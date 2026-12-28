package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"selfide/internal/claude"
	"selfide/internal/gitx"
	"selfide/internal/shell"
)

// The post_check is deterministic: no model. After a request that changed files it runs the
// project's cheap checks (build, typecheck, syntax). When one fails and the mode says "fix", the
// lead gets the output as a new turn and the checks run again after it, a few rounds at most.

// maxPostFixRounds: automatic fix turns after failed checks for one request.
const maxPostFixRounds = 2

const (
	postCheckTimeout = 3 * time.Minute // all checks of a round
	postOutputMax    = 4000            // chars of a failed check's output the lead gets
)

// checkCmd: one check to run.
type checkCmd struct {
	Name string
	Dir  string
	Args []string // argv; run directly
	Sh   string   // or a shell line (project config)
}

// postChangedPaths: replaced in tests.
var postChangedPaths = changedPaths

// changedPaths: the files changed since the snapshot (tracked changes and new untracked files).
func changedPaths(root string, base *treeSnap) []string {
	set := map[string]bool{}
	args := []string{"diff", "--name-only"}
	if base != nil && base.rev != "" {
		args = append(args, base.rev)
	}
	if out, err := gitx.Run(root, 10*time.Second, args...); err == nil {
		for _, f := range strings.Split(strings.TrimSpace(out), "\n") {
			if f = strings.TrimSpace(f); f != "" {
				set[f] = true
			}
		}
	}
	for _, f := range untrackedFiles(root) {
		if base == nil || !base.untracked[f] {
			set[f] = true
		}
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// projectChecks: the checks of a project for these changed files. <project>/.self_ide/checks.json
// ({"commands": ["make typecheck", ...]}) replaces the autodetected ones.
func projectChecks(root string, files []string) []checkCmd {
	if len(files) == 0 {
		return nil
	}
	if raw, err := os.ReadFile(filepath.Join(root, ".self_ide", "checks.json")); err == nil {
		var cfg struct {
			Commands []string `json:"commands"`
		}
		if json.Unmarshal(raw, &cfg) == nil {
			var out []checkCmd
			for _, c := range cfg.Commands {
				if c = strings.TrimSpace(c); c != "" {
					out = append(out, checkCmd{Name: c, Dir: root, Sh: c})
				}
			}
			return out
		}
	}
	var out []checkCmd
	var goFiles, tsFiles, pyFiles bool
	var py []string
	for _, f := range files {
		switch strings.ToLower(filepath.Ext(f)) {
		case ".go":
			goFiles = true
		case ".ts", ".tsx":
			tsFiles = true
		case ".py":
			pyFiles = true
			if fileExists(filepath.Join(root, f)) {
				py = append(py, f)
			}
		}
	}
	if goFiles && fileExists(filepath.Join(root, "go.mod")) && onPath("go") {
		out = append(out, checkCmd{Name: "go build", Dir: root, Args: []string{"go", "build", "./..."}})
	}
	if tsFiles && fileExists(filepath.Join(root, "tsconfig.json")) || tsFiles && fileExists(filepath.Join(root, "package.json")) {
		if c, ok := tsCheck(root); ok {
			out = append(out, c)
		}
	}
	if pyFiles && len(py) > 0 && onPath("python3") {
		out = append(out, checkCmd{Name: "python syntax", Dir: root, Args: append([]string{"python3", "-m", "py_compile"}, py...)})
	}
	return out
}

func onPath(name string) bool { _, err := exec.LookPath(name); return err == nil }

// tsCheck: the project's own "typecheck" script, else tsc --noEmit when TypeScript is installed.
func tsCheck(root string) (checkCmd, bool) {
	pm := "npm"
	switch {
	case fileExists(filepath.Join(root, "pnpm-lock.yaml")):
		pm = "pnpm"
	case fileExists(filepath.Join(root, "yarn.lock")):
		pm = "yarn"
	}
	if raw, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(raw, &pkg) == nil && pkg.Scripts["typecheck"] != "" && onPath(pm) {
			args := []string{pm, "run", "typecheck"}
			if pm == "yarn" {
				args = []string{pm, "typecheck"}
			}
			return checkCmd{Name: pm + " typecheck", Dir: root, Args: args}, true
		}
	}
	if fileExists(filepath.Join(root, "node_modules", ".bin", "tsc")) {
		return checkCmd{Name: "tsc", Dir: root, Args: []string{filepath.Join(root, "node_modules", ".bin", "tsc"), "--noEmit"}}, true
	}
	return checkCmd{}, false
}

type checkOutcome struct {
	Name   string
	OK     bool
	Output string
	Took   time.Duration
}

// runChecks runs the checks one after another; they all run even when an earlier one fails.
func runChecks(ctx context.Context, checks []checkCmd) []checkOutcome {
	return runChecksTimeout(ctx, checks, postCheckTimeout)
}

func runChecksTimeout(ctx context.Context, checks []checkCmd, timeout time.Duration) []checkOutcome {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var res []checkOutcome
	for _, c := range checks {
		start := time.Now()
		var cmd *exec.Cmd
		if c.Sh != "" {
			cmd = shell.Command(ctx, "", nil, c.Sh)
		} else {
			cmd = exec.CommandContext(ctx, c.Args[0], c.Args[1:]...)
		}
		cmd.Dir = c.Dir
		cmd.WaitDelay = 2 * time.Second
		out, err := cmd.CombinedOutput()
		o := checkOutcome{Name: c.Name, OK: err == nil, Took: time.Since(start)}
		if err != nil {
			o.Output = strings.TrimSpace(string(out))
			if ctx.Err() != nil {
				o.Output += "\n(timed out)"
			}
			if o.Output == "" {
				o.Output = err.Error()
			}
		}
		res = append(res, o)
	}
	return res
}

func failedChecks(res []checkOutcome) []checkOutcome {
	var f []checkOutcome
	for _, r := range res {
		if !r.OK {
			f = append(f, r)
		}
	}
	return f
}

// tailChars: the end of an output (the errors are at the end), cut at a line.
func tailChars(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	t := string(r[len(r)-max:])
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	return "…\n" + t
}

// checksFixPrompt: what the lead gets when checks failed: just the signal and the output.
func checksFixPrompt(failed []checkOutcome, round int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The automatic checks failed after your changes (fix round %d of %d). Fix exactly these errors, nothing else; never revert changes that were already in the working tree before this request. The checks run again after your fix.\n", round, maxPostFixRounds)
	for _, f := range failed {
		fmt.Fprintf(&b, "\n$ %s\n%s\n", f.Name, tailChars(f.Output, postOutputMax))
	}
	return strings.TrimSpace(b.String())
}

func checksLine(res []checkOutcome) string {
	var parts []string
	var total time.Duration
	for _, r := range res {
		mark := "ok"
		if !r.OK {
			mark = "failed"
		}
		parts = append(parts, r.Name+" "+mark)
		total += r.Took
	}
	return strings.Join(parts, ", ") + fmt.Sprintf(" (%s)", total.Round(time.Second))
}

const (
	testHookTimeout   = 600 * time.Second
	testHookOutputMax = 3000
)

// testHookCommands: the project's tests: checks.json "commands" (optional "timeoutSec"), else autodetected.
func testHookCommands(root string) ([]checkCmd, time.Duration) {
	timeout := testHookTimeout
	if raw, err := os.ReadFile(filepath.Join(root, ".self_ide", "checks.json")); err == nil {
		var cfg struct {
			Commands   []string `json:"commands"`
			TimeoutSec int      `json:"timeoutSec"`
		}
		if json.Unmarshal(raw, &cfg) == nil {
			if cfg.TimeoutSec > 0 {
				timeout = time.Duration(cfg.TimeoutSec) * time.Second
			}
			var out []checkCmd
			for _, c := range cfg.Commands {
				if c = strings.TrimSpace(c); c != "" {
					out = append(out, checkCmd{Name: c, Dir: root, Sh: c})
				}
			}
			return out, timeout
		}
	}
	var out []checkCmd
	if fileExists(filepath.Join(root, "go.mod")) && onPath("go") {
		out = append(out, checkCmd{Name: "go test ./...", Dir: root, Args: []string{"go", "test", "./..."}})
	}
	if raw, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		pm := "npm"
		switch {
		case fileExists(filepath.Join(root, "pnpm-lock.yaml")):
			pm = "pnpm"
		case fileExists(filepath.Join(root, "yarn.lock")):
			pm = "yarn"
		}
		if json.Unmarshal(raw, &pkg) == nil && pkg.Scripts["test"] != "" && onPath(pm) {
			out = append(out, checkCmd{Name: pm + " test", Dir: root, Args: []string{pm, "test"}})
		}
	}
	return out, timeout
}

