package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"omixor-voice-agent/internal/pipeline"
	"omixor-voice-agent/internal/store"
)

const stateFile = "state.json"

// state 正在跑的代理程序留下的狀態(給 status、stop、「同一台只跑一個」用);不含任何憑證
type state struct {
	Current   *pipeline.Current `json:"current"`
	LastError string            `json:"lastError,omitempty"`
	Org       string            `json:"org"`
	PID       int               `json:"pid"`
	Server    string            `json:"server"`
	Agent     string            `json:"agent"`
	StartedAt time.Time         `json:"startedAt"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

// live 執行中的資訊(Agent 的回呼寫、狀態寫入迴圈讀)
type live struct {
	mu    sync.Mutex
	cur   *pipeline.Current
	err   string
	dirty bool
}

func (l *live) setCur(c *pipeline.Current) { l.mu.Lock(); l.cur, l.dirty = c, true; l.mu.Unlock() }
func (l *live) setErr(s string) {
	l.mu.Lock()
	if s != l.err {
		l.err, l.dirty = s, true
	}
	l.mu.Unlock()
}

func (l *live) snapshot() (*pipeline.Current, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dirty = false
	return l.cur, l.err
}

func (l *live) takeDirty() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.dirty }

func (e *env) writeState(st state) {
	st.PID, st.UpdatedAt = os.Getpid(), time.Now().UTC()
	if err := store.WriteJSON(e.dir.Path(stateFile), st); err != nil {
		fmt.Fprintln(e.errw, "寫狀態檔失敗:", err)
	}
}

// liveState 有代理程序在跑(狀態檔存在、pid 還活著、不是自己)才回 true
func (e *env) liveState() (state, bool) {
	var st state
	if err := store.ReadJSON(e.dir.Path(stateFile), &st); err != nil {
		return st, false
	}
	// 狀態檔每 30 秒至少更新一次;太久沒更新(程序當掉後 pid 被別的程序用掉)不算在執行
	if st.PID == os.Getpid() || !pidAlive(st.PID) || time.Since(st.UpdatedAt) > 3*time.Minute {
		return st, false
	}
	return st, true
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}
