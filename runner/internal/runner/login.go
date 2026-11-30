package runner

import (
	"omixor-core/model"

	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"omixor-core/config"
)

// LookClaudeBin 找 claude:環境變數 OMIXOR_CLAUDE_BIN > 常見安裝位置 > PATH(同 App 版)
func LookClaudeBin() string {
	var cands []string
	if b := config.Current().Str(config.ClaudeBin); b != "" {
		cands = append(cands, b)
	}
	if home, err := os.UserHomeDir(); err == nil {
		cands = append(cands, "/opt/homebrew/bin/claude", "/usr/local/bin/claude",
			filepath.Join(home, ".local", "bin", "claude"), filepath.Join(home, ".claude", "local", "claude"))
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d != "" {
			cands = append(cands, filepath.Join(d, "claude"))
		}
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

// ---- claude 登入檢查 ----

type loginState int

const (
	loginUnknown loginState = iota // 還沒檢查或檢查失敗(逾時、指令不支援):不當成已登入
	loginIn
	loginOut
)

const (
	loginCacheTTL     = 30 * time.Second
	loginCheckTimeout = 5 * time.Second
	// LoginOutHint 找到 claude 但未登入時給畫面的說明
	LoginOutHint      = "找到 claude,但還沒登入:在終端機執行 claude,再輸入 /login"
	loginOutError     = "claude 尚未登入:在終端機執行 claude,再輸入 /login;登入後會自動繼續,任務先留在待領取"
	loginUnknownError = "無法確認 claude 是否已登入(`claude auth status` 沒有回應或不支援),任務先留在待領取"
	noClaudeError     = "找不到 claude(Claude Code CLI):請安裝並用訂閱帳號登入,或設定 OMIXOR_CLAUDE_BIN"
)

// parseClaudeAuth 解析 `claude auth status --json` 的輸出。
// 已驗證(claude 2.1.205):未登入時輸出 {"loggedIn":false,...} 且結束碼 0;已登入時假設為 {"loggedIn":true,...}。
// 也容許純文字輸出(含 "Not logged in" 視為未登入)。逾時、指令失敗、看不懂的輸出都回 loginUnknown。
func parseClaudeAuth(out []byte, runErr error) loginState {
	var j struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &j) == nil && j.LoggedIn != nil {
		if *j.LoggedIn {
			return loginIn
		}
		return loginOut
	}
	if strings.Contains(strings.ToLower(string(out)), "not logged in") {
		return loginOut
	}
	return loginUnknown
}

// notLoggedInBlock 不能啟動的原因(空白 = 已登入)
func notLoggedInBlock(ls loginState) string {
	switch ls {
	case loginIn:
		return ""
	case loginOut:
		return loginOutError
	}
	return loginUnknownError
}

// ---- 執行狀態 ----

type state struct {
	mu        sync.Mutex
	loop      bool // 迴圈有在跑
	current   *Current
	cancel    context.CancelFunc
	stopped   bool // 人工停止目前這筆
	busy      bool // 有一筆正在領取或執行(迴圈挑的、或人工啟動的);同一時間只跑一筆
	history   []Record
	seeded    map[string]bool // 已從日誌檔補進 history 的組織(重開後執行紀錄不會是空的)
	rec       *recorder       // 進行中那筆的執行日誌
	lastError string
	skip      map[string]time.Time // org/任務 → 這個時間前不再試(領取失敗、不是 409 的錯誤)
	wake      chan struct{}
	paused    bool           // 從網頁暫停:不自動領取(sync.go)
	unsent    []unsentRun    // 還沒回報給 server 的已結束紀錄
	manual    sync.WaitGroup // StartTask 啟動、還在跑的
	// 網頁的角色設定修改(remote_config.go):處理過的 ID、還沒回報出去的結果(每個組織)
	handled map[string]model.RunnerSettingResult
	results map[string][]model.RunnerSettingResult
	// claude 登入狀態快取(只在 mu 下讀寫)
	loginBin      string
	login         loginState
	loginAt       time.Time
	loginChecking bool
}

func (s *state) setError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

// acquire 搶「正在執行」的名額;已有一筆在領取或執行就回 false
func (s *state) acquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy || s.current != nil {
		return false
	}
	s.busy = true
	return true
}

func (s *state) release() {
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
}

// setLogin 記下登入狀態;狀態變了回 true。登入後清掉先前「尚未登入」的 lastError
func (r *Runner) setLogin(bin string, ls loginState) bool {
	s := &r.st
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.loginBin != bin || s.login != ls
	s.loginBin, s.login, s.loginAt = bin, ls, r.deps.Now()
	if ls == loginIn && (s.lastError == loginOutError || s.lastError == loginUnknownError) {
		s.lastError = ""
		changed = true
	}
	return changed
}

// refreshLogin 同步檢查一次(最多 loginCheckTimeout)並更新快取
func (r *Runner) refreshLogin(ctx context.Context, bin string) loginState {
	cctx, cancel := context.WithTimeout(ctx, loginCheckTimeout)
	defer cancel()
	out, err := r.deps.AuthStatus(cctx, bin)
	ls := parseClaudeAuth(out, err)
	if cctx.Err() != nil {
		ls = loginUnknown
	}
	if r.setLogin(bin, ls) {
		r.host.Changed()
	}
	return ls
}

// ensureLoggedIn 給領任務前用:快取還新鮮就直接用,否則同步檢查
func (r *Runner) ensureLoggedIn(ctx context.Context, bin string) loginState {
	st := &r.st
	st.mu.Lock()
	if st.loginBin == bin && r.deps.Now().Sub(st.loginAt) < loginCacheTTL {
		ls := st.login
		st.mu.Unlock()
		return ls
	}
	st.mu.Unlock()
	return r.refreshLogin(ctx, bin)
}

// loginForView 給畫面用,不阻塞:回快取(可能過期、可能 unknown),需要時在背景更新後通知畫面
func (r *Runner) loginForView(bin string) loginState {
	st := &r.st
	st.mu.Lock()
	defer st.mu.Unlock()
	ls := loginUnknown
	if st.loginBin == bin {
		ls = st.login
	}
	if (st.loginBin != bin || r.deps.Now().Sub(st.loginAt) >= loginCacheTTL) && !st.loginChecking {
		st.loginChecking = true
		go func() {
			r.refreshLogin(context.Background(), bin)
			st.mu.Lock()
			st.loginChecking = false
			st.mu.Unlock()
		}()
	}
	return ls
}
