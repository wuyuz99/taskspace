//go:build windows

package cli

import (
	osexec "os/exec"
	"syscall"
)

// detach runs cmd in a process group of its own, so that Ctrl-C or Ctrl-Break
// sent to tspace's group does not reach it.
func detach(cmd *osexec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
