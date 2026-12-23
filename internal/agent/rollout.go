package agent

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrMergeConflict is returned by RolloutMerge when the merge conflicts.
// The merge is aborted and nothing is rolled out.
var ErrMergeConflict = errors.New("rollout: merge conflict")

// RolloutOpts are the gates and target for RolloutMerge.
type RolloutOpts struct {
	TestsGreen        bool
	AcceptancePassed  bool
	RequireAcceptance bool
	TargetOverride    string
}

func rolloutGit(dir string, args ...string) (string, error) {
	full := append([]string{"-c", "user.name=Self IDE", "-c", "user.email=self-ide@localhost"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, s)
	}
	return s, nil
}

func rolloutRefExists(repo, ref string) bool {
	_, err := rolloutGit(repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil
}

// branchKnown reports whether branch exists locally or as origin/<branch>.
func branchKnown(repo, branch string) bool {
	return rolloutRefExists(repo, "refs/heads/"+branch) || rolloutRefExists(repo, "refs/remotes/origin/"+branch)
}

// PickRolloutBranch returns the lowest of dev/stage (dev below stage), else
// the main branch (origin/HEAD, then main, then master).
func PickRolloutBranch(repo string) (string, error) {
	for _, b := range []string{"dev", "stage"} {
		if branchKnown(repo, b) {
			return b, nil
		}
	}
	if out, err := rolloutGit(repo, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimPrefix(out, "refs/remotes/origin/"); b != "" && b != out {
			return b, nil
		}
	}
	for _, b := range []string{"main", "master"} {
		if branchKnown(repo, b) {
			return b, nil
		}
	}
	return "", errors.New("rollout: no target branch found")
}

// RolloutMerge merges the worktree's branch into the target branch of repo.
// It never pushes.
func RolloutMerge(repo, worktreePath string, o RolloutOpts) error {
	if !o.TestsGreen {
		return errors.New("rollout refused: tests are not green")
	}
	if o.RequireAcceptance && !o.AcceptancePassed {
		return errors.New("rollout refused: acceptance not passed")
	}
	target := strings.TrimSpace(o.TargetOverride)
	if target == "" {
		t, err := PickRolloutBranch(repo)
		if err != nil {
			return err
		}
		target = t
	}
	target = strings.TrimPrefix(target, "origin/")

	src, err := rolloutGit(worktreePath, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	if src == "HEAD" { // detached
		if src, err = rolloutGit(worktreePath, "rev-parse", "HEAD"); err != nil {
			return err
		}
	}
	if src == target {
		return errors.New("rollout: worktree branch is the target branch")
	}
	if dirty, err := rolloutGit(worktreePath, "status", "--porcelain"); err != nil {
		return err
	} else if dirty != "" {
		return errors.New("rollout: worktree has uncommitted changes")
	}
	if dirty, err := rolloutGit(repo, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if dirty != "" {
		return errors.New("rollout: repository has uncommitted changes")
	}

	if rolloutRefExists(repo, "refs/heads/"+target) {
		if _, err := rolloutGit(repo, "checkout", target); err != nil {
			return err
		}
	} else if rolloutRefExists(repo, "refs/remotes/origin/"+target) {
		if _, err := rolloutGit(repo, "checkout", "-b", target, "origin/"+target); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("rollout: target branch %q not found", target)
	}

	if out, err := rolloutGit(repo, "merge", "--no-ff", "-m", "Merge "+src+" into "+target, src); err != nil {
		if _, uerr := rolloutGit(repo, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); uerr == nil {
			_, _ = rolloutGit(repo, "merge", "--abort")
			return ErrMergeConflict
		}
		return fmt.Errorf("rollout merge failed: %s", out)
	}
	return nil
}

// RolloutPush pushes branch to origin. It does nothing unless confirmed.
func RolloutPush(repo, branch string, confirmed bool) error {
	if !confirmed {
		return errors.New("rollout push requires user confirmation")
	}
	if strings.TrimSpace(branch) == "" {
		return errors.New("rollout push: empty branch")
	}
	_, err := rolloutGit(repo, "push", "origin", branch)
	return err
}
