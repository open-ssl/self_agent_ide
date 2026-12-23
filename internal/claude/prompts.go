package claude

import (
	"strings"
	"sync"

	"selfide/internal/defaults"
	"selfide/internal/rules"
)

var (
	promptMu     sync.RWMutex
	promptSource func() map[string]any
)

// SetPromptSource: where the supervisor-cascade prompts come from (settings.json → "prompts").
func SetPromptSource(f func() map[string]any) {
	promptMu.Lock()
	promptSource = f
	promptMu.Unlock()
}

// Prompt returns the system prompt `key` (supervisor, supervisorLite, helper, implementer, reviewer):
// the user's text from settings, else the built-in default. {helper} {implementer} {reviewer}
// {readRule} and the extra vars (e.g. lead) are substituted.
func Prompt(key string, vars map[string]string) string {
	promptMu.RLock()
	src := promptSource
	promptMu.RUnlock()
	var t string
	if src != nil {
		t, _ = src()[key].(string)
	}
	if strings.TrimSpace(t) == "" {
		m, _ := defaults.Settings()["prompts"].(map[string]any)
		t, _ = m[key].(string)
	}
	var r []string
	for k, v := range vars {
		r = append(r, "{"+k+"}", v)
	}
	r = append(r, "{helper}", HelperAgent, "{implementer}", ImplementerAgent, "{reviewer}", ReviewerAgent, "{readRule}", SubagentReadRule)
	return strings.TrimSpace(strings.NewReplacer(r...).Replace(t))
}

var loopSource func() map[string]any

// SetLoopLimitSource: settings.json → "verificationLoopLimit" ({lead, subagent}).
func SetLoopLimitSource(f func() map[string]any) {
	promptMu.Lock()
	loopSource = f
	promptMu.Unlock()
}

// LoopLimit: max failed attempts with the same inputs for "lead" or "subagent" (settings, else defaults, min 1).
func LoopLimit(key string) int {
	promptMu.RLock()
	src := loopSource
	promptMu.RUnlock()
	read := func(m map[string]any) int {
		if f, ok := m[key].(float64); ok {
			return int(f)
		}
		if i, ok := m[key].(int); ok {
			return i
		}
		return 0
	}
	n := 0
	if src != nil {
		n = read(src())
	}
	if n < 1 {
		m, _ := defaults.Settings()["verificationLoopLimit"].(map[string]any)
		n = read(m)
	}
	if n < 1 {
		if key == "subagent" {
			return 2
		}
		return 3
	}
	return n
}

// LoopRule: the verification-loop stop rule with the limit for "lead" or "subagent".
func LoopRule(key string) string {
	id := rules.LoopLead
	if key == "subagent" {
		id = rules.LoopSubagent
	}
	return rules.Text(id, LoopLimit(key))
}

// SystemRules: the general rules every turn gets (loop limit, speed, access), from ~/.self_ide/rules.json;
// read on every call, so a change applies from the next message. Same for every provider.
func SystemRules() []string {
	var out []string
	for _, t := range []string{LoopRule("lead"), rules.Text(rules.Speed, 0), rules.Text(rules.ShellLoops, 0), rules.Text(rules.Access, 0)} {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// WithSubagentRule appends the subagent loop rule to a subagent prompt.
func WithSubagentRule(p string) string { return strings.TrimSpace(p + "\n\n" + LoopRule("subagent")) }
