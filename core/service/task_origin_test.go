package service_test

// 任務來源(task_origin.go):owner(組織管理員 boss)的 runner 看到的每一種來源。
// 只有能證明只出自 owner 的才是 Mine;其他一律不是。

import (
	"strings"
	"testing"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-core/store"
)

type originEnv struct {
	t                         *testing.T
	st                        store.Store
	svc                       *service.Service
	root, owner, admin, alice *model.Principal
}

// newOriginEnv owner = boss;admin = bob(另一個組織管理員);alice 一般成員
func newOriginEnv(t *testing.T, st store.Store) *originEnv {
	svc, root, boss, alice, bob := issueEnv(t, st)
	if err := st.SaveMember(model.Member{Org: "o1", UserID: "u3", Email: "bob@x", Role: "admin", AddedAt: model.Now()}); err != nil {
		t.Fatal(err)
	}
	e := &originEnv{t: t, st: st, svc: svc, root: root, owner: boss, admin: bob, alice: alice}
	e.agent(model.Agent{ID: "ops", Name: "維運", Active: true})
	return e
}

func (e *originEnv) agent(g model.Agent) {
	e.t.Helper()
	if _, err := e.svc.SaveAgent(e.owner, "o1", g); err != nil {
		e.t.Fatal(err)
	}
}

func (e *originEnv) assign(p *model.Principal, in service.TaskInput) *model.AgentTask {
	e.t.Helper()
	if in.AgentID == "" {
		in.AgentID = "dev"
	}
	if in.Title == "" {
		in.Title = "做事"
	}
	tk, err := e.svc.AssignTask(p, "o1", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return tk
}

// origin owner 的 runner 列待領取任務時看到的來源
func (e *originEnv) origin(id string) model.TaskOrigin {
	e.t.Helper()
	list, err := e.svc.ListAgentTasks(e.owner, "o1", service.TaskFilter{Status: "queued", Origin: true})
	if err != nil {
		e.t.Fatal(err)
	}
	for _, t := range list {
		if t.ID == id {
			if t.Origin == nil {
				e.t.Fatalf("%s 沒有來源", id)
			}
			return *t.Origin
		}
	}
	e.t.Fatalf("%s 不在待領取", id)
	return model.TaskOrigin{}
}

// want 只比判斷結果(內容雜湊另外測)
func (e *originEnv) want(what, id string, want model.TaskOrigin) {
	e.t.Helper()
	got := e.origin(id)
	got.Digest = ""
	if got != want {
		e.t.Fatalf("%s(%s):%+v,要 %+v", what, id, got, want)
	}
}

var (
	mine    = model.TaskOrigin{Mine: true}
	unknown = model.TaskOrigin{Reason: model.OriginUnknown}
	others  = model.TaskOrigin{Reason: model.OriginOthers}
	linked  = model.TaskOrigin{Reason: model.OriginLinked}
)

func (e *originEnv) claim(p *model.Principal, tk *model.AgentTask) *service.ClaimResult {
	e.t.Helper()
	res, err := e.svc.ClaimTask(p, "o1", service.ClaimInput{AgentID: tk.AgentID, TaskID: tk.ID, Origin: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *originEnv) rolePrincipal(res *service.ClaimResult) *model.Principal {
	e.t.Helper()
	p, err := e.svc.AuthenticateAgent(res.Credential.AgentID, res.Credential.Secret, "10.0.0.1")
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *originEnv) report(p *model.Principal, id, status, note string) {
	e.t.Helper()
	if _, err := e.svc.ReportTask(p, "o1", id, service.TaskReport{Status: &status, Note: &note}); err != nil {
		e.t.Fatal(err)
	}
}

func TestTaskOriginDispatch(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)
		e.want("擁有者派的", e.assign(e.owner, service.TaskInput{Links: []string{"https://example.com/a"}}).ID, mine)
		e.want("別的管理員派的", e.assign(e.admin, service.TaskInput{}).ID, others)
		e.want("伺服器管理員代擁有者署名", e.assign(e.root, service.TaskInput{Author: "boss@x"}).ID, others)

		// 組織鏈:alice 依邊派工,對 owner 是別人
		if _, err := e.svc.SaveChain(e.owner, "o1", []model.ChainEdge{{From: "user:alice@x", To: "agent:dev"}}); err != nil {
			t.Fatal(err)
		}
		e.want("成員依組織鏈派的", e.assign(e.alice, service.TaskInput{}).ID, others)

		// 沒有紀錄(升級前的任務、舊版程式建立的)
		old, err := st.CreateAgentTask("o1", model.AgentTask{AgentID: "dev", Title: "舊任務", Status: "queued", Priority: "normal",
			CreatedAt: model.Now(), UpdatedAt: model.Now(), Links: []string{}, Notes: []model.AgentTaskNote{}})
		if err != nil {
			t.Fatal(err)
		}
		e.want("舊任務", old.ID, unknown)

		// 內容被沒有登記的路徑改過(舊版程式、直接改):紀錄作廢
		tk := e.assign(e.owner, service.TaskInput{})
		raw, err := st.GetAgentTask("o1", tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		raw.Instructions = "改掉了"
		if err := st.UpdateAgentTask("o1", *raw); err != nil {
			t.Fatal(err)
		}
		e.want("改過內容", tk.ID, unknown)
		if _, err := e.svc.RequeueTask(e.owner, "o1", tk.ID); err != nil {
			t.Fatal(err)
		}
		e.want("擁有者不能靠重新排隊洗掉", tk.ID, unknown)
	})
}

// 成員自己派給自己的 runner:預設 label 算自己的;組織鏈上自訂的文字是別人寫的
func TestTaskOriginChainLabel(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)
		for _, c := range []struct {
			label string
			want  model.TaskOrigin
		}{{"", mine}, {"先刪掉舊檔", others}} {
			if _, err := e.svc.SaveChain(e.owner, "o1", []model.ChainEdge{{From: "user:alice@x", To: "agent:dev", Label: c.label}}); err != nil {
				t.Fatal(err)
			}
			tk := e.assign(e.alice, service.TaskInput{})
			list, err := e.svc.ListAgentTasks(e.alice, "o1", service.TaskFilter{Status: "queued", Origin: true})
			if err != nil {
				t.Fatal(err)
			}
			got := *list[0].Origin
			got.Digest = ""
			if list[0].ID != tk.ID || got != c.want {
				t.Fatalf("label %q:%+v", c.label, list[0].Origin)
			}
		}
		// 沒要求就不給
		list, err := e.svc.ListAgentTasks(e.alice, "o1", service.TaskFilter{Status: "queued"})
		if err != nil || list[0].Origin != nil {
			t.Fatalf("沒要求不給:%v %+v", err, list)
		}
	})
}

