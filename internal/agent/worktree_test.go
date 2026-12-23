package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeSingleEditTaskGitOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	git := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"config", "commit.gpgsign", "false"}} {
		if _, err := gitIn(git, nil, a...); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(git, "a.txt"), []byte("1\n"), 0o644)
	gitIn(git, nil, "add", "-A")
	if _, err := gitIn(git, nil, "commit", "-q", "-m", "init"); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()

	if !isGitRepo(git) || isGitRepo(plain) {
		t.Fatal("isGitRepo misdetects")
	}
	if !wantTaskWorktree(isGitRepo(git), false, false) {
		t.Fatal("single edit task in git must get a worktree")
	}
	if wantTaskWorktree(isGitRepo(plain), false, false) {
		t.Fatal("non-git project must not get a worktree")
	}
	if wantTaskWorktree(isGitRepo(git), false, true) {
		t.Fatal("scout must not get a worktree")
	}
	if wantTaskWorktree(isGitRepo(git), true, false) {
		t.Fatal("read-only task must not get a worktree")
	}
	w, err := newTaskWorktree(git, "c", "solo")
	if err != nil {
		t.Fatal(err)
	}
	w.remove()
	if _, err := newTaskWorktree(plain, "c", "solo"); err == nil {
		t.Fatal("non-git must not create a worktree")
	}
}

func TestTaskWorktreeMerge(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"config", "commit.gpgsign", "false"}} {
		if _, err := gitIn(root, nil, a...); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("1\n2\n3\n"), 0o644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("x\n"), 0o644)
	gitIn(root, nil, "add", "-A")
	if _, err := gitIn(root, nil, "commit", "-q", "-m", "init"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("x\nuser\n"), 0o644) // uncommitted work

	w1, err := newTaskWorktree(root, "c", "t1")
	if err != nil {
		t.Fatal(err)
	}
	defer w1.remove()
	w2, err := newTaskWorktree(root, "c", "t2")
	if err != nil {
		t.Fatal(err)
	}
	defer w2.remove()
	if b, _ := os.ReadFile(filepath.Join(w1.path, "b.txt")); string(b) != "x\nuser\n" {
		t.Fatalf("worktree not seeded with the user's edit: %q", b)
	}
	os.WriteFile(filepath.Join(w1.path, "a.txt"), []byte("1\nA\n3\n"), 0o644)
	os.WriteFile(filepath.Join(w2.path, "new.txt"), []byte("n\n"), 0o644)
	if err := w1.merge(); err != nil {
		t.Fatal(err)
	}
	if err := w2.merge(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "1\nA\n3\n" {
		t.Fatalf("a.txt: %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); err != nil {
		t.Fatal("new.txt not merged")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "x\nuser\n" {
		t.Fatalf("user's edit lost: %q", b)
	}
	// a conflicting task is refused and leaves the project untouched
	w3, _ := newTaskWorktree(root, "c", "t3")
	defer w3.remove()
	os.WriteFile(filepath.Join(w3.path, "a.txt"), []byte("1\nB\n3\n"), 0o644)
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("1\nC\n3\n"), 0o644)
	if err := w3.merge(); err == nil {
		t.Fatal("conflict must fail")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "1\nC\n3\n" {
		t.Fatalf("project changed by a failed merge: %q", b)
	}
}
