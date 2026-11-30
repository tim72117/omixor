// Package hosttest 是假的 omixor server(只實作旁白代理協定的兩條路由與 /api/auth/me),給 host、pipeline、app 的測試共用。
package hosttest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"omixor-core/model"

	"omixor-voice-agent/internal/pipeline"
)

// Server 假 server:Jobs 是排隊中的工作(Next 依序發出),Reports 記下每個工作收到的回報。
// Lost 裡的工作 id 之後的每次回報都回 409(模擬租約被收回)。
type Server struct {
	mu       sync.Mutex
	Org      string
	Token    string   // 預期的 Bearer token;空白 = 不檢查
	Jobs     []string // 要發出的工作(JSON 字串,原樣當作 job 內容)
	Bare     bool     // true:回應不包 {"result":…}
	Calls    []string // 「方法 路徑」
	NextBody []map[string]any
	Reports  map[string][]pipeline.Report
	Bodies   map[string]int // 工作 id → 最大的回報位元組數
	Lost     map[string]bool
	// LoseAfterBeats 非 0:某個工作收到這麼多次 running 之後,開始回 409
	LoseAfterBeats int
	Fail500        int // 接下來這麼多次回報回 500
	Beats          map[string]int
}

// New 開一個假 server(組織 o1,token tok-123)
func New(t testing.TB) (*Server, *httptest.Server) {
	f := &Server{Org: "o1", Token: "tok-123", Reports: map[string][]pipeline.Report{}, Bodies: map[string]int{}, Lost: map[string]bool{}, Beats: map[string]int{}}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *Server) handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, raw string) {
		w.Header().Set("Content-Type", "application/json")
		if f.Bare {
			_, _ = io.WriteString(w, raw)
			return
		}
		_, _ = io.WriteString(w, `{"result":`+raw+`}`)
	}
	deny := func(w http.ResponseWriter, code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
	}
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.Calls = append(f.Calls, r.Method+" "+r.URL.Path)
			bad := f.Token != "" && r.Header.Get("Authorization") != "Bearer "+f.Token
			f.mu.Unlock()
			if bad {
				deny(w, 401, "未登入")
				return
			}
			h(w, r)
		}
	}
	base := "/api/orgs/" + f.Org + "/integrations/voice/agent"
	mux.HandleFunc("GET /api/auth/me", guard(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"user": model.User{Email: "me@example.com"}})
		reply(w, string(b))
	}))
	mux.HandleFunc("POST "+base+"/next", guard(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.NextBody = append(f.NextBody, body)
		if len(f.Jobs) == 0 {
			reply(w, `{"job":null}`)
			return
		}
		j := f.Jobs[0]
		f.Jobs = f.Jobs[1:]
		reply(w, `{"job":`+j+`}`)
	}))
	mux.HandleFunc("POST "+base+"/jobs/{id}/report", guard(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		raw, _ := io.ReadAll(r.Body)
		var rep pipeline.Report
		_ = json.Unmarshal(raw, &rep)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.Fail500 > 0 {
			f.Fail500--
			deny(w, 500, "壞掉了")
			return
		}
		if f.Lost[id] {
			deny(w, 409, "lease lost")
			return
		}
		f.Reports[id] = append(f.Reports[id], rep)
		f.Bodies[id] = max(f.Bodies[id], len(raw))
		if rep.State == pipeline.StateRunning {
			f.Beats[id]++
			if f.LoseAfterBeats > 0 && f.Beats[id] >= f.LoseAfterBeats {
				f.Lost[id] = true
			}
		}
		reply(w, `{"ok":true}`)
	}))
	return mux
}

// Last 某個工作最後一次收到的回報(沒有回 nil)
func (f *Server) Last(id string) *pipeline.Report {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.Reports[id]
	if len(l) == 0 {
		return nil
	}
	r := l[len(l)-1]
	return &r
}

// Beat 某個工作收到幾次 running
func (f *Server) Beat(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.Reports[id] {
		if r.State == pipeline.StateRunning {
			n++
		}
	}
	return n
}

// All 某個工作收到的全部回報(依序)
func (f *Server) All(id string) []pipeline.Report {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.Reports[id])
}

// CallLog 目前為止的請求
func (f *Server) CallLog() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.Calls, "\n")
}

// Add 排一個工作
func (f *Server) Add(job string) {
	f.mu.Lock()
	f.Jobs = append(f.Jobs, job)
	f.mu.Unlock()
}

// NextCount agent/next 被呼叫幾次
func (f *Server) NextCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.NextBody)
}

// FirstNext 第一次 agent/next 的請求內容
func (f *Server) FirstNext() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.NextBody) == 0 {
		return nil
	}
	return f.NextBody[0]
}

// SetLost 之後這個工作的每次回報都回 409(模擬租約被收回)
func (f *Server) SetLost(id string) {
	f.mu.Lock()
	f.Lost[id] = true
	f.mu.Unlock()
}
