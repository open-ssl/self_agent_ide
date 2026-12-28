package agent

import (
	"strings"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/store"
)

func TestTurnBackend(t *testing.T) {
	oc := "opencode:opencode/big-pickle"
	for _, c := range []struct {
		md            claude.Mode
		override      string
		backend, lead string
	}{
		{claude.Mode{HeavyModel: "opus"}, "", backendClaude, "opus"},
		{claude.Mode{HeavyModel: oc}, "", backendOpenCode, oc},
		// a routed Claude tier does not move an OpenCode-led mode back to Claude
		{claude.Mode{HeavyModel: oc, MidModel: "sonnet"}, "sonnet", backendOpenCode, oc},
		// Auto mode: an OpenCode model picked in the chat leads
		{claude.Mode{HeavyModel: "opus"}, oc, backendOpenCode, oc},
	} {
		b, l := turnBackend(c.md, c.override)
		if b != c.backend || l != c.lead {
			t.Errorf("%+v %q: got %s %s", c.md, c.override, b, l)
		}
	}
}

// Regression: OpenCode ids in Settings → General (mid/small) leaked into Claude's --agents and
// ANTHROPIC_SMALL_FAST_MODEL (HTTP 404 model_not_found from the Anthropic API).
func TestNoOpenCodeIDReachesClaude(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	oc := "opencode:opencode/deepseek-v4.1-flash-free"
	_ = m.settings.Set(settings.M{"providers": map[string]any{"heavyModel": "sonnet", "midModel": oc, "smallModel": oc}})
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{
		{"id": "sup", "routing": "off", "supervisor": true, "permissionMode": "acceptEdits"},
		{"id": "own", "routing": "off", "supervisor": true, "lightModel": oc, "midModel": oc, "permissionMode": "acceptEdits"},
	})
	safe := t.TempDir() + "/safe.json"
	_ = store.WriteJSON(safe, map[string]any{})
	for _, md := range m.modes("/tmp/noleak") {
		if strings.HasPrefix(md.LightModel, "opencode:") || strings.HasPrefix(md.MidModel, "opencode:") {
			t.Fatalf("%s: opencode tier left on a Claude field: %+v", md.ID, md)
		}
		if md.OpenCodeModel != "opencode/deepseek-v4.1-flash-free" || md.OpenCodeLightModel != "opencode/deepseek-v4.1-flash-free" {
			t.Fatalf("%s: OpenCode tiers lost: %q %q", md.ID, md.OpenCodeModel, md.OpenCodeLightModel)
		}
		// An OpenCode-led mode never goes through Claude args: it runs on the OpenCode backend.
		if lead := claude.SessionModel(md); strings.HasPrefix(lead, "opencode:") {
			if b, l := turnBackend(md, lead); b != backendOpenCode || l != lead {
				t.Fatalf("%s: OpenCode lead %q got %s %s", md.ID, lead, b, l)
			}
			continue
		}
		args, env, err := claude.BuildArgs(md, claude.ArgsContext{SafeSettingsPath: safe})
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(args, " ")
		for _, v := range env {
			all += " " + v
		}
		if strings.Contains(all, "opencode:") {
			t.Fatalf("%s: opencode id in Claude args: %s", md.ID, all)
		}
	}
	// An OpenCode lead passed straight to BuildArgs is refused, not replaced by a Claude model.
	if _, _, err := claude.BuildArgs(claude.Mode{HeavyModel: oc, LightModel: oc, MidModel: oc, Supervisor: true, PermissionMode: "default"}, claude.ArgsContext{}); err == nil {
		t.Fatal("BuildArgs must refuse an OpenCode lead")
	}
}

