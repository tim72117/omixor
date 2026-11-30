package mcp_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"omixor-core/backend"
	"omixor-core/mcp"
	"omixor-core/model"
	"omixor-core/service"
)

// 撤回與重新開啟(issue_decision_withdraw、issue_decision_reopen):權限與狀態由 service 判斷,工具只轉發;
// 角色端點不開放;OAuth 唯讀擋掉、讀寫可用(同 issue_decision_answer),署名與權限照授權者本人
func TestDecisionWithdrawReopenTools(t *testing.T) {
	u := newUni(t)
	now := model.Now()
	people := map[string]model.User{}
	for _, n := range []string{"amy", "bob"} {
		user := model.User{ID: n, Email: n + "@x", Role: "member", CreatedAt: now}
		_ = u.svc.Store.SaveUser(user)
		_ = u.svc.Store.SaveMember(model.Member{Org: "lab", UserID: n, Email: user.Email, Role: "member", AddedAt: now})
		people[n] = user
	}
	endpoint := func(p *model.Principal) http.Handler {
		return mcp.AdminEndpoint(mcp.AdminEndpointConfig{Resolve: func(*http.Request) (backend.Backend, string, error) {
			return &backend.Local{Svc: u.svc, P: p}, "lab", nil
		}})
	}
	amy, bob, boss := endpoint(&model.Principal{User: people["amy"]}), endpoint(&model.Principal{User: people["bob"]}), endpoint(u.boss)
	add := func(title string) string {
		return ok(t, amy, "", "issue_decision_add", map[string]any{"title": title, "options": []any{"a", "b"}})["id"].(string)
	}
	id := func(v string) map[string]any { return map[string]any{"id": v} }

	// 撤回:別的一般成員 403;建立者可以;已撤回的 409;組織管理員可以撤回別人的
	d1, d2 := add("d1"), add("d2")
	failsWith(t, bob, "", "issue_decision_withdraw", id(d1), "只有建立者或組織管理員可以撤回")
	if w := ok(t, amy, "", "issue_decision_withdraw", id("dec-1")); w["id"] != d1 || w["status"] != "withdrawn" || w["createdBy"] != "amy@x" {
		t.Fatal(w)
	}
	failsWith(t, amy, "", "issue_decision_withdraw", id(d1), "不能撤回")
	if w := ok(t, boss, "", "issue_decision_withdraw", id(d2)); w["status"] != "withdrawn" {
		t.Fatal(w)
	}

	// 重新開啟:open 的 409;原處理人可以(答案清空);別的一般成員 403;組織管理員可以
	d3 := add("d3")
	failsWith(t, amy, "", "issue_decision_reopen", id(d3), "還沒處理過")
	ok(t, bob, "", "issue_decision_answer", map[string]any{"id": d3, "answer": "o1", "note": "n"})
	failsWith(t, amy, "", "issue_decision_reopen", id(d3), "只有組織管理員或原處理人可以重新開啟")
	if r := ok(t, bob, "", "issue_decision_reopen", id(d3)); r["status"] != "open" || r["answer"] != "" || r["answerNote"] != "" || r["decidedBy"] != "" {
		t.Fatal(r)
	}
	ok(t, bob, "", "issue_decision_answer", map[string]any{"id": d3, "answer": "o1"})
	if r := ok(t, boss, "", "issue_decision_reopen", id(d3)); r["status"] != "open" {
		t.Fatal(r)
	}
	for _, tool := range []string{"issue_decision_withdraw", "issue_decision_reopen"} {
		fails(t, boss, "", tool, id("DEC-99"), "DEC-99 not found")
		if _, e := call(t, boss, "", tool, map[string]any{}); e == "" {
			t.Fatal(tool, "沒給 id 要失敗")
		}
		if !mcp.AdminToolAllow[tool] || mcp.AgentToolAllow[tool] || mcp.ReadOnlyTools[tool] || !mcp.OAuthWriteTools[tool] {
			t.Fatal(tool, "分類不對")
		}
	}

	// 角色端點:不列出,呼叫也不行(就算是角色自己提的)
	if _, err := u.svc.SaveAgent(u.boss, "lab", model.Agent{ID: "cto", Name: "研發長", Active: true}); err != nil {
		t.Fatal(err)
	}
	tk, err := u.svc.AssignTask(u.boss, "lab", service.TaskInput{AgentID: "cto", Title: "做事"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := u.svc.ClaimTask(u.boss, "lab", service.ClaimInput{AgentID: "cto", TaskID: tk.ID})
	if err != nil {
		t.Fatal(err)
	}
	role, auth := mcp.AgentEndpoint(mcp.AgentEndpointConfig{Svc: u.svc}), "Bearer cto:"+claim.Credential.Secret
	mine := ok(t, role, auth, "issue_decision_add", map[string]any{"title": "角色提的", "kind": "help"})["id"].(string)
	listed := listTools(t, role, auth)
	for _, tool := range []string{"issue_decision_withdraw", "issue_decision_reopen"} {
		if slices.Contains(listed, tool) {
			t.Fatal("角色端點不能列出", tool)
		}
		if body := rpcPost(role, rpcReq(1, tool, id(mine)), auth).Body.String(); !strings.Contains(body, "Unknown tool: "+tool) {
			t.Fatal("角色端點不能呼叫", tool, body)
		}
	}
	if d := ok(t, boss, "", "issue_decisions", id(mine)); d["status"] != "open" {
		t.Fatal("被擋的呼叫不能有效果", d)
	}

	// OAuth(統一入口):唯讀擋掉;讀寫照授權者本人的權限,而且要帶 org
	oauth := func(user model.User, readOnly bool) http.Handler {
		return u.writeUnified(u.oauthPrincipal(user, readOnly))
	}
	d4 := add("d4")
	in := map[string]any{"org": "lab", "id": d4}
	if r := callRes(t, oauth(people["amy"], true), "issue_decision_withdraw", map[string]any{"org": "lab", "id": d4}); !r.isErr {
		t.Fatal("唯讀授權不能撤回", r)
	}
	if r := callRes(t, oauth(people["bob"], false), "issue_decision_withdraw", map[string]any{"org": "lab", "id": d4}); !r.isErr {
		t.Fatal("非建立者的一般成員不能撤回", r)
	}
	if r := callRes(t, oauth(people["amy"], false), "issue_decision_withdraw", map[string]any{"id": d4}); !r.isErr {
		t.Fatal("要帶 org", r)
	}
	if r := callRes(t, oauth(people["amy"], false), "issue_decision_withdraw", in); r.isErr || r.obj(t)["status"] != "withdrawn" {
		t.Fatal("建立者以讀寫授權可以撤回", r.all())
	}

	// 受限專案來源 Issue 的決定:非成員和不存在一樣
	prj, err := u.svc.CreateProject(u.boss, "lab", service.ProjectInput{Name: "機密", Key: "SEC", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := u.svc.CreateIssue(u.boss, "lab", service.IssueInput{Title: "機密 Issue", Project: &prj.ID})
	if err != nil {
		t.Fatal(err)
	}
	hidden := ok(t, boss, "", "issue_decision_add", map[string]any{"title": "機密", "kind": "help", "source_issue": sec.Key})["id"].(string)
	for _, tool := range []string{"issue_decision_withdraw", "issue_decision_reopen"} {
		fails(t, amy, "", tool, id(hidden), hidden+" not found")
	}
}
