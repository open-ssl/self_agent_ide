package gui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCopyUIStateOnlyTakesOwnNonCacheDirs checks that copyUIState copies the app's webview state
// (layout, open tabs) and nothing else: not another app's dir, not cache dirs.
func TestCopyUIStateOnlyTakesOwnNonCacheDirs(t *testing.T) {
	realHome := t.TempDir()
	tmpHome := t.TempDir()
	write := func(rel string) {
		t.Helper()
		p := filepath.Join(realHome, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("Library/WebKit/Self IDE/a.txt")
	write("Library/WebKit/Other/b.txt")
	write("Library/WebKit/Self IDE/Cache/c.txt")

	copied := copyUIState(realHome, tmpHome)
	if len(copied) != 1 || copied[0] != "Library/WebKit/Self IDE" {
		t.Fatalf("copied = %v, want exactly [Library/WebKit/Self IDE]", copied)
	}
	if _, err := os.Stat(filepath.Join(tmpHome, "Library/WebKit/Self IDE/a.txt")); err != nil {
		t.Fatalf("a.txt not copied: %v", err)
	}
	for _, rel := range []string{"Library/WebKit/Self IDE/Cache/c.txt", "Library/WebKit/Other/b.txt"} {
		if _, err := os.Stat(filepath.Join(tmpHome, filepath.FromSlash(rel))); err == nil {
			t.Errorf("%s must not be copied", rel)
		}
	}
}
