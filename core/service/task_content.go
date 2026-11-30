package service

// task_content.go 一個任務會讓角色讀到的全部內容:任務本身,加上相關連結指到的任務、Issue(內文、留言、子項、決定)、
// 決定、事件、頻道訊息,一路連下去。三個用途同一份走訪:擁有者開始前看的預覽(TaskPreview)、綁定「看過的那一份」的雜湊
// (model.TaskOrigin.Digest)、能碰檔案的執行讀得到哪些別人寫的內文(restricted.go)。
//
// 不涵蓋:連結以外的內容(文件櫃、其他 Issue、頻道)、Issue 綁的 commit 訊息、網址指到的網頁。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"omixor-core/model"
)

const (
	// 走訪上限;超過就沒辦法涵蓋全部(沒有雜湊,不能確認)
	maxContentNodes = 50
	maxContentBytes = 512 << 10
)

// contentPart 一段內容;node 是它所屬物件的內部 id、author 是 actor id(都進雜湊)
type contentPart struct {
	model.ContentPart
	node, author string
}

type contentWalk struct {
	r *contentReader
	// acc 呼叫者看不看得到;nil = 只算雜湊,不分
	acc   *projectAccess
	admin bool
	me    string

	parts     []contentPart
	seen      map[contentRef]bool
	size      int
	truncated bool
}

func (w *contentWalk) add(kind, node, ref, author, text string, hidden bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if w.size += len(text); w.size > maxContentBytes {
		w.truncated = true
		return
	}
	w.parts = append(w.parts, contentPart{node: node, author: author,
		ContentPart: model.ContentPart{Kind: kind, Ref: ref, Text: text, Hidden: hidden}})
}

// enter 第一次走到而且還沒超過上限
func (w *contentWalk) enter(ref contentRef) bool {
	if w.seen[ref] {
		return false
	}
	if len(w.seen) >= maxContentNodes {
		w.truncated = true
		return false
	}
	w.seen[ref] = true
	return true
}

func (w *contentWalk) follow(link string) error {
	ref, err := w.r.classify(link)
	if err != nil {
		return err
	}
	return w.visit(ref)
}

func (w *contentWalk) visit(ref contentRef) error {
	if ref.kind == refText || ref.kind == refMissing || !w.enter(ref) {
		return nil
	}
	switch ref.kind {
	case refTask:
		t, err := w.r.task(ref.id)
		if err != nil || t == nil {
			return err
		}
		return w.task(*t)
	case refIssue:
		return w.issue(ref.id)
	case refDecision:
		return w.decision(ref.id)
	case refIncident:
		return w.incident(ref.id)
	case refChannel:
		return w.channel(ref.id)
	}
	return nil
}

func (w *contentWalk) task(t model.AgentTask) error {
	hidden := false
	if w.acc != nil {
		var err error
		if hidden, err = w.acc.TaskHidden(&t); err != nil {
			return err
		}
	}
	add := func(kind, author, text string) { w.add(kind, t.ID, t.ID, author, text, hidden) }
	add(model.PartTitle, t.CreatedBy, t.Title)
	add(model.PartInstructions, t.CreatedBy, t.Instructions)
	add(model.PartResult, "", t.Result)
	for _, n := range t.Notes {
		add(model.PartNote, n.Author, n.Text)
	}
	for _, l := range t.Links {
		add(model.PartLink, "", l)
		if err := w.follow(l); err != nil {
			return err
		}
	}
	return nil
}

func (w *contentWalk) issue(id string) error {
	i, err := w.r.issue(id)
	if err != nil || i == nil {
		return err
	}
	hidden := w.acc != nil && !w.acc.Sees(i.Project)
	key := i.Display()
	add := func(kind, author, text string) { w.add(kind, i.ID, key, author, text, hidden) }
	add(model.PartTitle, i.CreatedBy, i.Title)
	add(model.PartBody, "", i.Body)
	add(model.PartMeta, "", issueMeta(*i))
	for _, c := range i.Comments {
		add(model.PartComment, c.Author, c.Text)
	}
	items, err := w.r.s.Store.ListIssueItems(w.r.org, i.ID)
	if err != nil {
		return err
	}
	for _, it := range items {
		for _, text := range itemTexts(it) {
			w.add(model.PartItem, i.ID, fmt.Sprintf("%s.%d", key, it.Seq), it.CreatedBy, text, hidden)
		}
		if it.PromotedIssueID != "" {
			if err := w.follow(it.PromotedIssueID); err != nil {
				return err
			}
		}
	}
	list, err := w.r.decisionsOf(i.ID)
	if err != nil {
		return err
	}
	for _, d := range list {
		if err := w.visit(contentRef{refDecision, d.ID}); err != nil {
			return err
		}
	}
	return nil
}

