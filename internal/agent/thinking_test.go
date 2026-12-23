package agent

import (
	"testing"

	"selfide/internal/claude"
)

func TestParseThinkingBlocks(t *testing.T) {
	evs := claude.ParseLine(`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"id":"m1","content":[{"type":"thinking","thinking":"plan it","signature":"x"},{"type":"thinking","thinking":"","signature":"y"},{"type":"redacted_thinking","data":"zz"},{"type":"text","text":"hi"}]}}`)
	var th []claude.Event
	for _, e := range evs {
		if e.Kind == "thinking" {
			th = append(th, e)
		}
	}
	if len(th) != 1 || th[0].Text != "plan it" || th[0].ParentToolUseID != "toolu_1" {
		t.Fatalf("thinking events: %+v", th)
	}
}

// Lead thinking is a top-level item; sub-agent thinking nests under the Task item.
func TestThinkingItems(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		var evs []claude.Event
		for _, l := range []string{
			`{"type":"assistant","message":{"id":"m0","content":[{"type":"thinking","thinking":"lead thought"},{"type":"tool_use","id":"toolu_1","name":"Agent","input":{"subagent_type":"Explore","description":"scan"}}]}}`,
			`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"id":"m1","content":[{"type":"thinking","thinking":"sub thought"}]}}`,
			`{"type":"assistant","parent_tool_use_id":"toolu_unknown","message":{"id":"m2","content":[{"type":"thinking","thinking":"orphan"}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"done"}]}}`,
		} {
			evs = append(evs, claude.ParseLine(l)...)
		}
		return evs
	}}
	m := newTestManager(t, f)
	root := t.TempDir()
	c := m.NewChat(root)
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "go"})
	waitIdle(t, m, c)
	m.mu.Lock()
	defer m.mu.Unlock()
	ag := agentItem(c)
	var got []*Item
	for _, i := range c.Items {
		if i.Kind == "thinking" {
			got = append(got, i)
		}
	}
	if ag == nil || len(got) != 2 || got[0].Text != "lead thought" || got[0].ParentID != "" || got[1].Text != "sub thought" || got[1].ParentID != ag.ID {
		t.Fatalf("thinking items: %+v", got)
	}
}
