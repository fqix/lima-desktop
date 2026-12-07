//go:build !windows

package service

import (
	"os/exec"
	"syscall"
)

// detach puts the command into a session of its own, so that it outlives this process.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
