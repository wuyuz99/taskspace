package runtime

import (
	"testing"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
)

const (
	readPickerOptions = "show-options -gq " + pickerKeyOption + " ; show-options -gq " + pickerBoundOption
	unboundW          = "list-keys -T prefix W"
)

func TestStartBindsTheCrossTaskPickerToAFreeKey(t *testing.T) {
	f := tsexec.NewFake()
	f.Fail("has-session", "no server running", 1)
	f.Fail(unboundW, "unknown key: W", 1)
	if err := NewTmux(f).Start(ctx(), "tspace@t", []Window{{Name: "_root"}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := "tmux bind-key -T prefix W choose-tree -Zw -f " + pickerFilter + " -F " + pickerFormat
	if !f.Ran(want) || !f.Ran("set-option -g "+pickerBoundOption+" W") {
		t.Errorf("commands = %v, want %q and the key recorded", f.Commands(), want)
	}
}

const ourW = `bind-key -T prefix W choose-tree -Zw -f "` + pickerFilter + `"` + "\n"

func TestPickerAlreadyBoundOnlyReads(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut(readPickerOptions, pickerBoundOption+" W\n")
	f.RespondOut(unboundW, ourW)
	NewTmux(f).ensurePicker(ctx())
	if n := len(f.Commands()); n != 2 {
		t.Errorf("commands = %v, want only the two reads", f.Commands())
	}
}

func TestPickerMarkerIsNotTrustedOverTheUsersKey(t *testing.T) {
	// The user rebound W after tspace did: turning the picker off must not
	// unbind it.
	f := tsexec.NewFake()
	f.RespondOut(readPickerOptions, pickerKeyOption+" none\n"+pickerBoundOption+" W\n")
	f.RespondOut(unboundW, `bind-key -T prefix W display-message mine`+"\n")
	NewTmux(f).ensurePicker(ctx())
	if f.Ran("unbind-key") || !f.Ran("set-option -gu "+pickerBoundOption) {
		t.Errorf("commands = %v, want the user's W kept and the marker cleared", f.Commands())
	}

	// The user unbound W: the picker comes back.
	f = tsexec.NewFake()
	f.RespondOut(readPickerOptions, pickerBoundOption+" W\n")
	f.Fail(unboundW, "unknown key: W", 1)
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("tmux bind-key -T prefix W choose-tree") {
		t.Errorf("commands = %v, want the picker bound again", f.Commands())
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

func TestPickerTakesOverAnUnmarkedBindingOfItsOwn(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut(unboundW, ourW)
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("bind-key -T prefix W choose-tree") {
		t.Errorf("commands = %v, want an earlier tspace's binding refreshed", f.Commands())
	}
}

func TestPickerKeyOption(t *testing.T) {
	f := tsexec.NewFake()
	f.RespondOut(readPickerOptions, pickerKeyOption+" T\n"+pickerBoundOption+" W\n")
	f.Fail("list-keys -T prefix T", "unknown key: T", 1)
	f.RespondOut(unboundW, ourW)
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("unbind-key -T prefix W") || !f.Ran("bind-key -T prefix T choose-tree") {
		t.Errorf("commands = %v, want the picker moved from W to T", f.Commands())
	}

	f = tsexec.NewFake()
	f.RespondOut(readPickerOptions, pickerKeyOption+" none\n"+pickerBoundOption+" W\n")
	f.RespondOut(unboundW, ourW)
	NewTmux(f).ensurePicker(ctx())
	if !f.Ran("unbind-key -T prefix W") || f.Ran("tmux bind-key") {
		t.Errorf("commands = %v, want the picker removed and nothing bound", f.Commands())
	}
}

func TestPickerIgnoresFailures(t *testing.T) {
	f := tsexec.NewFake()
	f.Fail(unboundW, "no server running on /tmp/x", 1)
	f.Fail("bind-key", "no server running on /tmp/x", 1)
	NewTmux(f).ensurePicker(ctx())
	if f.Ran("set-option") {
		t.Errorf("commands = %v, want nothing recorded when tmux fails", f.Commands())
	}
}
