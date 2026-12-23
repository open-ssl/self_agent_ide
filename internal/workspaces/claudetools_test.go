package workspaces

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestClaudeArgs(t *testing.T) {
	ro := strings.Join(claudeArgs("haiku", true), " ")
	if !strings.Contains(ro, "--model haiku") || !strings.Contains(ro, "--permission-mode default") || strings.Contains(ro, "Edit") {
		t.Fatalf("ask args: %s", ro)
	}
	rw := strings.Join(claudeArgs("sonnet", false), " ")
	if !strings.Contains(rw, "--model sonnet") || !strings.Contains(rw, "--permission-mode acceptEdits") || !strings.Contains(rw, "Edit") || !strings.Contains(rw, "Bash(go test:*)") || strings.Contains(rw, "Bash,") && strings.Contains(strings.SplitN(rw, "--allowedTools", 2)[1], "Bash,") {
		t.Fatalf("run args: %s", rw)
	}
}

func TestRunClaudeRejects(t *testing.T) {
	if _, isErr := runClaude(t.TempDir(), "haiku", " ", true, time.Second); !isErr {
		t.Fatal("empty task accepted")
	}
	if out, isErr := runClaude(t.TempDir(), "opencode:opencode/x", "hi", true, time.Second); !isErr || !strings.Contains(out, "Claude model") {
		t.Fatalf("opencode id passed to claude: %q", out)
	}
}

func TestClaudeToolsRegistration(t *testing.T) {
	cfg, allowed := MCPConfig(Workspace{}, nil, nil, "/bin/ide", SelfOptions{ClaudeRoot: "/p", ClaudeAskModel: "haiku", ClaudeRunModel: "sonnet"})
	if !strings.Contains(cfg, `"SELF_IDE_CLAUDE_ROOT":"/p"`) || !slices.Contains(allowed, ClaudeAskTool) || !slices.Contains(allowed, ClaudeRunTool) {
		t.Fatalf("cfg %s allowed %v", cfg, allowed)
	}
	if cfg, _ := MCPConfig(Workspace{}, nil, nil, "/bin/ide", SelfOptions{}); strings.Contains(cfg, "CLAUDE") {
		t.Fatalf("claude tools without options: %s", cfg)
	}
	if len(claudeToolDefs("", "haiku", "sonnet")) != 0 || len(claudeToolDefs("/p", "haiku", "")) != 1 {
		t.Fatal("tool defs")
	}
}
