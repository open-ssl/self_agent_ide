package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
)

// Deterministic checks of what the agent is given on every turn of a chat: the open corrections,
// the plan, the real mode and a request the pre-check stopped, in every mode, after a mode switch,
// after a model (backend) switch, and with a check that lies about the mode. No real CLI runs.

const stateFixA, stateFixB = "Исправить заголовок карточки голландской поставки", "Скрыть неприменимые проверки вместо «Нет данных»"

// stateChat: a chat with two open corrections and an active plan whose file exists.
func stateChat(t *testing.T, m *Manager, root string) (*Chat, string) {
	t.Helper()
	planPath := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(planPath, []byte("# План\n\n## Items\n- [ ] 1. Первый пункт\n- [ ] 2. Второй пункт\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := m.NewChat(root)
	m.mu.Lock()
	c.Fixes = []*Fix{{ID: "f1", Text: stateFixA}, {ID: "f2", Text: stateFixB}}
	c.Plan = &ChatPlan{Path: planPath, Title: "План", Status: "active", Items: []PlanItem{{Num: "1", Text: "Первый пункт", State: "todo"}, {Num: "2", Text: "Второй пункт", State: "todo"}}}
	m.mu.Unlock()
	return c, planPath
}

func lastTurnText(f *fakeProvider) string {
	all := f.all()
	if len(all) == 0 {
		return ""
	}
	o := all[len(all)-1]
	return o.Prompt + "\n" + o.ExtraSystem
}

func sendState(t *testing.T, m *Manager, c *Chat, root, text, mode, model string) {
	t.Helper()
	req := SendRequest{ChatID: c.ID, ProjectRoot: root, Text: text, ModeID: mode}
	if model != "" {
		req.Overrides = &Overrides{Model: model}
	}
	if err := m.Send(req); err != nil {
		t.Fatalf("send in %s: %v", mode, err)
	}
	waitIdle(t, m, c)
}

func needAll(t *testing.T, where, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: the agent does not see %q", where, w)
		}
	}
}

// Every mode: the open corrections, the plan file and the real mode reach the agent on a bare "continue".
func TestChatStateReachesAgentInEveryMode(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	for _, md := range m.modes(root) {
		c, plan := stateChat(t, m, root)
		sendState(t, m, c, root, "продолжи", md.ID, "")
		got := lastTurnText(f)
		needAll(t, "mode "+md.ID, got, stateFixA, stateFixB, plan, `"`+md.Label+`" mode`)
	}
}

// Mode switch on the go: each turn carries the state of the mode it runs in; nothing is lost.
func TestChatStateSurvivesModeSwitch(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c, plan := stateChat(t, m, root)
	modes := m.modes(root)
	for i := 0; i < len(modes)*2; i++ {
		md := modes[i%len(modes)]
		sendState(t, m, c, root, "делай", md.ID, "")
		needAll(t, "switch to "+md.ID, lastTurnText(f), stateFixA, stateFixB, plan, `"`+md.Label+`" mode`)
	}
}

// Model switch on the go, to another model and to another backend: same state, same corrections.
func TestChatStateSurvivesModelSwitch(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c, plan := stateChat(t, m, root)
	for _, model := range []string{"sonnet", "opus", "haiku", "opencode-go/deepseek-v4-pro", "sonnet", "opencode-go/claude-haiku-5-5"} {
		sendState(t, m, c, root, "делай правки", "code", model)
		needAll(t, "model "+model, lastTurnText(f), stateFixA, stateFixB, plan)
	}
}

// A closed correction is not offered again; an open one stays until closed.
func TestChatStateOnlyOpenFixes(t *testing.T) {
	c := &Chat{Fixes: []*Fix{{ID: "1", Text: "closed one", Done: true}, {ID: "2", Text: "open one"}}}
	n := openFixesNote(c, "")
	if strings.Contains(n, "closed one") || !strings.Contains(n, "open one") {
		t.Fatalf("%q", n)
	}
	if openFixesNote(&Chat{}, "") != "" {
		t.Fatal("no corrections, no note")
	}
}

// A check that read "РЕЖИМ ПЛАНА" in pasted text must not make the agent believe it is in Plan mode.
func TestPreCheckModeClaimIsDropped(t *testing.T) {
	p := &precheck{stageResult{Agent: "analyst", Status: "adjust", Text: "- Код на месте.\n- Сейчас включён режим Plan, реализация запрещена.\n- Режим: система ставит Plan mode. Правок не делаю.\n- Пункт 12 ждёт владельца.\nSTATUS: adjust"}}
	n := preCheckNote(p, "code")
	if strings.Contains(strings.ToLower(n), "plan") || !strings.Contains(n, "Код на месте") || !strings.Contains(n, "Пункт 12") {
		t.Fatalf("%q", n)
	}
	if !strings.Contains(preCheckNote(p, "plan"), "режим Plan") {
		t.Fatal("in Plan mode the note is kept as is")
	}
}

// The analyst's context states that the mode is authoritative.
func TestPreCheckContextNamesAuthoritativeMode(t *testing.T) {
	c := &Chat{}
	got := preCheckContext(c, t.TempDir(), "Code")
	if !strings.Contains(got, "Current mode: Code") || !strings.Contains(got, "authoritative") {
		t.Fatalf("%q", got)
	}
}

