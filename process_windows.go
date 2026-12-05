//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps LibreOffice's console window out of the native app.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
