package agent

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"selfide/internal/claude"
)

// A status/lookup turn ("what is left in the plan?") needs no edits: it runs on a read-only copy
// of the mode with the light tier allowed. The chat's mode, plan progress and tier memory stay.
var (
	// askRe: the user asks to look something up or check a status.
	askRe = regexp.MustCompile(`(?i)\b(what'?s left|what remains|what is left|status|where are we|show me|check (the )?(plan|progress|status)|how far)\b|проверь,? что|что осталось|что ещ[её] осталось|статус|как дела с|где мы|покажи|объясни|расскажи|почему|зачем`)
	// editRe: any sign the user also wants something changed or run: never a status turn.
	editRe         = regexp.MustCompile(`(?i)\b(fix|change|edit|write|add|remove|delete|refactor|implement|apply|rename|run|execute|commit|install|update|create|make)\b|исправ|поправ|почин|измени|правк|добав|удал|убер|напиши|созда|сдела|доработ|доделай|реализ|внедр|запуст|прогон|обнови|переимен|закоммит|установ`)
	statusMaxRunes = 200
)

// isStatusAsk: a short question that asks only for information.
func isStatusAsk(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || strings.HasPrefix(t, "/") || utf8.RuneCountInString(t) > statusMaxRunes || strings.Contains(t, "\n") {
		return false
	}
	if editRe.MatchString(t) || actRe.MatchString(t) || runRe.MatchString(t) || planRe.MatchString(t) {
		return false
	}
	return askRe.MatchString(t)
}

// ApplyStatusAsk: the one-turn read-only mode: no edits, no subagents, the light tier allowed.
func ApplyStatusAsk(md claude.Mode) claude.Mode {
	md.Supervisor = false
	md.MinTier = "light"
	if md.MaxTier == "" || md.MaxTier == "heavy" {
		md.MaxTier = "mid"
	}
	for _, t := range []string{"Edit", "Write", "MultiEdit", "NotebookEdit"} {
		if !slices.Contains(md.DisallowedTools, t) {
			md.DisallowedTools = append(slices.Clone(md.DisallowedTools), t)
		}
	}
	return md
}