// An OpenCode-led mode runs on the OpenCode backend; switching back starts a fresh Claude session.
func TestOpenCodeLeadSelectsBackend(t *testing.T) {
	claudeF, ocF := &fakeProvider{}, &fakeProvider{}
	m := newTestManager(t, claudeF)
	m.OpenCode = ocF
	_ = store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{
		{"id": "oc", "routing": "off", "heavyModel": "opencode:opencode/big-pickle"},
		{"id": "cl", "routing": "off", "heavyModel": "opus"},
	})
	root := t.TempDir()
	c := m.NewChat(root)
	prevReq := strings.Repeat("previous request detail ", 60) + "END"
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: prevReq, ModeID: "oc"})
	waitIdle(t, m, c)
	if len(ocF.all()) != 1 || len(claudeF.all()) != 0 {
		t.Fatalf("turns: opencode %d claude %d", len(ocF.all()), len(claudeF.all()))
	}
	if got := ocF.all()[0].Model; got != "opencode:opencode/big-pickle" {
		t.Fatalf("lead model %q", got)
	}
	if c.LeadModel != "opencode:opencode/big-pickle" {
		t.Fatalf("chat lead %q", c.LeadModel)
	}
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "again", ModeID: "cl"})
	waitIdle(t, m, c)
	if n := len(claudeF.all()); n != 1 {
		t.Fatalf("claude turns %d", n)
	}
	turn := claudeF.all()[0]
	if sid := turn.SessionID; sid != "" {
		t.Fatalf("an OpenCode session must not be resumed by Claude: %q", sid)
	}
	if !strings.Contains(turn.Prompt, "## Goal") {
		t.Fatalf("a backend switch must carry a compact summary: %s", turn.Prompt)
	}
	if !strings.Contains(turn.Prompt, prevReq) {
		t.Fatalf("the previous request must be carried over verbatim: %s", turn.Prompt)
	}
	if !strings.Contains(turn.Prompt, "again") {
		t.Fatalf("the current request must stay in the prompt: %s", turn.Prompt)
	}
}

// Regression: a fixed (routing=off) mode whose routed model is an OpenCode one led on the wrong
// backend, because the route model was dropped when the route source was "none".
func TestFixedOpenCodeLeadRunsOnOpenCode(t *testing.T) {
	claudeF, ocF := &fakeProvider{}, &fakeProvider{}
	m := newTestManager(t, claudeF)
	m.OpenCode = ocF
	if err := store.WriteJSON(store.AppDir()+"/modes.json", []map[string]any{
		{
			"id":             "fixed",
			"label":          "Fixed",
			"prefix":         "",
			"suffix":         "",
			"heavyModel":     "opus",
			"midModel":       "sonnet",
			"lightModel":     "opencode:opencode/deepseek-v4.1-flash-free",
			"routing":        "off",
			"primary":        "light",
			"permissionMode": "default",
			"supervisor":     false,
		},
	}); err != nil {
		t.Fatalf("write modes.json: %v", err)
	}
	root := t.TempDir()
	c := m.NewChat(root)
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "hi", ModeID: "fixed"})
	waitIdle(t, m, c)
	if len(ocF.all()) != 1 || len(claudeF.all()) != 0 {
		t.Fatalf("turns: opencode %d claude %d", len(ocF.all()), len(claudeF.all()))
	}
	if got := ocF.all()[0].Model; got != "opencode:opencode/deepseek-v4.1-flash-free" {
		t.Fatalf("lead model %q", got)
	}
}

func TestSelfOptionsClaudeToolsForOpenCodeLead(t *testing.T) {
	m := &Manager{}
	md := claude.Mode{HeavyModel: "opencode:opencode/big-pickle", Supervisor: true, LightModel: "opencode:opencode/mimo", MidModel: "sonnet"}
	so := m.selfOptions(md, "/p")
	if so.ClaudeRoot != "/p" || so.ClaudeAskModel != "" || so.ClaudeRunModel != "sonnet" {
		t.Fatalf("%+v", so)
	}
	md.SafeGuard = true
	if so := m.selfOptions(md, "/p"); so.ClaudeRoot != "" {
		t.Fatalf("Safe mode got claude tools: %+v", so)
	}
	md = claude.Mode{HeavyModel: "opus", Supervisor: true}
	if so := m.selfOptions(md, "/p"); so.ClaudeRoot != "" {
		t.Fatalf("Claude lead got claude tools: %+v", so)
	}
}

// Live run: a Claude model picked in the composer of an OpenCode-led mode ran on the OpenCode heavy
// model. turnBackend keeps routed tiers on one backend; Send honours an explicit pick (see Send).
func TestManualClaudePickIsKept(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/manual")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/manual", Text: "hi", ModeID: "fast", Overrides: &Overrides{Model: "haiku"}})
	waitIdle(t, m, c)
	if turns := f.all(); len(turns) != 1 || turns[0].Model != "haiku" {
		t.Fatalf("%+v", turns)
	}
}

func TestCodexBackend(t *testing.T) {
	if backendOf("codex:gpt-5-codex") != backendCodex {
		t.Fatal("backendOf")
	}
	b, lead := turnBackend(claude.Mode{HeavyModel: "codex:gpt-5"}, "sonnet")
	if b != backendCodex || lead != "codex:gpt-5" {
		t.Fatal(b, lead)
	}
	if b, _ := turnBackend(claude.Mode{HeavyModel: "opus"}, ""); b != backendClaude {
		t.Fatal(b)
	}
}
