package runtime

import (
	"testing"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
)

const unboundW = "list-keys -T prefix W"

func TestStartBindsTheCrossTaskPickerToAFreeKey(t *testing.T) {
	f := tsexec.NewFake()
	f.Fail("has-session", "no server running", 1)
	f.Fail(unboundW, "unknown key: W", 1)
	if err := NewTmux(f).Start(ctx(), "tspace@t", []Window{{Name: "_root"}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := "tmux bind-key -T prefix W choose-tree -Zw -f #{m:tspace@*,#{session_name}} -F " + pickerFormat
	if !f.Ran(want) {
		t.Errorf("commands = %v, want %q", f.Commands(), want)
	}
}

func TestPickerKeepsTheUsersOwnBinding(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut(unboundW, `bind-key -T prefix W run-shell "echo mine"`+"\n")
	NewTmux(f).ensurePicker(ctx())
	if f.Ran("bind-key") {
		t.Errorf("commands = %v, want the user's W kept", f.Commands())
	}
}

func TestPickerRebindsItsOwnBinding(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut(unboundW, `bind-key -T prefix W choose-tree -Zw -f "#{m:tspace@*,#{session_name}}"`+"\n")
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("bind-key -T prefix W choose-tree") {
		t.Errorf("commands = %v, want tspace's binding refreshed", f.Commands())
	}
}

func TestPickerKeyOption(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut("show-options -gqv @tspace_picker_key", "T\n")
	f.Fail("list-keys -T prefix T", "unknown key: T", 1)
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("bind-key -T prefix T choose-tree") || f.Ran(unboundW) {
		t.Errorf("commands = %v, want the picker on T", f.Commands())
	}

	for _, off := range []string{"none", "off"} {
		f := tsexec.NewFake()
		f.RespondOut("show-options -gqv @tspace_picker_key", off+"\n")
		NewTmux(f).ensurePicker(ctx())
		if f.Ran("list-keys") || f.Ran("bind-key") {
			t.Errorf("%s: commands = %v, want no binding", off, f.Commands())
		}
	}
}

func TestPickerIgnoresFailures(t *testing.T) {
	f := tsexec.NewFake()
	f.Fail(unboundW, "no server running on /tmp/x", 1)
	NewTmux(f).ensurePicker(ctx())
	if f.Ran("bind-key") {
		t.Errorf("commands = %v, want nothing bound when tmux fails otherwise", f.Commands())
	}
}
