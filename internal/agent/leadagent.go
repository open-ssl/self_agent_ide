package agent

import (
	"maps"

	"selfide/internal/agentcfg"
	"selfide/internal/claude"
)

// Deterministic routing: a mode (or a command) is run by exactly one lead agent (agentcfg.LeadFor).
// The lead's file fixes the turn: its model and reasoning effort, no per-turn router, and the
// sub-agent roles it may use; a lead with no sub-agents works alone (no plan loop, no scouts).

// turnCommand: the command a turn belongs to (a prompt command, or a checklist step's command).
func turnCommand(req SendRequest) string {
	if req.step != nil {
		return req.step.commandID
	}
	return req.CommandID
}

// leadOf: the lead of a turn: the agent the mode's pipeline names for execution, else the lead
// whose agent file names the mode (or the command).
func leadOf(md claude.Mode, commandID string) (agentcfg.Agent, bool) {
	if id := md.Pipeline.Exec().Agent; id != "" {
		if a, ok := agentcfg.ByID(id, agentcfg.KindLead); ok {
			return a, true
		}
	}
	return agentcfg.LeadFor(md.ID, commandID)
}

// applyLead fixes the mode by the lead agent's file.
func applyLead(md claude.Mode, a agentcfg.Agent) claude.Mode {
	md.Routing = "off"
	if len(a.Subagents) == 0 {
		md.Supervisor = false
	}
	if a.Model == "" && a.ReasoningEffort == "" {
		return md
	}
	role := routeRole(md)
	b := &claude.RoleBinding{}
	if cur := md.Roles[role]; cur != nil {
		c := *cur
		b = &c
	}
	if a.Model != "" {
		b.Model = a.Model
	}
	if e, thinking := agentcfg.CLIEffort(a.ReasoningEffort); e != "" {
		b.Effort = e
		b.Thinking = &thinking
	}
	roles := maps.Clone(md.Roles)
	if roles == nil {
		roles = map[string]*claude.RoleBinding{}
	}
	roles[role] = b
	md.Roles = roles
	return md
}
