//go:build windows

package app

import (
	"errors"
	"os"
)

func pidAlive(pid int) bool { return false }

func terminate(pid int) error {
	return errors.New("Windows 不支援 stop,請在執行的視窗按 Ctrl+C")
}

var stopSignals = []os.Signal{os.Interrupt}