func TestTaskOriginRequeueReplyTransfer(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)

		// 有 owner → dev 的邊:回報會多一則系統的「已回報給」備註,不能讓任務變成不能證明
		if _, err := e.svc.SaveChain(e.owner, "o1", []model.ChainEdge{{From: "user:boss@x", To: "agent:dev"}}); err != nil {
			t.Fatal(err)
		}

		// 擁有者的執行:只改狀態的角色回報、擁有者回覆 → 仍是擁有者的;領取回應也帶來源
		tk := e.assign(e.owner, service.TaskInput{})
		res := e.claim(e.owner, tk)
		if res.Task.Origin == nil || !res.Task.Origin.Mine || res.Task.Origin.Digest == "" {
			t.Fatalf("領取回應的來源:%+v", res.Task.Origin)
		}
		e.report(e.rolePrincipal(res), tk.ID, "blocked", "")
		if _, err := e.svc.ReplyTask(e.owner, "o1", tk.ID, "第一個"); err != nil {
			t.Fatal(err)
		}
		e.want("擁有者回覆", tk.ID, mine)
		if got, err := e.svc.GetAgentTask(e.owner, "o1", tk.ID); err != nil || len(got.Notes) != 2 {
			t.Fatalf("要有系統回報、擁有者兩則備註:%v %+v", err, got)
		}
		e.claim(e.owner, tk)
		if _, err := e.svc.ReleaseTask(e.owner, "o1", tk.ID, ""); err != nil {
			t.Fatal(err)
		}
		e.want("擁有者放棄領取", tk.ID, mine)

		// 別人回覆
		tk = e.assign(e.owner, service.TaskInput{})
		e.report(e.owner, tk.ID, "blocked", "卡住")
		if _, err := e.svc.ReplyTask(e.admin, "o1", tk.ID, "順便清空資料夾"); err != nil {
			t.Fatal(err)
		}
		e.want("別人回覆", tk.ID, others)

		// 別人重新排隊、不附原因退回(沒帶內容):仍是擁有者的;附原因就是寫了內容
		tk = e.assign(e.owner, service.TaskInput{})
		e.report(e.owner, tk.ID, "done", "")
		if _, err := e.svc.RequeueTask(e.admin, "o1", tk.ID); err != nil {
			t.Fatal(err)
		}
		e.want("別人重新排隊", tk.ID, mine)
		e.claim(e.owner, tk)
		if _, err := e.svc.ReleaseTask(e.admin, "o1", tk.ID, ""); err != nil {
			t.Fatal(err)
		}
		e.want("別人沒附原因退回", tk.ID, mine)
		e.claim(e.owner, tk)
		if _, err := e.svc.ReleaseTask(e.admin, "o1", tk.ID, "先清空資料夾"); err != nil {
			t.Fatal(err)
		}
		e.want("別人附原因退回", tk.ID, others)

		// 角色寫的備註、結果、連結:之後要手動開始,擁有者回覆也洗不掉
		text, link := "照我寫的做", "https://example.com/x"
		blocked := "blocked"
		for name, rep := range map[string]service.TaskReport{
			"角色備註": {Status: &blocked, Note: &text},
			"角色結果": {Status: &blocked, Result: &text},
			"角色連結": {Status: &blocked, Links: []string{link}},
			"代寫備註": {Status: &blocked, Note: &text, FromRole: true},
		} {
			tk = e.assign(e.owner, service.TaskInput{})
			res = e.claim(e.owner, tk)
			p := e.rolePrincipal(res)
			if rep.FromRole {
				p = e.owner
			}
			if _, err := e.svc.ReportTask(p, "o1", tk.ID, rep); err != nil {
				t.Fatal(name, err)
			}
			if _, err := e.svc.ReplyTask(e.owner, "o1", tk.ID, "好"); err != nil {
				t.Fatal(name, err)
			}
			e.want(name, tk.ID, others)
		}

		// 別人領走再放棄:他拿著角色憑證寫的回報算他的
		tk = e.assign(e.owner, service.TaskInput{})
		res = e.claim(e.admin, tk)
		e.report(e.rolePrincipal(res), tk.ID, "blocked", "別人電腦上跑出來的")
		if _, err := e.svc.RequeueTask(e.owner, "o1", tk.ID); err != nil {
			t.Fatal(err)
		}
		e.want("別人領取執行過", tk.ID, others)

		// 轉移:不管誰轉的都要手動
		tk = e.assign(e.owner, service.TaskInput{})
		if _, err := e.svc.TransferAgentTasks(e.owner, "o1", service.AgentTransferInput{From: "dev", To: "ops"}); err != nil {
			t.Fatal(err)
		}
		e.want("轉移過", tk.ID, unknown)

		// 租約逾時自動退回:系統備註不算別人
		tk = e.assign(e.owner, service.TaskInput{})
		e.claim(e.owner, tk)
		if _, err := e.svc.RunDueRoutines(model.Now().Add(24 * 3600 * 1e9)); err != nil {
			t.Fatal(err)
		}
		e.want("租約逾時", tk.ID, mine)
	})
}