func issueMeta(i model.Issue) string {
	labels := append([]string{}, i.Labels...)
	sort.Strings(labels)
	var out []string
	for _, v := range [][2]string{{"labels", strings.Join(labels, ", ")}, {"source", i.Source}, {"link", i.Link}, {"repo", i.Repo}} {
		if v[1] != "" {
			out = append(out, v[0]+": "+v[1])
		}
	}
	return strings.Join(out, "\n")
}

// itemTexts 子項裡寫給人與角色讀的文字
func itemTexts(it model.IssueItem) []string {
	evidence := ""
	if len(it.Evidence) > 0 && json.Valid(it.Evidence) {
		evidence = string(it.Evidence)
	}
	return []string{it.Title, it.Acceptance, evidence, it.BlockReason, it.WaitFor, strings.Join(it.Files, "\n")}
}

// decisionTexts 決定裡的文字(內文類)
func decisionTexts(d model.Decision) []string {
	out := []string{d.Title, d.Body}
	for _, o := range d.Options {
		out = append(out, strings.TrimSpace(o.Label+"\n"+o.Description))
	}
	return append(out, d.Answer, d.AnswerNote, d.Evidence)
}

func (w *contentWalk) decision(id string) error {
	d, err := found(w.r.s.Store.GetDecision(w.r.org, id))
	if err != nil || d == nil {
		return err
	}
	ids, err := w.r.issueRefs(*d)
	if err != nil {
		return err
	}
	hidden := false
	if w.acc != nil && d.SourceIssue != "" { // 同 decisionAccess.Sees:看不看得到跟著來源 Issue
		i, err := w.r.issue(d.SourceIssue)
		if err != nil {
			return err
		}
		hidden = i != nil && !w.acc.Sees(i.Project)
	}
	for k, text := range decisionTexts(*d) {
		author := d.CreatedBy
		if k >= len(d.Options)+2 {
			author = d.DecidedBy
		}
		w.add(model.PartDecision, d.ID, d.ID, author, text, hidden)
	}
	for _, b := range d.Blocks {
		w.add(model.PartLink, d.ID, d.ID, "", b, hidden)
	}
	for _, id := range ids {
		if err := w.visit(contentRef{refIssue, id}); err != nil {
			return err
		}
	}
	return nil
}

func (w *contentWalk) incident(id string) error {
	i, err := found(w.r.s.Store.GetIncident(w.r.org, id))
	if err != nil || i == nil {
		return err
	}
	add := func(kind, author, text string) { w.add(kind, i.ID, i.ID, author, text, false) }
	add(model.PartTitle, i.CreatedBy, i.Title)
	add(model.PartBody, "", i.Impact)
	if i.AISummary != nil {
		add(model.PartBody, "", *i.AISummary)
	}
	add(model.PartMeta, "", strings.Join(i.Services, ", "))
	for _, e := range i.Timeline {
		add(model.PartTimeline, e.ActorID, e.Text)
	}
	for _, f := range i.FollowUps {
		add(model.PartLink, "", f)
		if err := w.follow(f); err != nil {
			return err
		}
	}
	return nil
}

func (w *contentWalk) channel(id string) error {
	c, err := found(w.r.s.Store.GetChannel(w.r.org, id))
	if err != nil || c == nil {
		return err
	}
	hidden := w.acc != nil && !w.admin && !c.HasMember(w.me)
	w.add(model.PartTitle, c.ID, c.ID, "", strings.TrimSpace(c.Name+"\n"+c.Topic), hidden)
	list, _, err := w.r.s.Store.ListChannelMessages(w.r.org, c.ID, model.MessageQuery{})
	if err != nil {
		return err
	}
	for _, m := range list {
		w.add(model.PartMessage, c.ID, c.ID, m.Author, m.Text, hidden)
	}
	return nil
}

