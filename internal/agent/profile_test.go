package agent

import (
	"errors"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func prof(text string, cmds []command, ask func(string) (string, string, error)) Profile {
	in, _, _, _ := detectIntent(text, "", nil)
	return DetectProfile(text, in, cmds, ask)
}

func TestDetectProfile(t *testing.T) {
	cases := map[string]string{
		"что делает DecideTransition?":          ProfileSingle,
		"переименуй fooBar в fooBaz в utils.go": ProfileSingle,
		"where is the Read hook installed?":     ProfileSingle,
		"сначала найди, где считается комиссия, затем исправь и прогони тесты": ProfileComposite,
		"1. проанализируй сессию\n2. внеси правки\n3. прогони тесты":           ProfileComposite,
		"find the leak and then fix it":                ProfileComposite,
		strings.Repeat("длинное описание задачи ", 25): ProfileComposite,
	}
	for text, want := range cases {
		if got := prof(text, nil, nil); got.Kind != want {
			t.Errorf("%q: got %s (%s) want %s", text, got.Kind, got.Reason, want)
		}
	}
}

// A run request without clear parts: the local classifier decides; without one, composite.
func TestProfileRunAmbiguous(t *testing.T) {
	text := "сделай бектест по текущей пятиминутке для золота той что на проде сейчас работает - покажи статистику за интервал со 2 декабря по золоту"
	if got := prof(text, nil, nil); got.Kind != ProfileComposite {
		t.Fatalf("no classifier: %+v", got)
	}
	single := func(string) (string, string, error) { return `{"kind":"single"}`, "ollama:test", nil }
	if got := prof(text, nil, single); got.Kind != ProfileSingle || got.Source != "ollama:test" {
		t.Fatalf("classifier: %+v", got)
	}
	down := func(string) (string, string, error) { return "", "", errors.New("down") }
	if got := prof(text, nil, down); got.Kind != ProfileComposite || got.Source != "heuristic" {
		t.Fatalf("classifier down: %+v", got)
	}
}

func TestProfileCommandSuggested(t *testing.T) {
	cmds := []command{{ID: "c1", Name: "deploy-check", Label: "Deploy check", Kind: "checklist"}, {ID: "c2", Name: "fix"}}
	got := prof("запусти deploy check для staging", cmds, nil)
	if got.Kind != ProfileCommand || got.Command != "c1" {
		t.Fatalf("command: %+v", got)
	}
	// Short names (< 4 letters) never match by accident.
	if got := prof("fix the typo in README", cmds, nil); got.Kind == ProfileCommand {
		t.Fatalf("short name matched: %+v", got)
	}
}

func TestApplyProfileRespectsBounds(t *testing.T) {
	sup := claude.Mode{ID: "sup", Supervisor: true, HeavyModel: "opus", LightModel: "haiku", Primary: "heavy"}
	got := ApplyProfile(sup, Profile{Kind: ProfileSingle})
	if !got.Supervisor || got.MaxTier != "mid" {
		t.Fatalf("single on supervisor keeps its tiers: %+v", got)
	}
	// Composite keeps the mode as configured.
	if got := ApplyProfile(sup, Profile{Kind: ProfileComposite}); !got.Supervisor || got.MaxTier != "" {
		t.Fatalf("composite changed the mode: %+v", got)
	}
	// A heavy-only mode (min heavy) is never capped below its minimum.
	heavy := claude.Mode{ID: "h", MinTier: "heavy", MaxTier: "heavy"}
	if got := ApplyProfile(heavy, Profile{Kind: ProfileSingle}); got.MaxTier != "heavy" {
		t.Fatalf("heavy-only capped: %+v", got)
	}
	// Safe stays Safe.
	safe := claude.Mode{ID: "safe", SafeGuard: true, DisallowedTools: []string{"Edit", "Write"}}
	if got := ApplyProfile(safe, Profile{Kind: ProfileSingle}); !got.SafeGuard || len(got.DisallowedTools) != 2 {
		t.Fatalf("safe changed: %+v", got)
	}
}

func TestProfileHandoff(t *testing.T) {
	p := policyFrom(nil)
	stay := Transition{Action: ActionStay, From: "qa", FromLabel: "Q&A"}
	comp, single := Profile{Kind: ProfileComposite}, Profile{Kind: ProfileSingle}
	big := ChatSize{Items: 10, Tokens: 900_000}
	// A real mode switch from a sizeable Q&A chat hands off to Code and keeps the composite profile.
	sw := decide(t, "qa", "приступай", "", big, p)
	if got := withProfile(sw, comp, big, p); got.Action != ActionHandoff || got.To != "code" ||
		got.Profile == nil || got.Profile.Kind != ProfileComposite {
		t.Fatalf("qa → code, composite, sizeable chat: %+v (profile %+v)", got, got.Profile)
	}
	if got := withProfile(stay, comp, big, p); got.Action != ActionHandoff {
		t.Fatalf("composite, sizeable chat: %+v", got)
	}
	if got := withProfile(stay, single, big, p); got.Action != ActionStay {
		t.Fatalf("single: %+v", got)
	}
	if got := withProfile(stay, comp, ChatSize{Items: 2, Tokens: 3_000}, p); got.Action != ActionStay {
		t.Fatalf("small chat: %+v", got)
	}
	never := p
	never.Handoff = "never"
	if got := withProfile(stay, comp, big, never); got.Action != ActionStay {
		t.Fatalf("handoff never: %+v", got)
	}
	// A stay in a small chat stays.
	if got := withProfile(Transition{Action: ActionStay}, comp, ChatSize{Items: 5, Tokens: 9_000}, p); got.Action != ActionStay {
		t.Fatalf("stay: %+v", got)
	}
}

func TestProfileBlocks(t *testing.T) {
	ro := claude.Mode{AllowedTools: []string{"Read", "Grep", "Bash"}, DisallowedTools: []string{"Edit", "Write"}}
	s := SystemBlocks(ro, "x", false)
	if !strings.Contains(s, promptRestricted) || strings.Contains(s, promptEdit) || !strings.Contains(s, "do not work around") {
		t.Fatalf("read-only: %s", s)
	}
	code := claude.Mode{}
	if s := SystemBlocks(code, "x", false); !strings.Contains(s, "Large files") || strings.Contains(s, promptRestricted) {
		t.Fatalf("edit mode lacks the read rule: %s", s)
	}
	if profileBlock(Profile{Kind: ProfileCommand}, false) != "" || profileBlock(Profile{Kind: ProfileSingle}, false) != promptSingle+composeRW || !strings.Contains(profileBlock(Profile{Kind: ProfileComposite}, true), "read-only") {
		t.Fatal("profile blocks")
	}
}
