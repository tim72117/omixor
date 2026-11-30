package voice_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
)

// 代理協定端對端:真的 core/api 路由、omx_ token、真的資料庫。

func TestAgentHappyPath(t *testing.T) {
	e, boss, alice := newEnv(t)

	// 沒有工作:{job: null}
	if j := e.next(boss, "laptop-1", "batch", "collect"); j != nil {
		t.Fatalf("沒有工作要回 null:%v", j)
	}
	id := e.enqueue(boss, "batch", script1)
	j := e.next(boss, "laptop-1", "batch", "collect")
	if j == nil || j["id"] != id || j["kind"] != "batch" || j["script"] != script1 || j["lease"] != 600.0 {
		t.Fatalf("領到的工作:%v", j)
	}
	if o, _ := json.Marshal(j["options"]); string(o) != `{}` {
		t.Fatalf("options:%s", o)
	}
	// 領到後是 running,記下代理名稱與租約到期時間
	_, out := e.as(alice, "GET", o1+"jobs/"+id, "")
	r := result(t, out)
	if r["state"] != "running" || r["agent"] != "laptop-1" || r["leaseUntil"] == nil {
		t.Fatalf("running:%s", out)
	}
	// 同一個組織同時只跑一個:還有排隊的也領不到
	id2 := e.enqueue(boss, "batch", script2)
	if j2 := e.next(boss, "laptop-2"); j2 != nil {
		t.Fatalf("同時最多一個執行中:%v", j2)
	}
	// 心跳:續約並更新進度訊息
	code, out := e.report(boss, id, map[string]any{"state": "running", "message": "submitted batch X"})
	e.want(200, code, out, "心跳")
	if r := result(t, out); r["state"] != "running" || r["lease"] != 600.0 {
		t.Fatalf("%s", out)
	}
	_, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	if result(t, out)["message"] != "submitted batch X" {
		t.Fatalf("進度訊息:%s", out)
	}
	// 完成 → review,租約清掉
	f := voiceFile(script1, 1, "")
	code, out = e.report(boss, id, map[string]any{"state": "done", "message": "1 file", "result": map[string]any{"files": []any{f}, "audio": []any{audioOK(1)}, "log": "line"}})
	e.want(200, code, out, "完成")
	if result(t, out)["state"] != "review" {
		t.Fatal(out)
	}
	_, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	if r := result(t, out); r["state"] != "review" || r["leaseUntil"] != nil || r["message"] != "1 file" {
		t.Fatalf("review:%s", out)
	}
	// 已經 review 的不能再回報(409);下一個工作現在領得到
	code, out = e.report(boss, id, map[string]any{"state": "running"})
	e.want(409, code, out, "review 後再回報")
	if j2 := e.next(boss, "laptop-1"); j2 == nil || j2["id"] != id2 {
		t.Fatalf("下一個工作:%v", j2)
	}
	// 失敗 → failed,保留紀錄
	code, out = e.report(boss, id2, map[string]any{"state": "failed", "message": "npm exited 1", "result": map[string]any{"log": "boom log", "files": []any{f}}})
	e.want(200, code, out, "失敗")
	_, out = e.as(alice, "GET", o1+"jobs/"+id2, "")
	r = result(t, out)
	if r["state"] != "failed" || r["message"] != "npm exited 1" || r["log"] != "boom log" || len(r["files"].([]any)) != 0 {
		t.Fatalf("failed(檔案不收、紀錄留著):%s", out)
	}
}

func TestAgentCaps(t *testing.T) {
	e, boss, _ := newEnv(t)
	collect := e.enqueue(boss, "collect", script1)
	batch := e.enqueue(boss, "batch", script2)
	// 只會 batch 的代理領不到 collect(即使它排在前面)
	if j := e.next(boss, "a", "batch"); j == nil || j["id"] != batch {
		t.Fatalf("caps=batch:%v", j)
	}
	e.report(boss, batch, map[string]any{"state": "failed"})
	// 不認得的 caps:什麼都領不到;空 caps = 全部
	if j := e.next(boss, "a", "teleport"); j != nil {
		t.Fatalf("不認得的 caps:%v", j)
	}
	if j := e.next(boss, "a"); j == nil || j["id"] != collect {
		t.Fatalf("空 caps = 全部:%v", j)
	}
}

