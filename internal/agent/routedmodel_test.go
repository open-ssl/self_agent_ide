package agent

import (
	"testing"

	"selfide/internal/claude"
)

// A tier set to an OpenCode model in Settings leads the routed turn; the CLI's default model
// (Opus) must never stand in for it.
func TestRoutedModelFollowsSettings(t *testing.T) {
	md := claude.Mode{HeavyModel: "sonnet", OpenCodeLightModel: "opencode-go/light-x", OpenCodeModel: "opencode-go/mid-y"}
	for tier, want := range map[string]string{"light": "opencode:opencode-go/light-x", "mid": "opencode:opencode-go/mid-y", "heavy": "sonnet"} {
		if got := routedModel(md, tier); got != want {
			t.Errorf("%s → %q, want %q", tier, got, want)
		}
	}
	md.LightModel, md.MidModel = "haiku", "sonnet"
	if routedModel(md, "light") != "haiku" || routedModel(md, "mid") != "sonnet" {
		t.Error("a Claude tier model must win")
	}
	if backendOf(routedModel(claude.Mode{OpenCodeLightModel: "x/y"}, "light")) != backendOpenCode {
		t.Error("an OpenCode light tier must select the OpenCode backend")
	}
}
