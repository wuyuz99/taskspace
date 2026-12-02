//go:build unix

package cli

import (
	osexec "os/exec"
	"syscall"
)

// detach runs cmd in a session of its own, so that ending tspace's process
// group, or the terminal tspace runs in hanging up, does not end it.
func detach(cmd *osexec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
