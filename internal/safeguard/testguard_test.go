package safeguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsTestPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a/b_test.go": true, "x/a.test.ts": true, "x/a.test.tsx": true, "x/a.spec.js": true,
		"tests/a.py": true, "src/__tests__/a.js": true, "a/b.go": false, "src/app.ts": false,
	} {
		if IsTestPath(p) != want {
			t.Errorf("IsTestPath(%q) != %v", p, want)
		}
	}
}

func TestTestGuard(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "a_test.go")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "a.go")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SELF_IDE_TEST_CHANGE_ALLOW", "")

	if b, msg := TestGuardBlocks("Edit", existing); !b || !strings.Contains(msg, "TEST-CHANGE: "+existing+" | <reason>") {
		t.Errorf("existing test must be blocked, got %v %q", b, msg)
	}
	if b, _ := TestGuardBlocks("Write", filepath.Join(dir, "new_test.go")); b {
		t.Error("new test file must be allowed")
	}
	if b, _ := TestGuardBlocks("Edit", other); b {
		t.Error("non-test file must not be affected")
	}
	t.Setenv("SELF_IDE_TEST_CHANGE_ALLOW", `["`+existing+`"]`)
	if b, _ := TestGuardBlocks("MultiEdit", existing); b {
		t.Error("allowed path must pass")
	}
	t.Setenv("SELF_IDE_TEST_CHANGE_ALLOW", `{broken`)
	if b, _ := TestGuardBlocks("Edit", existing); b {
		t.Error("broken env: in doubt, allow")
	}
}
