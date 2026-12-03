//go:build unix

package cli

import (
	"os"
	osexec "os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// detach runs cmd in a session of its own unless tspace's process group is
// its terminal's foreground group, so that ending tspace's group once tspace
// returns, as an agent's shell may, does not end it. In the foreground, cmd
// stays in tspace's group: a launcher may talk to the terminal, as `kitty @`
// without a socket does, which a process in a background group or without
// the terminal cannot.
func detach(cmd *osexec.Cmd) {
	if inForeground() {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// inForeground says whether tspace's process group is the foreground group
// of its controlling terminal. Without one, it is not.
func inForeground() bool {
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	defer tty.Close()
	fg, err := unix.IoctlGetInt(int(tty.Fd()), unix.TIOCGPGRP)
	return err == nil && fg == syscall.Getpgrp()
}
