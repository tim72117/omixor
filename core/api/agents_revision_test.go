package api_test

import (
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// 角色整筆儲存的樂觀鎖:GET 給 revision,POST 帶 baseRevision;不帶的舊呼叫端照舊覆蓋
func TestAgentSaveBaseRevision(t *testing.T) {
	e := newEnv(t)
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	routine := model.AgentRoutine{ID: "r1", Title: "每日檢查", Kind: "daily", Hour: 9, Priority: "normal", Enabled: true}
	if _, err := boss.SaveAgent("o1", model.Agent{ID: "dev", Name: "工程師", Active: true, Routines: []model.AgentRoutine{routine}}); err != nil {
		t.Fatal(err)
	}
	read := func() service.AgentWithRevision {
		var list []service.AgentWithRevision
		if err := boss.Do("GET", "/api/orgs/o1/agents", nil, &list); err != nil || len(list) != 1 {
			t.Fatalf("list:%v %+v", err, list)
		}
		var one service.AgentWithRevision
		if err := boss.Do("GET", "/api/orgs/o1/agents/dev", nil, &one); err != nil || one.Revision == "" || one.Revision != list[0].Revision {
			t.Fatalf("單筆和清單的版本要一樣:%v %q %q", err, one.Revision, list[0].Revision)
		}
		return one
	}
	save := func(a model.Agent, base string) (int, map[string]any) {
		in := struct {
			model.Agent
			BaseRevision string `json:"baseRevision"`
		}{a, base}
		return e.rawDo(boss, "POST", "/api/orgs/o1/agents", nil, in)
	}

	opened := read() // 編輯畫面開著
	if _, err := boss.SaveAgent("o1", model.Agent{ID: "dev", Name: "工程師", Role: "別人寫的職責", Active: true, Routines: opened.Routines}); err != nil {
		t.Fatal(err) // 不帶 baseRevision:照舊覆蓋
	}
	stale := opened.Agent
	stale.Instructions = "我改的設定"
	code, body := save(stale, opened.Revision)
	current, _ := body["current"].(map[string]any)
	if code != 409 || body["code"] != "agentChanged" || current["role"] != "別人寫的職責" || current["revision"] != read().Revision {
		t.Fatalf("過期的版本要 409 並帶目前內容:%d %v", code, body)
	}
	if got := read(); got.Role != "別人寫的職責" || got.Instructions != "" {
		t.Fatalf("被拒絕的儲存不能改到資料:%+v", got.Agent)
	}

	// 例行任務排程只改 lastRunAt:版本不變,帶舊的 lastRunAt 存檔也不能蓋回去
	before := read()
	if _, err := boss.RunRoutine("o1", "dev", "r1", ""); err != nil {
		t.Fatal(err)
	}
	ran := read()
	if ran.Revision != before.Revision || ran.Routines[0].LastRunAt == nil {
		t.Fatalf("排程不算修改:%q %q %+v", before.Revision, ran.Revision, ran.Routines)
	}
	mine := before.Agent // 手上沒有 lastRunAt
	mine.Instructions = "我改的設定"
	if code, body := save(mine, before.Revision); code != 200 {
		t.Fatalf("版本相符要存得進去:%d %v", code, body)
	}
	after := read()
	if after.Instructions != "我改的設定" || after.Revision == before.Revision || after.Routines[0].LastRunAt == nil {
		t.Fatalf("%q %+v", after.Revision, after.Agent)
	}

	if err := boss.Do("POST", "/api/orgs/o1/agents/dev/delete", map[string]any{"transferTo": ""}, nil); err != nil {
		// 名下有剛排的任務:先轉給另一個角色
		if _, err := boss.SaveAgent("o1", model.Agent{ID: "other", Name: "其他", Active: true}); err != nil {
			t.Fatal(err)
		}
		if err := boss.Do("POST", "/api/orgs/o1/agents/dev/delete", map[string]any{"transferTo": "other"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if code, body := save(after.Agent, after.Revision); code != 409 || body["code"] != "agentChanged" || body["current"] != nil {
		t.Fatalf("刪掉的角色不能被舊畫面存回來:%d %v", code, body)
	}
}
