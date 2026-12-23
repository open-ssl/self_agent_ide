package agent

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"selfide/internal/store"
)

// taskWorktree: a separate git worktree for one parallel edit task. The task works in its own
// directory (detached at HEAD, seeded with the tracked uncommitted changes of the project), so
// parallel executors never write over each other; its result comes back to the project as a patch.
type taskWorktree struct {
	root, path, seed string
}

// worktreeMerge serialises the patches applied to one project tree.
var worktreeMerge sync.Mutex

func gitIn(dir string, stdin []byte, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Self IDE", "-c", "user.email=self-ide@localhost", "-c", "core.hooksPath=/dev/null"}, args...)...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return out.String(), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
		}
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), fmt.Errorf("git %s: timed out", strings.Join(args, " "))
	}
	return out.String(), nil
}

// newTaskWorktree: nil + error when root is not a git repository or git refuses (the caller then
// runs the task in the project tree as before).
func newTaskWorktree(root, chatID, taskID string) (*taskWorktree, error) {
	if _, err := gitIn(root, nil, "rev-parse", "--verify", "HEAD"); err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(root + "\x00" + chatID))
	dir := filepath.Join(store.AppDir(), "worktrees", hex.EncodeToString(sum[:4]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, safeName(taskID)+"-"+fmt.Sprint(time.Now().UnixNano()%1e6))
	if _, err := gitIn(root, nil, "worktree", "add", "--detach", path, "HEAD"); err != nil {
		return nil, err
	}
	w := &taskWorktree{root: root, path: path}
	// The task starts from what the project looks like now (tracked uncommitted work included).
	if patch, err := gitIn(root, nil, "diff", "HEAD", "--binary"); err == nil && strings.TrimSpace(patch) != "" {
		if _, err := gitIn(path, []byte(patch), "apply", "--binary", "-"); err != nil {
			w.remove()
			return nil, err
		}
	}
	_, _ = gitIn(path, nil, "add", "-A")
	_, _ = gitIn(path, nil, "commit", "--allow-empty", "-q", "-m", "seed")
	seed, err := gitIn(path, nil, "rev-parse", "HEAD")
	if err != nil {
		w.remove()
		return nil, err
	}
	w.seed = strings.TrimSpace(seed)
	return w, nil
}

// merge applies what the task changed to the project tree; an error (a conflict with another task
// or with the user's edits) leaves the project untouched.
func (w *taskWorktree) merge() error {
	_, _ = gitIn(w.path, nil, "add", "-A")
	patch, err := gitIn(w.path, nil, "diff", "--cached", "--binary", w.seed)
	if err != nil || strings.TrimSpace(patch) == "" {
		return err
	}
	worktreeMerge.Lock()
	defer worktreeMerge.Unlock()
	if _, err := gitIn(w.root, []byte(patch), "apply", "--binary", "-"); err != nil {
		return fmt.Errorf("the task's changes do not apply to the project (another task or an edit changed the same lines): %v", err)
	}
	return nil
}

func (w *taskWorktree) remove() {
	_, _ = gitIn(w.root, nil, "worktree", "remove", "--force", w.path)
	_ = os.RemoveAll(w.path)
	_, _ = gitIn(w.root, nil, "worktree", "prune")
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// wantTaskWorktree: every editing (non-read-only, non-scout) task of a git project gets its own
// worktree, even when it is the only task; a non-git project never does.
func wantTaskWorktree(worktrees, ro, scout bool) bool {
	return worktrees && !ro && !scout
}

func isGitRepo(root string) bool {
	_, err := gitIn(root, nil, "rev-parse", "--verify", "HEAD")
	return err == nil
}