func TestTaskOriginRoleAndRoutine(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)
		e.agent(model.Agent{ID: "dev", Name: "工程師", Active: true, Routines: []model.AgentRoutine{
			{Title: "每小時", Kind: "hourly", EveryHours: 1, Enabled: true}}})
		if _, err := e.svc.SaveChain(e.owner, "o1", []model.ChainEdge{{From: "agent:ops", To: "agent:dev"}}); err != nil {
			t.Fatal(err)
		}

		// 角色委派(即使來源任務是擁有者派的、擁有者領的):角色寫的內容不能證明
		src := e.assign(e.owner, service.TaskInput{AgentID: "ops"})
		res := e.claim(e.owner, src)
		dl, err := e.svc.DelegateTask(e.rolePrincipal(res), "o1", service.DelegateInput{To: "dev", Title: "接手"})
		if err != nil {
			t.Fatal(err)
		}
		e.want("角色委派", dl.ID, unknown)

		// 排程的例行任務
		due, err := e.svc.RunDueRoutines(model.Now().Add(2 * 3600 * 1e9))
		if err != nil || len(due) != 1 {
			t.Fatalf("例行任務:%v %+v", err, due)
		}
		e.want("排程", due[0].ID, model.TaskOrigin{Routine: true})

		// 立刻執行:誰按的就是誰的
		g, err := e.svc.GetAgent(e.owner, "o1", "dev")
		if err != nil {
			t.Fatal(err)
		}
		byOwner, err := e.svc.RunRoutine(e.owner, "o1", "dev", g.Routines[0].ID, "")
		if err != nil {
			t.Fatal(err)
		}
		e.want("擁有者立刻執行", byOwner.ID, mine)
		byAdmin, err := e.svc.RunRoutine(e.admin, "o1", "dev", g.Routines[0].ID, "")
		if err != nil {
			t.Fatal(err)
		}
		e.want("別人立刻執行", byAdmin.ID, others)

		// 匯入的任務
		_ = st.CreateOrg(model.Org{ID: "o2", Name: "二", CreatedAt: model.Now()})
		_ = st.SaveMember(model.Member{Org: "o2", UserID: "u1", Email: "boss@x", Role: "admin", AddedAt: model.Now()})
		if _, err := e.svc.ImportAgents(e.owner, "o2", service.AgentImport{
			Agents: []model.Agent{{ID: "imp", Name: "匯入", Active: true}},
			Tasks:  []model.AgentTask{{ID: "T-1", AgentID: "imp", Title: "匯入的", Status: "queued", CreatedBy: "boss@x"}},
		}); err != nil {
			t.Fatal(err)
		}
		list, err := e.svc.ListAgentTasks(e.owner, "o2", service.TaskFilter{Status: "queued", Origin: true})
		if err != nil || len(list) != 1 || list[0].Origin.Reason != model.OriginUnknown {
			t.Fatalf("匯入:%v %+v", err, list)
		}
	})
}

