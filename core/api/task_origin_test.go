package api_test

import (
	"testing"

	"omixor-core/model"
	"omixor-core/service"
)

// omixor-runner 走的路:列待領取要求來源、領取要求來源、回報 held、讀 runner 清單
func TestTaskOriginOverREST(t *testing.T) {
	e := newEnv(t)
	boss := e.login("evo-boss")
	if _, err := boss.CreateOrg("o1", "組織一"); err != nil {
		t.Fatal(err)
	}
	if _, err := boss.SaveAgent("o1", model.Agent{ID: "dev", Name: "工程師", Active: true}); err != nil {
		t.Fatal(err)
	}
	task, err := boss.AssignTask("o1", service.TaskInput{AgentID: "dev", Title: "處理"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := boss.ListAgentTasks("o1", service.TaskFilter{Status: "queued"})
	if err != nil || list[0].Origin != nil {
		t.Fatalf("沒要求不給:%v %+v", err, list)
	}
	list, err = boss.ListAgentTasks("o1", service.TaskFilter{Status: "queued", Origin: true})
	if err != nil || list[0].Origin == nil || !list[0].Origin.Mine {
		t.Fatalf("列表來源:%v %+v", err, list)
	}
	if _, err := boss.SyncRunner("o1", "runner-boss-01", service.RunnerSyncInput{
		Held: []model.RunnerHeldTask{{TaskID: task.ID, Reason: model.HoldRole}}}); err != nil {
		t.Fatal(err)
	}
	var runners []service.RunnerView
	if err := boss.Do("GET", "/api/orgs/o1/runners", nil, &runners); err != nil || len(runners) != 1 || len(runners[0].Held) != 1 {
		t.Fatalf("held:%v %+v", err, runners)
	}
	v, err := boss.PreviewTask("o1", task.ID)
	if err != nil || v.Digest == "" || v.ContentDigest != list[0].Origin.Digest || v.Agent.ID != "dev" || len(v.Parts) == 0 {
		t.Fatalf("預覽:%v %+v", err, v)
	}
	cl, err := boss.ClaimTask("o1", service.ClaimInput{AgentID: "dev", TaskID: task.ID, Origin: true})
	if err != nil || cl.Task.Origin == nil || !cl.Task.Origin.Mine {
		t.Fatalf("領取來源:%v %+v", err, cl)
	}
}