func TestAgentLeaseExpiry(t *testing.T) {
	e, boss, alice := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	if j := e.next(boss, "old-agent"); j == nil {
		t.Fatal("領不到")
	}
	// 租約內別人領不到
	e.advance(9 * time.Minute)
	if j := e.next(boss, "new-agent"); j != nil {
		t.Fatalf("租約還沒到:%v", j)
	}
	// 心跳續約:再過 9 分鐘仍然在租約內
	code, out := e.report(boss, id, map[string]any{"state": "running"})
	e.want(200, code, out, "續約")
	e.advance(9 * time.Minute)
	if j := e.next(boss, "new-agent"); j != nil {
		t.Fatalf("續約後租約還沒到:%v", j)
	}
	// 逾時:放回排隊,新代理領到(同一個工作)
	e.advance(2 * time.Minute)
	j := e.next(boss, "new-agent")
	if j == nil || j["id"] != id {
		t.Fatalf("逾時要重新領到:%v", j)
	}
	_, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	if r := result(t, out); r["state"] != "running" || r["agent"] != "new-agent" {
		t.Fatalf("%s", out)
	}
	// 舊代理(回報帶了自己的名稱)已經不是持有者:409
	code, out = e.report(boss, id, map[string]any{"state": "running", "agent": "old-agent"})
	e.want(409, code, out, "舊代理回報")
	code, out = e.report(boss, id, map[string]any{"state": "running", "agent": "new-agent"})
	e.want(200, code, out, "新代理回報")
	// 逾時但沒人接手:原本的代理仍可回報(不浪費做完的結果)
	e.advance(20 * time.Minute)
	code, out = e.report(boss, id, map[string]any{"state": "done", "result": map[string]any{"files": []any{voiceFile(script1, 1, "")}}})
	e.want(200, code, out, "逾時但沒人接手")
}

func TestAgentOnlyLeaseHolderCanReport(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")
	id := e.enqueue(boss, "batch", script1)
	// alice(成員)是另一個使用者:領不到 boss 領走的,也不能回報它
	if j := e.next(alice, "alice-agent"); j == nil || j["id"] != id {
		t.Fatalf("成員也能當代理領工作:%v", j) // 還沒被領走,alice 先領
	}
	code, out := e.report(boss, id, map[string]any{"state": "running"})
	e.want(409, code, out, "非持有者回報")
	code, out = e.report(alice, id, map[string]any{"state": "running"})
	e.want(200, code, out, "持有者回報")
	// 非組織成員:領與回報都 403
	for _, p := range []struct{ path, body string }{{"agent/next", `{"agent":"x"}`}, {"agent/jobs/" + id + "/report", `{"state":"running"}`}} {
		code, out = e.as(carol, "POST", o1+p.path, p.body)
		e.want(403, code, out, "非成員 "+p.path)
	}
	// 找不到的工作 / 壞 id
	code, out = e.report(alice, "00000000-0000-0000-0000-000000000000", map[string]any{"state": "running"})
	e.want(404, code, out, "找不到")
	code, out = e.report(alice, "nope", map[string]any{"state": "running"})
	e.want(404, code, out, "壞 id")
	// 別的組織的工作:o2 的路徑查不到
	code, out = e.as(boss, "POST", "/api/orgs/o2/integrations/voice/agent/jobs/"+id+"/report", `{"state":"running"}`)
	e.want(404, code, out, "跨組織")
}

func TestAgentCancelledJobGets409(t *testing.T) {
	e, boss, _ := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	e.next(boss, "a")
	code, out := e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
	e.want(200, code, out, "取消執行中")
	for _, st := range []string{"running", "done", "failed"} {
		code, out = e.report(boss, id, map[string]any{"state": st, "result": map[string]any{"files": []any{}}})
		e.want(409, code, out, "取消後回報 "+st)
	}
	// 取消後放掉位置:下一個工作領得到
	id2 := e.enqueue(boss, "batch", script2)
	if j := e.next(boss, "a"); j == nil || j["id"] != id2 {
		t.Fatalf("%v", j)
	}
}

