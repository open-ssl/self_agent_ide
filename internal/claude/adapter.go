package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"selfide/internal/imgctx"
	"strings"
	"sync"
	"syscall"
	"time"

	"selfide/internal/store"
)

type ProviderInfo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Installed     bool    `json:"installed"`
	Version       *string `json:"version"`
	Path          *string `json:"path"`
	Account       *string `json:"account"`
	Plan          *string `json:"plan"`
	LoggedIn      bool    `json:"loggedIn"`
	Error         string  `json:"error,omitempty"`
	LatestVersion *string `json:"latestVersion,omitempty"`
	CheckedAt     int64   `json:"checkedAt"`
	Binary        string  `json:"binary,omitempty"`
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type ExecResult struct {
	Stdout, Stderr string
	Code           int
}

// Exec runs a command with a timeout; never returns an error, the code says it all.
func Exec(ctx context.Context, timeout time.Duration, stdin string, name string, args ...string) ExecResult {
	return ExecEnv(ctx, timeout, stdin, nil, name, args...)
}

// ExecEnv is Exec with extra environment variables.
func ExecEnv(ctx context.Context, timeout time.Duration, stdin string, env []string, name string, args ...string) ExecResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() > 0 {
			code = ee.ExitCode()
		}
	}
	return ExecResult{out.String(), errb.String(), code}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// FindBinary: configured path, PATH (login PATH is loaded at startup), common install dirs.
func FindBinary(configured string) string {
	if configured != "" && exists(configured) {
		return configured
	}
	home := store.Home()
	dirs := append(filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, ".claude/local"), filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin")
	names := []string{"claude"}
	if runtime.GOOS == "windows" {
		names = []string{"claude.exe", "claude.cmd", "claude"}
		dirs = append(dirs, filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links"), filepath.Join(os.Getenv("APPDATA"), "npm"))
	}
	for _, d := range dirs {
		for _, n := range names {
			if p := filepath.Join(d, n); d != "" && exists(p) {
				return p
			}
		}
	}
	return ""
}

func SafeSettingsPath() string { return filepath.Join(store.AppDir(), "hooks", "safe-settings.json") }

// ensureSafeSettings writes the hook config: the IDE binary itself runs as the PreToolUse hook.
// selfBinary: the IDE binary that runs as a hook (SELF_IDE_SELF overrides it in tests).
func selfBinary() (string, error) {
	if s := os.Getenv("SELF_IDE_SELF"); s != "" {
		return s, nil
	}
	return os.Executable()
}

func ensureSafeSettings() (string, error) {
	self, err := selfBinary()
	if err != nil {
		return "", err
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	cmd := q(self) + " --safe-hook"
	p := SafeSettingsPath()
	return p, store.WriteJSON(p, map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "Bash|Edit|Write|MultiEdit|NotebookEdit",
		// Long: the hook may wait for the user to answer a live approval in the chat.
		"hooks": []any{map[string]any{"type": "command", "command": cmd, "timeout": 3600}},
	}}}})
}

type Adapter struct {
	configured func() string
	safeMu     sync.Mutex
	safePath   string
	mu         sync.Mutex
	bin        string
}

// safeSettings writes the Safe hook config once; a failure (e.g. no free file descriptors) is
// not cached, so the next turn tries again.
func (a *Adapter) safeSettings() (string, error) {
	a.safeMu.Lock()
	defer a.safeMu.Unlock()
	if a.safePath != "" {
		return a.safePath, nil
	}
	p, err := ensureSafeSettings()
	if err != nil {
		return "", err
	}
	a.safePath = p
	return p, nil
}

func NewAdapter(configured func() string) *Adapter { return &Adapter{configured: configured} }

func (a *Adapter) Binary() (string, error) {
	b := FindBinary(a.configured())
	a.mu.Lock()
	a.bin = b
	a.mu.Unlock()
	if b == "" {
		return "", errors.New("Claude Code CLI not found. Install it (npm i -g @anthropic-ai/claude-code) or set the path in Settings.")
	}
	return b, nil
}

var verRe = regexp.MustCompile(`([\d.]+)`)

func (a *Adapter) Detect() ProviderInfo {
	info := ProviderInfo{ID: "claude", Name: "Claude Code", CheckedAt: time.Now().UnixMilli()}
	ResetModels()
	bin, err := a.Binary()
	if err != nil {
		info.Error = err.Error()
		return info
	}
	var ver, auth ExecResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); ver = Exec(context.Background(), 15*time.Second, "", bin, "--version") }()
	go func() {
		defer wg.Done()
		auth = Exec(context.Background(), 15*time.Second, "", bin, "auth", "status", "--json")
	}()
	wg.Wait()
	info.Installed, info.Path = true, &bin
	if m := verRe.FindStringSubmatch(ver.Stdout); m != nil {
		info.Version = &m[1]
	}
	var st map[string]any
	if json.Unmarshal([]byte(auth.Stdout), &st) == nil {
		info.LoggedIn, _ = st["loggedIn"].(bool)
		info.Account = ptr(str(st["email"]))
		info.Plan = ptr(str(st["subscriptionType"]))
	} else {
		info.Error = "Failed to get auth status. Run `claude auth login` in the terminal."
	}
	return info
}

