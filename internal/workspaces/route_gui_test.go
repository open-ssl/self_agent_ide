package workspaces

import (
	"slices"
	"testing"

	"selfide/internal/gui"
)

// AllowGUI connects the IDE GUI server and DeskDive, and pre-approves both.
func TestMCPConfigGUI(t *testing.T) {
	old := DeskDiveBin
	DeskDiveBin = "/opt/deskdive"
	t.Cleanup(func() { DeskDiveBin = old })
	cfg, allowed := MCPConfig(Workspace{}, nil, nil, "/bin/selfide", SelfOptions{AllowGUI: true})
	if !contains(cfg, `"`+gui.ServerName+`"`) || !contains(cfg, `"--mcp-gui"`) {
		t.Fatalf("no gui server in %s", cfg)
	}
	if !contains(cfg, `"`+DeskDiveServer+`"`) || !contains(cfg, `/opt/deskdive`) {
		t.Fatalf("no deskdive in %s", cfg)
	}
	for _, tool := range append(slices.Clone(gui.ToolNames), "mcp__deskdive") {
		if !slices.Contains(allowed, tool) {
			t.Fatalf("%s not allowed: %v", tool, allowed)
		}
	}
	if cfg, _ := MCPConfig(Workspace{}, nil, nil, "/bin/selfide", SelfOptions{}); cfg != "" {
		t.Fatalf("no tools: %s", cfg)
	}
}

// The built-in connector is part of every Sync, so a settings save never stops it.
func TestSpecsKeepDeskDive(t *testing.T) {
	old := DeskDiveBin
	DeskDiveBin = "/opt/deskdive"
	t.Cleanup(func() { DeskDiveBin = old })
	specs := Specs(nil)
	if len(specs) != 2 || specs[0].ID != DeskDiveServer || specs[1].ID != BrowserServer {
		t.Fatalf("specs = %+v", specs)
	}
}

// Background view: the headless browser replaces DeskDive; no screen tools are connected.
func TestMCPConfigGUIBackground(t *testing.T) {
	old := DeskDiveBin
	DeskDiveBin = "/opt/deskdive"
	t.Cleanup(func() { DeskDiveBin = old })
	cfg, allowed := MCPConfig(Workspace{}, nil, nil, "/bin/selfide", SelfOptions{AllowGUI: true, GUIBackground: true})
	if !contains(cfg, `"`+BrowserServer+`"`) || !contains(cfg, "@playwright/mcp@"+browserVersion) || !contains(cfg, `"--headless"`) {
		t.Fatalf("no headless browser in %s", cfg)
	}
	if contains(cfg, `"`+DeskDiveServer+`"`) || slices.Contains(allowed, "mcp__deskdive") {
		t.Fatalf("deskdive must not be connected in the background view: %s %v", cfg, allowed)
	}
	if !slices.Contains(allowed, "mcp__playwright") {
		t.Fatalf("browser not allowed: %v", allowed)
	}
}
