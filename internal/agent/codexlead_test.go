package agent

import (
	"testing"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
)

// A mode whose primary/supervisor binding is a Codex model leads on Codex with no Claude model set.
func TestCodexOnlyLeadResolves(t *testing.T) {
	md := claude.Mode{HeavyModel: "codex:gpt-5", Supervisor: true}
	b, lead := turnBackend(md, "")
	if b != backendCodex || lead != "codex:gpt-5" {
		t.Fatal(b, lead)
	}
	if claude.ClaudeModel(claude.SessionModel(md)) != "" {
		t.Fatal("Claude model must be empty for a Codex-only lead")
	}
	if got := routedModel(md, "heavy"); got != "codex:gpt-5" {
		t.Fatal(got)
	}
}

// A check agent pinned to a Claude alias runs on the lead's Codex model in a Codex-only setup.
func TestCheckModelCodexOnly(t *testing.T) {
	md := claude.Mode{HeavyModel: "codex:gpt-5", Supervisor: true}
	if got := checkModel(agentcfg.Agent{Model: "sonnet"}, md); got != "codex:gpt-5" {
		t.Fatal(got)
	}
	md.LightModel = "haiku" // Claude is configured: the agent keeps its own model
	if got := checkModel(agentcfg.Agent{Model: "sonnet"}, md); got != "sonnet" {
		t.Fatal(got)
	}
}
