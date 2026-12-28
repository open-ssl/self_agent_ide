package workspaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"selfide/internal/small"
)

// Tools of the IDE's own server backed by non-Claude models.
const (
	OpenCodeAskTool = "mcp__" + SelfServer + "__opencode_ask"
	AskLocalTool    = "mcp__" + SelfServer + "__ask_local"
	OpenCodeRunTool = "mcp__" + SelfServer + "__opencode_run"
	GUIRunTool      = "mcp__" + SelfServer + "__gui_run"
	// OpenCodeReviewTool: read-only review / analysis by the OpenCode mid model.
	OpenCodeReviewTool = "mcp__" + SelfServer + "__opencode_review"
	// ClaudeAskTool / ClaudeRunTool: Claude Code tiers for OpenCode-led turns.
	ClaudeAskTool = "mcp__" + SelfServer + "__claude_ask"
	ClaudeRunTool = "mcp__" + SelfServer + "__claude_run"
	// OpenCodeKeyEnv is the env var holding the OpenCode API key (never written to a config).
	OpenCodeKeyEnv = "OPENCODE_API_KEY"
)

// OpenCodeKeyAccount: the credential-store entry of the key saved in Settings → Providers.
const OpenCodeKeyAccount = "_global"

// OpenCodeKey: OPENCODE_API_KEY from the environment, else the OS credential store (Keychain / Credential Manager; Settings → Providers),
// else the project's .env file. source names where it came from ("" = not set).
func OpenCodeKey(root string) (key, source string) {
	if k := os.Getenv(OpenCodeKeyEnv); k != "" {
		return k, "env " + OpenCodeKeyEnv
	}
	if k, err := SecretGet(OpenCodeKeyAccount, OpenCodeKeyEnv); err == nil && k != "" {
		return k, "Keychain"
	}
	if root == "" {
		return "", ""
	}
	b, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		return "", ""
	}
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ln), "export "))
		if v, ok := strings.CutPrefix(ln, OpenCodeKeyEnv+"="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`), "project .env"
		}
	}
	return "", ""
}

// askLocal answers a simple question with the on-device Apple model (no cloud, no Ollama).
func askLocal(prompt string) (string, bool) {
	if strings.TrimSpace(prompt) == "" {
		return "prompt is required", true
	}
	if !small.AppleSupported() {
		return "Apple Intelligence is unavailable on this Mac; do the task yourself.", true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	out, err := small.AskApple(ctx, prompt)
	if err != nil || out == "" {
		return "local model gave no answer; do the task yourself.", true
	}
	return out, false
}

// runOpenCode runs `opencode run -m <model> <task>` in root. The key comes from the server's own
// env, the Keychain or the project .env (OpenCodeKey) and is passed to the child as OPENCODE_API_KEY. The model is whatever the workspace chose from `opencode models`; readOnly uses the plan agent.
func runOpenCode(root, model, task string, readOnly bool, timeout time.Duration) (string, bool) {
	return RunOpenCode(context.Background(), root, model, task, readOnly, timeout)
}

// RunOpenCode: runOpenCode that stops with ctx (the supervisor harness cancels running executors).
func RunOpenCode(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration) (string, bool) {
	return RunOpenCodeProgress(parent, root, model, task, readOnly, timeout, nil)
}

// RunOpenCodeProgress: RunOpenCode that reports each tool call / text step through progress (may be nil).
func RunOpenCodeProgress(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration, progress func(Step)) (string, bool) {
	return RunOpenCodeReasoning(parent, root, model, task, readOnly, timeout, progress, "")
}

// RunOpenCodeReasoning: RunOpenCodeProgress with the model's reasoningEffort (see ReasoningFor);
// "" is thinking off, the default for DeepSeek.
func RunOpenCodeReasoning(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration, progress func(Step), reasoning string) (string, bool) {
	text, failed, _ := RunOpenCodeLimited(parent, root, model, task, readOnly, timeout, progress, reasoning, 0)
	return text, failed
}

// RunOpenCodeLimited: one opencode run with hard limits counted here, not left to the prompt.
//   - maxCalls > 0: at that many tool calls the run is stopped and the same session is asked, with
//     every tool denied, for its final report from what it already has;
//   - timeout: when it runs out, the run is stopped and what it had said and done so far comes back
//     as a partial result (partial=true) instead of being lost.
func RunOpenCodeLimited(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration, progress func(Step), reasoning string, maxCalls int) (text string, failed, partial bool) {
	if strings.TrimSpace(task) == "" {
		return "task is required", true, false
	}
	key, _ := OpenCodeKey(root)
	if key == "" {
		return OpenCodeKeyEnv + " is not set: add it in Settings → Providers → OpenCode or the environment", true, false
	}
	bin, err := exec.LookPath("opencode")
	if err != nil {
		return "opencode CLI is not installed or not in PATH", true, false
	}
	if reasoning == "" {
		reasoning = ReasoningFor(model, false, "")
	}
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()

	// --standalone: the shared background service ignores this process env (the key) → "Model unavailable".
	base := []string{"run", "--standalone", "--auto", "--format", "json", "-m", ResolveOpenCodeModel(model)}
	if readOnly {
		base = append(base, "--agent", "plan")
	}
	var (
		mu     sync.Mutex
		sid    string
		seen   = map[string]bool{}
		digest []string
		hit    bool
	)
	track := func(ln []byte) {
		ev := parseOCLine(ln)
		mu.Lock()
		if sid == "" {
			sid = ev.SessionID
		}
		count := false
		if ev.Step.Tool != "" && (ev.ToolID == "" || !seen[ev.ToolID]) {
			seen[ev.ToolID] = true
			digest = append(digest, stepDigest(ev.Step))
			count = true
			if maxCalls > 0 && len(digest) >= maxCalls && !hit {
				hit = true
				defer stopRun()
			}
		}
		mu.Unlock()
		if progress != nil && ev.OK && (count || ev.Step.Tool == "") {
			progress(ev.Step)
		}
	}
	workerCfg, _ := workerMCP(parent)
	mcpFor := func(noTools bool) string {
		if noTools {
			return ""
		}
		return workerCfg
	}
	run := func(c context.Context, args []string, prompt string, noTools bool, each func([]byte)) ([]byte, string, error) {
		cmd := exec.CommandContext(c, bin, args...)
		prepareCmd(cmd)
		// The task goes on stdin: argv would misread a task starting with "-".
		cmd.Stdin = strings.NewReader(prompt)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), OpenCodeKeyEnv+"="+key)
		if cfg, dir := ocRunConfig(model, reasoning, noTools, mcpFor(noTools)); cfg != "" {
			defer os.RemoveAll(dir)
			cmd.Env = append(cmd.Env, "OPENCODE_CONFIG="+cfg)
		}
		stderr := &tailBuffer{max: 64 << 10}
		b, err := streamLines(cmd, stderr, each)
		return b, strings.TrimSpace(stderr.String()), err
	}

	b, stderr, err := run(runCtx, base, task, false, track)
	final, all, evErr := openCodeTexts(b)
	mu.Lock()
	calls, wasHit, sessionID := append([]string(nil), digest...), hit, sid
	mu.Unlock()

	timedOut := ctx.Err() == context.DeadlineExceeded
	if wasHit && !timedOut && sessionID != "" && time.Until(deadline) > 5*time.Second {
		// The cap was reached: ask the stopped session for its report with all tools off.
		fctx, fcancel := context.WithTimeout(parent, min(time.Until(deadline), 25*time.Second))
		fargs := append(slices.Clone(base), "--session", sessionID)
		fb, _, _ := run(fctx, fargs, finalReportPrompt(maxCalls, readOnly), true, func([]byte) {})
		fcancel()
		if rep, _, _ := openCodeTexts(fb); strings.TrimSpace(rep) != "" {
			return clip12k(rep), false, false
		}
	}
	if timedOut || wasHit {
		why := fmt.Sprintf("the time budget of %s ran out", timeout.Round(time.Second))
		if wasHit {
			why = fmt.Sprintf("the %d-call cap was reached and no report followed", maxCalls)
		}
		if out := partialReport(final, all, calls, why); out != "" {
			return out, false, true
		}
		return "opencode timed out after " + timeout.String(), true, false
	}
	out := final
	if out == "" {
		out = stderr
	}
	out = clip12k(out)
	if err == nil && evErr != "" {
		err = errors.New(evErr)
	}
	if err != nil {
		return "opencode failed: " + err.Error() + "\n" + out, true, false
	}
	return out, false, false
}

func clip12k(s string) string {
	if len(s) > 12000 {
		return "…" + s[len(s)-12000:]
	}
	return s
}

// finalReportPrompt: the turn that follows a stopped run (every tool is denied).
func finalReportPrompt(calls int, readOnly bool) string {
	if readOnly {
		return fmt.Sprintf("Tool budget reached (%d calls): you cannot call any tool now. Write your final report now, only from what you have already read: at most 15 short facts (name the file when it matters, no line numbers), then one line `Missing: …` for what you did not find. If nothing relevant turned up, answer exactly `Nothing relevant in this slice.`", calls)
	}
	return fmt.Sprintf("Tool budget reached (%d calls): you cannot call any tool now. Write your final report now from what you have done: the changed files, one line per change, and anything left undone or unverified.", calls)
}

// partialReport: what a stopped run had said and done. "" when it had neither.
func partialReport(final, all string, calls []string, why string) string {
	said := strings.TrimSpace(final)
	if said == "" {
		said = strings.TrimSpace(all)
	}
	if said == "" && len(calls) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[stopped: %s; this is a partial result]\n", why)
	if said != "" {
		if len(said) > 4000 {
			said = "…" + said[len(said)-4000:]
		}
		b.WriteString(said + "\n")
	}
	if len(calls) > 0 {
		b.WriteString("Calls made before the stop: " + strings.Join(calls[:min(len(calls), 12)], "; ") + "\n")
	}
	return strings.TrimSpace(b.String())
}

// stepDigest: a short label of a tool call ("grep shapeLead", "read internal/agent/orchestrate.go").
func stepDigest(st Step) string {
	arg := ""
	for _, k := range []string{"pattern", "filePath", "file_path", "path", "command", "query"} {
		if v, ok := st.Input[k].(string); ok && v != "" {
			arg = v
			break
		}
	}
	if len(arg) > 70 {
		arg = arg[:70] + "…"
	}
	return strings.TrimSpace(st.Tool + " " + arg)
}

// claudeArgs: argv of a one-shot `claude -p` for claude_ask (readOnly) / claude_run. Lean: no
// MCP, skills or plugins; read-only tools for ask, edit tools with acceptEdits for run.
// agentTools: an agent's tool list for --tools/--allowedTools; read-only work never gets write tools.
func agentTools(tools []string, readOnly bool) string {
	var out []string
	for _, t := range tools {
		if readOnly && (t == "Edit" || t == "Write" || t == "MultiEdit" || t == "NotebookEdit") {
			continue
		}
		out = append(out, t)
	}
	return strings.Join(out, ",")
}

// checkCommands: the shell commands an editing executor may run (verification only).
var checkCommands = []string{"Bash(go test:*)", "Bash(go build:*)", "Bash(go vet:*)", "Bash(pnpm vitest:*)",
	"Bash(pnpm typecheck:*)", "Bash(pnpm test:*)", "Bash(make typecheck:*)", "Bash(make test:*)"}

func claudeArgs(model string, readOnly bool) []string {
	tools, perm := "Read,Grep,Glob,LS", "default"
	allowed := tools
	if !readOnly {
		tools, perm = "Read,Grep,Glob,LS,Edit,MultiEdit,Write,Bash", "acceptEdits"
		// An editing task checks its own change: only the project's test/build commands, nothing else
		// (without this an executor cannot run its check and the lead pays to re-run it).
		allowed = "Read,Grep,Glob,LS,Edit,MultiEdit,Write," + strings.Join(checkCommands, ",")
	}
	return []string{"-p", "--output-format", "text", "--model", model, "--strict-mcp-config",
		"--disable-slash-commands", "--tools", tools, "--allowedTools", allowed, "--permission-mode", perm}
}

// runClaude runs `claude -p` in root with the task on stdin. The env is the server's own (it
// inherits the workspace env, CLAUDE_CONFIG_DIR included, from the lead process).
func runClaude(root, model, task string, readOnly bool, timeout time.Duration) (string, bool) {
	return RunClaude(context.Background(), root, model, task, readOnly, timeout)
}

// RunClaude: runClaude that stops with ctx.
func RunClaude(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration) (string, bool) {
	return RunClaudeProgress(parent, root, model, task, readOnly, timeout, nil)
}

// RunClaudeProgress: RunClaude that reports what the model does (tool calls, text) through
// progress while it runs, so a long task is not silent. progress may be nil.
func RunClaudeProgress(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration, progress func(Step)) (string, bool) {
	text, failed, _ := RunClaudeLimited(parent, root, model, task, readOnly, timeout, progress, 0, ClaudeOpts{})
	return text, failed
}

// RunClaudeLimited: RunClaudeProgress with the same hard limits as RunOpenCodeLimited. At maxCalls
// tool calls (> 0) or when the time runs out the run is stopped and what it had said so far comes
// back as a partial result (partial=true).
// ClaudeOpts: per-agent settings of one run: the CLI's --effort (” = its default) and the built-in
// tools (” = the harness default; write tools are dropped when readOnly).
type ClaudeOpts struct {
	Effort string
	Tools  []string
	// MaxOutputTokens: hard cap of the answer (CLAUDE_CODE_MAX_OUTPUT_TOKENS); 0 = the CLI default.
	MaxOutputTokens int
	// Agents: JSON object for --agents (sub-agents the run may start through the Task tool); '' = none.
	Agents string
	// Env: extra environment of the run (the workspace's secrets for a GUI test's login).
	Env map[string]string
}

func RunClaudeLimited(parent context.Context, root, model, task string, readOnly bool, timeout time.Duration, progress func(Step), maxCalls int, o ClaudeOpts) (string, bool, bool) {
	if strings.TrimSpace(task) == "" {
		return "task is required", true, false
	}
	if model == "" || strings.HasPrefix(model, "opencode:") || strings.HasPrefix(model, "codex:") {
		return "no Claude model configured for this tool", true, false
	}
	bin, err := exec.LookPath("claude")
	if err != nil {
		return "claude CLI is not installed or not in PATH", true, false
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	args := claudeArgs(model, readOnly)
	if t := agentTools(o.Tools, readOnly); t != "" {
		for i := range args {
			if args[i] == "--tools" || args[i] == "--allowedTools" {
				args[i+1] = t
			}
		}
	}
	if o.Effort != "" {
		args = append(args, "--effort", o.Effort)
	}
	if o.Agents != "" {
		args = append(args, "--agents", o.Agents)
	}
	// The turn's connectors: the same long-lived IDE processes as the lead's (via the proxy).
	if cfg, tools := workerMCP(parent); cfg != "" {
		for i := range args {
			if args[i] == "--allowedTools" || args[i] == "--tools" {
				args[i+1] = strings.Join(append([]string{args[i+1]}, tools...), ",")
			}
		}
		args = append(args, "--mcp-config", cfg)
	}
	plain := progress == nil && maxCalls == 0 // nothing to watch: the CLI's plain text output
	if !plain {
		for i, a := range args {
			if a == "text" && i > 0 && args[i-1] == "--output-format" {
				args[i] = "stream-json"
			}
		}
		args = append(args, "--verbose")
	}
	cmd := exec.CommandContext(runCtx, bin, args...)
	prepareCmd(cmd)
	cmd.Stdin = strings.NewReader(task)
	cmd.Dir = root
	cmd.Env = os.Environ()
	if o.MaxOutputTokens > 0 {
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_MAX_OUTPUT_TOKENS="+strconv.Itoa(o.MaxOutputTokens))
	}
	for k, v := range o.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stderr := &tailBuffer{max: 64 << 10}
	if plain {
		all := &tailBuffer{max: 4 << 20}
		runErr := runPiped(cmd, all, stderr)
		out := strings.TrimSpace(all.String())
		if out == "" {
			out = strings.TrimSpace(stderr.String())
		}
		out = clip12k(out)
		if ctx.Err() == context.DeadlineExceeded {
			return "claude timed out after " + timeout.String() + "\n" + out, true, false
		}
		if runErr != nil {
			return "claude failed: " + runErr.Error() + "\n" + out, true, false
		}
		return out, false, false
	}
	var mu sync.Mutex
	var digest []string
	hit := false
	out, runErr := streamClaude(cmd, stderr, func(st Step) {
		if st.Tool != "" {
			mu.Lock()
			digest = append(digest, stepDigest(st))
			if maxCalls > 0 && len(digest) >= maxCalls && !hit {
				hit = true
				defer stopRun()
			}
			mu.Unlock()
		}
		if progress != nil {
			progress(st)
		}
	})
	out = strings.TrimSpace(out)
	mu.Lock()
	calls, wasHit := append([]string(nil), digest...), hit
	mu.Unlock()
	if ctx.Err() == context.DeadlineExceeded || wasHit {
		why := fmt.Sprintf("the time budget of %s ran out", timeout.Round(time.Second))
		if wasHit {
			why = fmt.Sprintf("the %d-call cap was reached", maxCalls)
		}
		if rep := partialReport(out, out, calls, why); rep != "" {
			return rep, false, true
		}
		return "claude timed out after " + timeout.String(), true, false
	}
	if out == "" {
		out = strings.TrimSpace(stderr.String())
	}
	out = clip12k(out)
	if runErr != nil {
		return "claude failed: " + runErr.Error() + "\n" + out, true, false
	}
	return out, false, false
}

// OnWorkerCost: set by the host to see what every worker run cost (scouts, executors, check agents, the system-map
// updater): they run as their own CLI processes, so their cost is not part of any chat turn.
var OnWorkerCost func(model string, costUSD, in, out, cacheRead, cacheWrite float64)

// streamClaude runs a `claude -p --output-format stream-json` command, forwards a one-line
// summary of each assistant step to progress and returns the final result text.
func streamClaude(cmd *exec.Cmd, stderr io.Writer, progress func(Step)) (string, error) {
	var result, lastText string
	var isErr bool
	lw := &lineWriter{max: 8 << 20, each: func(ln []byte) {
		var ev struct {
			Type    string `json:"type"`
			Result  string `json:"result"`
			IsError bool   `json:"is_error"`
			// the final event carries what the run cost, per model (the CLI's own keys)
			ModelUsage map[string]struct {
				InputTokens              float64 `json:"inputTokens"`
				OutputTokens             float64 `json:"outputTokens"`
				CacheReadInputTokens     float64 `json:"cacheReadInputTokens"`
				CacheCreationInputTokens float64 `json:"cacheCreationInputTokens"`
				CostUSD                  float64 `json:"costUSD"`
			} `json:"modelUsage"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Text  string          `json:"text"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(ln, &ev) != nil {
			return
		}
		switch ev.Type {
		case "assistant":
			for _, c := range ev.Message.Content {
				switch c.Type {
				case "text":
					if t := strings.TrimSpace(c.Text); t != "" {
						lastText = t
						progress(Step{Text: t})
					}
				case "tool_use":
					var in map[string]any
					_ = json.Unmarshal(c.Input, &in)
					progress(Step{Tool: c.Name, Input: in})
				}
			}
		case "result":
			result, isErr = strings.TrimSpace(ev.Result), ev.IsError
			if f := OnWorkerCost; f != nil {
				for model, u := range ev.ModelUsage {
					f(model, u.CostUSD, u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens)
				}
			}
		}
	}}
	werr := runPiped(cmd, lw, stderr)
	lw.Flush()
	if result == "" {
		result = lastText
	}
	if werr == nil && isErr {
		werr = errors.New("claude reported an error")
	}
	return result, werr
}

// Step is one thing an executor does: a tool call (Tool, Input as the CLI reports it) or a text
// message (Text).
type Step struct {
	Tool  string
	Input map[string]any
	Text  string
}

// OpenCode's model lists (Bearer OPENCODE_API_KEY): Zen (pay-as-you-go balance and free models,
// provider "opencode") and Go (the subscription, provider "opencode-go"). A Go subscriber with an
// empty balance can only use Go models, so they are listed first.
var (
	openCodeModelsURL   = "https://opencode.ai/inference/v1/models"
	openCodeGoModelsURL = "https://opencode.ai/inference/go/openai/v1/models"
)

// OpenCodeModel: a model of the OpenCode inference APIs. ID is what the CLI takes
// ("opencode-go/deepseek-v4.1-flash"); Name and CanonicalID are the API's readable name and the
// canonical id ("DeepSeek V4.1 Flash 1017", "deepseek/deepseek-v4.1-flash-1017").
type OpenCodeModel struct {
	ID          string
	Name        string
	CanonicalID string
	Description string
}

var ocModels struct {
	sync.Mutex
	at   time.Time
	list []string
	info map[string]OpenCodeModel // id → model
	go_  map[string]bool          // ids ("x") served by the Go subscription
}

// OpenCodeModels lists the OpenCode models ("opencode-go/<id>", then "opencode/<id>") from the
// inference APIs, cached for 10 minutes. Local providers (Ollama) are not offered. nil = no key or
// the APIs are unreachable.
func OpenCodeModels() []string {
	ocModels.Lock()
	defer ocModels.Unlock()
	if ocModels.list != nil && time.Since(ocModels.at) < 10*time.Minute {
		return ocModels.list
	}
	key, _ := OpenCodeKey("")
	if key == "" {
		return nil
	}
	goList := fetchOpenCodeModels(openCodeGoModelsURL, key, "opencode-go/")
	zen := fetchOpenCodeModels(openCodeModelsURL, key, "opencode/")
	cat := make([]OpenCodeModel, 0, len(goList)+len(zen))
	cat = append(cat, goList...)
	cat = append(cat, zen...)
	if len(cat) > 0 {
		ids := make([]string, 0, len(cat))
		info := make(map[string]OpenCodeModel, len(cat))
		set := map[string]bool{}
		for _, m := range cat {
			ids = append(ids, m.ID)
			info[m.ID] = m
			if strings.HasPrefix(m.ID, "opencode-go/") {
				set[strings.TrimPrefix(m.ID, "opencode-go/")] = true
			}
		}
		ocModels.list, ocModels.at, ocModels.go_, ocModels.info = ids, time.Now(), set, info
	}
	return ocModels.list // a stale list beats none
}

// OpenCodeModelList: the same models in the same order, with display names and canonical ids.
func OpenCodeModelList() []OpenCodeModel {
	ids := OpenCodeModels()
	ocModels.Lock()
	defer ocModels.Unlock()
	out := make([]OpenCodeModel, 0, len(ids))
	for _, id := range ids {
		m, ok := ocModels.info[id]
		if !ok {
			m = OpenCodeModel{ID: id, Name: id}
		}
		out = append(out, m)
	}
	return out
}

func fetchOpenCodeModels(url, key, prefix string) []OpenCodeModel {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil || res.StatusCode != http.StatusOK {
		return nil
	}
	return parseOpenCodeCatalog(b, prefix)
}

// ResolveOpenCodeModel routes a Zen id ("opencode/x") through the Go subscription
// ("opencode-go/x") when Go serves it: Zen bills the balance (or a small free quota), and saved
// settings may hold Zen ids picked before Go models were listed. Other ids are returned as is.
func ResolveOpenCodeModel(id string) string {
	x, ok := strings.CutPrefix(id, "opencode/")
	if !ok {
		return id
	}
	OpenCodeModels()
	ocModels.Lock()
	defer ocModels.Unlock()
	if ocModels.go_[x] {
		return "opencode-go/" + x
	}
	return id
}

// parseOpenCodeModels: {"data":[{"id":"big-pickle"},…]} → ["opencode/big-pickle", …].
func parseOpenCodeModels(b []byte) []string {
	cat := parseOpenCodeCatalog(b, "opencode/")
	if cat == nil {
		return nil
	}
	out := make([]string, 0, len(cat))
	for _, m := range cat {
		out = append(out, m.ID)
	}
	return out
}

// parseOpenCodeCatalog: the models of an inference API with their display name and canonical id.
// Only chat models are offered; embeddings and other types are skipped.
func parseOpenCodeCatalog(b []byte, prefix string) []OpenCodeModel {
	var r struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			CanonicalID string `json:"canonical_id"`
			Description string `json:"description"`
			Type        string `json:"type"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	out := []OpenCodeModel{}
	for _, d := range r.Data {
		if d.ID == "" || (d.Type != "" && d.Type != "chat") {
			continue
		}
		name := strings.TrimSpace(d.Name)
		if name == "" {
			name = d.ID
		}
		out = append(out, OpenCodeModel{
			ID:          prefix + strings.TrimPrefix(d.ID, "opencode/"),
			Name:        name,
			CanonicalID: strings.TrimSpace(d.CanonicalID),
			Description: strings.TrimSpace(d.Description),
		})
	}
	return out
}

