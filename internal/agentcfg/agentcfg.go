// Package agentcfg: one config file per agent (~/.self_ide/agents/<id>.json). An agent is either a
// lead (kind "lead": it runs a mode's turns itself, with its own model, effort and prompt, and may
// use only the sub-agent roles it lists) or a role of the supervisor team (kind "role": scout,
// executor, reviewer, utility, and supervisor = the planning rules). The file is the single place
// an agent is tuned, so it can be edited by hand, in Settings → Agents or by another agent.
package agentcfg

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"selfide/internal/store"
)

const (
	KindLead  = "lead"
	KindRole  = "role"
	KindCheck = "check" // runs a pipeline stage (pre_check / post_check)
	// All: the wildcard of Modes/Commands.
	All = "*"
)

// Roles: the supervisor team (Go: claude.Role*, TS: AGENT_ROLES).
var Roles = []string{"supervisor", "scout", "executor", "reviewer", "utility"}

// Leads: the built-in lead agents, one per built-in mode.
var Leads = []string{"fast", "code", "deep", "bug", "plan", "gui"}

// Checks: the built-in check agents of the pipeline stages.
var Checks = []string{"analyst", "verifier", "plan-reviewer", "map-updater", "gui-tester"}

// Efforts: reasoning_effort values. none = thinking off (the lowest effort the CLI takes).
var Efforts = []string{"none", "low", "medium", "high"}

type Agent struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Enabled: off = the agent never runs (a role's work falls to the next role or the lead).
	Enabled bool `json:"enabled"`
	// Prompt: a lead's instructions for every turn it runs; a role's rules appended to every task.
	Prompt string `json:"prompt"`
	// Model: '' = the mode's model / General settings. Effort: '' = the mode's effort.
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	// Subagents (lead only): the roles this lead may hand work to; [] = it works alone.
	Subagents []string `json:"subagents,omitempty"`
	// Tools: the built-in tools the agent may use (Claude CLI --tools); [] = the harness default.
	// Write tools are dropped for read-only work.
	Tools []string `json:"tools,omitempty"`
	// Hard limits of one run (roles, checks): time, tool calls, input and report size; 0 = default.
	TimeoutSec     int `json:"timeout_sec,omitempty"`
	MaxToolCalls   int `json:"max_tool_calls,omitempty"`
	MaxInputChars  int `json:"max_input_chars,omitempty"`
	MaxReportChars int `json:"max_report_chars,omitempty"`
	// MaxOutputTokens: the budget of the agent's whole answer, set in the request itself (the
	// prompt states it, the Claude CLI gets it as a hard cap), so the model finishes with its
	// STATUS line instead of being cut by the harness. 0 = DefaultCheckOutputTokens for a check.
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
	// Modes / Commands: ids where the agent runs (a lead: the modes it leads); ["*"] = all, [] = none.
	Modes    []string `json:"modes"`
	Commands []string `json:"commands"`
}

// Dir: where the agent files live.
func Dir() string { return filepath.Join(store.AppDir(), "agents") }

// Path: the agent's file.
func Path(id string) string { return filepath.Join(Dir(), id+".json") }

