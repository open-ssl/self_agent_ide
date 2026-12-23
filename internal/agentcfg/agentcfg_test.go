package agentcfg

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestFilesDefaultsAndScopes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	list, err := List()
	if err != nil || len(list) != len(Roles)+len(Leads)+len(Checks) {
		t.Fatalf("list: %v %d", err, len(list))
	}
	for _, r := range slices.Concat(Leads, Roles, Checks) {
		if _, err := os.Stat(Path(r)); err != nil {
			t.Fatalf("no file for %s: %v", r, err)
		}
	}
	a, _ := Get("reviewer")
	if !a.Allowed("code", "") || !a.Allowed("plan", "review") {
		t.Fatal("defaults must allow every mode and command")
	}
	a.Modes, a.Commands, a.Prompt = []string{"analysis"}, []string{}, ""
	if err := Save(a); err != nil {
		t.Fatal(err)
	}
	b, _ := Get("reviewer")
	if b.Allowed("code", "") || !b.Allowed("analysis", "") || b.Allowed("analysis", "x") {
		t.Fatalf("scopes not applied: %+v", b)
	}
	if b.Prompt != ReviewerPrompt {
		t.Fatal("an empty prompt must fall back to the default")
	}
	b.Enabled = false
	_ = Save(b)
	if c, _ := Get("reviewer"); c.Allowed("analysis", "") {
		t.Fatal("a disabled agent must not run")
	}
	_ = os.WriteFile(Path("scout"), []byte("{broken"), 0o644)
	if s, err := Get("scout"); err == nil || !s.Enabled || s.Prompt != ScoutPrompt {
		t.Fatal("a broken file must report and fall back to the defaults")
	}
}

func TestPromptsCiteNoLines(t *testing.T) {
	for _, p := range []string{ScoutPrompt, ReviewerPrompt, ExecutorPrompt, UtilityPrompt} {
		if strings.Contains(p, "file:line") || strings.Contains(p, "path:line") {
			t.Fatalf("prompt asks for line citations: %s", p)
		}
	}
}

func TestSchemaFieldsAndCustomLead(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if Default("scout").Model == "" || Default("scout").TimeoutSec == 0 || Default("scout").Modes[0] != "deep" {
		t.Fatal("the scout must default to a fast model, a hard limit and deep mode only")
	}
	if err := Save(Agent{ID: "x", ReasoningEffort: "max"}); err == nil {
		t.Fatal("unknown effort must be rejected")
	}
	if err := Save(Agent{ID: "x", Subagents: []string{"wizard"}}); err == nil {
		t.Fatal("unknown sub-agent must be rejected")
	}
	_ = Save(Agent{ID: "docs", Kind: KindLead, Enabled: true, Prompt: "write docs", Modes: []string{"docs"}, Commands: []string{"*"}})
	if a, ok := LeadFor("docs", ""); !ok || a.ID != "docs" {
		t.Fatal("a custom lead agent file must route its mode")
	}
	_ = Save(Agent{ID: "release", Kind: KindLead, Enabled: true, Modes: []string{}, Commands: []string{"ship"}})
	if a, _ := LeadFor("code", "ship"); a.ID != "release" {
		t.Fatal("a lead naming the command wins")
	}
	if e, th := CLIEffort("none"); e != "low" || th {
		t.Fatal("none = lowest effort, thinking off")
	}
}

func TestFactoryPromptIsTurnkey(t *testing.T) {
	for _, want := range []string{"Work autonomously to the end", "audit it critically", "turnkey"} {
		if !strings.Contains(FactoryPrompt, want) {
			t.Errorf("FactoryPrompt lacks %q", want)
		}
	}
}
