package server

import (
	"strings"
	"testing"
)

// omixor-runner 的網頁路由:瀏覽器讀得到清單、能下指令(權限由核心判斷);回報(sync)不開放給 cookie
func TestWebRunnerRoutes(t *testing.T) {
	x := newAgentFixture(t)
	x.ok(x.amy, "GET", "/api/orgs/o/runners", "")
	x.ok(x.amy, "GET", "/api/orgs/o/runner-runs", "")
	// 路由有開放:沒有這台時是核心的 404
	w := browser(x.o, x.boss, "POST", "/api/orgs/o/runners/no-such-runner/command", `{"action":"pause"}`)
	wantCode(t, w, 404, "沒有這台 runner")

	w = browser(x.o, x.boss, "POST", "/api/orgs/o/runners/no-such-runner/sync", `{}`)
	wantCode(t, w, 403, "cookie 不能回報")
	if !strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
		t.Fatalf("sync 要被路由白名單擋下:%s", w.Body.String())
	}
}

// 角色設定:runner 用 token 回報,網頁讀寫;成員被核心拒絕;token 讀寫不了;回應不帶多送的欄位
func TestWebRunnerSettings(t *testing.T) {
	x := newAgentFixture(t)
	const runner = "/api/orgs/o/runners/runner-mac-001"
	bearer := []string{"Authorization", "Bearer omx_mac"}
	sync := `{"remoteControl":true,"settings":[{"agentId":"bot","timeoutMinutes":30,"workdir":"~/p","revision":""}]}`
	wantCode(t, x.o.do("POST", runner+"/sync", sync, bearer...), 200, "runner 回報")
	wantCode(t, x.o.do("GET", runner+"/settings", "", bearer...), 403, "token 讀不了設定")
	wantCode(t, x.o.do("POST", runner+"/settings", `{"agentId":"bot","timeoutMinutes":5}`, bearer...), 403, "token 改不了設定")
	wantCode(t, browser(x.o, x.amy, "GET", runner+"/settings", ""), 403, "成員看不到別人的設定")
	wantCode(t, browser(x.o, x.amy, "POST", runner+"/settings", `{"agentId":"bot","timeoutMinutes":5}`), 403, "成員改不了別人的設定")

	// omx_mac 就是 boss 的 token,所以 boss 是擁有者
	x.ok(x.boss, "GET", runner+"/settings", "")
	x.ok(x.boss, "POST", runner+"/settings", `{"agentId":"bot","timeoutMinutes":5,"workdir":"/","allowBash":true}`)
	w := x.o.do("POST", runner+"/sync", sync, bearer...)
	wantCode(t, w, 200, "取回修改")
	if body := w.Body.String(); !strings.Contains(body, `"changes"`) || strings.Contains(body, "workdir") || strings.Contains(body, "allowBash") {
		t.Fatalf("交付的修改只有四個欄位:%s", body)
	}
}

// 網頁的「開始」:先讀預覽拿 digest。唯讀路由要在白名單,誰能看由核心判斷(成員且看得到任務);
// 開始指令送出後,清單帶著是哪個任務(只給能控制這台的人)
func TestWebRunnerTaskPreviewAndPendingStart(t *testing.T) {
	x := newAgentFixture(t)
	id := x.newTask("整理")
	preview := tasksBase + "/" + id + "/preview"
	digest, _ := x.ok(x.boss, "GET", preview, "")["result"].(map[string]any)["digest"].(string)
	if digest == "" {
		t.Fatal("預覽要有 digest")
	}
	x.ok(x.amy, "GET", preview, "")
	w := browser(x.o, x.zed, "GET", preview, "")
	wantCode(t, w, 403, "別組織讀預覽")
	if strings.Contains(w.Body.String(), "網頁版的登入不能做這個操作") {
		t.Fatalf("路由要開放,拒絕要來自核心:%s", w.Body.String())
	}
	wantCode(t, x.o.do("GET", preview, ""), 401, "沒登入")

	const runner = "/api/orgs/o/runners/runner-mac-001"
	wantCode(t, x.o.do("POST", runner+"/sync", `{"remoteControl":true}`, "Authorization", "Bearer omx_mac"), 200, "runner 回報")
	x.ok(x.boss, "POST", runner+"/command", `{"action":"start","taskId":"`+id+`","digest":"`+digest+`"}`)
	pending := func(cookie string) (any, any) {
		v := x.ok(cookie, "GET", "/api/orgs/o/runners", "")["result"].([]any)[0].(map[string]any)
		return v["pendingCommand"], v["pendingTaskId"]
	}
	if cmd, task := pending(x.boss); cmd != "start" || task != id {
		t.Fatalf("擁有者要看到等著開始的任務:%v %v", cmd, task)
	}
	if cmd, task := pending(x.amy); cmd != nil || task != nil {
		t.Fatalf("不能控制這台的人看不到等著的指令與任務:%v %v", cmd, task)
	}
}