// 只有人的 omx_ token:沒登入 401、OAuth 403、角色憑證 401/403、瀏覽器 cookie 403
func TestAgentRoutesAuth(t *testing.T) {
	e, boss, _ := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	web := e.web(boss)

	for _, p := range []struct{ path, body string }{{"agent/next", `{"agent":"x"}`}, {"agent/jobs/" + id + "/report", `{"state":"running"}`}} {
		if code, out := e.call("", "POST", o1+p.path, p.body); code != 401 {
			t.Errorf("沒登入 %s:%d %s", p.path, code, out)
		}
		if code, out := e.call("omxo_0123456789abcdef", "POST", o1+p.path, p.body); code != 401 && code != 403 {
			t.Errorf("OAuth %s:%d %s", p.path, code, out)
		}
		if code, out := e.browser(web, "POST", o1+p.path, p.body); code != 403 {
			t.Errorf("瀏覽器 cookie %s:要 403,實際 %d %s", p.path, code, out)
		}
	}
	// 角色憑證(Bearer <agentId>:<secret>)
	if _, err := boss.SaveAgent("o1", model.Agent{ID: "cto", Name: "cto", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.AssignTask("o1", service.TaskInput{AgentID: "cto", Title: "t"}); err != nil {
		t.Fatal(err)
	}
	c, err := boss.ClaimTask("o1", service.ClaimInput{AgentID: "cto"})
	if err != nil || c.Credential == nil {
		t.Fatal(c, err)
	}
	role := "cto:" + c.Credential.Secret
	if code, out := e.call(role, "POST", o1+"agent/next", `{"agent":"x"}`); code != 401 && code != 403 {
		t.Errorf("角色憑證領工作:%d %s", code, out)
	}
	if code, out := e.call(role, "POST", o1+"agent/jobs/"+id+"/report", `{"state":"running"}`); code != 401 && code != 403 {
		t.Errorf("角色憑證回報:%d %s", code, out)
	}
	// 被擋的請求沒有動到工作
	_, out := e.as(boss, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "queued" {
		t.Fatalf("工作不該被動到:%s", out)
	}
}

// 大小與格式上限
func TestAgentLimits(t *testing.T) {
	e, boss, _ := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	e.next(boss, "a")
	ok := voiceFile(script1, 1, "")
	rep := func(res map[string]any) (int, string) {
		return e.report(boss, id, map[string]any{"state": "done", "result": res})
	}
	files := func(n int) []any {
		var out []any
		for i := 0; i < n; i++ {
			out = append(out, voiceFile("web/src/content/live/launch/f"+string(rune('a'+i))+".voice.json", i, ""))
		}
		return out
	}
	badSha := voiceFile(script1, 2, "")
	badSha["sha256"] = sha("other")
	notJSON := map[string]any{"path": script1, "after": "not json", "sha256": sha("not json")}
	bigAfter := strings.Repeat("a", 256<<10+1)
	big := map[string]any{"path": script1, "after": `"` + bigAfter + `"`, "sha256": sha(`"` + bigAfter + `"`)}
	dup := []any{ok, voiceFile(script1, 3, "")}
	bigLog := strings.Repeat("l", 64<<10+1)
	tooManyAudio := make([]any, 1001)
	for i := range tooManyAudio {
		tooManyAudio[i] = audioOK(i)
	}

	for name, c := range map[string]struct {
		want int
		res  map[string]any
	}{
		"21 個檔案":        {413, map[string]any{"files": files(21)}},
		"after 太大":      {413, map[string]any{"files": []any{big}}},
		"log 太大":        {413, map[string]any{"files": []any{}, "log": bigLog}},
		"audio 太多":      {413, map[string]any{"files": []any{}, "audio": tooManyAudio}},
		"sha 不符":        {400, map[string]any{"files": []any{badSha}}},
		"after 不是 JSON": {400, map[string]any{"files": []any{notJSON}}},
		"路徑重複":          {400, map[string]any{"files": dup}},
		"路徑穿越":          {400, map[string]any{"files": []any{voiceFile("web/../x.voice.json", 1, "")}}},
		"路徑副檔名":         {400, map[string]any{"files": []any{voiceFile("web/x.json", 1, "")}}},
		"音檔網址不是 https":  {400, map[string]any{"files": []any{ok}, "audio": []any{map[string]any{"segment": "s", "url": "http://storage.googleapis.com/b/o.mp3", "seconds": 1}}}},
		"音檔主機不對":        {400, map[string]any{"files": []any{ok}, "audio": []any{map[string]any{"segment": "s", "url": "https://evil.example.com/b/o.mp3", "seconds": 1}}}},
		"音檔主機偽裝":        {400, map[string]any{"files": []any{ok}, "audio": []any{map[string]any{"segment": "s", "url": "https://storage.googleapis.com.evil.example.com/b/o.mp3", "seconds": 1}}}},
		"音檔帳密":          {400, map[string]any{"files": []any{ok}, "audio": []any{map[string]any{"segment": "s", "url": "https://storage.googleapis.com@evil.example.com/b/o.mp3", "seconds": 1}}}},
		"音檔秒數負的":        {400, map[string]any{"files": []any{ok}, "audio": []any{map[string]any{"segment": "s", "url": "https://storage.googleapis.com/b/o.mp3", "seconds": -1}}}},
	} {
		if code, out := rep(c.res); code != c.want {
			t.Errorf("%s:要 %d,實際 %d %s", name, c.want, code, cut(out))
		}
	}
	// 沒有 result;message 太長;壞 state
	if code, out := e.report(boss, id, map[string]any{"state": "done"}); code != 400 {
		t.Errorf("done 沒有 result:%d %s", code, out)
	}
	if code, out := e.report(boss, id, map[string]any{"state": "running", "message": strings.Repeat("字", 501)}); code != 400 {
		t.Errorf("message 501 字:%d %s", code, out)
	}
	if code, out := e.report(boss, id, map[string]any{"state": "running", "message": strings.Repeat("字", 500)}); code != 200 {
		t.Errorf("message 500 字:%d %s", code, out)
	}
	if code, out := e.report(boss, id, map[string]any{"state": "paused"}); code != 400 {
		t.Errorf("壞 state:%d %s", code, out)
	}
	// 整個 body 超過 2 MiB:413
	huge := `{"state":"done","result":{"files":[],"log":"` + strings.Repeat("x", 2<<20) + `"}}`
	if code, out := e.as(boss, "POST", o1+"agent/jobs/"+id+"/report", huge); code != 413 {
		t.Errorf("2 MiB:%d %s", code, cut(out))
	}
	// 代理名稱:空、太長
	for _, body := range []string{`{"agent":""}`, `{"agent":"` + strings.Repeat("n", 61) + `"}`, `{"caps":["batch"]}`, `{"agent":"x","caps":["a","b","c","d","e","f","g","h","i"]}`} {
		if code, out := e.as(boss, "POST", o1+"agent/next", body); code != 400 {
			t.Errorf("next %s:%d %s", cut(body), code, out)
		}
	}
	// 上面都被拒:工作仍是 running(沒被改成 review),最後一次合法的 done 成功
	_, out := e.as(boss, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "running" {
		t.Fatalf("被拒的回報不該改狀態:%s", out)
	}
	if code, out := rep(map[string]any{"files": []any{ok}, "audio": []any{audioOK(1)}}); code != 200 {
		t.Fatalf("合法的 done:%d %s", code, out)
	}
	// 20 個檔案剛好是上限
	id2 := e.enqueue(boss, "batch", script2)
	e.next(boss, "a")
	if code, out := e.report(boss, id2, map[string]any{"state": "done", "result": map[string]any{"files": files(20)}}); code != http.StatusOK {
		t.Fatalf("20 個檔案:%d %s", code, out)
	}
}

func cut(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
