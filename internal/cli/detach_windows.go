//go:build windows

package cli

import (
	osexec "os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// detach runs cmd without tspace's console, in a hidden one of its own, so
// that Ctrl-C or Ctrl-Break in tspace's console does not reach it. Not
// CREATE_NEW_PROCESS_GROUP: that starts cmd with Ctrl-C turned off, and every
// program it starts, such as the shells in a terminal it opens, inherits that.
// A GUI program ignores the flag; it has no console anyway.
func detach(cmd *osexec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
