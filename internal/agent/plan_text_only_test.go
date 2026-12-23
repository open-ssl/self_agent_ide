package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func planTextOnlyChat(extra ...*Item) *Chat {
	long := "# Plan\n\n" + strings.Repeat("1. A very detailed step of the plan\n", 40)
	items := []*Item{
		{Kind: "user", ID: "u1", Text: "make a plan", ModeID: "plan"},
		{Kind: "assistant", ID: "a1", Text: long},
	}
	return &Chat{ID: "plan-text-only", Items: append(items, extra...)}
}

func TestPlanTextOnlyNoSource(t *testing.T) {
	body, origin, err := findPlanSource(planTextOnlyChat(), t.TempDir(), "")
	if err == nil || body != "" || origin != "" {
		t.Fatalf("text-only chat must give no plan source, got body=%q origin=%q err=%v", body, origin, err)
	}
}

func TestPlanTextOnlyExitPlanMode(t *testing.T) {
	c := planTextOnlyChat(&Item{Kind: "tool", ID: "t1", Name: "ExitPlanMode", Input: map[string]any{"plan": "# Plan\n1. Do it"}})
	body, origin, err := findPlanSource(c, t.TempDir(), "")
	if err != nil || body != "# Plan\n1. Do it" || origin != "plan approved in this chat" {
		t.Fatalf("ExitPlanMode must give the plan, got body=%q origin=%q err=%v", body, origin, err)
	}
}

func TestPlanTextOnlyWritePlanFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".claude", "plans")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "x.md")
	if err := os.WriteFile(p, []byte("# Plan\n1. Do it\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := planTextOnlyChat(&Item{Kind: "tool", ID: "t2", Name: "Write", Input: map[string]any{"file_path": p, "content": "# Plan\n1. Do it\n"}})
	body, origin, err := findPlanSource(c, t.TempDir(), "")
	if err != nil || body != "# Plan\n1. Do it\n" || origin != p {
		t.Fatalf("Write of a plan file must give the plan, got body=%q origin=%q err=%v", body, origin, err)
	}
}
