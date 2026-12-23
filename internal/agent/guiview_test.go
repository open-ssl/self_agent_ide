package agent

import (
	"testing"

	"selfide/internal/claude"
)

func TestApplyGUIView(t *testing.T) {
	cases := []struct {
		name, setting, view, want string
		gui                       bool
	}{
		{"default is background", "", "", guiBackground, true},
		{"switch live", "", "live", guiLive, true},
		{"switch background over a live mode", guiLive, "background", guiBackground, true},
		{"mode setting live", guiLive, "", guiLive, true},
		{"unknown value falls back to the setting", guiLive, "bogus", guiLive, true},
		{"not a gui mode is untouched", "", "live", "", false},
	}
	for _, c := range cases {
		got := ApplyGUIView(claude.Mode{GUI: c.gui, GUIView: c.setting}, c.view).GUIView
		if got != c.want {
			t.Errorf("%s: view = %q, want %q", c.name, got, c.want)
		}
	}
}