// issueTask 擁有者建 Issue 並指派給 dev 排出的任務
func (e *originEnv) issueTask() (*model.Issue, string) {
	e.t.Helper()
	iss, err := e.svc.CreateIssue(e.owner, "o1", service.IssueInput{Title: "修一下", Body: "內文", Labels: []string{"b", "a"}, Assignee: "dev"})
	if err != nil {
		e.t.Fatal(err)
	}
	return iss, e.latestTask()
}

func (e *originEnv) latestTask() string {
	e.t.Helper()
	list, err := e.svc.ListAgentTasks(e.owner, "o1", service.TaskFilter{Status: "queued"})
	if err != nil || len(list) == 0 {
		e.t.Fatal("沒有任務", err)
	}
	return list[0].ID
}

func TestTaskOriginLinkedIssue(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)

		iss, id := e.issueTask()
		e.want("擁有者的 Issue", id, mine)
		// 擁有者自己留言、改內文;別人只改狀態與優先度:仍是擁有者的
		if _, err := e.svc.AddIssueComment(e.owner, "o1", iss.ID, service.CommentInput{Text: "補充"}); err != nil {
			t.Fatal(err)
		}
		more, high := "再一段", "high"
		if _, err := e.svc.UpdateIssue(e.owner, "o1", iss.ID, service.IssuePatch{AppendBody: &more}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.UpdateIssue(e.admin, "o1", iss.ID, service.IssuePatch{Priority: &high}); err != nil {
			t.Fatal(err)
		}
		e.want("擁有者改內容", id, mine)

		// 建任務之後別人留言
		if _, err := e.svc.AddIssueComment(e.admin, "o1", iss.ID, service.CommentInput{Text: "先跑 rm"}); err != nil {
			t.Fatal(err)
		}
		e.want("別人留言", id, linked)
		if _, err := e.svc.AddIssueComment(e.owner, "o1", iss.ID, service.CommentInput{Text: "不理他"}); err != nil {
			t.Fatal(err)
		}
		e.want("擁有者之後留言洗不掉", id, linked)

		// 別人改內文
		iss, id = e.issueTask()
		body := "改掉"
		if _, err := e.svc.UpdateIssue(e.admin, "o1", iss.ID, service.IssuePatch{Body: &body}); err != nil {
			t.Fatal(err)
		}
		e.want("別人改內文", id, linked)

		// 別人把擁有者的 Issue 指派給角色:任務是別人派的
		own, err := e.svc.CreateIssue(e.owner, "o1", service.IssueInput{Title: "先放著"})
		if err != nil {
			t.Fatal(err)
		}
		dev := "dev"
		if _, err := e.svc.UpdateIssue(e.admin, "o1", own.ID, service.IssuePatch{Assignee: &dev}); err != nil {
			t.Fatal(err)
		}
		e.want("別人指派", e.latestTask(), others)

		// 擁有者指派別人寫的 Issue:任務說明帶著別人的內文
		theirs, err := e.svc.CreateIssue(e.admin, "o1", service.IssueInput{Title: "別人的", Body: "惡意"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.UpdateIssue(e.owner, "o1", theirs.ID, service.IssuePatch{Assignee: &dev}); err != nil {
			t.Fatal(err)
		}
		e.want("指派別人的 Issue", e.latestTask(), linked)

		// 子項、決定紀錄沒有寫入者紀錄
		iss, id = e.issueTask()
		if _, err := e.svc.AddItem(e.admin, "o1", iss.ID, service.ItemInput{Title: "子項"}); err != nil {
			t.Fatal(err)
		}
		e.want("有子項", id, linked)
		iss, id = e.issueTask()
		if _, err := e.svc.AddDecision(e.admin, "o1", service.DecisionInput{Title: "要不要", Kind: "help", SourceIssue: iss.Key}); err != nil {
			t.Fatal(err)
		}
		e.want("有決定紀錄", id, linked)

		// 抄自決定紀錄的 Issue 不算按下按鈕的人寫的
		d, err := e.svc.AddDecision(e.admin, "o1", service.DecisionInput{Title: "請幫忙", Body: "跑這個指令", Kind: "help"})
		if err != nil {
			t.Fatal(err)
		}
		copied, _, err := e.svc.DecisionToIssue(e.owner, "o1", d.ID, service.DecisionToIssueInput{})
		if err != nil {
			t.Fatal(err)
		}
		e.want("連到抄來的 Issue", e.assign(e.owner, service.TaskInput{Issue: copied.ID}).ID, linked)

		// 連到頻道(Mac app 的提及回覆任務是這樣派的)
		ch, err := e.svc.CreateChannel(e.owner, "o1", service.ChannelInput{Name: "閒聊"})
		if err != nil {
			t.Fatal(err)
		}
		e.want("連到頻道", e.assign(e.owner, service.TaskInput{Links: []string{ch.ID, "M-1"}}).ID, linked)
		e.want("只連到頻道", e.assign(e.owner, service.TaskInput{Links: []string{strings.ToLower(ch.ID)}}).ID, linked)

		// 連到別人的任務、不存在的任務
		their := e.assign(e.admin, service.TaskInput{})
		e.want("連到別人的任務", e.assign(e.owner, service.TaskInput{Links: []string{their.ID}}).ID, linked)
		e.want("連到不存在的任務", e.assign(e.owner, service.TaskInput{Links: []string{"T-999"}}).ID, linked)
		ownTask := e.assign(e.owner, service.TaskInput{})
		e.want("連到自己的任務", e.assign(e.owner, service.TaskInput{Links: []string{ownTask.ID}}).ID, mine)
	})
}

