package voice_test

import (
	"strings"
	"testing"
)

// 發佈:只有網頁登入(cookie → Browser)的組織管理員 + confirm: true;PUT 到網站再讀回比對。
// server 網頁層的限頻、web.publish 稽核與 confirm 攔截在 server/plugin_voice_test.go;這裡測模組自己的規則。

func (e *env) publishPath(id string) string { return o1 + "jobs/" + id + "/publish" }

func (e *env) auditActions() []string {
	e.t.Helper()
	list, err := e.st.ListAudit(200)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range list {
		out = append(out, a.Action)
	}
	return out
}

func TestPublishAuthz(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	pub := e.publishPath(id)

	// omx_ token(代理、CLI)就算是組織管理員、帶了 confirm 也不能發佈
	code, out := e.as(boss, "POST", pub, `{"confirm":true}`)
	e.want(403, code, out, "omx_ token 發佈")
	// OAuth、沒登入
	if code, _ := e.call("omxo_0123456789abcdef", "POST", pub, `{"confirm":true}`); code != 401 && code != 403 {
		t.Fatalf("OAuth 發佈:%d", code)
	}
	code, out = e.call("", "POST", pub, `{"confirm":true}`)
	e.want(401, code, out, "沒登入發佈")
	// 瀏覽器:成員 403、非成員 403、管理員沒 confirm 400
	code, out = e.browser(e.web(alice), "POST", pub, `{"confirm":true}`)
	e.want(403, code, out, "成員發佈")
	code, out = e.browser(e.web(carol), "POST", pub, `{"confirm":true}`)
	e.want(403, code, out, "非成員發佈")
	webBoss := e.web(boss)
	for _, body := range []string{``, `{}`, `{"confirm":false}`, `{"confirm":"yes"}`} {
		code, out = e.browser(webBoss, "POST", pub, body)
		if code != 400 {
			t.Fatalf("沒 confirm(%q):%d %s", body, code, out)
		}
	}
	// 以上都沒送到網站
	if e.site.putCount() != 0 {
		t.Fatal("被拒的請求不該寫網站")
	}
	_, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "review" {
		t.Fatalf("狀態不該變:%s", out)
	}
}

func TestPublishSuccessAndNoSecretLeak(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	f1, f2 := voiceFile(script1, 1, ""), voiceFile(script2, 2, "")
	f1["course"], f1["lesson"] = "launch", "2.1"
	id := e.doneJob(boss, script1, f1, f2)
	web := e.web(boss)

	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(200, code, out, "發佈")
	r := result(t, out)
	if r["state"] != "published" || r["publishedAt"] == nil || r["publishedBy"] == "" {
		t.Fatalf("發佈結果:%s", out)
	}
	// 網站收到:路徑去掉旁白專案前綴、用管理員 token、課程與課編號放 query、內容原樣
	e.site.mu.Lock()
	puts := append([]putRec{}, e.site.puts...)
	auths := append([]string{}, e.site.auths...)
	e.site.mu.Unlock()
	if len(puts) != 2 || puts[0].path != "launch/2.1.voice.json" || puts[0].query != "course=launch&lesson=2.1" || puts[0].body != f1["after"] ||
		puts[1].path != "launch/2.2.voice.json" || puts[1].query != "" || puts[1].body != f2["after"] {
		t.Fatalf("PUT:%+v", puts)
	}
	for _, a := range auths[len(auths)-4:] { // 最後 2 次 PUT + 2 次 GET 都帶 token
		if a != "Bearer "+siteToken {
			t.Fatalf("要帶管理員 token:%v", auths)
		}
	}
	// 詳情與清單:每個檔案標 ok、沒有 token
	for _, path := range []string{"jobs/" + id, "jobs"} {
		_, out = e.as(alice, "GET", o1+path, "")
		if strings.Contains(out, siteToken) {
			t.Fatalf("%s 洩漏 token", path)
		}
		if path == "jobs/"+id {
			for _, f := range result(t, out)["files"].([]any) {
				if f.(map[string]any)["publish"] != "ok" {
					t.Fatalf("檔案要標 ok:%s", out)
				}
			}
		}
	}
	// 稽核:模組寫 voice.publish、送出時寫 voice.job.enqueue
	acts := strings.Join(e.auditActions(), ",")
	if !strings.Contains(acts, "voice.publish") || !strings.Contains(acts, "voice.job.enqueue") {
		t.Fatalf("稽核:%s", acts)
	}
	// 已經 published:不能再發佈、不能取消
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(409, code, out, "重複發佈")
	code, out = e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
	e.want(409, code, out, "取消已發佈")
	if e.site.putCount() != 2 {
		t.Fatal("重複發佈不該再寫網站")
	}
}