// A request the pre-check stopped is carried to the agent with the next message, verbatim.
func TestBlockedRequestReachesAgent(t *testing.T) {
	root := t.TempDir()
	f := &fakeProvider{}
	m := newTestManager(t, f)
	prev := runStageFunc
	runStageFunc = func(ctx context.Context, r, stage string, a agentcfg.Agent, md claude.Mode, input string) stageResult {
		if stage == "pre_check" {
			return stageResult{Stage: stage, Agent: a.ID, Model: "fake", Status: agentcfg.StatusBlock, Text: "contradiction\nSTATUS: block"}
		}
		return prev(ctx, r, stage, a, md, input)
	}
	t.Cleanup(func() { runStageFunc = prev })
	var mode claude.Mode
	for _, md := range m.modes(root) {
		if md.Pipeline.PreStage() != nil {
			mode = md
			break
		}
	}
	if mode.ID == "" {
		t.Skip("no mode with a pre_check")
	}
	c := m.NewChat(root)
	sendState(t, m, c, root, "ВАЖНАЯ ЗАДАЧА: поправь заголовок карточки", mode.ID, "")
	if n := len(f.all()); n != 0 {
		t.Fatalf("a stopped request must not run: %d turns", n)
	}
	runStageFunc = prev
	m.mu.Lock()
	carry := c.Carry
	m.mu.Unlock()
	if !strings.Contains(carry, "ВАЖНАЯ ЗАДАЧА: поправь заголовок карточки") {
		t.Fatalf("carry: %q", carry)
	}
}

// The harness never cuts a line in the middle, says it cut, and cuts nothing that fits.
func TestClipNeverCutsMidLine(t *testing.T) {
	text := "первая строка отчёта\nвторая строка отчёта\nтретья строка отчёта\nчетвёртая строка отчёта"
	if got := clipReport(text, 1000); got != text {
		t.Fatalf("a report that fits is whole: %q", got)
	}
	got := clipReport(text, 50)
	if !strings.Contains(got, "[report cut by the harness at 50 characters]") {
		t.Fatalf("the cut is announced: %q", got)
	}
	for _, l := range strings.Split(strings.SplitN(got, "\n[report", 2)[0], "\n") {
		if !strings.Contains(text, l+"\n") && !strings.HasSuffix(text, l) {
			t.Fatalf("line cut in the middle: %q", l)
		}
	}
	if got := clipInput(text, 50); !strings.Contains(got, "[input cut by the harness at 50 characters]") {
		t.Fatalf("%q", got)
	}
}

// The checks' default limits leave room for a full note (no more 1200-char cut of the analyst).
func TestAnalystReportLimitIsRoomy(t *testing.T) {
	if a := agentcfg.Default("analyst"); a.MaxReportChars < 3000 {
		t.Fatalf("analyst report limit %d", a.MaxReportChars)
	}
}

// The answer budget is part of the request of every check, last; the CLI cap sits above it.
func TestCheckAnswerBudgetIsInTheRequest(t *testing.T) {
	for _, id := range []string{"analyst", "verifier"} {
		a := agentcfg.Default(id)
		if a.OutputTokens() <= 0 || a.OutputTokens() > 2000 {
			t.Fatalf("%s: output budget %d", id, a.OutputTokens())
		}
		n := outputBudgetNote(a.OutputTokens())
		if !strings.Contains(n, "ANSWER BUDGET") || !strings.Contains(n, "STATUS") {
			t.Fatalf("%s: %q", id, n)
		}
		if capTokens(a.OutputTokens()) <= a.OutputTokens() {
			t.Fatalf("%s: the CLI cap must leave room above the stated budget", id)
		}
	}
	if (agentcfg.Agent{Kind: agentcfg.KindRole}).OutputTokens() != 0 || outputBudgetNote(0) != "" {
		t.Fatal("only checks get a budget unless set")
	}
	if (agentcfg.Agent{Kind: agentcfg.KindCheck, MaxOutputTokens: 300}).OutputTokens() != 300 {
		t.Fatal("an agent's own budget wins")
	}
}

// A report that is cut for display still ends with its verdict, so a stage never loses it.
func TestKeepVerdictAfterCut(t *testing.T) {
	text := strings.Repeat("строка отчёта\n", 40) + "STATUS: adjust"
	got := keepVerdict(text, 100)
	if stageStatus(got) != "adjust" || !strings.Contains(got, "cut by the harness") {
		t.Fatalf("%q", got)
	}
	if keepVerdict("short\nSTATUS: ok", 100) != "short\nSTATUS: ok" {
		t.Fatal("a report that fits is whole")
	}
}

// A check that produced no verdict (cut by a limit, crashed) never stops or fails the request.
func TestCheckWithoutVerdictDoesNotBlock(t *testing.T) {
	if stageStatus("the answer was cut here") != "" {
		t.Fatal("no STATUS line, no verdict")
	}
	p := &precheck{stageResult{Agent: "analyst", Status: "none", Text: "half an answer", Failed: true}}
	if preCheckNote(p, "code") != "" {
		t.Fatal("a failed check passes nothing to the lead")
	}
}
