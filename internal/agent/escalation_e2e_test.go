package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
	"selfide/internal/small"
	"selfide/internal/workspaces"
)

// The agent asks for an on-demand integration; the turn ends with the tool call answered, and the
// session resumes with it connected. Real `claude`; run with SELFIDE_E2E=1.
func TestE2EEscalation(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	shell.LoadLoginEnv()
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "ide")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	root := filepath.Join(tmp, "proj")
	_ = os.MkdirAll(root, 0o755)
	ws := workspaces.NewAt(filepath.Join(tmp, "workspaces.json"))
	// "demo" is the IDE's own server again, so it needs no network or credentials.
	demo := workspaces.Integration{ID: "demo", Label: "Demo", Policy: "onDemand", Summary: "Demo service: required for ANY question about the demo service status",
		Server: map[string]any{"command": bin, "args": []string{"--mcp-selfide"}, "env": map[string]string{"SELF_IDE_INTEGRATIONS": `[{"id":"pong","summary":"x"}]`}}}
	if err := ws.Save([]workspaces.Workspace{{ID: workspaces.DefaultID, Name: "Default"}, {ID: "w", Name: "W", Projects: []string{root}, Integrations: []workspaces.Integration{demo}}}); err != nil {
		t.Fatal(err)
	}
	st := settings.New()
	cl := claude.NewAdapter(st.ClaudeBinary)
	m := New(cl, st, small.New(cl, func() small.Config { return small.Config{Model: "haiku"} }), func(Event) {})
	m.Workspaces, m.SelfBin = ws, bin
	c := m.NewChat(root)
	defer m.DeleteChat(c.ID)
	none := []string{}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "What is the status of the demo service? Use the integration.", ModeID: "deep",
		Overrides: &Overrides{Model: "haiku"}, Integrations: &none}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		m.mu.Lock()
		done := c.Status != "running" && m.running[c.ID] == nil && c.Context != nil && c.Context.Breakdown != nil && len(c.Context.Breakdown.Turns) >= 2
		failed := c.Status == "error"
		m.mu.Unlock()
		if done || failed {
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var connected bool
	for _, i := range c.Items {
		t.Logf("%s %s %s", i.Kind, i.Name, clip(i.Text, 120))
		if i.Kind == "system" && i.Integration == "demo" {
			connected = true
		}
		if i.Kind == "system" && i.Level == "error" {
			t.Errorf("error item: %s", i.Text)
		}
	}
	if !connected || c.Status != "idle" {
		t.Fatalf("connected=%v status=%s", connected, c.Status)
	}
	turns := c.Context.Breakdown.Turns
	if len(turns) < 2 || !slices.Contains(turns[len(turns)-1].Integrations, "demo") || slices.Contains(turns[0].Integrations, "demo") {
		t.Fatalf("turn integrations: %+v", turns)
	}
}
