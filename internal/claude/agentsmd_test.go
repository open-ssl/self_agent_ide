package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The claude CLI reads only CLAUDE.md: a project that keeps its host table (ssh aliases → real
// addresses) in AGENTS.md must still reach the agent.
func TestProjectAgentsMD(t *testing.T) {
	write := func(dir, name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("AGENTS.md alone is passed on", func(t *testing.T) {
		d := t.TempDir()
		write(d, "AGENTS.md", "| myhost | 10.0.0.5 |")
		if got := projectAgentsMD(d); !strings.Contains(got, "10.0.0.5") {
			t.Fatalf("host table missing: %q", got)
		}
	})
	t.Run("CLAUDE.md that imports it: not duplicated", func(t *testing.T) {
		d := t.TempDir()
		write(d, "AGENTS.md", "| myhost | 10.0.0.5 |")
		write(d, "CLAUDE.md", "@AGENTS.md")
		if got := projectAgentsMD(d); got != "" {
			t.Fatalf("duplicated: %q", got)
		}
	})
	t.Run("unrelated CLAUDE.md does not hide it", func(t *testing.T) {
		d := t.TempDir()
		write(d, "AGENTS.md", "| myhost | 10.0.0.5 |")
		write(d, "CLAUDE.md", "style rules")
		if projectAgentsMD(d) == "" {
			t.Fatal("AGENTS.md dropped")
		}
	})
	t.Run("missing, empty or no cwd", func(t *testing.T) {
		d := t.TempDir()
		if projectAgentsMD(d) != "" || projectAgentsMD("") != "" {
			t.Fatal("expected nothing")
		}
		write(d, "AGENTS.md", " \n")
		if projectAgentsMD(d) != "" {
			t.Fatal("empty file passed on")
		}
	})
	t.Run("a huge file is cut", func(t *testing.T) {
		d := t.TempDir()
		write(d, "AGENTS.md", strings.Repeat("x", 100000))
		if got := projectAgentsMD(d); len(got) > 41000 || !strings.Contains(got, "truncated") {
			t.Fatalf("len %d", len(got))
		}
	})
}
