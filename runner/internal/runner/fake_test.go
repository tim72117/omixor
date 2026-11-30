package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"omixor-core/model"
	"omixor-core/service"
	"omixor-runner/internal/runner/runnertest"
)

// fakeHost 記憶體裡的宿主:任務狀態轉換照核心的規則(領取 → inProgress、被領走回 409、回報寫備註與結果)
type fakeHost struct {
	mu        sync.Mutex
	org       string
	featOff   bool
	agents    []model.Agent
	tasks     []model.AgentTask
	creds     map[string]model.AgentGrant // 任務 id → 領取憑證
	store     map[string][]byte
	protected []string
	endpoint  string
	by        []any    // 每次 Claim 收到的 by
	roleRep   []string // 以角色身分回報的任務 id
	plainRep  []string // 一般回報(不含續約)的任務 id
	renews    int
	finished  []string // RoleFinished 的任務 id
	changed   int
	seq       int
	badWorker bool // WorkerReport 一律失敗(角色停用、舊 server)
	released  []string
	onClaim   func(*service.ClaimResult) // 改領取回應(模擬列出之後到領取之間的修改)
	linked    map[string]string          // 任務 id → 連到的內容(改它 = 別人改了相關 Issue)
	// plainFromRole 每次一般回報(不含續約)有沒有標明是角色寫的
	plainFromRole []bool
	claims        []service.ClaimInput
}

// view 給出去的任務:有來源的附上目前內容(任務與連到的)的雜湊,像 server 一樣。呼叫端拿著 mu
func (h *fakeHost) view(t model.AgentTask) model.AgentTask {
	out := t.Clone()
	if t.Origin != nil {
		o := *t.Origin
		o.Digest = h.contentDigest(t)
		out.Origin = &o
	}
	return out
}

func (h *fakeHost) contentDigest(t model.AgentTask) string {
	return model.ShortDigest([]any{t.ID, t.Title, t.Instructions, t.Result, t.Links, h.linked[t.ID]})
}

func (h *fakeHost) setLinked(id, v string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.linked == nil {
		h.linked = map[string]string{}
	}
	h.linked[id] = v
}

func (h *fakeHost) Preview(_, id string) (*model.TaskPreview, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.find(id)
	if t == nil {
		return nil, &service.Error{Code: 404, Msg: "找不到任務"}
	}
	v := &model.TaskPreview{Task: t.Clone(), ContentDigest: h.contentDigest(*t)}
	for _, g := range h.agents {
		if g.ID == t.AgentID {
			v.Agent = g.Clone()
		}
	}
	v.RoleDigest = model.RoleDigest(v.Agent)
	v.Digest = model.StartDigest(v.ContentDigest, v.RoleDigest)
	return v, nil
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	return &fakeHost{
		org:       "o1",
		creds:     map[string]model.AgentGrant{},
		store:     map[string][]byte{},
		protected: []string{filepath.Join(t.TempDir(), "data")},
		endpoint:  "http://127.0.0.1:5191/mcp/agent",
		agents: []model.Agent{
			{ID: "narrator", Name: "旁白", Role: "旁白製作", Active: true},
			{ID: "triager", Name: "分流", Role: "分流", Active: true},
		},
	}
}

func (h *fakeHost) CurrentOrg() string { return h.org }
func (h *fakeHost) FeatureEnabled(string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.featOff
}
func (h *fakeHost) Agents(string) []model.Agent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.agents)
}
func (h *fakeHost) QueuedTasks(string) []model.AgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []model.AgentTask
	for _, t := range h.tasks {
		if t.Status == "queued" {
			out = append(out, h.view(t))
		}
	}
	return out
}
func (h *fakeHost) AgentEndpoint() string                { return h.endpoint }
func (h *fakeHost) ProtectedDirs() []string              { return h.protected }
func (h *fakeHost) Changed()                             { h.mu.Lock(); h.changed++; h.mu.Unlock() }
func (h *fakeHost) Subscribe() (<-chan struct{}, func()) { return nil, nil }
func (h *fakeHost) RoleFinished(_ model.Agent, t model.AgentTask) {
	h.mu.Lock()
	h.finished = append(h.finished, t.ID+":"+t.Status)
	h.mu.Unlock()
}

func (h *fakeHost) Read(org, name string, v any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.store[org+"/"+name]
	if !ok {
		return fs.ErrNotExist
	}
	return json.Unmarshal(b, v)
}
func (h *fakeHost) Write(org, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.store[org+"/"+name] = b
	h.mu.Unlock()
	return nil
}

func (h *fakeHost) find(id string) *model.AgentTask {
	for i := range h.tasks {
		if h.tasks[i].ID == id {
			return &h.tasks[i]
		}
	}
	return nil
}