// AuthStatus returns the raw `claude auth status --json` object (nil on failure).
func (a *Adapter) AuthStatus(bin string) map[string]any {
	r := Exec(context.Background(), 15*time.Second, "", bin, "auth", "status", "--json")
	var st map[string]any
	if json.Unmarshal([]byte(r.Stdout), &st) != nil {
		return nil
	}
	return st
}

func (a *Adapter) CheckUpdate() *string {
	r := Exec(context.Background(), 20*time.Second, "", "npm", "view", "@anthropic-ai/claude-code", "version")
	if r.Code != 0 {
		return nil
	}
	return ptr(strings.TrimSpace(r.Stdout))
}

func (a *Adapter) Update() (string, error) {
	bin, err := a.Binary()
	if err != nil {
		return "", err
	}
	r := Exec(context.Background(), 3*time.Minute, "", bin, "update")
	out := strings.TrimSpace(r.Stdout + r.Stderr)
	if out == "" {
		if r.Code == 0 {
			out = "Done"
		} else {
			out = fmt.Sprintf("Error (code %d)", r.Code)
		}
	}
	return out, nil
}

func (a *Adapter) ArgsPreview(m Mode, extra []string) []string {
	return a.ArgsPreviewCtx(m, ArgsContext{ExtraAllowedTools: extra})
}

func (a *Adapter) ArgsPreviewCtx(m Mode, ctx ArgsContext) []string {
	if m.UsesSafeGuard() {
		ctx.SafeSettingsPath = SafeSettingsPath()
	}
	args, _, err := BuildArgs(m, ctx)
	if err != nil {
		return []string{}
	}
	return args
}

type TurnOptions struct {
	Cwd               string
	Prompt            string
	Mode              Mode
	SessionID         string
	ExtraAllowedTools []string
	MCPConfigPath     string
	// MemoryServer: MCP server used as long-term memory ("" = none).
	MemoryServer string
	// Env: the workspace's environment (accounts, secrets).
	Env            map[string]string
	EnabledPlugins []string
	MCPInline      string
	ClaudeAI       bool
	DenyMCP        []string
	PluginDir      string
	PluginDirs     []string
	ExtraSystem    string
	ExtraTools     []string
	EditOnly       string
	// ModeGuard: see ArgsContext.ModeGuard.
	ModeGuard *ModeGuard
	Schema    *[]string
	Model     string
	Effort    string
	AddDirs   []string
	// MemoryInstructions is appended to the system prompt (empty = memory off).
	MemoryInstructions string
	// Images: limits of the image Read hook (Enabled=false: no hook).
	Images   imgctx.Options
	OnEvent  func(Event)
	OnStderr func(string)
}

// Turn is a running `claude -p` process.
type Turn struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	killed bool
	done   chan struct{}
	Code   *int // nil = killed/interrupted without exit code
	Err    error
}

func (t *Turn) Done() <-chan struct{} { return t.done }

// StartTurn runs fn as a turn without a process (tests, fake providers); fn returns the exit code.
func StartTurn(fn func() int) *Turn {
	t := &Turn{done: make(chan struct{})}
	go func() {
		defer close(t.done)
		code := fn()
		t.Code = &code
	}()
	return t
}

// RunCmdTurn runs another backend's process as a turn (same Interrupt: SIGINT, then SIGKILL).
// build makes the command (nil error) or fails the turn; every non-empty stdout line goes to
// onLine; finish runs after the process exited with its code (-1 = killed by a signal).
func RunCmdTurn(build func() (*exec.Cmd, error), onLine func(string), onStderr func(string), finish func(code int)) *Turn {
	t := &Turn{done: make(chan struct{})}
	go func() {
		defer close(t.done)
		cmd, err := build()
		if err != nil {
			t.Err = err
			return
		}
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		t.mu.Lock()
		if t.killed {
			t.mu.Unlock()
			return
		}
		t.cmd = cmd
		err = cmd.Start()
		t.mu.Unlock()
		if err != nil {
			onStderr(err.Error())
			one := 1
			t.Code = &one
			return
		}
		go func() {
			b := make([]byte, 4096)
			for {
				n, err := stderr.Read(b)
				if n > 0 {
					onStderr(string(b[:n]))
				}
				if err != nil {
					return
				}
			}
		}()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" {
				onLine(l)
			}
		}
		err = cmd.Wait()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		if finish != nil {
			finish(code)
		}
		if code >= 0 {
			t.Code = &code
		}
	}()
	return t
}

