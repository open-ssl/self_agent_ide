package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// A project the agent just created (not committed yet) must be visible to the scouts: otherwise a
// follow-up request about it scans the old, unrelated code.
func TestReconSeesUntrackedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.email=a@b", "-c", "user.name=x", "commit", "-q", "--allow-empty", "-m", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "newapp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "newapp", "server.py"), []byte("MONTHPICKER = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(trackedFiles(dir), "newapp/server.py") {
		t.Fatalf("untracked file not listed: %v", trackedFiles(dir))
	}
	if got := termFiles(dir, "monthpicker"); !slices.Contains(got, "newapp/server.py") {
		t.Fatalf("untracked file not searched: %v", got)
	}
}
