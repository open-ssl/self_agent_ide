package agent

import (
	"slices"
	"testing"

	"selfide/internal/claude"
)

func TestIsStatusAsk(t *testing.T) {
	for in, want := range map[string]bool{
		"проверь что осталось по плану?":  true,
		"what's left in the plan?":        true,
		"проверь что осталось и доделай":  false,
		"покажи статус и поправь":         false,
		"fix the status bar":              false,
		"запусти тесты, покажи результат": false,
		"/clear":      false,
		"сделай план": false,
	} {
		if got := isStatusAsk(in); got != want {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestApplyStatusAsk(t *testing.T) {
	md := claude.Mode{Supervisor: true, MinTier: "mid", DisallowedTools: []string{"X"}}
	r := ApplyStatusAsk(md)
	if r.Supervisor || r.MinTier != "light" || !slices.Contains(r.DisallowedTools, "Edit") || !readOnlyMode(r) {
		t.Fatalf("bad: %+v", r)
	}
	if md.MinTier != "mid" || len(md.DisallowedTools) != 1 {
		t.Fatal("input mutated")
	}
}
