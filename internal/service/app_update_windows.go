package service

import (
	"os/exec"
	"syscall"
)

// DETACHED_PROCESS: the new process does not inherit the console of this one.
const detachedProcess = 0x00000008

// detach lets the command outlive this process.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}
}
