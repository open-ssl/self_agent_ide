package claude

import (
	"slices"
	"testing"
)

func argAfter(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// Each tier runs at its own effort: the main agent with --effort, sub-agents in --agents.
func TestTierEfforts(t *testing.T) {
	m := Mode{Supervisor: true, HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku", PermissionMode: "default",
		Efforts: map[string]string{"heavy": "xhigh", "mid": "medium", "light": "low"}}
	args, _, err := BuildArgs(m, ArgsContext{})
	if err != nil {
		t.Fatal(err)
	}
	if argAfter(args, "--effort") != "xhigh" {
		t.Fatalf("main effort: %v", args)
	}
	// No per-tier efforts: the old single Effort drives the main agent only.
	m.Efforts, m.Effort = nil, "high"
	args, _, _ = BuildArgs(m, ArgsContext{})
	if argAfter(args, "--effort") != "high" {
		t.Fatalf("fallback: %v", args)
	}
	// A light primary uses the light tier's effort.
	if e := TierEffort(Mode{Primary: "light", Efforts: map[string]string{"light": "low"}, Effort: "max"}, "light"); e != "low" {
		t.Fatal(e)
	}
}
