package claude

import (
	"path/filepath"
	"testing"
)

// repoRoot: the repository root (e2e tests run against this checkout).
func repoRoot(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return p
}