var idRe = func(id string) bool {
	if id == "" || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Builtin: an agent shipped with defaults.
func Builtin(id string) bool { _, ok := defaults[id]; return ok }

// Default: the built-in config (a custom agent: an empty lead).
func Default(id string) Agent {
	if a, ok := defaults[id]; ok {
		a.ID = id
		a.Enabled = true
		a.Modes = slices.Clone(a.Modes)
		a.Commands = slices.Clone(a.Commands)
		a.Subagents = slices.Clone(a.Subagents)
		return a
	}
	return Agent{ID: id, Kind: KindLead, Label: id, Enabled: true, Modes: []string{}, Commands: []string{}, Subagents: []string{}}
}

// Get: the agent from its file (missing fields and an empty prompt = defaults). A broken file is
// reported but never blocks a turn: the default is used.
func Get(id string) (Agent, error) {
	def := Default(id)
	if !idRe(id) {
		return def, errors.New("invalid agent id: " + id)
	}
	b, err := os.ReadFile(Path(id))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	a := def
	a.Modes, a.Commands, a.Subagents = nil, nil, nil
	if err := json.Unmarshal(b, &a); err != nil {
		return def, errors.New(id + ".json: " + err.Error())
	}
	a.ID = id
	if Builtin(id) {
		a.Kind = def.Kind // a built-in agent keeps its kind
	} else if a.Kind != KindCheck {
		a.Kind = KindLead // a custom agent is a lead or a check: the team roles are fixed
	}
	if strings.TrimSpace(a.Prompt) == "" {
		a.Prompt = def.Prompt
	}
	if a.Label == "" {
		a.Label = def.Label
	}
	if !slices.Contains(Efforts, a.ReasoningEffort) {
		a.ReasoningEffort = ""
	}
	if a.Modes == nil {
		a.Modes = def.Modes
	}
	if a.Commands == nil {
		a.Commands = def.Commands
	}
	if a.Subagents == nil {
		a.Subagents = def.Subagents
	}
	return a, nil
}

// IDs: the built-in agents in their order, then the custom files (sorted).
func IDs() []string {
	ids := slices.Concat(Leads, Roles, Checks)
	ents, _ := os.ReadDir(Dir())
	var extra []string
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if ok && !e.IsDir() && idRe(id) && !slices.Contains(ids, id) {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	return append(ids, extra...)
}

// List: every agent. Missing built-in files are written with the defaults, so each agent has a
// file to open and edit.
func List() ([]Agent, error) {
	var out []Agent
	var errs []error
	for _, id := range IDs() {
		a, err := Get(id)
		if err != nil {
			errs = append(errs, err)
		}
		if _, statErr := os.Stat(Path(id)); errors.Is(statErr, os.ErrNotExist) {
			if err := Save(a); err != nil {
				errs = append(errs, err)
			}
		}
		out = append(out, a)
	}
	return out, errors.Join(errs...)
}

// Save writes one agent's file atomically.
func Save(a Agent) error {
	if !idRe(a.ID) {
		return errors.New("invalid agent id: " + a.ID)
	}
	if a.ReasoningEffort != "" && !slices.Contains(Efforts, a.ReasoningEffort) {
		return errors.New("reasoning_effort must be one of none, low, medium, high")
	}
	for _, r := range a.Subagents {
		if !slices.Contains(Roles, r) || r == "supervisor" {
			return errors.New("unknown sub-agent role: " + r)
		}
	}
	if a.Modes == nil {
		a.Modes = []string{}
	}
	if a.Commands == nil {
		a.Commands = []string{}
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	return store.WriteAtomic(Path(a.ID), append(b, '\n'))
}

// Reset restores a built-in agent's file to the defaults.
func Reset(id string) (Agent, error) {
	if !Builtin(id) {
		return Agent{}, errors.New("not a built-in agent: " + id)
	}
	a := Default(id)
	return a, Save(a)
}

func allows(list []string, id string) bool {
	return slices.Contains(list, All) || slices.Contains(list, id)
}

// Allowed: the agent may run in this mode and, for a command's turn, in this command.
func (a Agent) Allowed(modeID, commandID string) bool {
	if !a.Enabled || !allows(a.Modes, modeID) {
		return false
	}
	return commandID == "" || allows(a.Commands, commandID)
}

// ByID: an enabled agent of the kind, or false.
func ByID(id, kind string) (Agent, bool) {
	if !idRe(id) {
		return Agent{}, false
	}
	a, err := Get(id)
	if err != nil || !a.Enabled || a.Kind != kind {
		return Agent{}, false
	}
	return a, true
}

// LeadFor: the lead agent of a turn, deterministically: a lead that names the command explicitly,
// else the first lead (built-ins first, then custom ones by id) whose modes name the mode
// explicitly. A wildcard never makes an agent the lead of every mode.
func LeadFor(modeID, commandID string) (Agent, bool) {
	var leads []Agent
	for _, id := range IDs() {
		if a, err := Get(id); err == nil && a.Kind == KindLead && a.Enabled {
			leads = append(leads, a)
		}
	}
	if commandID != "" {
		for _, a := range leads {
			if slices.Contains(a.Commands, commandID) {
				return a, true
			}
		}
	}
	for _, a := range leads {
		if slices.Contains(a.Modes, modeID) && (commandID == "" || allows(a.Commands, commandID)) {
			return a, true
		}
	}
	return Agent{}, false
}

// CLIEffort: reasoning_effort as the CLI's --effort and the thinking switch (none = lowest, off).
func CLIEffort(e string) (effort string, thinking bool) {
	switch e {
	case "none":
		return "low", false
	case "low", "medium", "high":
		return e, true
	}
	return "", true
}

// DefaultCheckOutputTokens: the answer budget of a check agent that sets none.
const DefaultCheckOutputTokens = 800

// OutputTokens: the answer budget of one run (0 = none for an agent that is not a check).
func (a Agent) OutputTokens() int {
	if a.MaxOutputTokens > 0 {
		return a.MaxOutputTokens
	}
	if a.Kind == KindCheck {
		return DefaultCheckOutputTokens
	}
	return 0
}
