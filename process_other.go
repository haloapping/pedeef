//go:build !windows

package main

import "os/exec"

// hideWindow is a no-op away from Windows.
func hideWindow(cmd *exec.Cmd) {}
