package agent

import (
	"slices"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func prefixArgs(t *testing.T, o claude.TurnOptions) map[string]string {
	t.Helper()
	args, env, err := claude.BuildArgs(o.Mode, claude.ArgsContext{ExtraSystem: o.ExtraSystem, ExtraTools: o.ExtraTools, MemoryInstructions: o.MemoryInstructions,
		Model: o.Model, ModeGuard: o.ModeGuard, ModeGuardHook: "guard", Schema: o.Schema})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{"guardEnv": env[claude.EnvModeGuard]}
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--tools", "--append-system-prompt", "--agents", "--disallowedTools", "--model":
			out[args[i]] = args[i+1]
		}
	}
	return out
}

var (
	codeMode = claude.Mode{ID: "code", Label: "Code", HeavyModel: "opus", LightModel: "haiku", Supervisor: true, PermissionMode: "auto"}
	qaMode   = claude.Mode{ID: "qa", Label: "Q&A", HeavyModel: "opus", PermissionMode: "bypassPermissions",
		AllowedTools: []string{"Bash", "Read", "Grep", "Glob", "LS"}, DisallowedTools: []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}}
)

func turnFor(md claude.Mode) claude.TurnOptions {
	return claude.TurnOptions{Mode: md, Model: "opus", Prompt: "hi", ExtraSystem: SystemBlocks(md, "", false)}
}

func TestStablePrefixModeSwitchKeepsArgs(t *testing.T) {
	m := &Manager{}
	c := &Chat{}
	first := turnFor(codeMode)
	m.stablePrefix(c, &first, "", nil, nil)
	a1 := prefixArgs(t, first)

	second := turnFor(qaMode)
	if !m.stablePrefix(c, &second, "sess", nil, nil) {
		t.Fatal("warm session should keep its shape")
	}
	a2 := prefixArgs(t, second)
	for _, k := range []string{"--tools", "--append-system-prompt", "--agents", "--disallowedTools"} {
		if a1[k] != a2[k] {
			t.Fatalf("%s changed:\n%q\n%q", k, a1[k], a2[k])
		}
	}
	if !strings.Contains(second.Prompt, `"Q&A" mode`) || !strings.HasPrefix(second.Prompt, "hi") {
		t.Fatalf("prompt: %q", second.Prompt)
	}
	g := second.ModeGuard
	if g == nil || !slices.Contains(g.Deny, "Edit") || slices.Contains(g.Allow, "Edit") || !slices.Contains(g.Allow, "Bash") {
		t.Fatalf("guard: %+v", g)
	}
}

func TestStablePrefixWidensForMissingTools(t *testing.T) {
	m := &Manager{}
	c := &Chat{}
	first := turnFor(qaMode)
	m.stablePrefix(c, &first, "", nil, nil)
	second := turnFor(codeMode)
	m.stablePrefix(c, &second, "sess", nil, nil)
	a := prefixArgs(t, second)
	if a["--tools"] != "" || strings.Contains(a["--disallowedTools"], "Edit") {
		t.Fatalf("code mode must get Edit back: %+v", a)
	}
	if second.ModeGuard != nil && slices.Contains(second.ModeGuard.Deny, "Edit") {
		t.Fatalf("guard blocks Edit: %+v", second.ModeGuard)
	}
	// The next code turn changes nothing more.
	third := turnFor(codeMode)
	m.stablePrefix(c, &third, "sess", nil, nil)
	b := prefixArgs(t, third)
	for _, k := range []string{"--tools", "--append-system-prompt", "--agents", "--disallowedTools"} {
		if a[k] != b[k] {
			t.Fatalf("%s changed again", k)
		}
	}
}

