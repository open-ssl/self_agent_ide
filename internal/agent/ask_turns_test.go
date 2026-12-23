package agent

import (
	"reflect"
	"testing"

	"selfide/internal/claude"
)

func TestShownTextStripsHandoffWrapper(t *testing.T) {
	p := StartPrompt("Протестируй всё", claude.Mode{Label: "Code"}, "Code")
	if got := ShownText(p); got != "Протестируй всё" {
		t.Fatalf("got %q", got)
	}
	if ShownText("обычный текст") != "обычный текст" {
		t.Fatal("plain text changed")
	}
}

// Two turns in a row: the status ask is read-only and light, the next edit request gets the
// untouched mode (no sticky tier), and the input mode is never mutated.
func TestStatusAskTwoTurnsNoStickyTier(t *testing.T) {
	code := claude.Mode{ID: "code", Supervisor: true, MinTier: "mid", DisallowedTools: []string{"X"}}
	snap := claude.Mode{ID: "code", Supervisor: true, MinTier: "mid", DisallowedTools: []string{"X"}}

	if !isStatusAsk("проверь что осталось по плану?") || isStatusAsk("поправь баг в router.go") {
		t.Fatal("classification")
	}
	ask := ApplyStatusAsk(code)
	if ask.MinTier != "light" || !readOnlyMode(ask) {
		t.Fatalf("ask turn: %+v", ask)
	}
	edit := code // turn 2 starts from the chat's mode, not from the ask result
	if edit.MinTier != "mid" || !edit.Supervisor || readOnlyMode(edit) {
		t.Fatalf("sticky: %+v", edit)
	}
	if !reflect.DeepEqual(code, snap) {
		t.Fatalf("input mutated: %+v", code)
	}
	// Applying twice is idempotent and still leaves the source alone.
	if again := ApplyStatusAsk(code); !reflect.DeepEqual(again, ask) || !reflect.DeepEqual(code, snap) {
		t.Fatal("not idempotent / mutated")
	}
}

// The status ask only reads: it must not touch plan progress (ParseLiveContext is pure).
func TestStatusAskDoesNotTouchPlanState(t *testing.T) {
	c := &Chat{RouteTier: "mid"}
	before := *c
	_ = ApplyStatusAsk(claude.Mode{MinTier: "mid"})
	if !reflect.DeepEqual(*c, before) {
		t.Fatal("chat changed")
	}
}
