//go:build !windows

package app

import (
	"os"
	"syscall"
)

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

func terminate(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}
