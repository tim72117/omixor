package voice_test

import (
	"encoding/json"
	"strings"
	"testing"

	"omixor-core/module"
	"omixor-core/service"
)

// ---- 遷移與表名 ----

func TestMigrationsApplyAndNaming(t *testing.T) {
	e, boss, _ := newEnv(t)
	var vm *module.ModuleMigrations
	for _, m := range module.Migrations() {
		if m.Module == "voice" {
			vm = &m
		}
	}
	if vm == nil || len(vm.Migrations) != 1 || vm.Migrations[0].Version != 1 {
		t.Fatalf("模組要宣告遷移 #1:%+v", vm)
	}
	for _, tb := range vm.Migrations[0].Tables {
		if !strings.HasPrefix(tb, module.TablePrefix("voice")) {
			t.Fatalf("表名要有前綴 omixor_voice_:%s", tb)
		}
	}
	// 表真的在、可用;再跑一次遷移冪等
	e.enqueue(boss, "batch", script1)
	if err := module.Migrate(t.Context(), e.st, t.Logf); err != nil {
		t.Fatalf("再跑一次遷移:%v", err)
	}
	var n int
	if err := e.st.ModuleDB().QueryRow(t.Context(), `select count(*) from omixor_voice_jobs`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("工作表:%d %v", n, err)
	}
	// 外鍵 on delete cascade:欄位對得上(id 是 uuid、狀態有 check)
	if _, err := e.st.ModuleDB().Exec(t.Context(), `update omixor_voice_jobs set state = 'bogus'`); err == nil {
		t.Fatal("狀態要有 check 限制")
	}
}

// 模組拿掉(沒編進來):資料表與資料原封不動,只是被標成「脫離」
func TestPluginRemovalKeepsTable(t *testing.T) {
	e, boss, _ := newEnv(t)
	e.enqueue(boss, "batch", script1)
	det, err := e.st.DetachedModules(t.Context(), []string{}) // 啟用清單沒有 voice = 這版程式沒編進它
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range det {
		if d.Module == "voice" {
			found = len(d.Tables) == 1 && d.Tables[0] == "omixor_voice_jobs"
		}
	}
	if !found {
		t.Fatalf("要標成脫離、列出它的表:%+v", det)
	}
	var n int
	if err := e.st.ModuleDB().QueryRow(t.Context(), `select count(*) from omixor_voice_jobs`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("資料要留著:%d %v", n, err)
	}
}

// ---- 憑證與設定 ----

