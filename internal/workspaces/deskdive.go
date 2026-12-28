package workspaces

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"

	"selfide/internal/mcphost"
)

// DeskDiveServer: the id (and MCP server name) of the bundled DeskDive connector. GUI mode talks to
// the desktop only through it: tools are mcp__deskdive__desktop_observe / desktop_act / ….
const DeskDiveServer = "deskdive"

// DeskDiveBin: the bundled deskdive binary ("" = not found, GUI mode then reports it). Set at startup.
var DeskDiveBin string

// FindDeskDive looks for the binary next to the IDE executable (the .app's Contents/MacOS, or bin/ in
// dev), then in the app's Resources, then in PATH and ~/.local/bin.
func FindDeskDive(selfBin string) string {
	var cands []string
	if selfBin != "" {
		dir := filepath.Dir(selfBin)
		cands = append(cands, filepath.Join(dir, "deskdive"), filepath.Join(dir, "..", "Resources", "deskdive"))
	}
	if p, err := exec.LookPath("deskdive"); err == nil {
		cands = append(cands, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		cands = append(cands, filepath.Join(home, ".local", "bin", "deskdive"))
	}
	for _, c := range cands {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return filepath.Clean(c)
		}
	}
	return ""
}

// deskDiveSpec: the IDE-owned DeskDive process. It belongs to no workspace (the desktop is one).
// session_status is the read-only probe, so Settings shows an honest state.
func deskDiveSpec() (mcphost.Spec, bool) {
	if DeskDiveBin == "" {
		return mcphost.Spec{}, false
	}
	return mcphost.Spec{
		ID:     DeskDiveServer,
		Server: map[string]any{"command": DeskDiveBin, "args": []any{"mcp", "--auto"}},
		Probe:  &mcphost.Probe{Tool: "session_status"},
		// The process shows DeskDive's HUD on screen: keep it open only while it is being used.
		IdleStop: 120,
	}, true
}

// deskDiveEntry: the MCP config entry for agents: a proxy to the IDE's long-lived process, or the
// binary itself when the host is not running (tests, CLI modes).
func deskDiveEntry(selfBin string) (map[string]any, bool) {
	s, ok := deskDiveSpec()
	if !ok {
		return nil, false
	}
	if ProxySock == "" || selfBin == "" {
		return map[string]any{"command": DeskDiveBin, "args": []string{"mcp", "--auto"}}, true
	}
	b, _ := json.Marshal(s)
	return map[string]any{"command": selfBin, "args": []string{"--mcp-proxy"},
		"env": map[string]string{envProxySock: ProxySock, envProxySpec: string(b)}}, true
}

// BrowserServer: the headless-browser connector of GUI mode's Background view (Playwright MCP). It
// drives the system's Chrome in a private in-memory profile (no sign-ins kept, nothing on screen).
const BrowserServer = "playwright"

// browserVersion is pinned: a connector must not change under the user.
const browserVersion = "0.0.86"

func browserArgs() []string {
	return []string{"-y", "@playwright/mcp@" + browserVersion, "--headless", "--isolated", "--browser", "chrome"}
}

// browserSpec: the IDE-owned headless browser process (started on first use). browser_tabs is the
// read-only probe.
func browserSpec() mcphost.Spec {
	args := make([]any, 0, 6)
	for _, a := range browserArgs() {
		args = append(args, a)
	}
	return mcphost.Spec{
		ID:     BrowserServer,
		Server: map[string]any{"command": "npx", "args": args},
		Probe:  &mcphost.Probe{Tool: "browser_tabs", Args: map[string]any{"action": "list"}},
	}
}

// browserEntry: like deskDiveEntry, for the headless browser.
func browserEntry(selfBin string) map[string]any {
	if ProxySock == "" || selfBin == "" {
		return map[string]any{"command": "npx", "args": browserArgs()}
	}
	b, _ := json.Marshal(browserSpec())
	return map[string]any{"command": selfBin, "args": []string{"--mcp-proxy"},
		"env": map[string]string{envProxySock: ProxySock, envProxySpec: string(b)}}
}
