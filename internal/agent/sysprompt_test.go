package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/toolout"
	"selfide/internal/workspaces"
)

func TestSystemBlocksByMode(t *testing.T) {
	safe := claude.Mode{SafeGuard: true, AllowedTools: []string{"Read", "Grep", "Glob", "LS", "Bash"}, DisallowedTools: []string{"Edit", "Write"}}
	s := SystemBlocks(safe, "посмотри логи", false)
	if !strings.Contains(s, promptExplore) || !strings.Contains(s, promptBashReadOnly) || !strings.Contains(s, promptSafe) {
		t.Fatalf("safe: %s", s)
	}
	// Safe mode cannot write files: it must not be told to write scripts to a file.
	if strings.Contains(s, promptBash) || strings.Contains(s, "write the script to a file") {
		t.Fatalf("safe got the editing Bash rule: %s", s)
	}
	if strings.Contains(s, promptEdit) || strings.Contains(s, promptDB) || strings.Contains(s, promptProcessed) {
		t.Fatalf("safe must not get editing/db/processed blocks: %s", s)
	}
	if !strings.Contains(promptExplore, "Never use Bash (cat, sed") {
		t.Fatal("the exploration block forbids Bash for reading code")
	}

	code := claude.Mode{} // CLI default tools, may edit
	if s := SystemBlocks(code, "fix the bug", true); !strings.Contains(s, promptEdit) || !strings.Contains(s, promptBash) || !strings.Contains(s, promptProcessed) || strings.Contains(s, promptSafe) {
		t.Fatalf("code: %s", s)
	}

	qa := claude.Mode{AllowedTools: []string{"Read", "Grep"}, DisallowedTools: []string{"Edit", "Write", "Bash"}}
	if s := SystemBlocks(qa, "what does x do", false); strings.Contains(s, promptBash) || strings.Contains(s, promptEdit) || !strings.Contains(s, promptExplore) {
		t.Fatalf("qa: %s", s)
	}

	chat := claude.Mode{Tools: []string{"WebSearch"}, DisallowedTools: []string{"Edit"}}
	if s := SystemBlocks(chat, "hello", false); s != promptCore {
		t.Fatalf("no tools to explain: %q", s)
	}

	if s := SystemBlocks(safe, "сделай анализ на основе данных с бд прода", false); !strings.Contains(s, promptDB) {
		t.Fatal("db topic block")
	}
	if s := SystemBlocks(safe, "SELECT strategy from trades", false); !strings.Contains(s, promptDB) || !strings.Contains(s, promptDBReadOnly) {
		t.Fatal("sql topic block, read-only in Safe")
	}
	if s := SystemBlocks(code, "add a postgres migration", false); !strings.Contains(s, promptDB) || strings.Contains(s, promptDBReadOnly) {
		t.Fatal("code mode: db block without the read-only rule")
	}
}

// Safe mode: no on-demand catalog or auto-routed integrations unless the mode enables them.
func TestSafeModeNoOnDemand(t *testing.T) {
	ws := workspaces.Workspace{Integrations: []workspaces.Integration{
		{ID: "db", Policy: "onDemand", Server: map[string]any{"command": "x"}, Summary: "prod db"},
		{ID: "logs", Policy: "always", Server: map[string]any{"command": "y"}},
	}}
	ints, catalog := turnIntegrations(ws, claude.Mode{SafeGuard: true}, nil, nil, nil, "check prod db")
	if len(catalog) != 0 || len(ints) != 1 || ints[0] != "logs" {
		t.Fatalf("safe: %v %v", ints, catalog)
	}
	yes := true
	if _, catalog := turnIntegrations(ws, claude.Mode{SafeGuard: true, OnDemand: &yes}, nil, nil, nil, "x"); len(catalog) != 1 {
		t.Fatal("explicit on-demand in Safe is honoured")
	}
	if _, catalog := turnIntegrations(ws, claude.Mode{}, nil, nil, nil, "x"); len(catalog) != 1 {
		t.Fatal("other modes keep the catalog")
	}
}

// Local rungs that fail or time out end in deterministic clipping, never in a cloud call.
func TestProcessTranscriptLocalOnlyFallback(t *testing.T) {
	big := strings.Repeat("step done with a warning about something\n", 50) + strings.Repeat("x", 9000)
	data := []byte(strings.Join(toolTurn("go", "b1", "Bash", big), "\n"))
	down := toolout.Stage{Level: "ollama", Ask: func(context.Context, string) (string, error) { return "", errors.New("down") }}
	_, res := ProcessTranscript(context.Background(), data, []toolout.Stage{down})
	if len(res) != 1 || res[0].Level != toolout.LevelDeterministic {
		t.Fatalf("%+v", res)
	}
}
