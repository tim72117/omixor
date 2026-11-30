package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"omixor-core/model"

	"omixor-runner/internal/host"
	"omixor-runner/internal/runner"
	"omixor-runner/internal/store"
)

const stateFile = "state.json"

// state 正在跑的 runner 程序留下的狀態(給 status、stop 用);不含任何憑證
type state struct {
	Current   *runner.Current `json:"current"`
	LastError string          `json:"lastError,omitempty"`
	Org       string          `json:"org"`
	Paused    bool            `json:"paused,omitempty"`
	PID       int             `json:"pid"`
	Server    string          `json:"server"`
	StartedAt model.Time      `json:"startedAt"`
	UpdatedAt model.Time      `json:"updatedAt"`
}

func (e *env) writeState(r *runner.Runner, h *host.Server, started time.Time) {
	v := r.Status(h.Org)
	st := state{Current: v.Current, LastError: v.LastError, Paused: r.Paused(), Org: h.Org, PID: os.Getpid(), Server: h.URL,
		StartedAt: model.Time{Time: started.UTC()}, UpdatedAt: model.Time{Time: time.Now().UTC()}}
	if err := store.WriteJSON(e.dir.Path(stateFile), st); err != nil {
		fmt.Fprintln(e.errw, "寫狀態檔失敗:", err)
	}
}

// liveState 有 runner 程序在跑(狀態檔存在、pid 還活著、不是自己)才回 true
func (e *env) liveState() (state, bool) {
	var st state
	if err := store.ReadJSON(e.dir.Path(stateFile), &st); err != nil {
		return st, false
	}
	// 狀態檔每 30 秒至少更新一次;太久沒更新(程序當掉後 pid 被別的程序用掉)不算在執行
	if st.PID == os.Getpid() || !pidAlive(st.PID) || time.Since(st.UpdatedAt.Time) > 3*time.Minute {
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