func TestCredentialVerify(t *testing.T) {
	e, boss, alice := newEnv(t)
	// 還沒設網址:不能存憑證(409),也不會連網站
	code, out := e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(409, code, out, "沒設網址")
	if e.site.contacted() {
		t.Fatal("沒設網址不該連網站")
	}
	e.as(boss, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	code, out = e.as(alice, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(403, code, out, "成員存憑證")
	code, out = e.as(boss, "POST", credPath, `{"token":"adm_wrongTokenValue0123456789"}`)
	e.want(400, code, out, "壞 token", "wrongTokenValue")
	if _, err := e.st.GetOrgSecret("o1", "voice"); err == nil {
		t.Fatal("驗證失敗不該存")
	}
	code, out = e.as(boss, "POST", credPath, `{"token":"`+siteToken+`"}`)
	e.want(200, code, out, "存憑證")
	if !strings.Contains(out, `"configured":true`) || !strings.Contains(out, siteHost) || !strings.Contains(out, `"method":"bearer"`) {
		t.Fatalf("狀態:%s", out)
	}
	code, out = e.as(alice, "GET", "/api/orgs/o1/integrations/credentials", "")
	e.want(200, code, out, "成員讀憑證狀態")
	if !strings.Contains(out, `"kind":"voice"`) {
		t.Fatalf("憑證列表要有 voice:%s", out)
	}
	code, out = e.as(boss, "POST", credPath, `{"method":"pat","token":"`+siteToken+`"}`)
	e.want(400, code, out, "不認得的 method")
	// 驗證只讀、不寫任何腳本
	if e.site.putCount() != 0 {
		t.Fatal("驗證不該寫網站")
	}
}

func TestSettingsAuthzAndValidation(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")

	// 沒存過:成員可讀;isProduction 預設 true(寧可多警告)
	code, out := e.as(alice, "GET", o1+"settings", "")
	e.want(200, code, out, "成員讀")
	if r := result(t, out); r["baseUrl"] != "" || r["saved"] != false || r["isProduction"] != true {
		t.Fatalf("預設:%s", out)
	}
	code, out = e.as(alice, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	e.want(403, code, out, "成員改")
	code, out = e.as(carol, "GET", o1+"settings", "")
	e.want(403, code, out, "非成員讀")
	code, out = e.as(carol, "POST", o1+"settings", `{"baseUrl":"`+siteBase+`"}`)
	e.want(403, code, out, "非成員改")
	code, out = e.call("", "GET", o1+"settings", "")
	e.want(401, code, out, "沒登入")
	if code, _ := e.call("omxo_0123456789abcdef", "GET", o1+"settings", ""); code != 401 && code != 403 {
		t.Fatalf("OAuth 讀設定要被擋:%d", code)
	}

	code, out = e.as(boss, "POST", o1+"settings", `{"baseUrl":" https://Site.Example.com/ ","bucket":" shuttle-voice ","isProduction":false}`)
	e.want(200, code, out, "管理員改")
	r := result(t, out)
	if r["baseUrl"] != siteBase || r["bucket"] != "shuttle-voice" || r["isProduction"] != false || r["saved"] != true || r["updatedBy"] == "" {
		t.Fatalf("存好的設定:%s", out)
	}
	// 沒給的欄位不動、空字串清掉
	e.as(boss, "POST", o1+"settings", `{"isProduction":true}`)
	_, out = e.as(alice, "GET", o1+"settings", "")
	if r := result(t, out); r["baseUrl"] != siteBase || r["bucket"] != "shuttle-voice" || r["isProduction"] != true {
		t.Fatalf("只改 isProduction:%s", out)
	}
	e.as(boss, "POST", o1+"settings", `{"bucket":""}`)
	_, out = e.as(alice, "GET", o1+"settings", "")
	if r := result(t, out); r["bucket"] != "" {
		t.Fatalf("清掉:%s", out)
	}
	// 格式:只收 https、不收帳密 / query / fragment、bucket 名稱要像 bucket
	for _, bad := range []string{`{"baseUrl":"http://site.example.com"}`, `{"baseUrl":"https://u:p@site.example.com"}`, `{"baseUrl":"https://site.example.com/?a=1"}`,
		`{"baseUrl":"ftp://site.example.com"}`, `{"baseUrl":"site.example.com"}`, `{"bucket":"Bad Bucket!"}`, `{"baseUrl":5}`} {
		code, out = e.as(boss, "POST", o1+"settings", bad)
		e.want(400, code, out, "壞設定 "+bad)
	}
}

// ---- 送出工作 ----

func TestEnqueueValidationAndAuthz(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")
	// 成員、非成員不能送;沒登入 401
	code, out := e.as(alice, "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(403, code, out, "成員送工作")
	code, out = e.as(carol, "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(403, code, out, "非成員送工作")
	code, out = e.call("", "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(401, code, out, "沒登入")

	long := strings.Repeat("a", 300) + ".voice.json"
	bigOpts, _ := json.Marshal(map[string]any{"x": strings.Repeat("y", 9000)})
	for name, body := range map[string]string{
		"路徑穿越":         `{"kind":"batch","script":"web/../../etc/passwd.voice.json"}`,
		"只有 ..":        `{"kind":"batch","script":"../x.voice.json"}`,
		"絕對路徑":         `{"kind":"batch","script":"/etc/x.voice.json"}`,
		"雙斜線":          `{"kind":"batch","script":"a//x.voice.json"}`,
		"點段":           `{"kind":"batch","script":"a/./x.voice.json"}`,
		"副檔名不對":        `{"kind":"batch","script":"launch/2.1.json"}`,
		"結尾多字":         `{"kind":"batch","script":"launch/2.1.voice.json.exe"}`,
		"空白字元":         `{"kind":"batch","script":"launch/a b.voice.json"}`,
		"反斜線":          `{"kind":"batch","script":"launch\\x.voice.json"}`,
		"換行":           `{"kind":"batch","script":"launch/x.voice.json\n"}`,
		"太長":           `{"kind":"batch","script":"` + long + `"}`,
		"沒有 script":    `{"kind":"batch"}`,
		"壞 kind":       `{"kind":"shell","script":"` + script1 + `"}`,
		"沒有 kind":      `{"script":"` + script1 + `"}`,
		"options 不是物件": `{"kind":"batch","script":"` + script1 + `","options":[1]}`,
		"options 太大":   `{"kind":"batch","script":"` + script1 + `","options":` + string(bigOpts) + `}`,
		"不是 JSON":      `{{`,
	} {
		code, out = e.as(boss, "POST", o1+"jobs", body)
		if code != 400 {
			t.Errorf("%s:要 400,實際 %d %s", name, code, out)
		}
	}
	// body 太大:413
	code, out = e.as(boss, "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`","pad":"`+strings.Repeat("z", 40<<10)+`"}`)
	e.want(413, code, out, "body 太大")
	var n int
	_ = e.st.ModuleDB().QueryRow(t.Context(), `select count(*) from omixor_voice_jobs`).Scan(&n)
	if n != 0 {
		t.Fatalf("驗證失敗不該建工作:%d", n)
	}

	// 合法:collect 也可以;options 原樣(壓縮)存起來;沒給 options = {}
	code, out = e.as(boss, "POST", o1+"jobs", `{"kind":"collect","script":"`+script1+`","options":{ "limit": 5 }}`)
	e.want(200, code, out, "送出 collect")
	r := result(t, out)
	if r["state"] != "queued" || r["kind"] != "collect" || r["requestedBy"] == "" {
		t.Fatalf("%s", out)
	}
	if o, _ := json.Marshal(r["options"]); string(o) != `{"limit":5}` {
		t.Fatalf("options:%s", o)
	}
	code, out = e.as(boss, "POST", o1+"jobs", `{"kind":"batch","script":"`+script2+`"}`)
	e.want(200, code, out, "送出 batch")
	if o, _ := json.Marshal(result(t, out)["options"]); string(o) != `{}` {
		t.Fatalf("預設 options:%s", o)
	}
}

// 排隊中的工作每個組織最多 50 個
func TestQueueCap(t *testing.T) {
	e, boss, _ := newEnv(t)
	for i := 0; i < 50; i++ {
		e.enqueue(boss, "batch", script1)
	}
	code, out := e.as(boss, "POST", o1+"jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(429, code, out, "第 51 個")
	// 別的組織不受影響(o2 的管理員 boss 也是伺服器管理員)
	if _, err := boss.SaveSystemSettings("o2", service.SystemSettingsInput{Features: map[string]bool{"pipelines.voice": true}}); err != nil {
		t.Fatal(err)
	}
	code, out = e.as(boss, "POST", "/api/orgs/o2/integrations/voice/jobs", `{"kind":"batch","script":"`+script1+`"}`)
	e.want(200, code, out, "別的組織")
}

// ---- 清單、詳情、取消 ----

func TestListDetailCancel(t *testing.T) {
	e, boss, alice := newEnv(t)
	carol := e.login("evo-carol")
	queued := e.enqueue(boss, "batch", script2)
	// 先把一個做到 review(它先領到 → 要先送出這個再領,確保領到的是它)
	// 這裡簡單:取消 queued 那個,再用 doneJob
	code, out := e.as(alice, "POST", o1+"jobs/"+queued+"/cancel", "")
	e.want(403, code, out, "成員取消")
	code, out = e.as(boss, "POST", o1+"jobs/"+queued+"/cancel", "")
	e.want(200, code, out, "管理員取消")
	if result(t, out)["state"] != "cancelled" {
		t.Fatal(out)
	}
	code, out = e.as(boss, "POST", o1+"jobs/"+queued+"/cancel", "")
	e.want(409, code, out, "已取消的不能再取消")

	before := voiceFile(script1, 0, "")["after"].(string)
	f1 := voiceFile(script1, 1, before)
	id := e.doneJob(boss, script1, f1)

	code, out = e.as(alice, "GET", o1+"jobs", "")
	e.want(200, code, out, "成員讀清單")
	list := resultList(t, out)
	if len(list) != 2 || list[0]["id"] != id || list[0]["state"] != "review" { // 新的在前
		t.Fatalf("清單:%s", out)
	}
	// 清單的檔案只有路徑 / sha / 大小,沒有內容
	if strings.Contains(out, "hello 1") || strings.Contains(out, `"after"`) || strings.Contains(out, `"before"`) {
		t.Fatalf("清單不能帶檔案內容:%s", out)
	}
	files := list[0]["files"].([]any)
	f := files[0].(map[string]any)
	if f["path"] != script1 || f["sha256"] != f1["sha256"] || int(f["size"].(float64)) != len(f1["after"].(string)) || list[0]["audioCount"] != 1.0 {
		t.Fatalf("摘要:%v", list[0])
	}
	// 狀態過濾(逗號與重複參數);壞狀態 400
	_, out = e.as(alice, "GET", o1+"jobs?state=cancelled", "")
	if l := resultList(t, out); len(l) != 1 || l[0]["id"] != queued {
		t.Fatalf("過濾:%s", out)
	}
	_, out = e.as(alice, "GET", o1+"jobs?state=review,cancelled", "")
	if l := resultList(t, out); len(l) != 2 {
		t.Fatalf("多個狀態:%s", out)
	}
	code, out = e.as(alice, "GET", o1+"jobs?state=nope", "")
	e.want(400, code, out, "壞狀態")
	code, out = e.as(carol, "GET", o1+"jobs", "")
	e.want(403, code, out, "非成員讀清單")

	// 詳情:diff、音檔、紀錄
	code, out = e.as(alice, "GET", o1+"jobs/"+id, "")
	e.want(200, code, out, "成員讀詳情")
	r := result(t, out)
	df := r["files"].([]any)[0].(map[string]any)
	diff := df["diff"].(string)
	if !strings.Contains(diff, "@@") || !strings.Contains(diff, "+    \"hello 1\"") || !strings.Contains(diff, "-    \"hello 0\"") || df["isNew"] != false {
		t.Fatalf("diff:%s", diff)
	}
	if a := r["audio"].([]any); len(a) != 1 || a[0].(map[string]any)["url"] != "https://storage.googleapis.com/shuttle-voice/launch/a1.mp3" || r["log"] != "ok" {
		t.Fatalf("音檔與紀錄:%s", out)
	}
	code, out = e.as(carol, "GET", o1+"jobs/"+id, "")
	e.want(403, code, out, "非成員讀詳情")
	for _, bad := range []string{"nope", "00000000-0000-0000-0000-000000000000", "../x"} {
		code, out = e.as(alice, "GET", o1+"jobs/"+bad, "")
		e.want(404, code, out, "找不到 "+bad)
	}
	// 別的組織的工作在這個組織查不到
	code, out = e.as(boss, "GET", "/api/orgs/o2/integrations/voice/jobs/"+id, "")
	e.want(404, code, out, "跨組織")

	// 待審核的可以取消;取消後不能發佈(發佈在 publish_test)
	code, out = e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
	e.want(200, code, out, "取消待審核")
}

// ---- 重試、移除 ----

func TestRetryFailedJob(t *testing.T) {
	e, boss, alice := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	retry := o1 + "jobs/" + id + "/retry"
	code, out := e.as(boss, "POST", retry, "")
	e.want(409, code, out, "排隊中的不能重試")
	if j := e.next(boss, "a1"); j == nil || j["id"] != id {
		t.Fatalf("領工作:%v", j)
	}
	code, out = e.report(boss, id, map[string]any{"state": "failed", "message": "network error", "result": map[string]any{"log": "boom"}})
	e.want(200, code, out, "回報失敗")
	code, out = e.as(alice, "POST", retry, "")
	e.want(403, code, out, "成員重試")
	code, out = e.as(boss, "POST", retry, "")
	e.want(200, code, out, "管理員重試")
	if r := result(t, out); r["state"] != "queued" || r["agent"] != nil || r["message"] != nil {
		t.Fatalf("重試後:%s", out)
	}
	// 舊的租約作廢,重新領得到、上次的紀錄清掉
	code, out = e.report(boss, id, map[string]any{"state": "running"})
	e.want(409, code, out, "舊租約不能回報")
	_, out = e.as(boss, "GET", o1+"jobs/"+id, "")
	if _, ok := result(t, out)["log"]; ok {
		t.Fatalf("上次的紀錄要清掉:%s", out)
	}
	if j := e.next(boss, "a2"); j == nil || j["id"] != id {
		t.Fatalf("重試後要能再領:%v", j)
	}
}

func TestRetryRespectsQueueCapAndImportedHistory(t *testing.T) {
	e, boss, _ := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	e.next(boss, "a1")
	e.report(boss, id, map[string]any{"state": "failed"})
	for i := 0; i < 50; i++ {
		e.enqueue(boss, "batch", script1)
	}
	code, out := e.as(boss, "POST", o1+"jobs/"+id+"/retry", "")
	e.want(429, code, out, "排隊滿了不能重試")
	// 匯入的舊紀錄:腳本欄位不是代理能執行的格式
	if _, err := e.st.ModuleDB().Exec(t.Context(), `update omixor_voice_jobs set script = '(all scripts)' where id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ModuleDB().Exec(t.Context(), `update omixor_voice_jobs set state = 'cancelled' where state = 'queued'`); err != nil {
		t.Fatal(err)
	}
	code, out = e.as(boss, "POST", o1+"jobs/"+id+"/retry", "")
	e.want(409, code, out, "匯入的紀錄")
}

func TestDiscardFinishedJob(t *testing.T) {
	e, boss, alice := newEnv(t)
	id := e.enqueue(boss, "batch", script1)
	discard := o1 + "jobs/" + id + "/discard"
	code, out := e.as(boss, "POST", discard, "")
	e.want(409, code, out, "排隊中的不能移除")
	code, out = e.as(boss, "POST", o1+"jobs/"+id+"/cancel", "")
	e.want(200, code, out, "取消")
	code, out = e.as(alice, "POST", discard, "")
	e.want(403, code, out, "成員移除")
	code, out = e.as(boss, "POST", "/api/orgs/o2/integrations/voice/jobs/"+id+"/discard", "")
	e.want(404, code, out, "跨組織")
	code, out = e.as(boss, "POST", discard, "")
	e.want(200, code, out, "管理員移除")
	code, out = e.as(boss, "POST", discard, "")
	e.want(404, code, out, "已經移除")
}

// 收結果與「全部腳本」的批次可以不給 script(同代理的規則)
func TestEnqueueWithoutScript(t *testing.T) {
	e, boss, _ := newEnv(t)
	for _, body := range []string{`{"kind":"collect"}`, `{"kind":"batch","options":{"all":true}}`} {
		code, out := e.as(boss, "POST", o1+"jobs", body)
		e.want(200, code, out, body)
	}
	for _, body := range []string{`{"kind":"batch","options":{"all":false}}`, `{"kind":"batch","options":{"all":"yes"}}`, `{"kind":"collect","script":"../x.voice.json"}`} {
		code, out := e.as(boss, "POST", o1+"jobs", body)
		e.want(400, code, out, body)
	}
}
