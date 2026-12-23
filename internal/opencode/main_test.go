package opencode

import (
	"os"
	"testing"
)

// Tests must not read the developer's ~/.self_ide (rules.json, permissions.json, agents).
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "selfide-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