func (h *fakeHost) Claim(org string, in service.ClaimInput, by any) (*service.ClaimResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.by = append(h.by, by)
	h.claims = append(h.claims, in)
	t := h.find(in.TaskID)
	if t == nil {
		return nil, &service.Error{Code: 404, Msg: "找不到任務"}
	}
	if t.Status != "queued" {
		return nil, &service.Error{Code: 409, Msg: "任務已被領取"}
	}
	t.Status = "inProgress"
	h.seq++
	cred := model.AgentGrant{AgentID: t.AgentID, TaskID: t.ID, Secret: fmt.Sprintf("sek-%d-xyz", h.seq), Code: "123456"}
	h.creds[t.ID] = cred
	res := &service.ClaimResult{Task: ptr(h.view(*t)), Credential: &cred, AutoPostsResult: true}
	for _, g := range h.agents {
		if g.ID == t.AgentID {
			res.Agent = ptr(g)
		}
	}
	if h.onClaim != nil {
		h.onClaim(res)
	}
	return res, nil
}

func (h *fakeHost) GetTask(_, id string) (*model.AgentTask, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.find(id)
	if t == nil {
		return nil, &service.Error{Code: 404, Msg: "找不到任務"}
	}
	return ptr(t.Clone()), nil
}

func (h *fakeHost) apply(id string, in service.TaskReport) (*model.AgentTask, error) {
	t := h.find(id)
	if t == nil {
		return nil, &service.Error{Code: 404, Msg: "找不到任務"}
	}
	if in.Status != nil {
		t.Status = *in.Status
	}
	if in.Result != nil {
		t.Result = *in.Result
	}
	if in.Note != nil {
		t.Notes = append(t.Notes, model.AgentTaskNote{Text: *in.Note})
	}
	return ptr(t.Clone()), nil
}

func (h *fakeHost) Release(_, id, reason string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.released = append(h.released, id+":"+reason)
	if t := h.find(id); t != nil {
		t.Status = "queued"
	}
	return nil
}

func (h *fakeHost) Report(_, id string, in service.TaskReport) (*model.AgentTask, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if in.Status != nil && *in.Status == "inProgress" {
		h.renews++
	} else {
		h.plainRep = append(h.plainRep, id)
		h.plainFromRole = append(h.plainFromRole, in.FromRole)
	}
	return h.apply(id, in)
}

func (h *fakeHost) WorkerReport(_, id, code string, in service.TaskReport) (*model.AgentTask, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.badWorker || code != h.creds[id].Code || code == "" {
		return nil, &service.Error{Code: 409, Msg: "驗證碼不對"}
	}
	h.roleRep = append(h.roleRep, id)
	return h.apply(id, in)
}

func ptr[T any](v T) *T { return &v }

// add 派一筆任務(待領取)
func (h *fakeHost) add(agent, title string) model.AgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := model.AgentTask{
		ID: fmt.Sprintf("T-%d", len(h.tasks)+1), AgentID: agent, Title: title, Instructions: "說明:" + title,
		Links: []string{"ISS-1"}, Status: "queued", Origin: &model.TaskOrigin{Mine: true}, // 預設是擁有者派的
		CreatedAt: model.Time{Time: time.Now().Add(time.Duration(len(h.tasks)) * time.Second)},
	}
	h.tasks = append(h.tasks, t)
	return t
}

func (h *fakeHost) task(id string) model.AgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.find(id).Clone()
}

func (h *fakeHost) setAgentActive(id string, active bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.agents {
		if h.agents[i].ID == id {
			h.agents[i].Active = active
		}
	}
}

// setup 假宿主 + 假的 claude + 收集 log 的 Runner;回傳 log 內容的讀取函式
func setup(t *testing.T, f *runnertest.Claude) (*Runner, *fakeHost, func() string) {
	t.Helper()
	h := newFakeHost(t)
	var logMu sync.Mutex
	var logs strings.Builder
	r := New(h, Deps{
		Run:        f.Run,
		Find:       func() string { return "/fake/bin/claude" },
		AuthStatus: func(context.Context, string) ([]byte, error) { return []byte(`{"loggedIn":true}`), nil },
		Logf: func(format string, args ...any) {
			logMu.Lock()
			fmt.Fprintf(&logs, format+"\n", args...)
			logMu.Unlock()
		},
	})
	return r, h, func() string { logMu.Lock(); defer logMu.Unlock(); return logs.String() }
}

func approveRole(t *testing.T, r *Runner, id string) {
	t.Helper()
	g, err := r.Agent("o1", id)
	if err == nil {
		err = r.ApproveRole("o1", g)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func saveCfg(t *testing.T, r *Runner, agent string, c Config) {
	t.Helper()
	if _, err := r.SaveConfig("o1", agent, c); err != nil {
		t.Fatal(err)
	}
}

func mustRunLog(t *testing.T, r *Runner, task string) *RunLog {
	t.Helper()
	l, err := r.Log("o1", task, "")
	if err != nil || l == nil {
		t.Fatalf("找不到 %s 的執行日誌:%v", task, err)
	}
	return l
}

func isNotExist(err error) bool { return errors.Is(err, os.ErrNotExist) }

func reportOf(status, result string) service.TaskReport {
	return service.TaskReport{Status: &status, Result: &result}
}
