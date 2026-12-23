package agent

import (
	"github.com/open-ssl/harness_ade_core/prefix"

	"selfide/internal/claude"
	"selfide/internal/opencode"
)

// Agent backends: the CLI that runs a turn, chosen by the turn's lead model.
const (
	backendClaude   = "claude"
	backendOpenCode = "opencode"
)

// TurnRunner runs one agent turn (opencode.Backend; a fake in tests).
type TurnRunner interface {
	RunTurn(o claude.TurnOptions) *claude.Turn
}

func (m *Manager) openCode() TurnRunner {
	if m.OpenCode != nil {
		return m.OpenCode
	}
	return opencode.Backend{}
}

// backendOf: the backend a lead model runs on ("" = an old chat, Claude Code).
func backendOf(model string) string {
	if opencode.IsModel(model) {
		return backendOpenCode
	}
	return backendClaude
}

func backendLabel(b string) string {
	if b == backendOpenCode {
		return "OpenCode"
	}
	return "Claude Code"
}

// turnBackend: the backend and lead model of a turn. override is the routed or manually picked
// model ("" = the mode's session model). A mode whose heavy model is an OpenCode one always runs
// on OpenCode (a routed Claude tier does not move it back, so the session stays on one backend).
func turnBackend(md claude.Mode, override string) (backend, lead string) {
	lead = opencode.LeadModel(md, override)
	if opencode.IsModel(lead) {
		return backendOpenCode, lead
	}
	if opencode.IsModel(md.HeavyModel) {
		return backendOpenCode, md.HeavyModel
	}
	return backendClaude, lead
}

func withNotes(prompt string, notes []string) string { return prefix.WithNotes(prompt, notes) }