// testHookMessage runs all existing tests and renders the message for the agent:
// "TEST-HOOK: pass" / "TEST-HOOK: fail" plus the tail of the output.
func testHookMessage(ctx context.Context, root string) string {
	cmds, timeout := testHookCommands(root)
	if len(cmds) == 0 {
		return "TEST-HOOK: pass (no tests found)"
	}
	res := runChecksTimeout(ctx, cmds, timeout)
	failed := failedChecks(res)
	if len(failed) == 0 {
		return "TEST-HOOK: pass\n" + checksLine(res)
	}
	var b strings.Builder
	b.WriteString("TEST-HOOK: fail\n")
	for _, f := range failed {
		fmt.Fprintf(&b, "\n$ %s\n%s\n", f.Name, tailChars(f.Output, testHookOutputMax))
	}
	return strings.TrimSpace(b.String())
}

// runTestHook: after a request of an editing mode without a post_check that changed files, the IDE
// runs the tests itself and hands the result to the agent as the next message (once per request).
func (m *Manager) runTestHook(c *Chat, req SendRequest, md claude.Mode) {
	m.mu.Lock()
	base := c.postBase
	m.mu.Unlock()
	var files []string
	func() {
		defer func() { _ = recover() }()
		files = postChangedPaths(req.ProjectRoot, base)
	}()
	if len(files) == 0 {
		m.runMapOnly(c, req, md)
		return
	}
	msg := testHookMessage(context.Background(), req.ProjectRoot)
	m.mu.Lock()
	if strings.HasPrefix(msg, "TEST-HOOK: fail") {
		m.sysItem(c, "warning", "Tests failed")
	} else {
		m.sysItem(c, "info", "Tests passed")
	}
	interrupted := m.interrupted[c.ID]
	if interrupted && c.Status == "running" {
		m.setStatus(c, "idle")
		m.persist(c, true)
	}
	m.mu.Unlock()
	if interrupted {
		return
	}
	next := SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: req.ModeID, Overrides: req.Overrides, Memory: req.Memory, Vars: req.Vars,
		planContinue: msg, postFixed: true, postRound: maxPostFixRounds}
	if err := m.Send(next); err != nil {
		m.mu.Lock()
		m.sysItem(c, "error", err.Error())
		m.setStatus(c, "error")
		m.mu.Unlock()
	}
}

