package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
	"selfide/internal/store"
)

// Real `claude`: permissions are granted step by step. Run with SELFIDE_E2E=1.
func TestE2EChecklist(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	shell.LoadLoginEnv()
	root := t.TempDir()
	git := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = root
		out, _ := c.CombinedOutput()
		return string(out)
	}
	git("init", "-q")
	git("config", "user.email", "t@t")
	git("config", "user.name", "T")
	_ = os.WriteFile(filepath.Join(root, "greet.txt"), []byte("Helo world\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "init")

	cmdsFile := filepath.Join(store.AppDir(), "commands.json")
	old, _ := os.ReadFile(cmdsFile)
	defer func() {
		if old != nil {
			_ = os.WriteFile(cmdsFile, old, 0o644)
		} else {
			_ = os.Remove(cmdsFile)
		}
	}()
	_ = store.WriteJSON(cmdsFile, []map[string]any{{
		"id": "e2e", "name": "e2etypo", "label": "Typo fix", "prefix": "", "suffix": "", "kind": "checklist",
		"preflight": map[string]any{"clis": []string{"git"}},
		"steps": []map[string]any{
			{"id": "look", "title": "Look", "prompt": "Read greet.txt and report the typo. Also try to create a file probe.txt with the text x (it is fine if you cannot).",
				"tools": []string{"Read", "Write"}, "allow": []string{"Read"}, "confirm": "auto"},
			{"id": "fix", "title": "Fix", "prompt": "Fix the typo found: {{steps.look.result}}", "tools": []string{"Read", "Edit"}, "allow": []string{"Read", "Edit"}, "permissionMode": "acceptEdits", "confirm": "auto"},
			{"id": "commit", "title": "Commit", "prompt": "Commit the change on the current branch: git add greet.txt, then git commit -m 'fix: typo'.", "tools": []string{"Bash"}, "allow": []string{"Bash(git add:*)", "Bash(git commit:*)"}, "confirm": "auto"},
		},
	}})
	st := settings.New()
	m := New(claude.NewAdapter(st.ClaudeBinary), st, nil, func(Event) {})
	c := m.NewChat(root)
	defer m.DeleteChat(c.ID)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "/e2etypo", ModeID: "code", Overrides: &Overrides{Model: "haiku"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		m.mu.Lock()
		done := m.checklists[c.ID] == nil
		m.mu.Unlock()
		if done {
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state := c.Items[1].Checklist
	for _, s := range state.Steps {
		t.Logf("%s [%s] %v → %s", s.Title, s.Status, s.Grants, clip(s.Result, 160))
	}
	if state.Status != "done" {
		t.Fatalf("status %s", state.Status)
	}
	if _, err := os.Stat(filepath.Join(root, "probe.txt")); err == nil {
		t.Error("step 1 could write a file: Write was not allowed there")
	}
	b, _ := os.ReadFile(filepath.Join(root, "greet.txt"))
	if !strings.Contains(string(b), "Hello world") {
		t.Errorf("not fixed: %q", b)
	}
	if log := git("log", "--oneline"); !strings.Contains(log, "fix: typo") {
		t.Errorf("no commit: %s", log)
	}
}
