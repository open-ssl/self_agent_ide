package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rtGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := rolloutGit(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func rtWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rtRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	rtGit(t, repo, "init", "-q", "-b", "main")
	rtWrite(t, repo, "a.txt", "base\n")
	rtGit(t, repo, "add", ".")
	rtGit(t, repo, "commit", "-q", "-m", "init")
	return repo
}

func rtWorktree(t *testing.T, repo, file, content string) string {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "wt")
	rtGit(t, repo, "worktree", "add", "-q", "-b", "feat", wt)
	rtWrite(t, wt, file, content)
	rtGit(t, wt, "add", ".")
	rtGit(t, wt, "commit", "-q", "-m", "feat")
	return wt
}

func TestRolloutPickBranch(t *testing.T) {
	repo := rtRepo(t)
	if b, err := PickRolloutBranch(repo); err != nil || b != "main" {
		t.Fatalf("none: %q %v", b, err)
	}
	rtGit(t, repo, "branch", "stage")
	if b, _ := PickRolloutBranch(repo); b != "stage" {
		t.Fatalf("stage only: %q", b)
	}
	rtGit(t, repo, "branch", "dev")
	if b, _ := PickRolloutBranch(repo); b != "dev" {
		t.Fatalf("both: %q", b)
	}
	rtGit(t, repo, "branch", "-D", "stage")
	if b, _ := PickRolloutBranch(repo); b != "dev" {
		t.Fatalf("dev only: %q", b)
	}
}

func TestRolloutMergeRefusals(t *testing.T) {
	repo := rtRepo(t)
	wt := rtWorktree(t, repo, "b.txt", "x\n")
	if err := RolloutMerge(repo, wt, RolloutOpts{TestsGreen: false}); err == nil {
		t.Fatal("expected refusal on red tests")
	}
	if err := RolloutMerge(repo, wt, RolloutOpts{TestsGreen: true, RequireAcceptance: true}); err == nil {
		t.Fatal("expected refusal without acceptance")
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); err == nil {
		t.Fatal("nothing must be merged on refusal")
	}
}

func TestRolloutMergeOK(t *testing.T) {
	repo := rtRepo(t)
	rtGit(t, repo, "branch", "dev")
	wt := rtWorktree(t, repo, "b.txt", "x\n")
	err := RolloutMerge(repo, wt, RolloutOpts{TestsGreen: true, AcceptancePassed: true, RequireAcceptance: true})
	if err != nil {
		t.Fatal(err)
	}
	if rtGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD") != "dev" {
		t.Fatal("expected dev checked out")
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); err != nil {
		t.Fatal("merge result missing")
	}
}

func TestRolloutMergeConflict(t *testing.T) {
	repo := rtRepo(t)
	rtGit(t, repo, "checkout", "-q", "-b", "dev")
	rtWrite(t, repo, "a.txt", "dev\n")
	rtGit(t, repo, "commit", "-q", "-am", "dev change")
	rtGit(t, repo, "checkout", "-q", "main")
	wt := rtWorktree(t, repo, "a.txt", "feat\n")
	before := rtGit(t, repo, "rev-parse", "dev")
	err := RolloutMerge(repo, wt, RolloutOpts{TestsGreen: true, TargetOverride: "dev"})
	if !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("want ErrMergeConflict, got %v", err)
	}
	if rtGit(t, repo, "rev-parse", "dev") != before {
		t.Fatal("dev must be unchanged")
	}
	if rtGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("repo must be clean after abort")
	}
}

func TestRolloutPushNeedsConfirmation(t *testing.T) {
	repo := rtRepo(t)
	remote := t.TempDir()
	rtGit(t, remote, "init", "-q", "--bare")
	rtGit(t, repo, "remote", "add", "origin", remote)
	if err := RolloutPush(repo, "main", false); err == nil {
		t.Fatal("expected error without confirmation")
	}
	if out := rtGit(t, remote, "branch", "--list"); strings.TrimSpace(out) != "" {
		t.Fatalf("push happened: %q", out)
	}
	if err := RolloutPush(repo, "main", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rtGit(t, remote, "branch", "--list"), "main") {
		t.Fatal("confirmed push did not happen")
	}
}
