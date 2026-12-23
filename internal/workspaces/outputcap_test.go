package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The answer cap is passed to the Claude CLI through its environment.
func TestRunClaudeLimitedPassesOutputCap(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncat >/dev/null\necho \"{\\\"type\\\":\\\"result\\\",\\\"result\\\":\\\"cap=$CLAUDE_CODE_MAX_OUTPUT_TOKENS\\\",\\\"is_error\\\":false}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	out, _, _ := RunClaudeLimited(context.Background(), t.TempDir(), "haiku", "task", true, 10*time.Second, func(Step) {}, 3, ClaudeOpts{MaxOutputTokens: 2400})
	if !strings.Contains(out, "cap=2400") {
		t.Fatalf("the CLI must get the cap: %q", out)
	}
}
