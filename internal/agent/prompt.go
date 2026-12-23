package agent

import (
	"regexp"
	"strings"
)

// Ports src/shared/prompt.ts.

type Vars struct {
	Selection string `json:"selection,omitempty"`
	File      string `json:"file,omitempty"`
	Branch    string `json:"branch,omitempty"`
}

var varRe = regexp.MustCompile(`\{\{\s*(selection|file|branch)\s*\}\}`)

func FillVars(t string, v Vars) string {
	return varRe.ReplaceAllStringFunc(t, func(m string) string {
		switch varRe.FindStringSubmatch(m)[1] {
		case "selection":
			return v.Selection
		case "file":
			return v.File
		}
		return v.Branch
	})
}

type Wrap struct{ Prefix, Suffix string }

// BuildPrompt = mode.prefix + command.prefix + text + command.suffix + mode.suffix.
func BuildPrompt(text string, mode Wrap, cmd *Wrap, v Vars) string {
	parts := []string{FillVars(mode.Prefix, v), "", text, "", FillVars(mode.Suffix, v)}
	if cmd != nil {
		parts[1], parts[3] = FillVars(cmd.Prefix, v), FillVars(cmd.Suffix, v)
	}
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

var slashRe = regexp.MustCompile(`^/([\w-]+)(?:\s+([\s\S]*))?$`)

func ParseSlash(text string) (name, rest string, ok bool) {
	m := slashRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

var wsRe = regexp.MustCompile(`\s+`)

// FallbackTitle: first line, trimmed to a word boundary (~50 chars).
func FallbackTitle(text string) string {
	line := strings.TrimSpace(wsRe.ReplaceAllString(text, " "))
	r := []rune(line)
	if len(r) <= 50 {
		return line
	}
	cut := string(r[:50])
	if sp := strings.LastIndex(cut, " "); sp > 20 {
		cut = cut[:sp]
	}
	return cut + "…"
}
