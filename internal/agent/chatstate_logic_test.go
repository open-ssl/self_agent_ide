package agent

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
)

// The invariant: the IDE owns the corrections and the plan (files on disk); EVERY turn it sends
// the agent, whatever started it (a typed message, a mode or model switch, a stopped pre-check,
// the rocket, the auto plan), carries their paths, can read them, and the files hold the truth.
// Each scenario drives the chat; afterwards every turn recorded by the provider is checked.

// agentSees checks one turn the agent received against the chat state.
func agentSees(t *testing.T, where string, o claude.TurnOptions, m *Manager, c *Chat, planPath string) {
	t.Helper()
	text := o.Prompt + "\n" + o.ExtraSystem
	m.mu.Lock()
	var open []string
	for _, f := range pendingFixes(c) {
		open = append(open, f.Text)
	}
	fixes := fixesFile(c)
	hasFixes := len(c.Fixes) > 0
	m.mu.Unlock()
	if planPath != "" && !strings.Contains(text, planPath) {
		t.Errorf("%s: the request does not name the plan file %s", where, planPath)
	}
	if hasFixes {
		if !strings.Contains(text, fixes) && len(open) > 0 {
			t.Errorf("%s: the request does not name the corrections file %s", where, fixes)
		}
		// Readable: the directory is added and Read is neither disallowed nor missing.
		if len(open) > 0 {
			if !slices.Contains(o.AddDirs, fixesDir()) {
				t.Errorf("%s: %s is not in the readable dirs %v", where, fixesDir(), o.AddDirs)
			}
			if slices.Contains(o.Mode.DisallowedTools, "Read") || !slices.Contains(o.ExtraAllowedTools, "Read") {
				t.Errorf("%s: the agent cannot Read the corrections file", where)
			}
		}
	}
	for _, f := range open {
		if !strings.Contains(text, f) {
			t.Errorf("%s: the open correction %q is missing from the request", where, f)
		}
	}
}

// fileHoldsFixes: the corrections file on disk mirrors the chat's list, open and closed.
func fileHoldsFixes(t *testing.T, where string, m *Manager, c *Chat) {
	t.Helper()
	m.mu.Lock()
	path := fixesFile(c)
	want := append([]*Fix(nil), c.Fixes...)
	m.mu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: corrections file: %v", where, err)
		return
	}
	for _, f := range want {
		mark := "- [ ] "
		if f.Done {
			mark = "- [x] "
		}
		if !strings.Contains(string(b), mark+f.Text) {
			t.Errorf("%s: the file lacks %q", where, mark+f.Text)
		}
	}
}

type scenario struct {
	name string
	run  func(t *Manager, c *Chat, root string, send func(text, mode, model string))
}

func TestChatStateLogic(t *testing.T) {
	modeIDs := func(m *Manager, root string) []string {
		var ids []string
		for _, md := range m.modes(root) {
			ids = append(ids, md.ID)
		}
		return ids
	}
	scenarios := []scenario{
		{"typed message in every mode", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			for _, id := range modeIDs(m, root) {
				send("продолжи", id, "")
			}
		}},
		{"mode switch on the go, twice around", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			ids := modeIDs(m, root)
			for i := 0; i < len(ids)*2; i++ {
				send("делай", ids[i%len(ids)], "")
			}
		}},
		{"model and backend switch on the go", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			for _, model := range []string{"sonnet", "opus", "opencode-go/deepseek-v4-pro", "haiku", "opencode-go/claude-haiku-5-5"} {
				send("делай правки", "code", model)
			}
		}},
		{"corrections change between messages", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			send("раз", "code", "")
			m.mu.Lock()
			c.Fixes = append(c.Fixes, &Fix{ID: "f3", Text: "Новая правка после первого сообщения"})
			c.Fixes[0].Done = true
			m.mu.Unlock()
			send("два", "code", "")
			m.mu.Lock()
			c.Fixes = nil
			m.mu.Unlock()
			send("три", "code", "")
		}},
		{"text with a pasted РЕЖИМ ПЛАНА in Code mode", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			send("сделай 1 и 2\n\nРЕЖИМ ПЛАНА. Код не менять — только исследовать.", "code", "")
			send("начни опять", "code", "")
		}},
		{"pre-check lies about the mode", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			prev := runStageFunc
			runStageFunc = func(ctx context.Context, r, stage string, a agentcfg.Agent, md claude.Mode, in string) stageResult {
				if stage == "pre_check" {
					return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: agentcfg.StatusAdjust, Text: "- Сейчас включён режим Plan, реализация запрещена.\nSTATUS: adjust"}
				}
				return prev(ctx, r, stage, a, md, in)
			}
			defer func() { runStageFunc = prev }()
			for _, id := range modeIDs(m, root) {
				send("реализуй правки", id, "")
			}
		}},
		{"pre-check blocks, then the user goes on", func(m *Manager, c *Chat, root string, send func(string, string, string)) {
			prev := runStageFunc
			blocked := true
			runStageFunc = func(ctx context.Context, r, stage string, a agentcfg.Agent, md claude.Mode, in string) stageResult {
				if stage == "pre_check" && blocked {
					return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: agentcfg.StatusBlock, Text: "no\nSTATUS: block"}
				}
				return prev(ctx, r, stage, a, md, in)
			}
			defer func() { runStageFunc = prev }()
			send("первое, заблокированное", "code", "")
			blocked = false
			send("начни опять", "code", "")
		}},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			root := t.TempDir()
			f := &fakeProvider{}
			m := newTestManager(t, f)
			c, plan := stateChat(t, m, root)
			checked := 0
			send := func(text, mode, model string) {
				before := len(f.all())
				sendState(t, m, c, root, text, mode, model)
				all := f.all()
				for i := checked; i < len(all); i++ {
					agentSees(t, sc.name+" turn "+itoa(i), all[i], m, c, plan)
				}
				checked = len(all)
				m.mu.Lock()
				has := len(c.Fixes) > 0
				m.mu.Unlock()
				if has && len(all) > before { // the file is written for a turn the agent gets
					fileHoldsFixes(t, sc.name, m, c)
				}
			}
			sc.run(m, c, root, send)
			if checked == 0 {
				t.Fatal("no turn reached the agent")
			}
		})
	}
}

// The rocket and the auto plan send turns by themselves: they carry the same state.
func TestChatStateInIDESentTurns(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c, plan := stateChat(t, m, root)
	sendState(t, m, c, root, "начни", "code", "")
	before := len(f.all())
	if err := m.SetFixAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	all := f.all()
	if len(all) <= before {
		t.Fatalf("the rocket sent no turn (%d turns)", len(all))
	}
	for i := before; i < len(all); i++ {
		agentSees(t, "rocket turn "+itoa(i), all[i], m, c, plan)
	}
}

// The plan is read from the file at each turn: an edit made between messages is what the agent follows.
func TestChatStatePlanFileIsTheSource(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c, plan := stateChat(t, m, root)
	sendState(t, m, c, root, "один", "code", "")
	if err := os.WriteFile(plan, []byte("# План\n\n## Items\n- [x] 1. Первый пункт\n- [ ] 2. Второй пункт\n- [ ] 3. Добавлен позже\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sendState(t, m, c, root, "два", "code", "")
	got := lastTurnText(f)
	if !strings.Contains(got, plan) || !strings.Contains(got, "1 of 3 items done") {
		t.Fatalf("the agent must see the edited plan: %q", got)
	}
}