// streamLines runs cmd and calls each with every stdout line as it arrives. It returns the text and
// error events only (what openCodeText reads), capped: tool results can be megabytes.
func streamLines(cmd *exec.Cmd, stderr io.Writer, each func([]byte)) ([]byte, error) {
	var keep bytes.Buffer
	lw := &lineWriter{max: 8 << 20, each: func(ln []byte) {
		if keep.Len() < 2<<20 {
			switch {
			case isTextOrError(ln):
				keep.Write(ln)
				keep.WriteByte('\n')
			case isToolEvent(ln): // openCodeTexts drops what the model said before its last tool call
				keep.WriteString(`{"type":"tool_use"}` + "\n")
			}
		}
		each(ln)
	}}
	err := runPiped(cmd, lw, stderr)
	lw.Flush()
	return keep.Bytes(), err
}

// isTextOrError: a cheap pre-check (no JSON parsing) for the events openCodeText reads.
func isTextOrError(ln []byte) bool {
	for _, k := range []string{`"type":"text"`, `"type": "text"`, `"type":"error"`, `"type": "error"`} {
		if bytes.Contains(ln, []byte(k)) {
			return true
		}
	}
	return false
}

// isToolEvent: a tool call event of `opencode run --format json`.
func isToolEvent(ln []byte) bool {
	for _, k := range []string{`"type":"tool_use"`, `"type": "tool_use"`, `"type":"tool"`, `"type": "tool"`} {
		if bytes.Contains(ln, []byte(k)) {
			return true
		}
	}
	return false
}

