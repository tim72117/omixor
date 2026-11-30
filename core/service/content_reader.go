package service

// content_reader.go 一次請求裡讀任務與它連到的內容(任務、Issue、決定、事件、頻道),讀過的留著。
// 來源判斷(task_origin.go)與內容涵蓋(task_content.go)共用,兩邊對「這個連結指到什麼」的認定一致。

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"omixor-core/model"
	"omixor-core/store"
)

// 一個相關連結指到什麼
const (
	refText     = "text"    // 網址等文字(算任務本身的內容)
	refMissing  = "missing" // 像編號但找不到(子項、已刪、之後才會出現)
	refTask     = originTask
	refIssue    = originIssue
	refDecision = originDecision
	refIncident = originIncident
	refChannel  = "channel"
)

var (
	taskLinkRe     = regexp.MustCompile(`^(?i)t-[0-9]+$`)
	decisionLinkRe = regexp.MustCompile(`^(?i)dec-[0-9]+$`)
	incidentLinkRe = regexp.MustCompile(`^(?i)inc-[0-9]+$`)
)

type contentRef struct{ kind, id string }

type contentReader struct {
	s   *Service
	org string

	tasks     map[string]*model.AgentTask // nil = 沒有這筆
	issues    map[string]*model.Issue
	refs      map[string]contentRef
	decisions []model.Decision
	byIssue   map[string][]model.Decision // Issue 內部 id → 指到它的決定
}

func (s *Service) newContentReader(org string) *contentReader {
	return &contentReader{s: s, org: org, tasks: map[string]*model.AgentTask{}, issues: map[string]*model.Issue{}, refs: map[string]contentRef{}}
}

// found 讀取結果:沒有回 nil、nil
func found[T any](v *T, err error) (*T, error) {
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// cached 讀過就用上次的(含「沒有」)
func cached[T any](m map[string]*T, id string, read func() (*T, error)) (*T, error) {
	if v, ok := m[id]; ok {
		return v, nil
	}
	v, err := found(read())
	if err == nil {
		m[id] = v
	}
	return v, err
}

func (r *contentReader) task(id string) (*model.AgentTask, error) {
	return cached(r.tasks, id, func() (*model.AgentTask, error) { return r.s.Store.GetAgentTask(r.org, id) })
}

func (r *contentReader) issue(id string) (*model.Issue, error) {
	return cached(r.issues, id, func() (*model.Issue, error) { return r.s.Store.GetIssue(r.org, id) })
}

// classify 相關連結(或決定的 blocks、事件的後續工作)指到什麼
func (r *contentReader) classify(link string) (contentRef, error) {
	l := strings.TrimSpace(link)
	if v, ok := r.refs[l]; ok {
		return v, nil
	}
	v, err := r.lookup(l)
	if err == nil {
		r.refs[l] = v
	}
	return v, err
}

func (r *contentReader) lookup(l string) (contentRef, error) {
	up := strings.ToUpper(l)
	switch {
	case l == "":
		return contentRef{kind: refText}, nil
	case taskLinkRe.MatchString(l):
		return contentRef{refTask, up}, nil
	case strings.HasPrefix(up, model.ChannelPrefix):
		if c, err := found(r.s.Store.GetChannel(r.org, up)); err != nil || c != nil {
			return contentRef{refChannel, up}, err
		}
	case decisionLinkRe.MatchString(l):
		if d, err := found(r.s.Store.GetDecision(r.org, up)); err != nil || d != nil {
			return contentRef{refDecision, up}, err
		}
	case incidentLinkRe.MatchString(l):
		if i, err := found(r.s.Store.GetIncident(r.org, up)); err != nil || i != nil {
			return contentRef{refIncident, up}, err
		}
	}
	id, err := r.s.Store.ResolveIssueID(r.org, l)
	if errors.Is(err, store.ErrNotFound) {
		if model.IsUUID(l) || model.IssueKeyNumber(l) != 0 {
			return contentRef{refMissing, l}, nil
		}
		return contentRef{kind: refText}, nil
	}
	return contentRef{refIssue, id}, err
}

func (r *contentReader) allDecisions() ([]model.Decision, error) {
	if r.decisions != nil {
		return r.decisions, nil
	}
	list, err := r.s.Store.ListDecisions(r.org)
	if err != nil {
		return nil, err
	}
	r.decisions = append([]model.Decision{}, list...)
	return r.decisions, nil
}

// issueRefs 決定指到的 Issue(來源與 blocks;舊的 key 也解析成內部 id)
func (r *contentReader) issueRefs(d model.Decision) ([]string, error) {
	var out []string
	for _, v := range append([]string{d.SourceIssue}, d.Blocks...) {
		ref, err := r.classify(v)
		if err != nil {
			return nil, err
		}
		if ref.kind == refIssue && !slices.Contains(out, ref.id) {
			out = append(out, ref.id)
		}
	}
	return out, nil
}

// decisionsOf 指到這張 Issue 的決定
func (r *contentReader) decisionsOf(issueID string) ([]model.Decision, error) {
	if r.byIssue == nil {
		all, err := r.allDecisions()
		if err != nil {
			return nil, err
		}
		idx := map[string][]model.Decision{}
		for _, d := range all {
			ids, err := r.issueRefs(d)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				idx[id] = append(idx[id], d)
			}
		}
		r.byIssue = idx
	}
	return r.byIssue[issueID], nil
}
