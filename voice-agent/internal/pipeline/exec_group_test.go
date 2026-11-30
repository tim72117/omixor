//go:build !windows

package pipeline_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omixor-voice-agent/internal/pipeline"
)

// 取消(例如工作被取消)要終止整個行程群組:npm 啟動的 node 這類孫行程也要結束
func TestCancelKillsProcessGroup(t *testing.T) {
	pid := filepath.Join(t.TempDir(), "grandchild.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if b, _ := os.ReadFile(pid); strings.HasSuffix(string(b), "\n") {
				break
			}
		}
		cancel()
	}()
	pipeline.ExecCmd{}.Run(ctx, pipeline.Spec{Name: "/bin/sh", Args: []string{"-c", `sleep 60 & echo $! > "$0"; wait`, pid}, Env: []string{"PATH=/usr/bin:/bin"}})
	pidGone(t, pid)
}