// ocEvent: one parsed line of the opencode event stream.
type ocEvent struct {
	Step      Step
	OK        bool // the step is worth showing
	SessionID string
	ToolID    string
}

func parseOCLine(ln []byte) ocEvent {
	var o struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionID"`
		Part      struct {
			ID     string `json:"id"`
			CallID string `json:"callID"`
			Text   string `json:"text"`
			Tool   string `json:"tool"`
			State  struct {
				Input map[string]any `json:"input"`
			} `json:"state"`
		} `json:"part"`
	}
	if json.Unmarshal(ln, &o) != nil {
		return ocEvent{}
	}
	ev := ocEvent{SessionID: o.SessionID}
	switch o.Type {
	case "text":
		if t := strings.TrimSpace(o.Part.Text); t != "" {
			ev.Step, ev.OK = Step{Text: t}, true
		}
	case "tool_use", "tool":
		ev.ToolID = o.Part.CallID
		if ev.ToolID == "" {
			ev.ToolID = o.Part.ID
		}
		ev.Step, ev.OK = Step{Tool: o.Part.Tool, Input: o.Part.State.Input}, true
	}
	return ev
}

// openCodeProgress: the step of an `opencode run --format json` event (ok=false: not worth showing).
func openCodeProgress(ln []byte) (Step, bool) {
	var o struct {
		Type string `json:"type"`
		Part struct {
			Text  string `json:"text"`
			Tool  string `json:"tool"`
			State struct {
				Input map[string]any `json:"input"`
			} `json:"state"`
		} `json:"part"`
	}
	if json.Unmarshal(ln, &o) != nil {
		return Step{}, false
	}
	switch o.Type {
	case "text":
		if t := strings.TrimSpace(o.Part.Text); t != "" {
			return Step{Text: t}, true
		}
	case "tool_use", "tool":
		return Step{Tool: o.Part.Tool, Input: o.Part.State.Input}, true
	}
	return Step{}, false
}

