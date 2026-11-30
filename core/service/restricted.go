package service

// restricted.go 能碰檔案的自動執行(ClaimInput.OwnerOnly)拿到的角色憑證讀什麼:別人寫的內文換成固定的句子,
// 免得任何成員靠一則提及、留言就把文字送進有 Bash 的執行。放行的只有:擁有者(領取者)自己寫的,以及領取當下
// 任務涵蓋到、擁有者看得到的那些文字(task_content.go;他確認開始或自動執行時看的就是那一份,之後改過就不放行)。
// 擋在 service 的讀取出口,MCP 角色端點與 REST 都一樣。人與沒有限制的角色憑證不受影響。
//
// 沒有擋(runner/README.md 列給使用者):文件櫃、頻道名稱與主題、組織鏈的文字、角色目前的設定、專案與角色名稱、
// commit 訊息、模組(整合)提供的資料。

import (
	"encoding/json"
	"errors"

	"omixor-core/model"
)

// withheldText 給角色(LLM)看的,英文
const withheldText = "[Withheld: not written by the person who started this run. Ask them if you need it.]"

// contentGate nil = 沒有限制;所有方法 nil 也能呼叫
type contentGate struct {
	owner string
	allow map[string]bool
}

func gateOf(p *model.Principal) *contentGate {
	if p == nil || p.Agent == nil || p.Agent.Restrict == nil {
		return nil
	}
	g := &contentGate{owner: p.Agent.Restrict.Owner, allow: map[string]bool{}}
	for _, h := range p.Agent.Restrict.Allow {
		g.allow[h] = true
	}
	return g
}

func (g *contentGate) allows(author, text string) bool {
	return text == "" || (author != "" && author == g.owner) || g.allow[model.ShortDigest(text)]
}

// text 不能給就換成固定的句子;author 空 = 沒有可信的作者,只看涵蓋過的
func (g *contentGate) text(author, text string) string {
	if g == nil || g.allows(author, text) {
		return text
	}
	return withheldText
}

// ownerWrote 這份內容的紀錄只有擁有者(或例行排程)
func (s *Service) ownerWrote(g *contentGate, org, kind, ref, seal string) bool {
	j := s.newContentReader(org).judge(g.owner)
	w, err := j.writers(kind, ref, seal)
	ok, _ := j.onlyMe(w)
	return err == nil && ok
}

// restrictIssues 存放處的原值(present 之前);回新的切片,不動傳入的
func (s *Service) restrictIssues(p *model.Principal, org string, list []model.Issue) []model.Issue {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := make([]model.Issue, len(list))
	for k, i := range list {
		if !s.ownerWrote(g, org, originIssue, i.ID, issueSeal(i)) {
			if !g.allows("", issueMeta(i)) {
				i.Labels, i.Link, i.Source, i.Repo = []string{}, "", "", ""
			}
			i.Title, i.Body = g.text("", i.Title), g.text("", i.Body)
		}
		comments := append([]model.Comment{}, i.Comments...)
		for c := range comments {
			comments[c].Text = g.text(comments[c].Author, comments[c].Text)
		}
		i.Comments = comments
		out[k] = i
	}
	return out
}

func (s *Service) restrictIssue(p *model.Principal, org string, i *model.Issue) *model.Issue {
	if i == nil || gateOf(p) == nil {
		return i
	}
	out := s.restrictIssues(p, org, []model.Issue{*i})[0]
	return &out
}

// restrictConflict 版本衝突的 409 帶著目前的 Issue:受限的憑證不附
func restrictConflict(p *model.Principal, err error) error {
	var e *Error
	if gateOf(p) == nil || !errors.As(err, &e) || e.Data["current"] == nil {
		return err
	}
	return &Error{Code: e.Code, Msg: e.Msg, Data: map[string]any{"currentVersion": e.Data["currentVersion"]}}
}

func restrictMessages(p *model.Principal, list []model.ChannelMessage) []model.ChannelMessage {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := append([]model.ChannelMessage{}, list...)
	for k := range out {
		out[k].Text = g.text(out[k].Author, out[k].Text)
	}
	return out
}

// restrictTasks 含別人派給同一個角色的其他任務(角色列得到自己的全部任務)
func (s *Service) restrictTasks(p *model.Principal, org string, list []model.AgentTask) []model.AgentTask {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := make([]model.AgentTask, len(list))
	for k, t := range list {
		t = t.Clone()
		if !s.ownerWrote(g, org, originTask, t.ID, taskSeal(list[k])) {
			t.Title, t.Instructions, t.Result = g.text("", t.Title), g.text("", t.Instructions), g.text("", t.Result)
			for n := range t.Notes {
				t.Notes[n].Text = g.text(t.Notes[n].Author, t.Notes[n].Text)
			}
		}
		out[k] = t
	}
	return out
}

func (s *Service) restrictTask(p *model.Principal, org string, t *model.AgentTask) *model.AgentTask {
	if t == nil || gateOf(p) == nil {
		return t
	}
	out := s.restrictTasks(p, org, []model.AgentTask{*t})[0]
	return &out
}

func restrictDecisions(p *model.Principal, list []model.Decision) []model.Decision {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := make([]model.Decision, len(list))
	for k, d := range list {
		d = d.Clone()
		d.Title, d.Body = g.text(d.CreatedBy, d.Title), g.text(d.CreatedBy, d.Body)
		for n, o := range d.Options {
			if !g.allows(d.CreatedBy, decisionTexts(model.Decision{Options: []model.DecisionOption{o}})[2]) {
				d.Options[n].Label, d.Options[n].Description = withheldText, ""
			}
		}
		d.AnswerNote, d.Evidence = g.text(d.DecidedBy, d.AnswerNote), g.text(d.DecidedBy, d.Evidence)
		for n := range d.Blocks {
			d.Blocks[n] = g.text(d.CreatedBy, d.Blocks[n])
		}
		out[k] = d
	}
	return out
}

// restrictItems 子項建立後別人改得到(作者欄不變),只放行領取時涵蓋過的
func restrictItems(p *model.Principal, list []model.IssueItem) []model.IssueItem {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := make([]model.IssueItem, len(list))
	for k, it := range list {
		it = it.Clone()
		if len(it.Evidence) > 0 && !g.allows("", itemTexts(it)[2]) {
			it.Evidence, _ = json.Marshal(withheldText)
		}
		if !g.allows("", itemTexts(it)[5]) {
			it.Files = nil
		}
		it.Title, it.Acceptance = g.text("", it.Title), g.text("", it.Acceptance)
		it.BlockReason = g.text("", it.BlockReason)
		if it.WaitForKind != model.WaitItem { // 等子項的是編號,不是文字
			it.WaitFor = g.text("", it.WaitFor)
		}
		out[k] = it
	}
	return out
}

// restrictIncidents 時間軸看事件執行者;其餘欄位別人改得到,只放行涵蓋過的
func restrictIncidents(p *model.Principal, list []model.Incident) []model.Incident {
	g := gateOf(p)
	if g == nil {
		return list
	}
	out := make([]model.Incident, len(list))
	for k, i := range list {
		i = i.Clone()
		i.Title, i.Impact = g.text("", i.Title), g.text("", i.Impact)
		if i.AISummary != nil {
			v := g.text("", *i.AISummary)
			i.AISummary = &v
		}
		for n := range i.Timeline {
			i.Timeline[n].Text = g.text(i.Timeline[n].ActorID, i.Timeline[n].Text)
		}
		i.FollowUps = []string{}
		out[k] = i
	}
	return out
}
