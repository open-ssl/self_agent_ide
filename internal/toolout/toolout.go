// Package toolout is the Tool Output Processor: it shrinks bulky tool results (Bash, Grep, Read…)
// before they stay in the main agent's context. Cheapest first: a deterministic prefilter
// (0 LLM tokens), then a ladder of models from the lightest up (local Ollama → light cloud →
// mid cloud). The heavy model never processes output: it only receives the result.
package toolout

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	// ShortLimit: results up to this size stay as they are (after noise removal).
	ShortLimit = 4000
	// LLMInput: the most a model is shown (head + the more telling end).
	LLMInput = 12000
	// MaxOut: the deterministic fallback keeps at most this much.
	MaxOut = 6000
	// GrepMax: matches kept from a search result.
	GrepMax = 120
	// ReadMax: lines kept from a file read (head + tail).
	ReadMax = 400
)

// Levels: who processed a result.
const (
	LevelNone          = "none"
	LevelDeterministic = "deterministic"
)

// Stage is one rung of the ladder: Level names it ("ollama", "haiku", "sonnet"…).
type Stage struct {
	Level   string
	Timeout time.Duration
	Ask     func(ctx context.Context, prompt string) (string, error)
}

// Chain tries the stages in order; an error, a timeout or an answer valid rejects moves to the
// next rung. It returns the answer and the level that gave it.
func Chain(stages []Stage, valid func(string) bool) func(ctx context.Context, prompt string) (string, string, error) {
	return func(ctx context.Context, prompt string) (string, string, error) {
		var errs []string
		for _, s := range stages {
			if s.Ask == nil {
				continue
			}
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			t := s.Timeout
			if t <= 0 {
				t = 30 * time.Second
			}
			out, err := ask(ctx, s, t, prompt)
			if err == nil && (valid == nil || valid(out)) {
				return out, s.Level, nil
			}
			if err == nil {
				err = errors.New("unusable answer")
			}
			errs = append(errs, s.Level+": "+err.Error())
		}
		return "", "", errors.New("no stage answered: " + strings.Join(errs, "; "))
	}
}

// ask runs one rung and gives up at its timeout even if the rung ignores the context.
func ask(ctx context.Context, s Stage, t time.Duration, prompt string) (string, error) {
	c, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		out, err := s.Ask(c, prompt)
		ch <- res{out, err}
	}()
	select {
	case r := <-ch:
		return r.s, r.err
	case <-c.Done():
		return "", c.Err()
	}
}

// Result of processing one tool output.
type Result struct {
	Text     string `json:"text"`
	Level    string `json:"level"`
	RawChars int    `json:"rawChars"`
	OutChars int    `json:"outChars"`
}

// Saved: characters kept out of the context.
func (r Result) Saved() int {
	if r.RawChars > r.OutChars {
		return r.RawChars - r.OutChars
	}
	return 0
}

// Marker starts every processed result (so it is never processed twice).
const Marker = "[tool output processed by "

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// noisePath: generated, vendored or service files whose matches are noise.
var noisePath = regexp.MustCompile(`(^|/)(node_modules|vendor|dist|dist-wails|build|\.git|\.next|coverage|__pycache__|\.venv|target)/|\.min\.(js|css)\b|(^|/)(package-lock\.json|pnpm-lock\.yaml|yarn\.lock|go\.sum|Cargo\.lock)\b|\.map\b`)

// Prefilter removes noise without a model: ANSI codes, runs of repeated lines, matches in
// generated/vendored files (Grep), and caps searches and file reads.
func Prefilter(tool, text string) string {
	text = ansi.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := dedupe(strings.Split(strings.TrimRight(text, "\n"), "\n"))
	switch tool {
	case "Grep":
		lines = grepFilter(lines)
	case "Read":
		lines = headTail(lines, ReadMax, "lines of the file omitted; Read with offset/limit for them")
	}
	return strings.Join(lines, "\n")
}

// dedupe collapses runs of identical lines into one with a count.
func dedupe(lines []string) []string {
	var out []string
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j] == lines[i] {
			j++
		}
		out = append(out, lines[i])
		if n := j - i; n > 2 {
			out = append(out, fmt.Sprintf("… (previous line repeated %d more times)", n-1))
		} else if n == 2 {
			out = append(out, lines[i])
		}
		i = j
	}
	return out
}

