//go:build !windows

package pipeline

import (
	"os/exec"
	"syscall"
)

// prepare 讓子行程自成一個行程群組,取消時整組(npm 與它啟動的 node)一起終止
func prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func kill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
