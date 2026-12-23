package agent

import (
	"os"
	"strings"
	"testing"
)

func TestBackendSwitchBriefCarriesUnacceptedPlan(t *testing.T) {
	plan := "# Plan\n\n## Steps\n\n1. Read the Excel files\n2. " + strings.Repeat("x", 3000) + "\n12. Update AGENTS.md"
	c := &Chat{Items: []*Item{
		{Kind: "user", Text: "make a plan"},
		{Kind: "tool", Name: "ExitPlanMode", Input: map[string]any{"plan": plan}},
		{Kind: "assistant", Text: "Plan ready."},
		{Kind: "user", Text: "switched to code, start"},
	}}
	b := backendSwitchBrief(c, t.TempDir(), "Code")
	for _, want := range []string{"1. Read the Excel files", "12. Update AGENTS.md", `"Code" mode`, "Plan ready.", "make a plan"} {
		if !strings.Contains(b, want) {
			t.Fatalf("brief lacks %q:\n%s", want, b)
		}
	}
}

func TestBackendSwitchBriefPassesPlanFileByPath(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/.claude/plans/p.md"
	if err := os.MkdirAll(dir+"/.claude/plans", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# Plan\n1. STEP BODY"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Chat{Items: []*Item{
		{Kind: "user", Text: "plan it"},
		{Kind: "tool", Name: "Write", Input: map[string]any{"file_path": path, "content": "x"}},
		{Kind: "user", Text: "start"},
	}}
	b := backendSwitchBrief(c, dir, "Code")
	if !strings.Contains(b, path) || strings.Contains(b, "STEP BODY") {
		t.Fatalf("want the path, not the body:\n%s", b)
	}
}

func TestBackendSwitchBriefNamesActivePlan(t *testing.T) {
	c := &Chat{Plan: &ChatPlan{Title: "Holland", Path: "/p/x.md", Status: "active"}, Items: []*Item{
		{Kind: "user", Text: "go"},
		{Kind: "tool", Name: "ExitPlanMode", Input: map[string]any{"plan": "SHOULD NOT BE INLINED"}},
		{Kind: "user", Text: "next"},
	}}
	b := backendSwitchBrief(c, t.TempDir(), "")
	if !strings.Contains(b, "/p/x.md") || strings.Contains(b, "SHOULD NOT BE INLINED") {
		t.Fatalf("unexpected brief:\n%s", b)
	}
}

func TestBackendSwitchBriefEmptyWithoutHistory(t *testing.T) {
	if b := backendSwitchBrief(&Chat{Items: []*Item{{Kind: "user", Text: "first"}}}, "", ""); b != "" {
		t.Fatalf("want empty, got %q", b)
	}
}
