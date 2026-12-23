package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/defaults"
)

// Context hygiene applies to every mode, built-in, custom and workspace alike: the Read/Grep/Glob
// hook is installed, the reading rules are in the system prompt whenever the agent can read, the
// supervisor's subagents carry the same rule, and the blocked-tool rule is in the core.
func TestHygieneInEveryMode(t *testing.T) {
	var modes []claude.Mode
	b, _ := json.Marshal(defaults.Modes())
	if err := json.Unmarshal(b, &modes); err != nil || len(modes) == 0 {
		t.Fatalf("defaults: %v", err)
	}
	modes = append(modes,
		claude.Mode{ID: "custom-sup", Label: "Custom", Supervisor: true, HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku"},
		claude.Mode{ID: "ws-ro", Label: "Workspace RO", AllowedTools: []string{"Read", "Grep", "Glob", "Bash"}, DisallowedTools: []string{"Edit", "Write"}},
		claude.Mode{ID: "ws-plan", Label: "Workspace plan", PermissionMode: "plan"},
	)
	safe := filepath.Join(t.TempDir(), "safe.json")
	_ = os.WriteFile(safe, []byte(`{"hooks":{"PreToolUse":[]}}`), 0o644)
	for _, md := range modes {
		for _, kind := range []string{"", ProfileSingle, ProfileComposite} {
			m := ApplyProfile(md, Profile{Kind: kind})
			args, env, err := claude.BuildArgs(m, claude.ArgsContext{ImageHook: "'/x' --image-hook", ImageOptions: `{"enabled":true}`, SafeSettingsPath: safe})
			if err != nil {
				t.Fatalf("%s/%s: %v", md.ID, kind, err)
			}
			all := strings.Join(args, " ")
			if !strings.Contains(all, `"matcher":"Read|Grep|Glob"`) || env["SELF_IDE_TURN"] == "" {
				t.Errorf("%s/%s: no context hook: %s", md.ID, kind, all)
			}
			if m.Supervisor && strings.Contains(all, "--agents") && !strings.Contains(all, "never Read a large file") {
				t.Errorf("%s/%s: subagents lack the read rule", md.ID, kind)
			}
			if kind == ProfileSingle && md.Supervisor && !m.Supervisor {
				t.Errorf("%s: single pass dropped the supervisor's tiers", md.ID)
			}
			s := SystemBlocks(m, "x", false)
			if !strings.Contains(s, "do not work around it") {
				t.Errorf("%s/%s: core rule missing", md.ID, kind)
			}
			if hasTool(modeTools(m), "Read") && !strings.Contains(s, "Large files") {
				t.Errorf("%s/%s: reading rule missing: %s", md.ID, kind, s)
			}
		}
	}
}

// A bloated thread: a new multi-part task gets a fresh chat; a simple one stays light, in place.
func TestLargeThreadHandoff(t *testing.T) {
	p := policyFrom(nil)
	big := ChatSize{Items: 30, Tokens: 900_000, ToolCalls: 16}
	stay := Transition{Action: ActionStay, From: "code", FromLabel: "Code"}
	if got := withProfile(stay, Profile{Kind: ProfileComposite}, big, p); got.Action != ActionHandoff || got.To != "code" {
		t.Fatalf("composite in a large thread: %+v", got)
	}
	if got := withProfile(stay, Profile{Kind: ProfileSingle}, big, p); got.Action != ActionStay {
		t.Fatalf("single in a large thread: %+v", got)
	}
	if got := withProfile(stay, Profile{Kind: ProfileComposite}, ChatSize{Items: 30, ToolCalls: 301}, p); got.Action != ActionHandoff {
		t.Fatalf("many tool calls: %+v", got)
	}
	if !sizeLarge(big, p) || sizeLarge(ChatSize{Tokens: 10_000, ToolCalls: 5}, p) {
		t.Fatal("sizeLarge")
	}
}
