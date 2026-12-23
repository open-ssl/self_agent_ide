package claude

import (
	"os"
	"selfide/internal/rules"
	"strings"
	"testing"
)

func TestPromptOverrideAndDefault(t *testing.T) {
	t.Cleanup(func() { SetPromptSource(nil) })
	if p := Prompt("supervisor", map[string]string{"lead": "LEAD"}); !strings.HasPrefix(p, "LEAD") || !strings.Contains(p, "implementer") || strings.Contains(p, "{") {
		t.Fatalf("default: %q", p)
	}
	SetPromptSource(func() map[string]any { return map[string]any{"helper": "mine {readRule}", "reviewer": "  "} })
	if p := Prompt("helper", nil); !strings.HasPrefix(p, "mine ") || !strings.Contains(p, "Grep first") {
		t.Fatalf("override: %q", p)
	}
	if Prompt("reviewer", nil) == "" {
		t.Fatal("empty override must fall back to the default")
	}
}

func TestLoopLimitInPrompts(t *testing.T) {
	t.Cleanup(func() { SetLoopLimitSource(nil) })
	SetLoopLimitSource(func() map[string]any { return map[string]any{"lead": float64(7), "subagent": float64(5)} })
	if !strings.Contains(LoopRule("lead"), "limit: 7") || !strings.Contains(WithSubagentRule(Prompt("helper", nil)), "limit: 5") {
		t.Fatal("custom limits not applied")
	}
	SetLoopLimitSource(nil)
	if LoopLimit("lead") != 3 || LoopLimit("subagent") != 2 {
		t.Fatalf("defaults: %d %d", LoopLimit("lead"), LoopLimit("subagent"))
	}
}

func TestLoopLimitInArgs(t *testing.T) {
	t.Cleanup(func() { SetLoopLimitSource(nil) })
	SetLoopLimitSource(func() map[string]any { return map[string]any{"lead": float64(4), "subagent": float64(6)} })
	m := Mode{HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku", Supervisor: true, PermissionMode: "auto"}
	args, _, err := BuildArgs(m, ArgsContext{})
	if err != nil {
		t.Fatal(err)
	}
	var sys string
	for i, a := range args {
		switch a {
		case "--append-system-prompt":
			sys = args[i+1]
		}
	}
	if !strings.Contains(sys, "Verification loop limit: 4") {
		t.Fatalf("lead prompt lacks limit: %s", sys)
	}
}

// The general rules come from ~/.self_ide/rules.json, are read on every call and reach both backends.
func TestSystemRulesFromFile(t *testing.T) {
	joined := func() string { return strings.Join(SystemRules(), "\n") }
	if !strings.Contains(joined(), "Access: any read-only retrieval") || !strings.Contains(joined(), "Speed:") {
		t.Fatalf("defaults missing: %s", joined())
	}
	if _, err := rules.List(); err != nil { // writes the file with the defaults
		t.Fatal(err)
	}
	if _, err := os.Stat(rules.Path()); err != nil {
		t.Fatal("rules.json was not created")
	}
	// A hand edit of the file applies at once, without restart.
	edited := `{"access":{"enabled":true,"text":"Access: ask before anything."},"speed":{"enabled":false}}`
	if err := os.WriteFile(rules.Path(), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if j := joined(); !strings.Contains(j, "ask before anything") || strings.Contains(j, "Speed:") || strings.Contains(j, "read-only retrieval") {
		t.Fatalf("edit not applied: %s", j)
	}
	args := strings.Join((&Adapter{}).ArgsPreview(Mode{PermissionMode: "default"}, nil), " ")
	if !strings.Contains(args, "ask before anything") {
		t.Fatalf("not in --append-system-prompt: %s", args)
	}
	// A broken edit keeps the last valid version.
	if err := os.WriteFile(rules.Path(), []byte(`{"access": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(joined(), "ask before anything") {
		t.Fatal("a broken file must not drop the rules")
	}
}
