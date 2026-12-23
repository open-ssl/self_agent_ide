package agent

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"selfide/internal/macos"
	"selfide/internal/workspaces"
)

// PrepareDeskDive makes the live GUI view ready before the agent starts: macOS permissions are
// there, the DeskDive session is not paused (it is resumed), and the state is read back honestly.
// It returns "" when ready, else a short reason the user can act on.
func PrepareDeskDive() string {
	bin := workspaces.DeskDiveBin
	if bin == "" {
		return "DeskDive binary not found."
	}
	if p := macos.PrivacyStatus(); !p.Complete() {
		return "DeskDive needs macOS Screen Recording and Accessibility for Self IDE (System Settings → Privacy & Security)."
	}
	state := deskDiveState(bin)
	if strings.Contains(state, "paused") {
		runDeskDive(bin, "session", "resume")
		state = deskDiveState(bin)
	}
	if strings.Contains(state, "paused") {
		return "DeskDive session is still paused after resume; run `deskdive session reset`."
	}
	return ""
}

func runDeskDive(bin string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, append(args, "--json")...).CombinedOutput()
	return string(out)
}

func deskDiveState(bin string) string {
	out := runDeskDive(bin, "session", "status")
	var v map[string]any
	if json.Unmarshal([]byte(out), &v) == nil {
		if s, ok := v["state"].(string); ok {
			return strings.ToLower(s)
		}
	}
	return strings.ToLower(out)
}
