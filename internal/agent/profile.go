package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"selfide/internal/claude"
)

// Task profile: alongside the stage transition, a local detector decides how much machinery a
// message needs. Local-first: heuristics, then (only for an ambiguous mid-length message) the
// local classifier with a short timeout; never the cloud.
//   - single:    a simple/pointed request: one lean pass, no subagents, routing capped at mid;
//   - composite: several parts or "find, then do, then check": locate → act → verify;
//   - command:   a configured custom command matches the request: offered to the user, never
//                started on its own (its fixed steps run only when chosen explicitly).

const (
	ProfileSingle    = "single"
	ProfileComposite = "composite"
	ProfileCommand   = "command"

	profileSingleMaxRunes    = 160
	profileCompositeMinRunes = 450
)

// Profile: the detector's decision for one message.
type Profile struct {
	Kind         string  `json:"kind"`
	Reason       string  `json:"reason"`
	Source       string  `json:"source"` // heuristic | ollama:… | apple
	Confidence   float64 `json:"confidence"`
	Command      string  `json:"command,omitempty"` // id of the suggested custom command
	CommandLabel string  `json:"commandLabel,omitempty"`
}

var (
	// compositeRe: sequencing words and multi-part asks.
	compositeRe = regexp.MustCompile(`(?i)\b(and then|after that|then (run|check|test|verify|fix)|step by step|first\b.*\bthen)\b|(^|\P{L})(затем|потом|после этого|сначала|по шагам|а также|и проверь|и прогони|и внеси|и исправь)(\P{L}|$)`)
	// profileListRe: a numbered or bulleted line.
	profileListRe = regexp.MustCompile(`(?m)^\s*(\d+[.)]|[-*•])\s+\S`)
	// pointedRe: a lookup/explanation, a one-place fix.
	pointedRe = regexp.MustCompile(`(?i)^\s*(what|where|why|how|which|show|explain|rename|find)\b|^\s*(что|где|почему|зачем|как|какой|какая|какие|покажи|объясни|найди|переименуй)(\P{L}|$)`)
)

// commandMatch: a custom command whose name or label the message names (≥ 4 letters, a word).
func commandMatch(text string, cmds []command) (command, bool) {
	low := strings.ToLower(text)
	for _, c := range cmds {
		for _, n := range []string{c.Name, c.Label} {
			n = strings.ToLower(strings.TrimSpace(n))
			if utf8.RuneCountInString(n) < 4 {
				continue
			}
			re, err := regexp.Compile(`(^|\P{L})` + regexp.QuoteMeta(n) + `(\P{L}|$)`)
			if err == nil && re.MatchString(low) {
				return c, true
			}
		}
	}
	return command{}, false
}

// DetectProfile is the rule (pure apart from ask; nil ask = heuristics only).
func DetectProfile(text, intent string, cmds []command, ask func(string) (string, string, error)) Profile {
	t := strings.TrimSpace(text)
	n := utf8.RuneCountInString(t)
	if c, ok := commandMatch(t, cmds); ok {
		label := c.Label
		if label == "" {
			label = c.Name
		}
		return Profile{Kind: ProfileCommand, Reason: "names the command " + label, Source: "heuristic", Confidence: 0.7, Command: c.ID, CommandLabel: label}
	}
	lists := len(profileListRe.FindAllString(t, -1))
	switch {
	case lists >= 2 || compositeRe.MatchString(t) || n >= profileCompositeMinRunes:
		return Profile{Kind: ProfileComposite, Reason: "several parts", Source: "heuristic", Confidence: 0.8}
	case n <= profileSingleMaxRunes && (intent != intentRun || pointedRe.MatchString(t)):
		return Profile{Kind: ProfileSingle, Reason: "short, pointed request", Source: "heuristic", Confidence: 0.8}
	case pointedRe.MatchString(t) && !strings.Contains(t, "\n"):
		return Profile{Kind: ProfileSingle, Reason: "a lookup or explanation", Source: "heuristic", Confidence: 0.7}
	}
	if ask != nil {
		if k, src, err := classifyProfile(t, ask); err == nil {
			return Profile{Kind: k, Reason: "local classifier", Source: src, Confidence: 0.65}
		}
	}
	// Unsure: running something needs locate → run → check; anything else stays lean.
	if intent == intentRun {
		return Profile{Kind: ProfileComposite, Reason: "runs something: locate, run, check", Source: "heuristic", Confidence: 0.6}
	}
	return Profile{Kind: ProfileSingle, Reason: "no sign of several parts", Source: "heuristic", Confidence: 0.6}
}

const profilePrompt = `A user asked a coding agent:
%s

Is this one simple/pointed task ("single") or a task with several parts that needs finding things, doing them and checking the result ("composite")? Reply with JSON only: {"kind":"single|composite"}`

func classifyProfile(text string, ask func(string) (string, string, error)) (string, string, error) {
	out, src, err := ask(fmt.Sprintf(profilePrompt, clip(text, 1200)))
	if err != nil {
		return "", "", err
	}
	if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
		out = out[i : j+1]
	}
	var r struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal([]byte(out), &r) != nil {
		return "", "", errors.New("classifier: bad answer")
	}
	if r.Kind != ProfileSingle && r.Kind != ProfileComposite {
		return "", "", errors.New("classifier: unknown kind")
	}
	return r.Kind, src, nil
}

// ApplyProfile: the mode for this turn under the profile. Only lightens: a single pass caps Auto
// routing at mid (never below the mode's own minimum); a supervisor mode keeps its tiers, so the
// lead still delegates the work. Safe/read-only rules are untouched.
func ApplyProfile(md claude.Mode, p Profile) claude.Mode {
	if p.Kind != ProfileSingle {
		return md
	}
	if lo, hi := claude.TierBounds(md); hi == "heavy" && lo != "heavy" {
		md.MaxTier = "mid"
	}
	return md
}

const promptSingle = `Task profile: single pass. Answer or act with the fewest tool calls, no broad exploration. In a supervisor mode the lower tiers still do the work: delegate to them as the supervisor rules say.`

const promptComposite = `Task profile: composite. Work in stages: 1) locate (Grep/Glob, ranged Reads — no whole large files); 2) act; 3) verify with one narrow check (tests/run).`

// Whether the mode can edit is decided by the IDE from the mode's config, never by the agent.
const (
	composeRO = " This mode is read-only (the IDE decided it): verify by reading; if a stage needs an edit, stop and say which mode is needed."
	composeRW = " This mode can edit files and run commands (the IDE decided it): do the edits yourself or through your executors; never say the mode cannot edit and never ask the user to switch mode."
)

// profileBlock: the system block for a profile ("" for none).
func profileBlock(p Profile, readOnly bool) string {
	note := composeRW
	if readOnly {
		note = composeRO
	}
	switch p.Kind {
	case ProfileSingle:
		return promptSingle + note
	case ProfileComposite:
		return promptComposite + note
	}
	return ""
}
