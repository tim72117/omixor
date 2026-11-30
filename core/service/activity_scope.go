package service

// feedScope 一次讀動態用的快取與可見性:每一類資料第一次用到時,用呼叫者自己的清單方法讀一次
// (可見性規則就是那些方法的規則,這裡不另外判斷)。

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"omixor-core/model"
	"omixor-core/store"
)

// feedIndex 第一次用到才讀的「編號 → 資料」
type feedIndex[T any] struct{ m map[string]T }

func (x *feedIndex[T]) get(f *feedScope, ref string, load func() ([]T, error), keys func(T) []string) (T, bool) {
	var zero T
	if x.m == nil {
		x.m = map[string]T{}
		list, err := load()
		f.note(err)
		for _, v := range list {
			for _, k := range keys(v) {
				x.m[strings.ToUpper(k)] = v
			}
		}
	}
	if ref == "" {
		return zero, false
	}
	v, ok := x.m[strings.ToUpper(ref)]
	return v, ok
}

type feedScope struct {
	s   *Service
	p   *model.Principal
	org string
	// err 讀取時發生的非權限錯誤(整個請求失敗,不要靜默少資料)
	err error

	issues    feedIndex[model.Issue]
	decisions feedIndex[model.Decision]
	channels  feedIndex[model.ChannelSummary]
	incidents feedIndex[model.Incident]
	projects  feedIndex[model.Project]
	agents    feedIndex[model.Agent]
	tasks     feedIndex[model.AgentTask]
	docs      map[string]*model.CabinetDoc // nil 值 = 看不到
	access    *projectAccess
	hidden    *hiddenRefs
}

func (s *Service) newFeedScope(p *model.Principal, org string) *feedScope {
	return &feedScope{s: s, p: p, org: org, docs: map[string]*model.CabinetDoc{}}
}

// note 沒權限、不存在 = 看不到(那一類就是空的);其他錯誤記下來
func (f *feedScope) note(err error) {
	if err == nil || f.err != nil {
		return
	}
	if c := Code(err); c != 403 && c != 404 {
		f.err = err
	}
}

func (f *feedScope) issue(ref string) (model.Issue, bool) {
	return f.issues.get(f, ref, func() ([]model.Issue, error) { return f.s.ListIssues(f.p, f.org) },
		func(i model.Issue) []string { return []string{i.ID, i.Display()} })
}

func (f *feedScope) decision(id string) (model.Decision, bool) {
	return f.decisions.get(f, id, func() ([]model.Decision, error) { return f.s.ListDecisions(f.p, f.org, DecisionListQuery{}) },
		func(d model.Decision) []string { return []string{d.ID} })
}

func (f *feedScope) channel(id string) (model.ChannelSummary, bool) {
	return f.channels.get(f, id, func() ([]model.ChannelSummary, error) { return f.s.ListChannels(f.p, f.org, ChannelFilter{}) },
		func(c model.ChannelSummary) []string { return []string{c.ID} })
}

func (f *feedScope) incident(id string) (model.Incident, bool) {
	return f.incidents.get(f, id, func() ([]model.Incident, error) { return f.s.ListIncidents(f.p, f.org) },
		func(i model.Incident) []string { return []string{i.ID} })
}

func (f *feedScope) project(id string) (model.Project, bool) {
	return f.projects.get(f, id, func() ([]model.Project, error) { return f.s.ListProjects(f.p, f.org) },
		func(x model.Project) []string { return []string{x.ID} })
}

func (f *feedScope) agent(id string) (model.Agent, bool) {
	return f.agents.get(f, id, func() ([]model.Agent, error) { return f.s.ListAgents(f.p, f.org) },
		func(g model.Agent) []string { return []string{g.ID} })
}

func (f *feedScope) task(id string) (model.AgentTask, bool) {
	return f.tasks.get(f, id, func() ([]model.AgentTask, error) { return f.s.ListAgentTasks(f.p, f.org, TaskFilter{}) },
		func(t model.AgentTask) []string { return []string{t.ID} })
}

func (f *feedScope) doc(id string) (model.CabinetDoc, bool) {
	d, done := f.docs[id]
	if !done && id != "" {
		var err error
		d, err = f.s.GetDoc(f.p, f.org, id)
		if err != nil {
			f.note(err)
			d = nil
		}
		f.docs[id] = d
	}
	if d == nil {
		return model.CabinetDoc{}, false
	}
	return *d, true
}

func (f *feedScope) projectAccess() *projectAccess {
	if f.access == nil {
		a, err := f.s.newProjectAccess(f.p, f.org)
		if err != nil {
			f.err = err
			// 讀不到可見性:當成什麼受限專案都看不到(呼叫端看到 err 會整個失敗)
			a = &projectAccess{s: f.s, org: f.org, restricted: map[string]bool{}}
		}
		f.access = a
	}
	return f.access
}

func (f *feedScope) seesProject(id string) bool { return f.projectAccess().Sees(id) }

