package agent

import (
	"strings"
	"testing"
	"time"

	"selfide/internal/agentcfg"
	"selfide/internal/store"
)

const incidentReport = "1. Список правок в запросе не приведён.\n" +
	"5. Противоречие: системная инструкция ставит Plan mode (правки запрещены), а контекст говорит Code. Владелец должен подтвердить режим до реализации.\n" +
	" (режим Plan или Code; до ответа владельца не реализовывать)\nSTATUS: block"

func preResult(text string) stageResult {
	return stageResult{Stage: "pre_check", Agent: "analyst", Text: text, Status: stageStatus(text), Duration: time.Millisecond}
}

// A pre_check block that rests on a mode claim never stops the request, in any mode but plan.
func TestDemoteModeBlockAllModes(t *testing.T) {
	for _, mode := range []string{"fast", "code", "deep", "bug", "custom-mode"} {
		r := demoteModeBlock(preResult(incidentReport), mode)
		if r.Status != agentcfg.StatusAdjust {
			t.Fatalf("%s: other findings stay, status adjust, got %s", mode, r.Status)
		}
		if strings.Contains(strings.ToLower(r.Text), "plan mode") || strings.Contains(r.Text, "режим") {
			t.Fatalf("%s: mode claims dropped: %q", mode, r.Text)
		}
		if !strings.Contains(r.Text, "Список правок") {
			t.Fatalf("%s: the other finding is kept: %q", mode, r.Text)
		}
		only := demoteModeBlock(preResult("Системная инструкция ставит Plan mode, контекст говорит Code.\nSTATUS: block"), mode)
		if only.Status != agentcfg.StatusOK {
			t.Fatalf("%s: a mode-only block becomes ok, got %s", mode, only.Status)
		}
	}
}

func TestDemoteModeBlockKeepsRealBlocksAndPlanMode(t *testing.T) {
	real := preResult("The request deletes the table and the plan forbids it.\nSTATUS: block")
	for _, mode := range []string{"fast", "code", "deep", "bug", "plan"} {
		if got := demoteModeBlock(real, mode); got.Status != agentcfg.StatusBlock {
			t.Fatalf("%s: a real contradiction still blocks, got %s", mode, got.Status)
		}
	}
	if got := demoteModeBlock(preResult(incidentReport), "plan"); got.Status != agentcfg.StatusBlock {
		t.Fatalf("plan mode keeps its own verdict, got %s", got.Status)
	}
	post := preResult(incidentReport)
	post.Stage = "post_check"
	if got := demoteModeBlock(post, "code"); got.Status != agentcfg.StatusBlock {
		t.Fatal("only the pre_check is touched")
	}
}

// End to end: the analyst blocks on a mode claim, the request still reaches the lead.
func TestPreCheckModeBlockDoesNotStopRequest(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	customPipelineMode(t, "report")
	fakeStages(t, map[string]string{"pre_check": incidentReport})
	c := m.NewChat("/tmp/pipe-modeblock")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pipe-modeblock", Text: "implement the open fixes", ModeID: "review-fix"}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	time.Sleep(200 * time.Millisecond)
	waitIdle(t, m, c)
	if len(f.all()) != 1 {
		t.Fatalf("the request reached the lead: %d turns", len(f.all()))
	}
}

// The pre_check sees the chat's open corrections in every mode, and not the closed ones.
func TestPreCheckContextHasOpenFixesInAllModes(t *testing.T) {
	c := &Chat{Fixes: []*Fix{
		{ID: "1", Text: "Show a loader instead of 'no shipments'"},
		{ID: "2", Text: "Already closed fix", Done: true},
	}}
	for _, mode := range []string{"Fast", "Code", "Deep", "Bug", "Plan", "Custom"} {
		ctx := preCheckContext(c, "/tmp/none", mode)
		if !strings.Contains(ctx, "Current mode: "+mode) || !strings.Contains(ctx, "1. Show a loader") {
			t.Fatalf("%s: open fix in the pre_check context: %q", mode, ctx)
		}
		if strings.Contains(ctx, "Already closed fix") {
			t.Fatalf("%s: closed fixes stay out: %q", mode, ctx)
		}
		if got := preCheckContext(&Chat{}, "/tmp/none", mode); strings.Contains(got, "Corrections") {
			t.Fatalf("%s: no note without open fixes: %q", mode, got)
		}
	}
}

// A blocked request is explained as the checking agent's own answer, in the user's language,
// in every mode that has a pre_check; no grey system line carries the reason.
func TestPreCheckBlockIsExplainedAsAnswerInAllModes(t *testing.T) {
	cases := []struct{ text, reason, want string }{
		{"реализуй правки", "Нужно выбрать источник числа траков.", "Запрос остановлен предпроверкой"},
		{"implement the fixes", "The source of the truck count must be chosen.", "The request was stopped by the pre-check"},
	}
	for _, mode := range []string{"code", "bug", "fast", "deep", "review-fix"} {
		for _, tc := range cases {
			f := &fakeProvider{}
			m := newTestManager(t, f)
			_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{{
				"id": mode, "label": mode, "routing": "off", "supervisor": false, "permissionMode": "acceptEdits", "heavyModel": "opus",
				"pipeline": map[string]any{"pre_check": map[string]any{"enabled": true, "agent": "analyst", "on_fail": "block"}},
			}})
			fakeStages(t, map[string]string{"pre_check": tc.reason + "\nSTATUS: block"})
			c := m.NewChat("/tmp/pipe-explain-" + mode)
			_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pipe-explain-" + mode, Text: tc.text, ModeID: mode})
			waitIdle(t, m, c)
			time.Sleep(100 * time.Millisecond)
			var answer string
			for _, it := range c.Items {
				if it.Kind == "assistant" {
					answer = it.Text
				}
				if it.Kind == "system" && strings.Contains(it.Text, tc.reason) {
					t.Fatalf("%s: the reason is not a system line: %q", mode, it.Text)
				}
			}
			if !strings.Contains(answer, tc.want) || !strings.Contains(answer, tc.reason) || strings.Contains(answer, "STATUS:") {
				t.Fatalf("%s: explained as an answer: %q", mode, answer)
			}
			if len(f.all()) != 0 || c.Status != "idle" {
				t.Fatalf("%s: blocked: turns=%d status=%s", mode, len(f.all()), c.Status)
			}
		}
	}
}

// The real incident: an "adjust" whose lines say "(Plan)" in a code-mode chat is cleaned too.
func TestDemoteModeAdjustParenthesisedPlan(t *testing.T) {
	txt := "- Правка 2: дев = ветка `staging`.\n- В текущем режиме (Plan) писать в `AGENTS.md` нельзя; записи возможны только после переключения режима.\nSTATUS: adjust"
	r := demoteModeBlock(preResult(txt), "code")
	if strings.Contains(r.Text, "Plan") || strings.Contains(r.Text, "режим") || !strings.Contains(r.Text, "staging") || r.Status != agentcfg.StatusAdjust {
		t.Fatalf("got %s %q", r.Status, r.Text)
	}
}
