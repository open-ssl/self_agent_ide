package agent

import (
	"errors"
	"strings"
	"testing"

	"selfide/internal/claude"
)

var tModes = []claude.Mode{
	{ID: "auto", Label: "Auto", Primary: "light"},
	{ID: "plan", Label: "Plan", PermissionMode: "plan", Supervisor: true},
	{ID: "qa", Label: "Q&A", DisallowedTools: []string{"Edit", "Write"}},
	{ID: "code", Label: "Code", Supervisor: true},
	{ID: "safe", Label: "Safe", SafeGuard: true},
}

func mode(id string) claude.Mode {
	for _, m := range tModes {
		if m.ID == id {
			return m
		}
	}
	return claude.Mode{}
}

func decide(t *testing.T, from, text, last string, size ChatSize, p TransitionPolicy) Transition {
	t.Helper()
	in, r, src, c := detectIntent(text, last, nil)
	return DecideTransition(mode(from), tModes, in, r, src, c, size, policyFrom(p))
}

func TestDetectIntent(t *testing.T) {
	cases := map[string]string{
		"приступай":                       intentAct,
		"давай реализуем это":             intentAct,
		"go ahead and implement the plan": intentAct,
		"внеси правки в router.go":        intentAct,
		"составь план миграции":           intentPlan,
		"сделай бектест по текущей пятиминутке для золота": intentRun,
		"прогони тесты":                 intentRun,
		"run the backtest for october":  intentRun,
		"почему не запустилось?":        intentNone,
		"почему не обновляется кнопка?": intentNone,
		"покажи файл routing-log.jsonl": intentNone,
		"/compact":                           intentNone,
		"what does Decide do with the tier?": intentNone,
	}
	for text, want := range cases {
		if got, r, _, _ := detectIntent(text, "", nil); got != want {
			t.Errorf("%q: got %q (%s) want %q", text, got, r, want)
		}
	}
	// A bare "да" means "act" only after the assistant offered a change.
	if got, _, _, _ := detectIntent("да", "Исправить можно двумя способами. Сделать?", nil); got != intentAct {
		t.Errorf("confirmation of an offer: %q", got)
	}
	if got, _, _, _ := detectIntent("да", "Готово, тесты прошли.", nil); got != intentNone {
		t.Errorf("plain yes: %q", got)
	}
}

func TestDetectIntentClassifier(t *testing.T) {
	ask := func(string) (string, string, error) { return `{"intent":"ask"}`, "ollama:qwen3:1.7b", nil }
	if got, _, src, _ := detectIntent("ок", "Сделать?", ask); got != intentNone || src != "ollama:qwen3:1.7b" {
		t.Fatalf("classifier says ask: %q %s", got, src)
	}
	down := func(string) (string, string, error) { return "", "", errors.New("down") }
	if got, _, src, _ := detectIntent("ок", "Сделать?", down); got != intentAct || src != "heuristic" {
		t.Fatalf("classifier down falls back to heuristics: %q %s", got, src)
	}
}

