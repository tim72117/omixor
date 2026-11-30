package voice

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/service"
)

// 代理協定(本機程式 voice-agent 用;瀏覽器與 MCP 都碰不到,路由只收 omx_ 使用者 token,見 routes.go):
//
//	POST agent/next              {"agent": "名稱", "caps": ["batch", "collect"]}  → {"job": null} 或 {"job": {id, kind, script, options, lease}}
//	POST agent/jobs/{id}/report  {"state": "running|done|failed", "message": "…", "result": {files, audio, log}}  → {state, lease}
//
// 領到的工作有 lease 秒的租約:代理要定期送 running 續約;租約逾時(下一次有人 next)工作就放回排隊。
// 只有領到的那個使用者(與代理名稱,若回報帶 agent)能回報,別人、已取消、已結束的一律 409(代理看到 409 就要停掉工作)。
// 逾時但還沒被別人接走的工作,原本的代理仍然可以回報(不浪費它做完的結果)。

// NextInput 領工作
type NextInput struct {
	Agent string   `json:"agent"`
	Caps  []string `json:"caps"`
}

// AgentJob 派給代理的工作
type AgentJob struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Script  string          `json:"script"`
	Options json.RawMessage `json:"options"`
	Lease   int             `json:"lease"`
}

// NextResult next 的回應
type NextResult struct {
	Job *AgentJob `json:"job"`
}

// kindsOf caps → 要領的工作種類。沒給或空 = 全部;有給但沒有一個認得的 = 什麼都不領(以後多的種類不會讓舊代理領錯)
func kindsOf(caps []string) []string {
	if len(caps) == 0 {
		return allKinds
	}
	out := []string{}
	for _, c := range caps {
		if validKind(c) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// agentPrincipal 代理路由的呼叫者:要是真人 token(不是瀏覽器 cookie 轉來的)、是組織成員
func (v *svc) agentPrincipal(p *model.Principal, org string) error {
	if p.Browser || p.Agent != nil || p.Via == model.ViaOAuth {
		return service.Fail(403, "the narration agent routes only accept a user token (omx_…)")
	}
	return v.s.RequireViewer(p, org)
}

// Next 代理領一個工作(沒有可領的、或組織關掉了功能,回 {job: null};進行中的工作照常能回報)
func (v *svc) Next(ctx context.Context, p *model.Principal, org string, in NextInput) (*NextResult, error) {
	if err := v.agentPrincipal(p, org); err != nil {
		return nil, err
	}
	name, err := cleanAgentName(in.Agent)
	if err != nil {
		return nil, err
	}
	if len(in.Caps) > maxCaps {
		return nil, service.Fail(400, "caps has at most %d entries", maxCaps)
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	on, err := v.s.FeatureEnabled(org, featureVoice)
	if err != nil {
		return nil, err
	}
	kinds := kindsOf(in.Caps)
	if !on || len(kinds) == 0 {
		return &NextResult{}, nil
	}
	j, err := v.jobs.lease(ctx, org, name, v.s.WhoActor(p), kinds, v.s.NowTime().Time, leaseSeconds*1e9)
	if err != nil || j == nil {
		return &NextResult{}, err
	}
	return &NextResult{Job: &AgentJob{ID: j.ID, Kind: j.Kind, Script: j.Script, Options: j.Options, Lease: leaseSeconds}}, nil
}

// ReportInput 代理回報。Agent 選填(協定沒有這個欄位;帶了就要和領工作時的名稱相同)
type ReportInput struct {
	State   string  `json:"state"`
	Message string  `json:"message"`
	Result  *Result `json:"result"`
	Agent   string  `json:"agent,omitempty"`
}

// ReportResult report 的回應
type ReportResult struct {
	State string `json:"state"`
	Lease int    `json:"lease,omitempty"`
}

// Report 代理回報進度、結果或失敗
func (v *svc) Report(ctx context.Context, p *model.Principal, org, id string, in ReportInput) (*ReportResult, error) {
	if err := v.agentPrincipal(p, org); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(in.Message) > maxMessageRunes {
		return nil, service.Fail(400, "message is at most %d characters", maxMessageRunes)
	}
	msg := cleanText(in.Message, maxMessageRunes)
	var res *Result
	switch in.State {
	case "running":
	case "done":
		if err := in.Result.validate(); err != nil {
			return nil, err
		}
		res = in.Result
	case "failed":
		if in.Result != nil { // 失敗只留紀錄(檔案與音檔不收)
			if len(in.Result.Log) > maxLogBytes {
				return nil, service.Fail(413, "result.log is larger than %d bytes", maxLogBytes)
			}
			res = &Result{Files: []File{}, Audio: []Audio{}, Log: in.Result.Log}
		}
	default:
		return nil, service.Fail(400, "state must be running, done or failed")
	}
	if err := v.need(); err != nil {
		return nil, err
	}
	who := v.s.WhoActor(p)
	agent := strings.TrimSpace(in.Agent)
	now := v.s.NowTime()
	var out ReportResult
	_, err := v.jobs.mutate(ctx, org, id, now.Time, func(j *Job) error {
		if j.State != stateRunning || j.LeasedBy != who || (agent != "" && j.Agent != agent) {
			return service.Fail(409, "this job is not leased to you: it was cancelled, finished or taken by another agent; stop working on it")
		}
		switch in.State {
		case "running":
			until := mt(now.Add(leaseSeconds * 1e9))
			j.LeaseUntil = &until
			if msg != "" {
				j.Message = msg
			}
			out = ReportResult{State: stateRunning, Lease: leaseSeconds}
		case "done":
			j.State, j.LeaseUntil, j.Result = stateReview, nil, res
			j.Message = firstNonEmpty(msg, "ready for review")
			out = ReportResult{State: stateReview}
		case "failed":
			j.State, j.LeaseUntil, j.Result = stateFailed, nil, res
			j.Message = firstNonEmpty(msg, "the agent reported a failure")
			out = ReportResult{State: stateFailed}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