func grepFilter(lines []string) []string {
	var kept []string
	noise := 0
	for _, l := range lines {
		p := l
		if i := strings.IndexByte(l, ':'); i > 0 {
			p = l[:i]
		}
		if noisePath.MatchString(p) {
			noise++
			continue
		}
		kept = append(kept, l)
	}
	more := len(kept) - GrepMax
	if more > 0 {
		kept = append(kept[:GrepMax], fmt.Sprintf("… %d more matches omitted; narrow the pattern, path or glob, or use head_limit/offset", more))
	}
	if noise > 0 {
		kept = append(kept, fmt.Sprintf("… %d matches in generated/vendored files omitted", noise))
	}
	return kept
}

func headTail(lines []string, max int, what string) []string {
	if len(lines) <= max {
		return lines
	}
	h := max * 2 / 3
	t := max - h
	out := append([]string{}, lines[:h]...)
	out = append(out, fmt.Sprintf("… %d %s", len(lines)-max, what))
	return append(out, lines[len(lines)-t:]...)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n/4] + "\n…[cut]…\n" + s[len(s)-n*3/4:]
}

var prompts = map[string]string{
	"Bash": "Compress this command output for a coding agent. Keep: status/exit, what happened, every distinct error line verbatim, file paths with line numbers, key numbers (tests passed/failed, sizes). Drop progress bars and repeated noise.",
	"Grep": "Compress these search results for a coding agent: group by file, keep paths with line numbers and the most relevant matching lines verbatim, say how many matches each file has.",
	"Read": "Summarize this file for a coding agent: purpose, main types/functions with line numbers, important details. Do not invent code.",
}

func promptFor(tool, text string, isErr bool) string {
	p, ok := prompts[tool]
	if !ok {
		p = "Compress this tool output for a coding agent: keep status, key facts, file paths, error lines verbatim and important fragments."
	}
	status := "ok"
	if isErr {
		status = "error"
	}
	return fmt.Sprintf("%s\nAnswer in plain text, at most 40 lines.\nTool: %s, status: %s.\nOutput:\n%s", p, tool, status, clip(text, LLMInput))
}

// usable: a non-empty answer clearly shorter than its input.
func usable(in string) func(string) bool {
	return func(s string) bool {
		s = strings.TrimSpace(s)
		return s != "" && len(s) < len(in)/2 && len(s) <= MaxOut
	}
}

// Process shrinks one tool output: unchanged when short, prefiltered when that is enough,
// otherwise summarized by the first rung of the ladder that answers; the deterministic
// head/tail clip if none does.
func Process(ctx context.Context, tool, text string, isErr bool, stages []Stage) Result {
	r := Result{RawChars: len(text)}
	if strings.HasPrefix(text, Marker) || strings.HasPrefix(text, "[trimmed older tool output") {
		r.Text, r.Level, r.OutChars = text, LevelNone, len(text)
		return r
	}
	if len(text) <= ShortLimit {
		r.Text, r.Level, r.OutChars = text, LevelNone, len(text)
		return r
	}
	pre := Prefilter(tool, text)
	if len(pre) <= ShortLimit {
		return finish(r, tool, pre, LevelDeterministic)
	}
	// Numbers, tables, CSV, JSON: a model summary loses or invents figures, so data is only clipped.
	if len(stages) > 0 && !IsDataLike(pre) {
		if s, lvl, err := Chain(stages, usable(pre))(ctx, promptFor(tool, pre, isErr)); err == nil {
			return finish(r, tool, strings.TrimSpace(s)+"\n\n"+LossyNote, lvl)
		}
	}
	return finish(r, tool, clip(pre, MaxOut), LevelDeterministic)
}

func finish(r Result, tool, body, level string) Result {
	r.Level = level
	r.Text = fmt.Sprintf("%s%s: %s, %d→%d chars]\n%s", Marker, level, tool, r.RawChars, len(body), body)
	r.OutChars = len(r.Text)
	return r
}

// LossyNote ends every model summary: the agent must not quote figures from it.
const LossyNote = "[summary by a small model: exact values (numbers, tables) are NOT preserved — never quote figures from it; re-run the command, filtered, to get exact data]"

// IsDataLike: mostly numeric or tabular output (CSV/TSV, tables, JSON with numbers).
func IsDataLike(text string) bool {
	lines := strings.Split(text, "\n")
	n, data := 0, 0
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		n++
		digits := 0
		for _, ch := range l {
			if ch >= '0' && ch <= '9' {
				digits++
			}
		}
		delim := strings.Count(l, ",") + strings.Count(l, "|") + strings.Count(l, "\t")
		if float64(digits) >= 0.25*float64(len(l)) || delim >= 3 && digits > 0 {
			data++
		}
	}
	return n >= 5 && data*10 >= n*4 // at least 40% of the lines
}

// Processable: tools whose results go through the processor.
func Processable(tool string) bool {
	return tool == "Bash" || tool == "Grep" || tool == "Read" || tool == "Glob" || tool == "WebFetch"
}
