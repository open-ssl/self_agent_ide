package agent

import (
	"path/filepath"
	"testing"
)

func TestIsPlanFilePathToSlash(t *testing.T) {
	ok := filepath.Join("/home/u", ".claude", "plans", "a.md")
	if !isPlanFilePath(ok) {
		t.Errorf("%s should be a plan path", ok)
	}
	if isPlanFilePath("/home/u/.claude/plans/a.txt") {
		t.Error("non-md must not match")
	}
}