func TestStablePrefixNotesAndCold(t *testing.T) {
	m := &Manager{}
	c := &Chat{}
	o := turnFor(codeMode)
	m.stablePrefix(c, &o, "", []string{"Plan progress: 1 of 3 items done."}, nil)
	if !strings.HasSuffix(o.Prompt, "<turn-context>\nPlan progress: 1 of 3 items done.\n</turn-context>") {
		t.Fatalf("notes go with the message: %q", o.Prompt)
	}
	c.Prefix.Core.At = now() - prefixWarmMs - 1
	q := turnFor(qaMode)
	if m.stablePrefix(c, &q, "sess", nil, nil) {
		t.Fatal("cold session takes a fresh snapshot")
	}
	if c.Prefix.Mode.ID != "qa" || q.ModeGuard != nil {
		t.Fatalf("fresh snapshot expected: %+v", c.Prefix.Mode.ID)
	}
}

func TestPlanSystemIsStable(t *testing.T) {
	p := &ChatPlan{Title: "T", Path: "/tmp/p.md"}
	if strings.Contains(planSystem(p), "done") && strings.Contains(planSystem(p), " of ") {
		t.Fatal("progress must not be in the system prompt")
	}
}

func TestDBBlockIsPerTurn(t *testing.T) {
	if strings.Contains(SystemBlocks(codeMode, "", false), promptDB) {
		t.Fatal("DB block must not be in the system prompt")
	}
}

func TestUnionPrefixNoRewriteAcrossModes(t *testing.T) {
	analysis := claude.Mode{ID: "analysis", Label: "Analyze", HeavyModel: "opus", PermissionMode: "default",
		AllowedTools: []string{"Read", "Grep", "Glob", "LS"}, DisallowedTools: []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}}
	plan := claude.Mode{ID: "plan", Label: "Plan", HeavyModel: "opus", LightModel: "haiku", Supervisor: true, CodeIndex: true, PermissionMode: "plan"}
	all := []claude.Mode{analysis, plan, codeMode}
	m := &Manager{}
	c := &Chat{}
	var args []map[string]string
	for i, md := range []claude.Mode{analysis, plan, codeMode, analysis} {
		o := turnFor(md)
		sid := "sess"
		if i == 0 {
			sid = ""
		}
		m.stablePrefix(c, &o, sid, nil, all)
		if i == 0 && (o.ModeGuard == nil || !slices.Contains(o.ModeGuard.Deny, "Edit") || slices.Contains(o.ModeGuard.Allow, "Edit")) {
			t.Fatalf("analysis must be limited by the guard from the first turn: %+v", o.ModeGuard)
		}
		if i == 1 && o.ModeGuard != nil && slices.Contains(o.ModeGuard.Deny, "Edit") {
			t.Fatal("plan mode must not be limited to read tools")
		}
		args = append(args, prefixArgs(t, o))
	}
	for i := 1; i < len(args); i++ {
		for _, k := range []string{"--tools", "--append-system-prompt", "--agents", "--disallowedTools"} {
			if args[i][k] != args[0][k] {
				t.Fatalf("turn %d: %s changed:\n%q\n%q", i, k, args[0][k], args[i][k])
			}
		}
	}
}

// The GUI view is chosen per turn: a chat that started in Background must switch to Live on the
// next turn, although the stable prefix keeps the first turn's mode shape.
func TestStablePrefixKeepsGUIViewOfTheTurn(t *testing.T) {
	m := &Manager{}
	c := &Chat{}
	gui := claude.Mode{ID: "gui", Label: "GUI", HeavyModel: "opus", PermissionMode: "auto", GUI: true}
	first := turnFor(ApplyGUIView(gui, "background"))
	m.stablePrefix(c, &first, "", nil, nil)
	if first.Mode.GUIView != guiBackground {
		t.Fatalf("first turn view = %q", first.Mode.GUIView)
	}
	second := turnFor(ApplyGUIView(gui, "live"))
	if !m.stablePrefix(c, &second, "sess", nil, nil) {
		t.Fatal("warm session should keep its shape")
	}
	if second.Mode.GUIView != guiLive || !second.Mode.GUI {
		t.Fatalf("second turn view = %q gui=%v, want live", second.Mode.GUIView, second.Mode.GUI)
	}
}
