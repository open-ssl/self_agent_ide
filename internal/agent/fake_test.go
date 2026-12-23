package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
	"selfide/internal/settings"
)

// fakeProvider records turns and replays a scripted stream for each.
type fakeProvider struct {
	mu    sync.Mutex
	turns []claude.TurnOptions
	// reply builds the events of turn n (0-based); nil = one assistant text "ok".
	reply func(n int, o claude.TurnOptions) []claude.Event
}

func (f *fakeProvider) RunTurn(o claude.TurnOptions) *claude.Turn {
	f.mu.Lock()
	n := len(f.turns)
	f.turns = append(f.turns, o)
	f.mu.Unlock()
	return claude.StartTurn(func() int {
		evs := []claude.Event{{Kind: "init", SessionID: "sess-1"}, {Kind: "text", ID: "a" + itoa(n), Text: "ok"}}
		if f.reply != nil {
			evs = append([]claude.Event{{Kind: "init", SessionID: "sess-1"}}, f.reply(n, o)...)
		}
		for _, e := range evs {
			o.OnEvent(e)
		}
		o.OnEvent(claude.Event{Kind: "result", SessionID: "sess-1"})
		return 0
	})
}

func (f *fakeProvider) ProbeMCP(string) []claude.MCPServer { return nil }
func (f *fakeProvider) ProbeCommands(string) []string { return nil }
func (f *fakeProvider) ArgsPreviewCtx(claude.Mode, claude.ArgsContext) []string {
	return nil
}

func (f *fakeProvider) all() []claude.TurnOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]claude.TurnOptions(nil), f.turns...)
}

func itoa(n int) string { return string(rune('0' + n)) }

func newTestManager(t *testing.T, f *fakeProvider) *Manager {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := New(f, settings.New(), nil, func(Event) {})
	// The final plan review never starts a real claude in unit tests: it passes unless a test
	// replaces runStageFunc itself.
	prev := runStageFunc
	runStageFunc = func(ctx context.Context, root, stage string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
		if stage == "plan_check" {
			return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: "pass", Text: "STATUS: pass"}
		}
		return prev(ctx, root, stage, a, md, input)
	}
	t.Cleanup(func() { runStageFunc = prev })
	// Cleanups run in reverse: every save lands in the temp HOME before it is restored.
	t.Cleanup(m.FlushAll)
	return m
}

// waitIdle waits until the chat's turn (and any follow-up) finished.
func waitIdle(t *testing.T, m *Manager, c *Chat) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		done := c.Status != "running" && m.running[c.ID] == nil && m.checklists[c.ID] == nil
		m.mu.Unlock()
		if done {
			time.Sleep(20 * time.Millisecond)
			m.mu.Lock()
			still := c.Status != "running" && m.running[c.ID] == nil && m.checklists[c.ID] == nil
			m.mu.Unlock()
			if still {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("chat did not finish: %s", c.Status)
}
