package agent

import (
	"testing"

	"selfide/internal/claude"
)

func agentItem(c *Chat) *Item {
	for _, i := range c.Items {
		if i.Kind == "tool" && i.Agent != nil {
			return i
		}
	}
	return nil
}

func launchEvents() []claude.Event {
	return []claude.Event{
		{Kind: "toolUse", ID: "toolu_1", Name: "Agent", Input: map[string]any{"subagent_type": "Explore", "description": "scan", "run_in_background": true}},
		claude.ParseLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Async agent launched successfully.\nagentId: a3f9c2 (internal)"}]}}`)[0],
	}
}

// The launch result is not completion; the notification (same process) ends it with its result.
func TestAsyncAgentRunsUntilNotification(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		evs := launchEvents()
		// Mid-stream check: still running after the launch result.
		evs = append(evs, claude.Event{Kind: "text", ID: "probe", Text: "launched"})
		evs = append(evs, claude.ParseLine(`{"type":"user","message":{"content":"<task-notification><task-id>a3f9c2</task-id><status>completed</status><result>All good</result></task-notification>"}}`)...)
		return evs
	}}
	m := newTestManager(t, f)
	root := t.TempDir()
	c := m.NewChat(root)
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "go"})
	waitIdle(t, m, c)
	m.mu.Lock()
	defer m.mu.Unlock()
	it := agentItem(c)
	if it == nil || it.Agent.Status != "done" || !it.Agent.Async || it.Agent.AgentID != "a3f9c2" || it.Result == nil || *it.Result != "All good" {
		t.Fatalf("agent: %+v result %v", it.Agent, it.Result)
	}
}

// The process exits before the notification: the agent stays running; a later turn's
// notification ends it, or the next turn's end closes it.
func TestAsyncAgentSurvivesTurnEnd(t *testing.T) {
	for _, notify := range []bool{true, false} {
		f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
			if n == 0 {
				return launchEvents()
			}
			if notify {
				return claude.ParseLine(`{"type":"system","subtype":"task_notification","tool_use_id":"toolu_1","status":"failed","summary":"crashed"}`)
			}
			return []claude.Event{{Kind: "text", ID: "t", Text: "ok"}}
		}}
		m := newTestManager(t, f)
		root := t.TempDir()
		c := m.NewChat(root)
		_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "go"})
		waitIdle(t, m, c)
		m.mu.Lock()
		if st := agentItem(c).Agent.Status; st != "running" {
			t.Fatalf("after first turn: %s", st)
		}
		m.mu.Unlock()
		_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "next"})
		waitIdle(t, m, c)
		m.mu.Lock()
		a := agentItem(c).Agent
		want := "done"
		if notify {
			want = "error"
		}
		if a.Status != want || a.EndedAt == 0 {
			t.Fatalf("notify=%v: %+v", notify, a)
		}
		m.mu.Unlock()
	}
}

// A completed background agent notification ends a chat in "checking corrections"
// (idle, phase cleared); other phases keep the running status and their phase.
func TestAsyncAgentNotificationClearsCheckingCorrectionsPhase(t *testing.T) {
	for _, phase := range []string{"checking corrections", "post-check: Review"} {
		f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
			return launchEvents()
		}}
		m := newTestManager(t, f)
		root := t.TempDir()
		c := m.NewChat(root)
		_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "go"})
		waitIdle(t, m, c)
		m.mu.Lock()
		it := agentItem(c)
		if it == nil || it.Agent == nil || it.Agent.Status != "running" {
			m.mu.Unlock()
			t.Fatalf("phase=%q: agent not running before notification: %+v", phase, it)
		}
		c.Status = "running"
		c.Phase = phase
		m.finishAsyncAgent(c, it, "completed", "All good")
		status := it.Agent.Status
		gotPhase, gotStatus := c.Phase, c.Status
		m.mu.Unlock()
		if status == "running" {
			t.Fatalf("phase=%q: agent still running after notification", phase)
		}
		wantStatus := "running"
		wantPhase := phase
		if phase == "checking corrections" {
			wantStatus = "idle"
			wantPhase = ""
		}
		if gotStatus != wantStatus {
			t.Fatalf("phase=%q: chat status = %q, want %q", phase, gotStatus, wantStatus)
		}
		if gotPhase != wantPhase {
			t.Fatalf("phase=%q: chat phase = %q, want %q", phase, gotPhase, wantPhase)
		}
	}
}
