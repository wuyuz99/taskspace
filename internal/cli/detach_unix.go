//go:build unix

package cli

import (
	osexec "os/exec"
	"syscall"
)

// detach runs cmd in a process group of its own, so that ending tspace's
// group, as an agent's shell may once tspace returns, does not end it. It
// stays in tspace's session, keeping the controlling terminal: `kitty @`
// without a socket reaches kitty through /dev/tty.
func detach(cmd *osexec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
