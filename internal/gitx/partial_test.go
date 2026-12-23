package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPartialCommit(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		out, err := Run(dir, time.Minute, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	run("init", "-q")
	run("config", "user.email", "t@t")
	run("config", "user.name", "t")
	write := func(name, s string) { _ = os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644) }
	write("a.txt", "1\n2\n3\n")
	write("other.txt", "o\n")
	run("add", "-A")
	run("commit", "-qm", "init")

	write("a.txt", "1 changed\n2\n3 changed\n") // two hunks
	write("other.txt", "o staged\n")
	run("add", "other.txt") // unrelated staged change must survive

	s := New()
	_, err := s.CommitWith(dir, "partial", CommitOptions{Paths: []string{"a.txt"}, Partial: map[string]string{"a.txt": "1 changed\n2\n3\n"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := run("show", "HEAD:a.txt"); got != "1 changed\n2\n3\n" {
		t.Fatalf("committed a.txt = %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "1 changed\n2\n3 changed\n" {
		t.Fatalf("working a.txt changed: %q", b)
	}
	if st := run("diff", "--cached", "--name-only"); strings.TrimSpace(st) != "other.txt" {
		t.Fatalf("staged after commit = %q", st)
	}
	if names := run("show", "--name-only", "--format=", "HEAD"); strings.TrimSpace(names) != "a.txt" {
		t.Fatalf("commit files = %q", names)
	}
}