// item 一筆稽核紀錄 → 動態;不在白名單、看不到回 false
func (f *feedScope) item(e model.AuditEntry) (model.ActivityItem, bool) {
	rule, ok := feedRules[e.Action]
	if !ok {
		return model.ActivityItem{}, false
	}
	line, ok := rule(f, auditDetail(e.Detail))
	if !ok || f.mentionsHidden(line.text) {
		return model.ActivityItem{}, false
	}
	return model.ActivityItem{ID: e.ID, At: e.At, Action: e.Action, Section: line.section, Icon: line.icon, Text: line.text, Ref: line.ref}, true
}

// ---- 文字裡提到的受限內容 ----

// feedRefRe 文字裡的編號:ISS-5、APP-12、DOC-3、T-7
var feedRefRe = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*-[0-9]+\b`)

// feedNameMin、feedNameMinASCII 比對名稱、標題時太短的(容易誤擋)不比;中文兩個字就能是完整的標題,英數要長一點
const (
	feedNameMin      = 2
	feedNameMinASCII = 4
)

func feedComparable(name string) bool {
	n := utf8.RuneCountInString(name)
	if n == len(name) {
		return n >= feedNameMinASCII
	}
	return n >= feedNameMin
}

// hiddenRefs 呼叫者看不到的受限專案內容
type hiddenRefs struct {
	any    bool            // 有看不到的受限專案
	issues map[string]bool // 看不到的 Issue 內部 id
	names  []string        // 看不到的專案名稱、Issue 與文件標題、綁著那些 Issue 的頻道名稱(小寫)
	// prefixes 看不到的專案的 Issue 代號;known 組織裡所有的 Issue 代號(像 Issue 編號但查不到的,例如永久刪除的舊 key,當作看不到)
	prefixes, known map[string]bool
	docs            map[string]bool // 看得到的文件 id(DOC-n 不在裡面的當作看不到)
}

func (f *feedScope) hiddenRefs() *hiddenRefs {
	if f.hidden != nil {
		return f.hidden
	}
	h := &hiddenRefs{issues: map[string]bool{}, prefixes: map[string]bool{}, known: map[string]bool{model.IssueKeyPrefix: true}, docs: map[string]bool{}}
	f.hidden = h
	a := f.projectAccess()
	for id := range a.restricted {
		h.any = h.any || !a.Sees(id)
	}
	if !h.any {
		return h
	}
	name := func(n string) {
		if n = strings.TrimSpace(n); feedComparable(n) {
			h.names = append(h.names, strings.ToLower(n))
		}
	}
	projects, err := f.s.Store.ListProjects(f.org)
	f.note(err)
	for _, x := range projects {
		key := strings.ToUpper(x.Key)
		if key != "" {
			h.known[key] = true
		}
		if !a.Sees(x.ID) {
			name(x.Name)
			if key != "" {
				h.prefixes[key] = true
			}
		}
	}
	issues, err := f.s.Store.ListIssuesWithDeleted(f.org)
	f.note(err)
	for _, i := range issues {
		if !a.Sees(i.Project) {
			h.issues[i.ID] = true
			name(i.Title)
		}
	}
	docs, err := f.s.Store.ListDocs(f.org)
	f.note(err)
	for _, d := range docs {
		if a.Sees(d.Project) {
			h.docs[strings.ToUpper(d.ID)] = true
		} else {
			name(d.Title)
		}
	}
	channels, err := f.s.Store.ListChannels(f.org)
	f.note(err)
	for _, c := range channels {
		if h.issues[c.IssueID] {
			name(c.Name)
		}
	}
	return h
}

// mentionsHidden 文字提到呼叫者看不到的專案、Issue、文件、頻道、任務、待決定
func (f *feedScope) mentionsHidden(text string) bool {
	h := f.hiddenRefs()
	if !h.any {
		return false
	}
	lower := strings.ToLower(text)
	for _, n := range h.names {
		if strings.Contains(lower, n) {
			return true
		}
	}
	for _, ref := range feedRefRe.FindAllString(text, -1) {
		if f.refHidden(h, strings.ToUpper(ref)) {
			return true
		}
	}
	return false
}

// refHidden 一個長得像編號的字串指到看不到(或無法確認看得到)的東西
func (f *feedScope) refHidden(h *hiddenRefs, ref string) bool {
	prefix, _, _ := strings.Cut(ref, "-")
	switch prefix {
	case "DOC":
		return !h.docs[ref]
	case "T":
		_, ok := f.task(ref)
		return !ok
	case "DEC":
		if !h.known[prefix] { // DEC 沒有保留:有專案用它當代號時照 Issue 編號判斷
			_, ok := f.decision(ref)
			return !ok
		}
	}
	if h.prefixes[prefix] {
		return true
	}
	id, err := f.s.Store.ResolveIssueID(f.org, ref) // 目前或舊的 key
	switch {
	case err == nil:
		return h.issues[id]
	case errors.Is(err, store.ErrNotFound): // UTF-8、INC-3 這類不是 Issue 代號的照常顯示
		return h.known[prefix]
	}
	f.note(err)
	return true
}
