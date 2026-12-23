package agent

import (
	"testing"

	"selfide/internal/claude"
)

func TestCtxTrackerBreakdown(t *testing.T) {
	c := &Chat{ID: "c"}
	atts := []Attachment{{Path: "/a/shot.png", Kind: "image"}}
	tr := newCtxTracker(c, "look at this", "look at this", atts, false)
	tr.turn.ItemID = "u1"
	call := func(id string, in, read, write float64, parent string) {
		tr.usage(claude.Event{Kind: "usage", MsgID: id, InputTokens: in, CacheRead: read, CacheWrite: write, ParentToolUseID: parent, ToolInputChars: 40})
	}
	call("m1", 10, 0, 5010, "") // system ≈ 5020 - message
	if tr.b.Categories[CatSystem] < 4900 {
		t.Fatalf("system %v", tr.b.Categories)
	}
	tr.toolUse(claude.Event{ID: "r1", Name: "Read", Input: map[string]any{"file_path": "/a/shot.png"}})
	tr.toolResult(claude.Event{ToolUseID: "r1", Images: 1})
	call("m2", 10, 5020, 1600, "")
	if tr.b.Categories[CatAttachments] < 1400 {
		t.Fatalf("attachments %v", tr.b.Categories)
	}
	it := &Item{ID: "i1", Agent: &SubAgent{Type: "Explore"}}
	tr.subagentStart("task1", it)
	tr.toolUse(claude.Event{ID: "task1", Name: "Task"})
	call("s1", 100, 0, 3000, "task1")
	call("s2", 100, 3000, 900, "task1")
	tr.toolResult(claude.Event{ToolUseID: "task1", Content: string(make([]byte, 700))})
	call("m3", 10, 6630, 300, "")
	tr.finish()
	b := tr.b
	if len(b.Subagents) != 1 || b.Subagents[0].Calls != 2 || b.Subagents[0].PeakContext != 4000 || b.Subagents[0].Handback <= 0 {
		t.Fatalf("subagents %+v", b.Subagents)
	}
	var sum float64
	for _, v := range b.Categories {
		sum += v
	}
	if d := sum - 6940; d > 3 || d < -3 {
		t.Fatalf("categories must sum to the measured context: %v %v", sum, b.Categories)
	}
	if b.Turns[0].ItemID != "u1" || b.Totals.CacheRead != 11650 || len(b.Turns) != 1 || b.Turns[0].Calls != 3 || len(b.Top) == 0 {
		t.Fatalf("%+v", b)
	}
}
