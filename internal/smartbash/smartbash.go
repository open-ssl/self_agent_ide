// Package smartbash runs a shell command for the agent and returns its output compressed: short
// successful output as is; long or failed output as {status, summary, errors, tail}, parsed by
// the local Ollama model first and by deterministic rules when it is unavailable. The command
// itself always comes from the calling agent.
package smartbash

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"selfide/internal/small"
	"selfide/internal/toolout"
)

// Result of one run.
type Result struct {
	Status   string   `json:"status"` // ok | failed | timeout
	ExitCode int      `json:"exitCode"`
	Summary  string   `json:"summary"`
	Errors   []string `json:"errors,omitempty"`
	Tail     string   `json:"tail,omitempty"`
	// Output: the raw output when it is short and successful (no compression needed).
	Output string `json:"output,omitempty"`
	// Source: who compressed it: raw | rules | ollama:<model>.
	Source string `json:"source"`
	// RawChars: size of the full output (what the agent would have read without compression).
	RawChars int `json:"rawChars,omitempty"`
}

const (
	shortLimit   = 4000
	llmInput     = 12000
	tailLines    = 30
	maxErrors    = 15
	localTimeout = 6 * time.Second
)

// Summarizer compresses long output (nil = rules only). Returns JSON and its source.
type Summarizer func(ctx context.Context, prompt string) (string, string, error)

// LadderSummarizer climbs the toolout ladder (Ollama → light → mid) until a rung returns a
// usable JSON summary.
func LadderSummarizer(stages []toolout.Stage) Summarizer {
	return toolout.Chain(stages, func(s string) bool {
		var p struct {
			Summary string `json:"summary"`
		}
		return json.Unmarshal([]byte(jsonPart(s)), &p) == nil && strings.TrimSpace(p.Summary) != ""
	})
}

// jsonPart: the {...} of a cloud answer that may wrap it in prose or a code fence.
func jsonPart(s string) string {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return s
	}
	return s[i : j+1]
}

// OllamaSummarizer uses the local model when it is running and pulled.
func OllamaSummarizer(o small.Ollama) Summarizer {
	return func(ctx context.Context, prompt string) (string, string, error) {
		if !o.Ready() {
			return "", "", fmt.Errorf("ollama unavailable")
		}
		s, err := o.Chat(ctx, prompt, true, localTimeout)
		return s, o.Source(), err
	}
}

func shell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/sh"
}

// Run executes command in dir with a time limit and compresses the output.
func Run(ctx context.Context, dir, command string, timeout time.Duration, sum Summarizer) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell(), "-c", command)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	status := "ok"
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		status = "timeout"
	case err != nil:
		status = "failed"
		if code == 0 {
			code = -1
			buf.WriteString("\n" + err.Error())
		}
	}
	return Compress(context.Background(), buf.String(), status, code, sum)
}

var errLine = regexp.MustCompile(`(?i)\b(error|err:|fail(ed|ure)?|fatal|panic|exception|traceback|cannot|undefined|not found|denied)\b`)

// Compress turns output into a Result: raw when short and ok, otherwise Ollama, otherwise rules.
func Compress(ctx context.Context, out, status string, code int, sum Summarizer) Result {
	if status == "ok" && len(out) <= shortLimit {
		return Result{Status: status, ExitCode: code, Output: out, Summary: "ok", Source: "raw"}
	}
	r := rules(out, status, code)
	r.RawChars = len(out)
	// Data (numbers, tables, CSV) is never summarized by a model: it would lose or invent figures.
	if sum == nil || toolout.IsDataLike(out) {
		return r
	}
	in := toolout.Prefilter("Bash", out)
	if len(in) > llmInput { // keep the head and the (more telling) end
		in = in[:llmInput/4] + "\n…[cut]…\n" + in[len(in)-llmInput*3/4:]
	}
	prompt := fmt.Sprintf("Command output (exit code %d, status %s). Reply with JSON only: "+
		`{"summary":"one or two sentences: what happened","errors":["each distinct error line, verbatim, max 15"]}`+
		"\nOutput:\n%s", code, status, in)
	js, src, err := sum(ctx, prompt)
	if err != nil {
		return r
	}
	var p struct {
		Summary string   `json:"summary"`
		Errors  []string `json:"errors"`
	}
	if json.Unmarshal([]byte(jsonPart(js)), &p) != nil || strings.TrimSpace(p.Summary) == "" {
		return r
	}
	if len(p.Errors) > maxErrors {
		p.Errors = p.Errors[:maxErrors]
	}
	r.Summary, r.Errors, r.Source = p.Summary, p.Errors, src
	return r
}

// rules: deterministic compression (error-looking lines + the tail).
func rules(out, status string, code int) Result {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	var errs []string
	seen := map[string]bool{}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" && errLine.MatchString(t) && !seen[t] {
			seen[t] = true
			if len(t) > 300 {
				t = t[:300]
			}
			errs = append(errs, t)
			if len(errs) == maxErrors {
				break
			}
		}
	}
	tail := lines
	if len(tail) > tailLines {
		tail = tail[len(tail)-tailLines:]
	}
	return Result{Status: status, ExitCode: code, Errors: errs, Tail: strings.Join(tail, "\n"), Source: "rules",
		Summary: fmt.Sprintf("%s, exit %d, %d lines of output, %d error-like lines", status, code, len(lines), len(errs))}
}

// Text renders a result for the agent.
func (r Result) Text() string {
	if r.Source == "raw" {
		return r.Output
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	return string(b)
}