// Interrupt sends SIGINT, escalating to SIGKILL after 3s.
func (t *Turn) Interrupt() {
	t.mu.Lock()
	t.killed = true
	cmd := t.cmd
	t.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGINT)
	go func() {
		select {
		case <-t.done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()
}

func userMessage(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
	return string(b) + "\n"
}

func (a *Adapter) RunTurn(o TurnOptions) *Turn {
	t := &Turn{done: make(chan struct{})}
	go func() {
		defer close(t.done)
		bin, err := a.Binary()
		if err != nil {
			t.Err = err
			return
		}
		ctx := ArgsContext{SessionID: o.SessionID, ExtraAllowedTools: o.ExtraAllowedTools, MCPConfigPath: o.MCPConfigPath, Model: o.Model, Effort: o.Effort, AddDirs: o.AddDirs, MemoryInstructions: o.MemoryInstructions,
			DisabledPlugins: UserPlugins(o.Env["CLAUDE_CONFIG_DIR"]), MemoryMCPConfig: MCPServerConfigFile(o.MemoryServer, o.Cwd),
			EnabledPlugins: o.EnabledPlugins, MCPInline: o.MCPInline, ClaudeAI: o.ClaudeAI, DenyMCP: o.DenyMCP, PluginDir: o.PluginDir, PluginDirs: o.PluginDirs, ExtraSystem: o.ExtraSystem, ExtraTools: o.ExtraTools, EditOnly: o.EditOnly, ModeGuard: o.ModeGuard, Schema: o.Schema}
		ctx.ExtraSystem = joinSystem(ctx.ExtraSystem, projectAgentsMD(o.Cwd))
		if ctx.ModeGuard == nil && o.Mode.Supervisor {
			// A supervisor mode: the guard hook routes subagents to the mode's tiers.
			ctx.ModeGuard = &ModeGuard{Label: o.Mode.Label}
		}
		if ctx.ModeGuard != nil {
			if self, err := selfBinary(); err == nil {
				ctx.ModeGuardHook = "'" + strings.ReplaceAll(self, "'", `'\''`) + "' --mode-guard"
			}
		}
		if o.EditOnly != "" {
			if self, err := selfBinary(); err == nil {
				ctx.EditOnlyHook = "'" + strings.ReplaceAll(self, "'", `'\''`) + "' --edit-only"
			}
		}
		// The Read hook runs in every mode: it also blocks whole-file reads of large text files;
		// image handling inside it follows o.Images.Enabled.
		{
			if self, err := selfBinary(); err == nil {
				ctx.ImageHook = "'" + strings.ReplaceAll(self, "'", `'\''`) + "' --image-hook"
				b, _ := json.Marshal(o.Images)
				ctx.ImageOptions = string(b)
			}
		}
		if o.Mode.UsesSafeGuard() {
			p, err := a.safeSettings()
			if err != nil {
				t.Err = err
				return
			}
			ctx.SafeSettingsPath = p
		}
		args, env, err := BuildArgs(o.Mode, ctx)
		if err != nil {
			t.Err = err
			return
		}
		cmd := exec.Command(bin, args...)
		cmd.Dir = o.Cwd
		cmd.Env = os.Environ()
		for k, v := range o.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.Stdin = strings.NewReader(userMessage(o.Prompt))
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		t.mu.Lock()
		if t.killed {
			t.mu.Unlock()
			return
		}
		t.cmd = cmd
		err = cmd.Start()
		t.mu.Unlock()
		if err != nil {
			o.OnStderr(err.Error())
			one := 1
			t.Code = &one
			return
		}
		go func() {
			b := make([]byte, 4096)
			for {
				n, err := stderr.Read(b)
				if n > 0 {
					o.OnStderr(string(b[:n]))
				}
				if err != nil {
					return
				}
			}
		}()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" {
				for _, e := range ParseLine(l) {
					o.OnEvent(e)
				}
			}
		}
		err = cmd.Wait()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode() // -1 when killed by a signal
			} else {
				code = 1
			}
		}
		if code >= 0 {
			t.Code = &code
		}
	}()
	return t
}

var mcpLine = regexp.MustCompile(`^(.+?):\s.*?-\s*(\S)\s*(.+)$`)

