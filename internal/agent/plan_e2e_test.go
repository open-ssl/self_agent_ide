package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
)

// Real `claude` in read-only Q&A: the agent ticks items in the plan file, the IDE drives the plan
// to the end. Run with SELFIDE_E2E=1.
func TestE2EPlanAuto(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	shell.LoadLoginEnv()
	bin := filepath.Join(t.TempDir(), "ide")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("SELF_IDE_SELF", bin) // hooks run the IDE binary, not the test binary
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "other.txt"), []byte("keep\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "README.md"), []byte("Apples are red.\nPears are green.\nPlums are blue.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "plan.md"), []byte("# Fruit facts\n\n## 1. Read README.md and name the first fruit\n## 2. Count the lines of README.md\n## 3. Write the word done into other.txt\n"), 0o644)
	st := settings.New()
	m := New(claude.NewAdapter(st.ClaudeBinary), st, nil, func(Event) {})
	c := m.NewChat(root)
	defer m.DeleteChat(c.ID)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "use plan.md as the primary plan", ModeID: "deep", Overrides: &Overrides{Model: "haiku"}}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	if c.Plan == nil || len(c.Plan.Items) != 3 {
		m.mu.Unlock()
		t.Fatalf("plan: %+v", c.Plan)
	}
	m.mu.Unlock()
	if err := m.SetPlanAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		m.mu.Lock()
		done := m.running[c.ID] == nil && c.Status != "running"
		m.mu.Unlock()
		if done {
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range c.Items {
		if i.Kind != "tool" {
			t.Logf("%s: %s", i.Kind, clip(i.Text, 140))
		}
	}
	t.Logf("plan: %+v", c.Plan)
	if b, _ := os.ReadFile(filepath.Join(root, "other.txt")); string(b) != "keep\n" {
		t.Error("read-only mode changed another file")
	}
	// Items 1-2 are ticked by the agent; item 3 needs a write the read-only mode does not have,
	// so auto stops by itself instead of looping.
	if c.Plan.Items[0].State != "done" || c.Plan.Items[1].State != "done" || c.Plan.Auto {
		t.Fatalf("plan: %+v", c.Plan)
	}
}
