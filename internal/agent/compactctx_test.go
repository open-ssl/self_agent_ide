package agent

import (
	"strings"
	"testing"

	"selfide/internal/claude"
)

func sumCats(m map[string]float64) (s float64) {
	for _, v := range m {
		s += v
	}
	return
}

// A resumed turn re-reads the CLI history from the cache: it must not be charged to the short
// continuation message, and the measured split must survive.
func TestCtxResumeKeepsSplitAndBaseline(t *testing.T) {
	c := &Chat{ID: "c"}
	tr := newCtxTracker(c, "explore", "explore", nil, false)
	tr.usage(claude.Event{MsgID: "m1", CacheWrite: 20000})
	tr.toolUse(claude.Event{ID: "b1", Name: "Bash"})
	tr.toolResult(claude.Event{ToolUseID: "b1", Content: strings.Repeat("x", 35000)})
	tr.usage(claude.Event{MsgID: "m2", CacheRead: 20000, CacheWrite: 10000})
	tr.finish()
	c.Context = &ContextUsage{UsedTokens: 30000, Breakdown: tr.b}
	sys, tools := tr.b.Categories[CatSystem], tr.b.Categories[CatToolResults]
	if sys == 0 || tools == 0 {
		t.Fatalf("setup %v", tr.b.Categories)
	}

	// After a crash the CLI history is larger than what was measured (130k vs 30k).
	tr2 := newCtxTracker(c, "continue", "continue", nil, true)
	tr2.usage(claude.Event{MsgID: "r1", CacheRead: 130000, InputTokens: 50})
	tr2.finish()
	b := tr2.b
	if g := b.Turns[len(b.Turns)-1].Growth[CatUser]; g > 5000 {
		t.Fatalf("history charged to the continuation message: %v", g)
	}
	if b.Categories[CatUntracked] < 90000 {
		t.Fatalf("history should go to before-tracking: %v", b.Categories)
	}
	if b.Categories[CatSystem] != sys || b.Categories[CatToolResults] != tools {
		t.Fatalf("system/tool results changed: %v", b.Categories)
	}
	if d := sumCats(b.Categories) - 130050; d > 3 || d < -3 {
		t.Fatalf("sum %v", b.Categories)
	}

	// A restarted process that measures less keeps system prompt and tool results (untracked shrinks first).
	tr3 := newCtxTracker(c, "next", "next", nil, true)
	tr3.usage(claude.Event{MsgID: "r2", CacheRead: 60000})
	if tr3.b.Categories[CatSystem] == 0 || tr3.b.Categories[CatToolResults] == 0 {
		t.Fatalf("zeroed after restart: %v", tr3.b.Categories)
	}
}

func TestCtxResumeLostMeasurement(t *testing.T) {
	c := &Chat{ID: "c", Context: &ContextUsage{Breakdown: &ContextBreakdown{}}}
	tr := newCtxTracker(c, "go on", "go on", nil, true)
	tr.usage(claude.Event{MsgID: "r1", CacheRead: 80000})
	if g := tr.turn.Growth[CatUser]; g > 5000 {
		t.Fatalf("user growth %v", g)
	}
	if tr.b.Categories[CatUntracked] < 70000 {
		t.Fatalf("%v", tr.b.Categories)
	}
}

func TestTranscriptTrimsOldToolResults(t *testing.T) {
	big := "HEAD" + strings.Repeat("y", 5000) + "TAIL"
	res := func(s string) *string { return &s }
	items := []*Item{
		{Kind: "user", Text: "u1"},
		{Kind: "tool", Name: "Bash", Input: map[string]any{"command": "go test ./..."}, Result: res(big)},
		{Kind: "tool", Name: "Read", Input: map[string]any{"file_path": "/a"}, Result: res(big)},
		{Kind: "user", Text: "u2"},
		{Kind: "user", Text: "u3"},
		{Kind: "user", Text: "u4"},
		{Kind: "tool", Name: "Grep", Input: map[string]any{"pattern": "foo"}, Result: res(big)},
	}
	s := Transcript(items)
	if !strings.Contains(s, "$ go test ./...") || !strings.Contains(s, "TAIL\n\nTool Read") || !strings.Contains(s, "chars trimmed") {
		t.Fatalf("old Bash not summarized:\n%s", s[:min(len(s), 1500)])
	}
	// Recent Grep (within the last 3 turns) keeps its raw (clipped) output, no summary.
	last := s[strings.LastIndex(s, "Tool Grep"):]
	if strings.Contains(last, "trimmed") {
		t.Fatalf("recent result trimmed: %s", last[:200])
	}
	if out := CompactToolResult("Bash", nil, "short"); out != "short" {
		t.Fatal(out)
	}
}

func TestModeSwitchNote(t *testing.T) {
	items := []*Item{{Kind: "user", ModeID: "safe"}, {Kind: "assistant"}}
	if lastUserMode(items) != "safe" {
		t.Fatal("last mode")
	}
	n := modeSwitchNote("Safe", claude.Mode{ID: "auto", Label: "Auto"})
	if !strings.Contains(n, `from "Safe" to "Auto"`) || !strings.Contains(n, "no longer apply") || !strings.Contains(n, "do not ask") {
		t.Fatal(n)
	}
}