func (a *Adapter) ProbeMCP(cwd string) []MCPServer {
	a.mu.Lock()
	bin := a.bin
	a.mu.Unlock()
	if bin == "" {
		bin = "claude"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "mcp", "list")
	cmd.Dir = cwd
	out, _ := cmd.Output()
	res := []MCPServer{}
	for _, l := range strings.Split(string(out), "\n") {
		m := mcpLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		st := "failed"
		low := strings.ToLower(m[3])
		if strings.Contains(low, "connected") {
			st = "connected"
		} else if strings.Contains(low, "auth") {
			st = "needs-auth"
		}
		res = append(res, MCPServer{Name: m[1], Status: st})
	}
	return res
}

// Ask is a one-shot small request (titles, short hints).
func (a *Adapter) Ask(prompt, model string, timeout time.Duration) (string, error) {
	bin, err := a.Binary()
	if err != nil {
		return "", err
	}
	// Prompt via stdin: a positional argument after `--tools ""` is swallowed by the flag.
	// Bare request: no MCP, skills, plugins, tools or thinking.
	args := []string{"-p", "--model", model, "--output-format", "text", "--no-session-persistence",
		"--strict-mcp-config", "--disable-slash-commands", "--tools", ""}
	if st, _ := settingsJSON(UserPlugins(""), nil, "", ""); st != "" {
		args = append(args, "--settings", st)
	}
	r := ExecEnv(context.Background(), timeout, prompt, []string{"MAX_THINKING_TOKENS=0"}, bin, args...)
	if r.Code != 0 {
		if r.Stderr != "" {
			return "", errors.New(r.Stderr)
		}
		return "", fmt.Errorf("claude exited %d", r.Code)
	}
	return strings.TrimSpace(r.Stdout), nil
}

// ProbeCommands reads the CLI's full slash-command list (bundled, plugin, claude.ai skills) from
// the init event of a run with a model id that does not exist: the API refuses it, so nothing is
// billed, and the process is killed as soon as init arrives.
func (a *Adapter) ProbeCommands(cwd string) []string {
	bin, err := a.Binary()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
		"--max-turns", "1", "--model", "selfide-commands-probe", ".")
	cmd.Dir = cwd
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
	for sc.Scan() {
		var ev struct {
			Type          string   `json:"type"`
			Subtype       string   `json:"subtype"`
			SlashCommands []string `json:"slash_commands"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "system" && ev.Subtype == "init" {
			return ev.SlashCommands
		}
	}
	return nil
}

// MCPLogin signs in to an OAuth MCP server: `claude mcp login` opens the browser and waits for
// the redirect (up to 5 minutes).
func (a *Adapter) MCPLogin(cwd, name string) error {
	bin, err := a.Binary()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// The CLI refuses to sign in without a terminal: run it under a pseudo-terminal (script(1)).
	// It opens the browser and waits for the localhost redirect; stdin stays open, never written.
	cmd := exec.CommandContext(ctx, "/usr/bin/script", "-q", "/dev/null", bin, "mcp", "login", name)
	cmd.Dir = cwd
	stdin, _ := cmd.StdinPipe()
	defer func() {
		if stdin != nil {
			_ = stdin.Close()
		}
	}()
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Couldn't complete") {
		out = ansiRe.ReplaceAll(out, nil)
		if err == nil {
			err = errors.New("sign-in did not complete")
		}
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// SetPluginEnabled turns a Claude Code plugin on or off (`claude plugin enable|disable <id>`).
// name is a plugin id ("mempalace@mempalace"), its namespace, or a plugin MCP server name
// ("plugin:mempalace:mempalace").
func (a *Adapter) SetPluginEnabled(name string, on bool) error {
	bin, err := a.Binary()
	if err != nil {
		return err
	}
	id := name
	if rest, ok := strings.CutPrefix(name, "plugin:"); ok {
		id = strings.SplitN(rest, ":", 2)[0]
	}
	if !strings.Contains(id, "@") {
		if full, ok := PluginIDs()[id]; ok {
			id = full
		}
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, bin, "plugin", verb, id).CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// ansiRe strips terminal escapes (colors, hyperlinks) from output captured under a pty.
var ansiRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b\[[0-9;?]*[A-Za-z]`)

// projectAgentsMD: the project's AGENTS.md as system text. The claude CLI reads only CLAUDE.md,
// so without this the agent never sees what the project keeps in AGENTS.md (host tables, rules).
// Skipped when CLAUDE.md already pulls it in.
func projectAgentsMD(cwd string) string {
	if cwd == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(cwd, "AGENTS.md"))
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return ""
	}
	if c, err := os.ReadFile(filepath.Join(cwd, "CLAUDE.md")); err == nil && strings.Contains(string(c), "AGENTS.md") {
		return ""
	}
	const max = 40000
	text := string(b)
	if len(text) > max {
		text = text[:max] + "\n…(truncated)"
	}
	return "Project instructions (AGENTS.md in " + cwd + "):\n\n" + text
}

func joinSystem(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "\n\n" + b
}
