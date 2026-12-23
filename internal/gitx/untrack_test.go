package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitStagedUntrackOfIgnoredFile(t *testing.T) {
	root := t.TempDir()
	sh := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	write := func(n, s string) { _ = os.WriteFile(filepath.Join(root, n), []byte(s), 0o644) }
	sh("init", "-q")
	write("a.txt", "1")
	write("secret.zip", "x")
	sh("add", ".")
	sh("commit", "-qm", "init")
	sh("rm", "-q", "--cached", "secret.zip")
	write(".gitignore", "secret.zip\n")
	write("a.txt", "2")
	write("b.txt", "other staged work")
	sh("add", "b.txt")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@e")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@e")
	if _, err := New().CommitWith(root, "untrack", CommitOptions{Paths: []string{"secret.zip", ".gitignore", "a.txt"}}); err != nil {
		t.Fatal(err)
	}
	tree := sh("ls-tree", "--name-only", "HEAD")
	if strings.Contains(tree, "secret.zip") || !strings.Contains(tree, ".gitignore") || strings.Contains(tree, "b.txt") {
		t.Fatalf("tree: %s", tree)
	}
	if sh("show", "HEAD:a.txt") != "2" {
		t.Fatal("a.txt change not committed")
	}
	if _, err := os.Stat(filepath.Join(root, "secret.zip")); err != nil {
		t.Fatal("the file must stay on disk")
	}
	if st := sh("status", "--porcelain"); !strings.Contains(st, "A  b.txt") || strings.Contains(st, "secret") || strings.Contains(st, "a.txt") {
		t.Fatalf("status after commit: %q", st)
	}
}

func newRepo(t *testing.T) (string, func(args ...string) string, func(n, s string)) {
	t.Helper()
	root := t.TempDir()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@e", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@e"} {
		t.Setenv(k, v)
	}
	sh := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	write := func(n, s string) { _ = os.WriteFile(filepath.Join(root, n), []byte(s), 0o644) }
	sh("init", "-q")
	write("a.txt", "1\n")
	write("secret.zip", "x")
	sh("add", ".")
	sh("commit", "-qm", "init")
	return root, sh, write
}

func TestCommitIgnoredFileGoneFromDisk(t *testing.T) {
	root, sh, write := newRepo(t)
	sh("rm", "-q", "--cached", "secret.zip")
	_ = os.Remove(filepath.Join(root, "secret.zip"))
	write(".gitignore", "secret.zip\n")
	if _, err := New().CommitWith(root, "m", CommitOptions{Paths: []string{"secret.zip", ".gitignore"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sh("ls-tree", "--name-only", "HEAD"), "secret.zip") {
		t.Fatal("secret.zip still committed")
	}
}

func TestPartialCommitWithIgnoredFile(t *testing.T) {
	root, sh, write := newRepo(t)
	sh("rm", "-q", "--cached", "secret.zip")
	write(".gitignore", "secret.zip\n")
	write("a.txt", "1\n2\n3\n")
	_, err := New().CommitWith(root, "m", CommitOptions{
		Paths:   []string{"secret.zip", ".gitignore", "a.txt"},
		Partial: map[string]string{"a.txt": "1\n2\n"}, // the "3" hunk excluded
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := sh("ls-tree", "--name-only", "HEAD")
	if strings.Contains(tree, "secret.zip") || !strings.Contains(tree, ".gitignore") || sh("show", "HEAD:a.txt") != "1\n2\n" {
		t.Fatalf("tree %q a.txt %q", tree, sh("show", "HEAD:a.txt"))
	}
	if _, err := os.Stat(filepath.Join(root, "secret.zip")); err != nil {
		t.Fatal("must stay on disk")
	}
}

func TestStageIgnoredPath(t *testing.T) {
	root, sh, write := newRepo(t)
	write(".gitignore", "secret.zip\n")
	if err := New().Stage(root, []string{"secret.zip", ".gitignore"}); err != nil {
		t.Fatal(err)
	}
	if st := sh("status", "--porcelain"); !strings.Contains(st, "D  secret.zip") || !strings.Contains(st, "A  .gitignore") {
		t.Fatalf("%q", st)
	}
}