func TestPublishStateRules(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	web := e.web(boss)
	// queued / running / cancelled / failed 都不能發佈
	q := e.enqueue(boss, "batch", script1)
	code, out := e.browser(web, "POST", e.publishPath(q), `{"confirm":true}`)
	e.want(409, code, out, "排隊中發佈")
	e.next(boss, "a")
	code, out = e.browser(web, "POST", e.publishPath(q), `{"confirm":true}`)
	e.want(409, code, out, "執行中發佈")
	e.report(boss, q, map[string]any{"state": "failed"})
	code, out = e.browser(web, "POST", e.publishPath(q), `{"confirm":true}`)
	e.want(409, code, out, "失敗的發佈")
	// review 但沒有檔案:沒東西可發佈
	empty := e.doneJob(boss, script2)
	code, out = e.browser(web, "POST", e.publishPath(empty), `{"confirm":true}`)
	e.want(409, code, out, "沒有檔案")
	// 取消後不能發佈
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(409, code, out, "取消後發佈")
	// 找不到
	code, out = e.browser(web, "POST", e.publishPath("00000000-0000-0000-0000-000000000000"), `{"confirm":true}`)
	e.want(404, code, out, "找不到")
	if e.site.putCount() != 0 {
		t.Fatal("不該寫網站")
	}
}

func TestPublishNeedsSettingsAndCredential(t *testing.T) {
	e, boss, _ := newEnv(t)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	web := e.web(boss)
	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(409, code, out, "沒設網址")
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(409, code, out, "沒有憑證")
	if !strings.Contains(out, "credential") || e.site.contacted() {
		t.Fatalf("要說明沒憑證、不連網站:%s", out)
	}
	_, out = e.as(boss, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "review" {
		t.Fatal("狀態不該變")
	}
}

// 讀回不一致:維持 review、說明哪個檔案、記下每個檔案的結果;修好後再發佈只重送失敗的
func TestPublishReadbackMismatchThenRetry(t *testing.T) {
	e, boss, alice := newEnv(t)
	e.setup(boss)
	f1, f2 := voiceFile(script1, 1, ""), voiceFile(script2, 2, "")
	id := e.doneJob(boss, script1, f1, f2)
	web := e.web(boss)

	e.site.tamper = func(path, body string) string {
		if strings.HasSuffix(path, "2.2.voice.json") {
			return strings.Replace(body, "hello 2", "HELLO", 1)
		}
		return body
	}
	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(502, code, out, "讀回不一致", "SECRETDETAIL")
	if !strings.Contains(out, "2.2.voice.json") || !strings.Contains(out, "differs") || !strings.Contains(out, "1 of 2") {
		t.Fatalf("要說明哪個檔案、為什麼:%s", out)
	}
	_, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	r := result(t, out)
	files := r["files"].([]any)
	if r["state"] != "review" || r["publishedAt"] != nil || files[0].(map[string]any)["publish"] != "ok" ||
		!strings.Contains(files[1].(map[string]any)["publish"].(string), "differs") || !strings.Contains(r["message"].(string), "failed for 1 of 2") {
		t.Fatalf("維持 review、記下每個檔案的結果:%s", out)
	}
	// 網站修好:再按一次只重送失敗的那個
	e.site.tamper = nil
	before := e.site.putCount()
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(200, code, out, "重試")
	if n := e.site.putCount() - before; n != 1 {
		t.Fatalf("只該重送 1 個檔案,實際 %d", n)
	}
	if result(t, out)["state"] != "published" {
		t.Fatal(out)
	}
}

func TestPublishUpstreamErrors(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	web := e.web(boss)
	for _, status := range []int{401, 403, 500, 404} {
		e.site.putStatus = status
		code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
		e.want(502, code, out, "上游錯誤", "SECRETDETAIL")
	}
	e.site.putStatus = 0
	// 讀回不是 JSON(例如網站回 HTML)也算失敗
	e.site.tamper = func(string, string) string { return "<html>oops</html>" }
	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(502, code, out, "讀回不是 JSON")
	e.site.tamper = nil
	// 網站把 JSON 重新排版:內容一樣就算一致
	e.site.reformat = true
	code, out = e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(200, code, out, "重新排版")
}

// 發佈中途工作被取消:不會變成 published
func TestPublishCancelledMidway(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	web := e.web(boss)
	e.site.tamper = func(path, body string) string { // 讀回的當下取消(模擬使用者同時按了取消)
		e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
		return body
	}
	code, out := e.browser(web, "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(409, code, out, "發佈中取消")
	_, out = e.as(boss, "GET", o1+"jobs/"+id, "")
	if result(t, out)["state"] != "cancelled" {
		t.Fatalf("要維持 cancelled:%s", out)
	}
}

// 伺服器管理員在瀏覽器裡是一般成員:能不能發佈看的是組織管理員身分(boss 在 o1 是管理員),別的組織的管理員不能動這個組織
func TestPublishOtherOrgAdminRejected(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.setup(boss)
	id := e.doneJob(boss, script1, voiceFile(script1, 1, ""))
	// 在 o2 當管理員、但不是 o1 成員的人
	if _, err := boss.SaveMember("o2", "bob@example.com", "admin"); err != nil {
		t.Fatal(err)
	}
	other := e.login("evo-bob")
	if p := e.principal(other); p.User.Role == "admin" || p.Browser {
		t.Fatalf("測試前提:bob 不是伺服器管理員:%+v", p.User)
	}
	code, out := e.browser(e.web(other), "POST", e.publishPath(id), `{"confirm":true}`)
	e.want(403, code, out, "別的組織的管理員")
}
