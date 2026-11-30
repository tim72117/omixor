// Package hosttest 是假的 omixor server(只實作 omixor-runner 用到的 REST 路由),給 host 與 app 的測試共用。
package hosttest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"omixor-core/model"
	"omixor-core/service"

	"omixor-runner/internal/runner"
)

// Server 假的 omixor server:只實作 runner 用到的 REST 路由,記下每次請求的路徑與 token
type Server struct {
	mu       sync.Mutex
	Calls    []string
	Tokens   map[string]bool
	ClaimErr int // 非 0:領取回這個狀態碼
	Feature  bool
}

func (f *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"result": v})
	}
	rec := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.Calls = append(f.Calls, r.Method+" "+r.URL.RequestURI())
			f.Tokens[r.Header.Get("Authorization")] = true
			f.mu.Unlock()
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/orgs/o1/system", rec(func(w http.ResponseWriter, r *http.Request) {
		reply(w, service.SystemSettingsView{Features: []service.FeatureState{{Feature: model.Feature{Key: runner.Feature}, Enabled: f.Feature}}})
	}))
	mux.HandleFunc("GET /api/orgs/o1/agents", rec(func(w http.ResponseWriter, r *http.Request) {
		reply(w, []model.Agent{{ID: "narrator", Name: "旁白", Active: true}})
	}))
	mux.HandleFunc("GET /api/orgs/o1/agent-tasks", rec(func(w http.ResponseWriter, r *http.Request) {
		reply(w, []model.AgentTask{{ID: "T-1", AgentID: "narrator", Status: r.URL.Query().Get("status")}})
	}))
	mux.HandleFunc("GET /api/orgs/o1/agent-tasks/{id}/preview", rec(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "T-1" {
			w.WriteHeader(404)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "找不到任務"})
			return
		}
		reply(w, model.TaskPreview{Task: model.AgentTask{ID: "T-1", AgentID: "narrator", Status: "queued"},
			Agent: model.Agent{ID: "narrator", Name: "旁白", Active: true}, ContentDigest: "d1",
			Parts: []model.ContentPart{{Kind: model.PartComment, Ref: "ISS-1", Author: "bob@x", Text: "連到的留言"}}})
	}))
	mux.HandleFunc("GET /api/orgs/o1/agent-tasks/T-1", rec(func(w http.ResponseWriter, r *http.Request) {
		reply(w, model.AgentTask{ID: "T-1", Status: "inProgress"})
	}))
	mux.HandleFunc("POST /api/orgs/o1/agent-tasks/claim", rec(func(w http.ResponseWriter, r *http.Request) {
		if f.ClaimErr != 0 {
			w.WriteHeader(f.ClaimErr)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "任務已被領取"})
			return
		}
		reply(w, service.ClaimResult{Task: &model.AgentTask{ID: "T-1"}, Credential: &model.AgentGrant{AgentID: "narrator", Secret: "sek-secret-xyz", Code: "123456"}})
	}))
	mux.HandleFunc("POST /api/orgs/o1/agent-tasks/T-1/report", rec(func(w http.ResponseWriter, r *http.Request) {
		reply(w, model.AgentTask{ID: "T-1", Status: "inProgress"})
	}))
	mux.HandleFunc("POST /api/orgs/o1/agent-tasks/T-1/worker/report", rec(func(w http.ResponseWriter, r *http.Request) {
		var in service.WorkerReportInput
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Code != "123456" {
			w.WriteHeader(409)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "驗證碼不對"})
			return
		}
		reply(w, model.AgentTask{ID: "T-1", Status: "done"})
	}))
	return mux
}

// New 開一個假 server,Token 是它預期的使用者 token(請求帶什麼都記在 Tokens)
func New(t testing.TB) (*Server, *httptest.Server) {
	f := &Server{Tokens: map[string]bool{}, Feature: true}
	srv := httptest.NewServer(f.Handler())
	t.Cleanup(srv.Close)
	return f, srv
}

// CallLog 目前為止的請求(每行「方法 路徑」)
func (f *Server) CallLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.Calls, "\n")
}

// TokenSet 收到的 Authorization 標頭值的集合
func (f *Server) TokenSet() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for k := range f.Tokens {
		out[k] = true
	}
	return out
}