// runPostCheck: the deterministic check of a finished request. Quiet when nothing changed or the
// project has no checks; on a failure with on_fail "fix" the lead gets the output and one more turn.
func (m *Manager) runPostCheck(c *Chat, req SendRequest, md claude.Mode, onFail string) {
	m.mu.Lock()
	base := c.postBase
	m.mu.Unlock()
	checks := projectChecks(req.ProjectRoot, postChangedPaths(req.ProjectRoot, base))
	var res []checkOutcome
	if len(checks) > 0 {
		res = runChecks(context.Background(), checks)
	}
	failed := failedChecks(res)

	m.mu.Lock()
	if len(res) > 0 {
		if len(failed) == 0 {
			m.sysItem(c, "info", "Checks passed: "+checksLine(res))
		} else {
			m.sysItem(c, "warning", "Checks failed: "+checksLine(res)+"\n"+tailChars(failed[0].Output, 1500))
		}
	}
	if len(failed) > 0 {
		if n := reopenClosedFixes(c); n > 0 {
			m.sysItem(c, "warning", fmt.Sprintf("Corrections reopened: %d (the checks failed after the turn that closed them)", n))
			m.emitFixes(c)
		}
	}
	var next *SendRequest
	toIdle := false
	if len(failed) > 0 && onFail == "fix" && req.postRound < maxPostFixRounds && !m.interrupted[c.ID] {
		next = &SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: req.ModeID, Overrides: req.Overrides, Memory: req.Memory, Vars: req.Vars,
			planContinue: checksFixPrompt(failed, req.postRound+1), postFixed: true, postRound: req.postRound + 1}
	} else if c.Status == "running" {
		toIdle = true
	}
	m.mu.Unlock()
	if toIdle && len(failed) == 0 {
		// The project checks passed: the developed UI is tested through the GUI on the stand (gui_check).
		if fix := m.guiAfterPost(c, req, md, base); fix != nil {
			next, toIdle = fix, false
		}
	}
	if toIdle {
		// The code passed its checks: the system map follows it (a failed check means more edits are coming).
		if len(failed) == 0 {
			m.mapRefresh(c, req, md)
		}
		m.mu.Lock()
		if c.Status == "running" {
			m.setStatus(c, "idle")
			m.persist(c, true)
		}
		m.mu.Unlock()
	}
	if next != nil {
		if err := m.Send(*next); err != nil {
			m.mu.Lock()
			m.sysItem(c, "error", err.Error())
			m.setStatus(c, "error")
			m.mu.Unlock()
		}
	}
}