// walkTask 走訪 t(存放處的原值)
func (w *contentWalk) walkTask(t model.AgentTask) error {
	w.seen = map[contentRef]bool{}
	w.enter(contentRef{refTask, t.ID})
	return w.task(t)
}

// digest 全部內容的雜湊;沒涵蓋完回空字串
func (w *contentWalk) digest(t model.AgentTask) string {
	if w.truncated {
		return ""
	}
	routine := ""
	if t.RoutineID != nil {
		routine = *t.RoutineID
	}
	rows := [][]string{{t.ID, t.AgentID, routine}}
	for _, p := range w.parts {
		rows = append(rows, []string{p.Kind, p.node, p.author, p.Text})
	}
	return model.ShortDigest(rows)
}

// visibleHashes 呼叫者看得到的每一段文字的雜湊(ContentRestriction.Allow)
func (w *contentWalk) visibleHashes() []string {
	out := []string{}
	for _, p := range w.parts {
		if !p.Hidden {
			out = append(out, model.ShortDigest(p.Text))
		}
	}
	return out
}

// callerWalk 帶呼叫者可見性的走訪
func (s *Service) callerWalk(p *model.Principal, r *contentReader) (*contentWalk, error) {
	role, err := s.orgRole(p, r.org)
	if err != nil {
		return nil, err
	}
	me, err := s.callerActorID(p, r.org)
	if err != nil {
		return nil, err
	}
	acc, err := s.newProjectAccess(p, r.org)
	if err != nil {
		return nil, err
	}
	return &contentWalk{r: r, acc: acc, admin: role == "admin", me: me}, nil
}

// PreviewTask 開始一個任務前給人看的全部內容與綁定它的雜湊(組織成員;看不到的任務 404;角色身分不能)
func (s *Service) PreviewTask(p *model.Principal, org, id string) (*model.TaskPreview, error) {
	if err := notAgent(p); err != nil {
		return nil, err
	}
	if _, err := s.orgRole(p, org); err != nil {
		return nil, err
	}
	t, err := s.findTask(org, id)
	if err != nil {
		return nil, err
	}
	r := s.newContentReader(org)
	w, err := s.callerWalk(p, r)
	if err != nil {
		return nil, err
	}
	if hidden, err := w.acc.TaskHidden(t); err != nil {
		return nil, err
	} else if hidden {
		return nil, fail(404, "找不到任務 %s", id)
	}
	return s.previewTask(w, *t)
}

func (s *Service) previewTask(w *contentWalk, t model.AgentTask) (*model.TaskPreview, error) {
	g, err := s.mustAgent(w.r.org, t.AgentID)
	if err != nil {
		return nil, err
	}
	if err := w.walkTask(t); err != nil {
		return nil, err
	}
	parts, err := s.presentParts(w.parts)
	if err != nil {
		return nil, err
	}
	task, err := s.presentTask(&t)
	if err != nil {
		return nil, err
	}
	out := &model.TaskPreview{Task: *task, Agent: *g, Parts: parts, ContentDigest: w.digest(t), RoleDigest: model.RoleDigest(*g)}
	out.Digest = model.StartDigest(out.ContentDigest, out.RoleDigest)
	return out, nil
}

// presentParts 作者換成顯示名稱;看不到的不附文字
func (s *Service) presentParts(list []contentPart) ([]model.ContentPart, error) {
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.author)
	}
	names, err := s.LoadActors(model.ActorIDs(ids...)...)
	if err != nil {
		return nil, err
	}
	out := make([]model.ContentPart, len(list))
	for k, p := range list {
		v := p.ContentPart
		if p.author != "" {
			v.Author = legacyOrRaw(names, p.author)
		}
		if v.Hidden {
			v.Author, v.Text = "", ""
		}
		out[k] = v
	}
	return out, nil
}
