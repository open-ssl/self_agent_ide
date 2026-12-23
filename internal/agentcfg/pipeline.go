package agentcfg

// Pipeline: a mode as a declarative conveyor. Every user request of the mode runs
//
//	pre_check → execution → post_check
//
// A stage names the agent that runs it; a new mode is assembled from agent files and this block,
// with no mode-specific code. Absent stages are off; an absent execution block keeps the defaults
// (the lead from the agents' "modes", no parallel sub-tasks).
type Pipeline struct {
	PreCheck  *Stage     `json:"pre_check,omitempty"`
	Execution *Execution `json:"execution,omitempty"`
	PostCheck *Stage     `json:"post_check,omitempty"`
	// GuiCheck: after the post_check (and in the final plan review) a check agent tests the
	// developed UI through the GUI on the project's stand (.self_ide/stand.json).
	GuiCheck *Stage `json:"gui_check,omitempty"`
}

// Stage: a check run by a check agent (kind "check"), read-only, with the agent's own model,
// effort, time, tool-call, input and report limits.
type Stage struct {
	Enabled bool   `json:"enabled"`
	Agent   string `json:"agent"`
	// OnFail: pre_check "block" (stop the request, the default) | "warn" (go on with the findings);
	// post_check "report" (show the failed checks, the default) | "fix" (the lead gets the output and fixes it,
	// checks re-run after each fix, a few rounds at most). Agent is ignored by the post_check.
	OnFail string `json:"on_fail,omitempty"`
}

// Execution: who does the work.
type Execution struct {
	// Agent: the lead agent; '' = the lead whose agent file names the mode.
	Agent string `json:"agent,omitempty"`
	// Parallel: independent sub-tasks (disjoint file scopes) may run at the same time in the one
	// working tree. MaxParallel bounds them (0 = the harness default). Off = one task at a time.
	Parallel    bool `json:"parallel,omitempty"`
	MaxParallel int  `json:"max_parallel,omitempty"`
}

// Stage statuses written by check agents (last "STATUS: x" line of the report).
const (
	StatusOK     = "ok"     // pre: the task is consistent
	StatusAdjust = "adjust" // pre: go on, with corrections for the lead
	StatusBlock  = "block"  // pre: contradiction, the request stops
	StatusPass   = "pass"   // post: the change meets the request
	StatusFail   = "fail"   // post: findings to fix
)

// On: the stage is configured and enabled.
func (s *Stage) On() bool { return s != nil && s.Enabled && s.Agent != "" }

// PreStage / PostStage / Exec: nil-safe accessors.
func (p *Pipeline) PreStage() *Stage {
	if p == nil || !p.PreCheck.On() {
		return nil
	}
	return p.PreCheck
}

func (p *Pipeline) PostStage() *Stage {
	// The post_check is deterministic (project checks, no model): it needs no agent.
	if p == nil || p.PostCheck == nil || !p.PostCheck.Enabled {
		return nil
	}
	return p.PostCheck
}

// GuiStage: the GUI check stage, nil when off. Like the pre_check it names a check agent.
func (p *Pipeline) GuiStage() *Stage {
	if p == nil || !p.GuiCheck.On() {
		return nil
	}
	return p.GuiCheck
}

func (p *Pipeline) Exec() Execution {
	if p == nil || p.Execution == nil {
		return Execution{}
	}
	return *p.Execution
}
