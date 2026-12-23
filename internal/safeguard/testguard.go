package safeguard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// IsTestPath: *_test.go, *.test.ts(x), *.spec.*, or a file under a tests/ or __tests__/ directory.
func IsTestPath(path string) bool {
	if path == "" {
		return false
	}
	p := filepath.ToSlash(path)
	base := p[strings.LastIndex(p, "/")+1:]
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, ".test.ts") || strings.HasSuffix(base, ".test.tsx") {
		return true
	}
	if strings.Contains(base, ".spec.") {
		return true
	}
	dir := p[:len(p)-len(base)]
	for _, part := range strings.Split(dir, "/") {
		if part == "tests" || part == "__tests__" {
			return true
		}
	}
	return false
}

// testChangeAllowed: path is listed in SELF_IDE_TEST_CHANGE_ALLOW (JSON list). A broken value
// allows nothing extra (it is ignored), but the hook itself never fails because of it.
func testChangeAllowed(path string) bool {
	v := os.Getenv("SELF_IDE_TEST_CHANGE_ALLOW")
	if v == "" {
		return false
	}
	var list []string
	if json.Unmarshal([]byte(v), &list) != nil {
		return true // cannot parse: in doubt, allow
	}
	clean := filepath.Clean(path)
	for _, a := range list {
		if a != "" && filepath.Clean(a) == clean {
			return true
		}
	}
	return false
}

// TestGuardBlocks: whether Edit/Write/MultiEdit of path must be blocked (an existing test file
// without an allowed reason). Creating a new test file is allowed.
func TestGuardBlocks(tool, path string) (bool, string) {
	if tool != "Edit" && tool != "Write" && tool != "MultiEdit" {
		return false, ""
	}
	if !IsTestPath(path) {
		return false, ""
	}
	if _, err := os.Stat(path); err != nil {
		return false, "" // new file, or unknown: allow
	}
	if testChangeAllowed(path) {
		return false, ""
	}
	return true, "Existing test " + path + " must not be changed unless the logic under test changed. " +
		"If it really must change, state the reason on its own line: `TEST-CHANGE: " + path + " | <reason>` " +
		"and ask the user to allow it (SELF_IDE_TEST_CHANGE_ALLOW)."
}

// RunTestGuardHook is a PreToolUse hook: blocks changes of existing tests. Exit 2 blocks.
// It never fails on unreadable input (in doubt, allow).
func RunTestGuardHook() int {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 0
	}
	var p struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(in, &p) != nil {
		return 0
	}
	if blocked, msg := TestGuardBlocks(p.ToolName, p.ToolInput.FilePath); blocked {
		fmt.Fprint(os.Stderr, msg)
		return 2
	}
	return 0
}
