#!/usr/bin/env python3
"""Exercise tspace's window picker on an isolated tmux server (Unix only).

PICKER copies the binding internal/runtime/tmux_picker.go installs
(pickerFilter and pickerFormat); keep the two in step.
TestRealTmuxPickerBinding checks that tspace installs it.
"""
import fcntl
import os
import pty
import select
import struct
import subprocess
import tempfile
import termios
import time

PICKER = ["choose-tree", "-Zw", "-f", "#{m:tspace@*,#{session_name}}", "-F",
          "#{?pane_format,#{pane_current_command},#{?window_format,"
          "#{window_name}#{window_flags},#{@tspace_label}}}"]

with tempfile.TemporaryDirectory(prefix="tspace-picker-") as tmp:
    prefix = ["tmux", "-S", tmp + "/socket", "-f", "/dev/null"]

    def tmux(*args):
        return subprocess.check_output(prefix + list(args), text=True).strip()

    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 140, 0, 0))
    client = None

    def screen_output():
        chunks = []
        while select.select([master], [], [], 0.2)[0]:
            chunks.append(os.read(master, 65536))
        return b"".join(chunks).decode(errors="replace")

    def press(keys):
        os.write(master, keys)
        time.sleep(0.15)

    def current():
        return tmux("display-message", "-p", "-c", client_name, "#{session_name}:#{window_name}")

    try:
        tmux("new-session", "-d", "-s", "notes", "-n", "scratch", "sleep 120")
        for n in range(10):
            session = "tspace@task" + str(n)
            tmux("new-session", "-d", "-s", session, "-n", "_root", "sleep 120")
            tmux("set-option", "-t", session + ":", "@tspace_label", "TASK-" + str(n) + " - title")
            for window in ["backend", "_logs"]:
                tmux("new-window", "-d", "-t", session, "-n", window, "sleep 120")
        tmux("bind-key", "-T", "prefix", "W", *PICKER)
        client = subprocess.Popen(prefix + ["attach", "-t", "=tspace@task0:=_root"],
                                  stdin=slave, stdout=slave, stderr=slave,
                                  env={**os.environ, "TERM": "xterm-256color", "TMUX": ""})
        time.sleep(0.3)
        client_name = tmux("list-clients", "-F", "#{client_name}")
        screen_output()

        # Ctrl-b W opens the tree on the current window, tasks only.
        press(b"\x02W")
        screen = screen_output()
        assert "TASK-0 - title" in screen and "backend" in screen and "_logs" in screen, screen
        assert "task1" in screen, screen
        assert "notes" not in screen and "scratch" not in screen, screen

        # q leaves the client where it was.
        press(b"q")
        assert current() == "tspace@task0:_root", current()
        screen_output()

        # Rows: task0, _root (selected), backend, _logs, task1, _root, backend.
        press(b"\x02W")
        for _ in range(5):
            press(b"\x1b[B")
        press(b"\r")
        assert current() == "tspace@task1:backend", current()

        print(tmux("-V") + ": built-in picker lists every task's windows, hides other sessions, switches tasks and cancels: PASS")
        print(tmux("list-keys", "-T", "prefix", "W"))
    finally:
        subprocess.run(prefix + ["kill-server"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if client is not None:
            # The client exits only once its last output is read.
            for _ in range(25):
                screen_output()
                if client.poll() is not None:
                    break
            else:
                client.kill()
        os.close(master)
        os.close(slave)
