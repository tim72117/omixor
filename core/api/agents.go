package api

import (
	"net/http"

	"omixor-core/model"
	"omixor-core/service"
)

// agentRoutes 虛擬角色與任務的路由(說明見 api.go 檔頭)
func (a *API) agentRoutes(mux *http.ServeMux) {
	ag := "/api/orgs/{org}/agents"
	mux.HandleFunc("GET "+ag, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.ListAgents(p, r.PathValue("org"))
		out := []service.AgentWithRevision{}
		for _, g := range l {
			out = append(out, service.WithRevision(g))
		}
		reply(w, out, err)
	}))
	mux.HandleFunc("POST "+ag, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			model.Agent
			BaseRevision string `json:"baseRevision"` // 樂觀鎖:讀到的 revision;不帶 = 不檢查
		}
		in.Active = true // 沒給 active 視為啟用
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		g, err := a.Svc.SaveAgentIf(p, r.PathValue("org"), in.Agent, in.BaseRevision)
		reply(w, g, err)
	}))
	mux.HandleFunc("GET "+ag+"/{id}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		g, err := a.Svc.GetAgent(p, r.PathValue("org"), r.PathValue("id"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, service.WithRevision(*g), nil)
	}))
	// 角色在角色端點(/mcp/agent)能用的工具與不能用的原因
	mux.HandleFunc("GET "+ag+"/{id}/tools", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		l, err := a.Svc.AgentTools(p, r.PathValue("org"), r.PathValue("id"))
		reply(w, l, err)
	}))
	// 刪角色:名下有任務(任何狀態)時 409(回應多帶 code = agentHasTasks、agent、taskCounts、total);
	// body {"transferTo": "<角色 id>"} = 同一個交易裡先把任務轉給它再刪
	mux.HandleFunc("POST "+ag+"/{id}/delete", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			TransferTo string `json:"transferTo"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		reply(w, true, a.Svc.DeleteAgentTo(p, r.PathValue("org"), r.PathValue("id"), in.TransferTo))
	}))

	// 立刻排一筆例行任務:body 可帶 {"author": "..."}(署名,只有伺服器管理員的有效)
	mux.HandleFunc("POST "+ag+"/{id}/routines/{rid}/run", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Author string `json:"author"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.RunRoutine(p, r.PathValue("org"), r.PathValue("id"), r.PathValue("rid"), in.Author)
		reply(w, t, err)
	}))

	// 第一次搬資料:{"agents": [...], "tasks": [...]}(組織管理員;已有角色或任務回 409)
	mux.HandleFunc("POST /api/orgs/{org}/agents-import", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.AgentImport
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.ImportAgents(p, r.PathValue("org"), in)
		reply(w, res, err)
	}))

	tk := "/api/orgs/{org}/agent-tasks"
	mux.HandleFunc("GET "+tk, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		q := r.URL.Query()
		l, err := a.Svc.ListAgentTasks(p, r.PathValue("org"), service.TaskFilter{AgentID: q.Get("agent"), Status: q.Get("status"), ReportTo: q.Get("reportTo"), Origin: q.Get("origin") == "1"})
		reply(w, l, err)
	}))
	mux.HandleFunc("POST "+tk, a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.TaskInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.AssignTask(p, r.PathValue("org"), in)
		reply(w, t, err)
	}))
	mux.HandleFunc("GET "+tk+"/{id}", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		t, err := a.Svc.GetAgentTask(p, r.PathValue("org"), r.PathValue("id"))
		reply(w, t, err)
	}))
	// 開始前的預覽:任務、相關內容、角色定義與綁定它的雜湊
	mux.HandleFunc("GET "+tk+"/{id}/preview", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		v, err := a.Svc.PreviewTask(p, r.PathValue("org"), r.PathValue("id"))
		reply(w, v, err)
	}))
	// 不刪角色的單獨轉移:{"from": "<角色>", "to": "<角色>", "scope": "all|open"}(組織管理員;scope 空 = open,只轉待領取與需要協助)
	mux.HandleFunc("POST "+tk+"/transfer", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.AgentTransferInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.TransferAgentTasks(p, r.PathValue("org"), in)
		reply(w, res, err)
	}))
	mux.HandleFunc("POST "+tk+"/claim", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.ClaimInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.ClaimTask(p, r.PathValue("org"), in)
		reply(w, res, err)
	}))
	// 領最優先的一筆(全部啟用中角色;body {"agentId": "..."} 可限定角色)
	mux.HandleFunc("POST "+tk+"/claim-next", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			AgentID string `json:"agentId"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		res, err := a.Svc.ClaimNext(p, r.PathValue("org"), in.AgentID)
		reply(w, res, err)
	}))
	// 放棄領取:body {"reason": "..."}
	mux.HandleFunc("POST "+tk+"/{id}/release", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Reason string `json:"reason"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.ReleaseTask(p, r.PathValue("org"), r.PathValue("id"), in.Reason)
		reply(w, t, err)
	}))
	mux.HandleFunc("POST "+tk+"/{id}/claim", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.ClaimInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		in.TaskID = r.PathValue("id")
		res, err := a.Svc.ClaimTask(p, r.PathValue("org"), in)
		reply(w, res, err)
	}))
	mux.HandleFunc("POST "+tk+"/{id}/report", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.TaskReport
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.ReportTask(p, r.PathValue("org"), r.PathValue("id"), in)
		reply(w, t, err)
	}))
	// 執行者(領取者本人)以角色身分回報與留言,不需要角色憑證,但要帶領取驗證碼 code:
	// 回報 {"code", "status"?, "result"?, "note"?, "links"?};留言 {"code", "issueId", "comment"}
	mux.HandleFunc("POST "+tk+"/{id}/worker/report", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in service.WorkerReportInput
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.WorkerReport(p, r.PathValue("org"), r.PathValue("id"), in.Code, in.TaskReport)
		reply(w, t, err)
	}))
	mux.HandleFunc("POST "+tk+"/{id}/worker/comment", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Code    string `json:"code"`
			IssueID string `json:"issueId"`
			Comment string `json:"comment"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		i, err := a.Svc.WorkerComment(p, r.PathValue("org"), r.PathValue("id"), in.Code, in.IssueID, in.Comment)
		reply(w, i, err)
	}))
	mux.HandleFunc("POST "+tk+"/{id}/cancel", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		t, err := a.Svc.CancelTask(p, r.PathValue("org"), r.PathValue("id"))
		reply(w, t, err)
	}))
	// 回覆需要協助的任務:body {"text": "..."};回覆記成備註、任務退回待領取(組織管理員)
	mux.HandleFunc("POST "+tk+"/{id}/reply", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		var in struct {
			Text string `json:"text"`
		}
		if err := read(r, &in); err != nil {
			bad(w, err)
			return
		}
		t, err := a.Svc.ReplyTask(p, r.PathValue("org"), r.PathValue("id"), in.Text)
		reply(w, t, err)
	}))
	mux.HandleFunc("POST "+tk+"/{id}/requeue", a.authed(func(w http.ResponseWriter, r *http.Request, p *model.Principal) {
		t, err := a.Svc.RequeueTask(p, r.PathValue("org"), r.PathValue("id"))
		reply(w, t, err)
	}))
}
