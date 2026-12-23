package agent

import (
	"testing"

	"selfide/internal/claude"
)

// The global allow list puts Bash into every mode; that must not make the GUI mode "read-only".
func TestGUIAllowedAfterGlobalAllow(t *testing.T) {
	md := claude.Mode{ID: "gui", GUI: true, PermissionMode: "auto", AllowedTools: []string{"Bash"}}
	if !guiAllowed(md) {
		t.Fatal("gui mode with only Bash allowed must get the GUI tools")
	}
	for name, m := range map[string]claude.Mode{
		"safe":     {SafeGuard: true},
		"plan":     {PermissionMode: "plan"},
		"no edits": {DisallowedTools: []string{"Edit"}},
	} {
		if guiAllowed(m) {
			t.Errorf("%s: read-only modes must not drive the GUI", name)
		}
	}
}
