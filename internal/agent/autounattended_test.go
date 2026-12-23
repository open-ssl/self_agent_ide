package agent

import (
	"strings"
	"testing"
	"time"
)

func TestHandoffReport(t *testing.T) {
	p := &ChatPlan{Title: "Feature", Items: []PlanItem{{Num: "1", State: "done"}, {Num: "2", State: "deferred"}},
		Reviews:   []PlanVerdict{{Status: "fail"}, {Status: "pass"}},
		Decisions: []PlanDecision{{Item: "1", Question: "Q?", Answer: "A"}}}
	out := p.handoffReport(t.TempDir(), "all good")
	for _, want := range []string{"Feature", "1 of 2", "review rounds: 2", "Left for your own check: 2", "Reviewer: all good", "Q? → A"} {
		if !strings.Contains(out, want) {
			t.Errorf("report misses %q:\n%s", want, out)
		}
	}
}

func TestWaitForLimitBounds(t *testing.T) {
	m := &Manager{}
	c := &Chat{Plan: &ChatPlan{Title: "x"}}
	for _, at := range []float64{0, float64(time.Now().Add(-time.Minute).Unix()), float64(time.Now().Add(7 * time.Hour).Unix())} {
		if m.waitForLimit(c, SendRequest{}, at) {
			t.Errorf("reset %v must not be waited for", at)
		}
	}
}