// openCodeText: the reply of `opencode run --format json` and the error, if any (see openCodeTexts).
func openCodeText(b []byte) (text, errText string) {
	final, _, errs := openCodeTexts(b)
	return final, errs
}

// openCodeTexts: the final reply (the text written after the last tool call: what a model says
// between its calls, "let me read…", is narration), everything it said, and the errors. A run that
// ended on a tool call has no final text: then the final reply is all of it.
func openCodeTexts(b []byte) (final, all, errText string) {
	var every, tail, errs []string
	for _, ln := range strings.Split(string(b), "\n") {
		var o struct {
			Type string `json:"type"`
			Part struct {
				Text string `json:"text"`
			} `json:"part"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(ln)), &o) != nil {
			continue
		}
		switch o.Type {
		case "text":
			if t := strings.TrimSpace(o.Part.Text); t != "" {
				every = append(every, t)
				tail = append(tail, t)
			}
		case "tool_use", "tool":
			tail = nil
		case "error":
			errs = append(errs, o.Error.Message)
		}
	}
	all = strings.Join(every, "\n\n")
	final = strings.Join(tail, "\n\n")
	if final == "" {
		final = all
	}
	return final, all, strings.Join(errs, "; ")
}

// OpenCodeInfo: the opencode CLI as a provider (version, path, where its key comes from).
func OpenCodeInfo(root string) (installed bool, path, version, keySource string) {
	bin, err := exec.LookPath("opencode")
	if err != nil {
		_, keySource = OpenCodeKey(root)
		return false, "", "", keySource
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if b, err := exec.CommandContext(ctx, bin, "--version").Output(); err == nil {
		version = strings.TrimPrefix(strings.TrimSpace(string(b)), "opencode ")
	}
	_, keySource = OpenCodeKey(root)
	return true, bin, version, keySource
}

// OpenCodeAsk: a one-shot prompt to an OpenCode model ("provider/model") from a background helper.
func OpenCodeAsk(model, prompt string, timeout time.Duration) (string, error) {
	out, failed := runOpenCode(os.TempDir(), model, prompt, true, timeout)
	if failed {
		return "", errors.New(out)
	}
	return out, nil
}

// OpenCodeHasModel: whether `opencode models` still lists the model. Unknown (no list) counts as yes.
func OpenCodeHasModel(model string) bool {
	l := OpenCodeModels()
	if len(l) == 0 {
		return true
	}
	for _, m := range l {
		if m == model || m == ResolveOpenCodeModel(model) {
			return true
		}
	}
	return false
}
