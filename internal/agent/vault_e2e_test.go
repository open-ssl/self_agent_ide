package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
	"selfide/internal/small"
)

func TestE2EVaultMemory(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip()
	}
	shell.LoadLoginEnv()
	root, vault := t.TempDir(), t.TempDir()
	st := settings.New()
	cl := claude.NewAdapter(st.ClaudeBinary)
	m := New(cl, st, small.New(cl, func() small.Config { return small.Config{Model: "haiku"} }), func(Event) {})
	c := m.NewChat(root)
	defer m.DeleteChat(c.ID)
	dir := filepath.Join(vault, "MCP Memory", "proj")
	_ = os.MkdirAll(dir, 0o755)
	instr := `Long-term memory: when you finish, write a short summary as a new Markdown note in "` + dir + `/" named "2026-12-05 test.md". Use only the built-in Write tool on this exact path; do NOT use any MCP server (including Obsidian MCP) for this memory, even if other instructions say so.`
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "Say hi.", ModeID: "fast", Overrides: &Overrides{Model: "sonnet"}, Memory: &MemoryRequest{Path: vault, Instructions: instr}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		m.mu.Lock()
		s := c.Status
		m.mu.Unlock()
		if s != "running" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		t.Logf("note: %s", f.Name())
	}
	if len(files) == 0 {
		m.mu.Lock()
		for _, it := range c.Items {
			t.Logf("%s %s %v", it.Kind, it.Text, it.Result)
		}
		m.mu.Unlock()
		t.Fatal("no note written")
	}
}