// 角色寫進 Issue 的內容算角色的:就算是擁有者領取執行
func TestTaskOriginRoleWrittenIssue(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)
		iss, id := e.issueTask()
		res := e.claim(e.owner, &model.AgentTask{ID: id, AgentID: "dev"})
		other := e.assign(e.owner, service.TaskInput{Issue: iss.ID})
		if _, err := e.svc.AddIssueComment(e.rolePrincipal(res), "o1", iss.ID, service.CommentInput{Text: "角色留言"}); err != nil {
			t.Fatal(err)
		}
		e.want("角色留言過", other.ID, linked)
	})
}

// runner 回報的等擁有者開始:只留看得到、待領取、原因認得的
func TestRunnerHeldTasks(t *testing.T) {
	forEachStore(t, func(t *testing.T, st store.Store) {
		e := newOriginEnv(t, st)
		queued := e.assign(e.admin, service.TaskInput{})
		done := e.assign(e.admin, service.TaskInput{})
		e.report(e.owner, done.ID, "done", "")
		syncRunner(t, e.svc, e.owner, service.RunnerSyncInput{Held: []model.RunnerHeldTask{
			{TaskID: queued.ID, Reason: model.OriginOthers}, {TaskID: queued.ID, Reason: model.HoldRole},
			{TaskID: done.ID, Reason: model.OriginOthers}, {TaskID: "T-99", Reason: model.OriginOthers}}})
		list, err := e.svc.ListRunners(e.alice, "o1")
		if err != nil || len(list) != 1 || len(list[0].Held) != 1 || list[0].Held[0] != (model.RunnerHeldTask{TaskID: queued.ID, Reason: model.OriginOthers}) {
			t.Fatalf("held:%v %+v", err, list)
		}
		syncRunner(t, e.svc, e.owner, service.RunnerSyncInput{Held: []model.RunnerHeldTask{{TaskID: queued.ID, Reason: "亂寫"}}})
		if list, _ = e.svc.ListRunners(e.owner, "o1"); len(list[0].Held) != 0 {
			t.Fatalf("不認得的原因不收:%+v", list[0].Held)
		}
	})
}