func TestDecideTransition(t *testing.T) {
	small := ChatSize{Items: 4, Tokens: 8_000}
	large := ChatSize{Items: 40, Tokens: 900_000}
	p := TransitionPolicy{}

	// Read-only → coding: switch in a small chat, hand off from a large one.
	if tr := decide(t, "qa", "приступай", "", small, p); tr.Action != ActionSwitch || tr.To != "code" {
		t.Fatalf("qa small: %+v", tr)
	}
	if tr := decide(t, "qa", "приступай", "", large, p); tr.Action != ActionHandoff || tr.To != "code" {
		t.Fatalf("qa large: %+v", tr)
	}
	// Many tool calls count as large too.
	if tr := decide(t, "qa", "приступай", "", ChatSize{Items: 10, ToolCalls: 450}, p); tr.Action != ActionHandoff {
		t.Fatalf("tool calls: %+v", tr)
	}
	// The mode already fits: stay.
	if tr := decide(t, "code", "приступай", "", large, p); tr.Action != ActionStay {
		t.Fatalf("code stays: %+v", tr)
	}
	if tr := decide(t, "plan", "составь план", "", small, p); tr.Action != ActionStay {
		t.Fatalf("plan stays: %+v", tr)
	}
	// Plan intent goes to the plan-capable mode.
	if tr := decide(t, "code", "составь план рефакторинга", "", small, p); tr.To != "plan" || tr.Action != ActionSwitch {
		t.Fatalf("to plan: %+v", tr)
	}
	// No intent: stay.
	if tr := decide(t, "qa", "почему так?", "", large, p); tr.Action != ActionStay {
		t.Fatalf("question stays: %+v", tr)
	}
	// Leaving Safe always needs a click.
	if tr := decide(t, "safe", "исправь это", "", small, TransitionPolicy{Mode: "auto"}); !tr.Confirm || tr.To != "code" {
		t.Fatalf("safe: %+v", tr)
	}
	if tr := decide(t, "qa", "исправь это", "", small, TransitionPolicy{Mode: "auto"}); tr.Confirm {
		t.Fatalf("qa needs no confirm under auto: %+v", tr)
	}
	// Policy.
	if tr := decide(t, "qa", "приступай", "", large, TransitionPolicy{Mode: "off"}); tr.Action != ActionStay {
		t.Fatalf("off: %+v", tr)
	}
	if tr := decide(t, "qa", "приступай", "", large, TransitionPolicy{Handoff: "never"}); tr.Action != ActionSwitch {
		t.Fatalf("never: %+v", tr)
	}
	if tr := decide(t, "qa", "приступай", "", small, TransitionPolicy{Handoff: "always"}); tr.Action != ActionHandoff {
		t.Fatalf("always: %+v", tr)
	}
	// An empty chat has nothing to hand off.
	if tr := decide(t, "qa", "приступай", "", ChatSize{}, TransitionPolicy{Handoff: "always"}); tr.Action != ActionSwitch {
		t.Fatalf("empty chat: %+v", tr)
	}
	// A configured target wins when it fits; one that cannot edit is ignored.
	if tr := decide(t, "qa", "приступай", "", small, TransitionPolicy{ActMode: "auto"}); tr.To != "auto" {
		t.Fatalf("configured: %+v", tr)
	}
	if tr := decide(t, "qa", "приступай", "", small, TransitionPolicy{ActMode: "safe"}); tr.To != "code" {
		t.Fatalf("unfit configured target: %+v", tr)
	}
}

func TestDecideTransitionNoTarget(t *testing.T) {
	only := []claude.Mode{{ID: "qa", Label: "Q&A", DisallowedTools: []string{"Edit"}}}
	tr := DecideTransition(only[0], only, intentAct, "x", "heuristic", 0.8, ChatSize{Items: 3}, policyFrom(nil))
	if tr.Action != ActionStay {
		t.Fatalf("no editing mode: %+v", tr)
	}
}

func TestStartPromptRespectsTarget(t *testing.T) {
	if p := StartPrompt("fix it", mode("safe"), "Q&A"); !strings.Contains(p, "read-only") || !strings.Contains(p, "fix it") {
		t.Fatalf("safe: %s", p)
	}
	if p := StartPrompt("plan it", mode("plan"), "Q&A"); !strings.Contains(p, "do not change files") {
		t.Fatalf("plan: %s", p)
	}
	if p := StartPrompt("приступай", mode("code"), "Q&A"); !strings.Contains(p, "Code mode") || strings.Contains(p, "read-only") {
		t.Fatalf("code: %s", p)
	}
}

// A backtest asked in Safe mode leaves Safe (it writes caches/reports): switch with confirmation.
func TestRunIntentLeavesSafe(t *testing.T) {
	safe := claude.Mode{ID: "safe", Label: "Safe", SafeGuard: true, AllowedTools: []string{"Read", "Bash"}}
	code := claude.Mode{ID: "code", Label: "Code"}
	ro := claude.Mode{ID: "ro", Label: "RO", AllowedTools: []string{"Read", "Grep", "Bash"}, DisallowedTools: []string{"Edit", "Write"}}
	modes := []claude.Mode{safe, ro, code}
	in, r, src, c := detectIntent("сделай бектест по золоту и покажи статистику", "", nil)
	tr := DecideTransition(safe, modes, in, r, src, c, ChatSize{}, policyFrom(nil))
	if tr.Action != ActionSwitch || tr.To != "code" || !tr.Confirm {
		t.Fatalf("safe → %+v", tr)
	}
	// Large chat: hand off with a briefing instead of growing the thread.
	tr = DecideTransition(safe, modes, in, r, src, c, ChatSize{Items: 30, Tokens: 900_000}, policyFrom(nil))
	if tr.Action != ActionHandoff || tr.To != "code" {
		t.Fatalf("large safe → %+v", tr)
	}
	// A read mode with Bash and no guard can run it: stay.
	if tr := DecideTransition(ro, modes, in, r, src, c, ChatSize{}, policyFrom(nil)); tr.Action != ActionStay {
		t.Fatalf("ro → %+v", tr)
	}
}
