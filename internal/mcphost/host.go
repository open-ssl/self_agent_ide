// Package mcphost keeps each stdio connector (workspace integration) of the IDE running as ONE
// long-lived process owned by the IDE. Agent processes of any backend (Claude Code, OpenCode,
// delegated workers) never start a connector themselves: their MCP config points at
// `Self IDE --mcp-proxy`, a thin pipe to this host over a unix socket. So a connector's sign-in
// (an OAuth redirect to localhost, a token cache) happens once, in a process that outlives the
// turn, and every model shares it. Status is honest: it comes from real traffic and probes, not
// from "the process started".
package mcphost

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Spec: one connector as the host runs it.
type Spec struct {
	Workspace string         `json:"workspace"`
	ID        string         `json:"id"`
	Server    map[string]any `json:"server"` // {command,args,env}
	Probe     *Probe         `json:"probe,omitempty"`
	// IdleStop: seconds without any call after which the process is stopped (0 = never). It starts
	// again on the next use; it is not part of the process identity (Key).
	IdleStop int `json:"idleStop,omitempty"`
}

// Probe: a cheap read-only tool call that proves the connector really works (auth included).
type Probe struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args,omitempty"`
}

// States of a connector.
const (
	StateStopped   = "stopped"    // not started yet (starts on first use, Test or Sign in)
	StateStarting  = "starting"   // process launched, MCP handshake running
	StateRunning   = "running"    // handshake ok, tools listed; no probe and no real call proved auth yet
	StateOK        = "ok"         // a probe or a real tool call succeeded
	StateNeedsAuth = "needs-auth" // the server asked for sign-in
	StateError     = "error"      // failed to start, crashed or the probe failed
)

// Status of one connector (sent to the UI).
type Status struct {
	Workspace string `json:"workspace"`
	ID        string `json:"id"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
	AuthURL   string `json:"authUrl,omitempty"`
	Tools     int    `json:"tools"`
	Managed   bool   `json:"managed"` // false: remote (url) connector, not hosted here
	CheckedAt int64  `json:"checkedAt,omitempty"`
}

// Key: identity of a hosted process (workspace, id and the exact server config).
func Key(s Spec) string {
	b, _ := json.Marshal(s.Server) // map keys are sorted: canonical
	h := sha256.Sum256(append([]byte(s.Workspace+"/"+s.ID+"\n"), b...))
	return s.Workspace + "/" + s.ID + "#" + hex.EncodeToString(h[:6])
}

// Hostable: a stdio server (remote url servers are dialled by the agent CLI itself).
func Hostable(server map[string]any) bool {
	cmd, _ := server["command"].(string)
	url, _ := server["url"].(string)
	return cmd != "" && url == ""
}

// Host owns the connector processes.
type Host struct {
	Sock string
	// Env: the workspace's process env (accounts, Keychain secrets) for a connector.
	Env func(workspace string) map[string]string
	// OnStatus: called on every status change.
	OnStatus func(Status)
	// OpenURL opens a sign-in link in the browser.
	OpenURL func(string)

	mu    sync.Mutex
	procs map[string]*proc
	ln    net.Listener
}

// Listen starts serving proxies on h.Sock.
func (h *Host) Listen() error {
	_ = os.Remove(h.Sock)
	ln, err := net.Listen("unix", h.Sock)
	if err != nil {
		return err
	}
	_ = os.Chmod(h.Sock, 0o600)
	h.mu.Lock()
	h.ln = ln
	if h.procs == nil {
		h.procs = map[string]*proc{}
	}
	h.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return nil
}

// Close stops every connector.
func (h *Host) Close() {
	h.mu.Lock()
	if h.ln != nil {
		_ = h.ln.Close()
	}
	ps := h.procs
	h.procs = map[string]*proc{}
	h.mu.Unlock()
	for _, p := range ps {
		p.stop()
	}
	_ = os.Remove(h.Sock)
}

// Status of spec without starting it.
func (h *Host) Status(s Spec) Status {
	if !Hostable(s.Server) {
		return Status{Workspace: s.Workspace, ID: s.ID, State: StateRunning, Managed: false,
			Detail: "Remote connector: the agent CLI connects to it directly"}
	}
	h.mu.Lock()
	p := h.procs[Key(s)]
	h.mu.Unlock()
	if p == nil {
		return Status{Workspace: s.Workspace, ID: s.ID, State: StateStopped, Managed: true}
	}
	return p.status()
}

// Sync stops processes whose spec is no longer wanted (a removed or edited connector).
func (h *Host) Sync(want []Spec) {
	keep := map[string]bool{}
	for _, s := range want {
		keep[Key(s)] = true
	}
	h.mu.Lock()
	var drop []*proc
	for k, p := range h.procs {
		if !keep[k] {
			drop = append(drop, p)
			delete(h.procs, k)
		}
	}
	h.mu.Unlock()
	for _, p := range drop {
		p.stop()
	}
}

// Check starts the connector if needed and runs its probe (or lists tools). Returns the status.
func (h *Host) Check(ctx context.Context, s Spec) Status {
	p, err := h.get(ctx, s)
	if err != nil {
		return h.Status(s)
	}
	p.probe(ctx)
	return p.status()
}

// SignIn makes the connector ask for sign-in in its own long-lived process: the probe call makes
// a server with built-in OAuth start the flow (it opens the browser itself and receives the
// redirect on localhost); a sign-in link the server only prints is opened here.
func (h *Host) SignIn(ctx context.Context, s Spec) Status {
	p, err := h.get(ctx, s)
	if err != nil {
		return h.Status(s)
	}
	p.probe(ctx)
	st := p.status()
	if st.State == StateNeedsAuth && st.AuthURL != "" && !p.selfOpened() && h.OpenURL != nil {
		h.OpenURL(st.AuthURL)
	}
	return st
}

// Restart stops the connector and starts it again.
func (h *Host) Restart(ctx context.Context, s Spec) Status {
	h.mu.Lock()
	k := Key(s)
	p := h.procs[k]
	delete(h.procs, k)
	h.mu.Unlock()
	if p != nil {
		p.stop()
	}
	return h.Check(ctx, s)
}

func (h *Host) get(ctx context.Context, s Spec) (*proc, error) {
	if !Hostable(s.Server) {
		return nil, errors.New("not a stdio connector")
	}
	k := Key(s)
	h.mu.Lock()
	if h.procs == nil {
		h.procs = map[string]*proc{}
	}
	p := h.procs[k]
	if p == nil || p.dead() {
		p = &proc{spec: s, host: h, pending: map[int64]chan rpcMsg{}, st: Status{Workspace: s.Workspace, ID: s.ID, State: StateStopped, Managed: true}}
		h.procs[k] = p
	}
	h.mu.Unlock()
	return p, p.ensure(ctx)
}

// ---- one connector process ----

type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type proc struct {
	spec Spec
	host *Host

	startMu sync.Mutex // one start at a time
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   interface{ Write([]byte) (int, error) }
	exited  chan struct{}
	init    json.RawMessage // initialize result, replayed to every proxy client
	nextID  int64
	pending map[int64]chan rpcMsg
	st      Status
	stderr  []string
	opened  bool // the server said it opened the browser itself
	lastUse time.Time
	idled   bool // stopped by the idle timer: shown as stopped, not as a crash
}

func (p *proc) status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.st
}

func (p *proc) selfOpened() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opened
}

func (p *proc) dead() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited == nil {
		return false
	}
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (p *proc) set(f func(*Status)) {
	p.mu.Lock()
	f(&p.st)
	p.st.CheckedAt = time.Now().UnixMilli()
	st := p.st
	p.mu.Unlock()
	if p.host.OnStatus != nil {
		p.host.OnStatus(st)
	}
}

func (p *proc) ensure(ctx context.Context) error {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	p.mu.Lock()
	running := p.cmd != nil && p.init != nil
	p.mu.Unlock()
	if running && !p.dead() {
		return nil
	}
	return p.start(ctx)
}

func (p *proc) start(ctx context.Context) error {
	srv := p.spec.Server
	command, _ := srv["command"].(string)
	var args []string
	if a, ok := srv["args"].([]any); ok {
		for _, x := range a {
			args = append(args, fmt.Sprint(x))
		}
	}
	cmd := exec.Command(command, args...)
	env := os.Environ()
	if p.host.Env != nil {
		for k, v := range p.host.Env(p.spec.Workspace) {
			env = append(env, k+"="+v)
		}
	}
	if e, ok := srv["env"].(map[string]any); ok {
		for k, v := range e {
			env = append(env, k+"="+fmt.Sprint(v))
		}
	}
	cmd.Env = env
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return p.fail(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return p.fail(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return p.fail(err)
	}
	p.set(func(s *Status) {
		*s = Status{Workspace: p.spec.Workspace, ID: p.spec.ID, State: StateStarting, Managed: true}
	})
	if err := cmd.Start(); err != nil {
		return p.fail(err)
	}
	exited := make(chan struct{})
	p.mu.Lock()
	p.cmd, p.stdin, p.exited, p.init, p.stderr, p.opened = cmd, stdin, exited, nil, nil, false
	p.pending = map[int64]chan rpcMsg{}
	p.mu.Unlock()
	go p.readErr(stderr)
	go p.read(stdout)
	go func() {
		err := cmd.Wait()
		close(exited)
		p.mu.Lock()
		for id, ch := range p.pending {
			close(ch)
			delete(p.pending, id)
		}
		tail := strings.Join(p.stderr, "\n")
		p.mu.Unlock()
		msg := "The connector process exited"
		if err != nil {
			msg += ": " + err.Error()
		}
		if tail != "" {
			msg += "\n" + tail
		}
		p.mu.Lock()
		idled := p.idled
		p.idled = false
		p.mu.Unlock()
		if idled {
			p.set(func(s *Status) {
				*s = Status{Workspace: p.spec.Workspace, ID: p.spec.ID, State: StateStopped, Managed: true}
			})
			return
		}
		p.set(func(s *Status) { s.State, s.Detail, s.Tools = StateError, msg, 0 })
	}()
	if p.spec.IdleStop > 0 {
		go p.watchIdle(exited, time.Duration(p.spec.IdleStop)*time.Second)
	}

	// Handshake: a first start may download the server (uvx/npx), give it time.
	hctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	res, err := p.call(hctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{"roots": map[string]any{"listChanged": false}},
		"clientInfo":      map[string]any{"name": "self-ide", "version": "1"},
	})
	if err != nil {
		p.stop()
		return p.fail(fmt.Errorf("MCP handshake failed: %w", err))
	}
	p.mu.Lock()
	p.init = res
	p.mu.Unlock()
	p.notify("notifications/initialized", nil)
	n := 0
	if tl, err := p.call(hctx, "tools/list", map[string]any{}); err == nil {
		var r struct {
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.Unmarshal(tl, &r)
		n = len(r.Tools)
	}
	p.set(func(s *Status) {
		s.State, s.Tools, s.Detail = StateRunning, n, "Started; sign-in not verified yet"
	})
	return nil
}

func (p *proc) fail(err error) error {
	p.set(func(s *Status) { s.State, s.Detail = StateError, err.Error() })
	return err
}

// watchIdle stops the process after d without a call and without calls in flight.
func (p *proc) watchIdle(exited chan struct{}, d time.Duration) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-exited:
			return
		case <-t.C:
		}
		p.mu.Lock()
		idle := len(p.pending) == 0 && !p.lastUse.IsZero() && time.Since(p.lastUse) > d
		if idle {
			p.idled = true
		}
		p.mu.Unlock()
		if idle {
			p.stop()
			return
		}
	}
}

func (p *proc) stop() {
	p.mu.Lock()
	cmd := p.cmd
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (p *proc) readErr(r interface{ Read([]byte) (int, error) }) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		ln := strings.TrimSpace(ansi.ReplaceAllString(sc.Text(), ""))
		if ln == "" {
			continue
		}
		p.mu.Lock()
		p.stderr = append(p.stderr, ln)
		if len(p.stderr) > 20 {
			p.stderr = p.stderr[len(p.stderr)-20:]
		}
		p.mu.Unlock()
	}
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func (p *proc) read(r interface{ Read([]byte) (int, error) }) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m rpcMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0: // a request from the server
			p.answerServer(m)
		case m.Method != "": // a notification: not forwarded
		default:
			var id int64
			if json.Unmarshal(m.ID, &id) != nil {
				continue
			}
			p.mu.Lock()
			ch := p.pending[id]
			delete(p.pending, id)
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

// answerServer: the host is the MCP client; it has no roots, sampling or elicitation.
func (p *proc) answerServer(m rpcMsg) {
	var out map[string]any
	switch m.Method {
	case "ping":
		out = map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}}
	case "roots/list":
		out = map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"roots": []any{}}}
	default:
		out = map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not supported by Self IDE"}}
	}
	p.write(out)
}

func (p *proc) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdin == nil {
		return errors.New("connector is not running")
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *proc) notify(method string, params any) {
	m := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		m["params"] = params
	}
	_ = p.write(m)
}

// raw sends a request and returns the whole response message.
func (p *proc) raw(ctx context.Context, method string, params json.RawMessage) (rpcMsg, error) {
	ch := make(chan rpcMsg, 1)
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	p.lastUse = time.Now()
	p.mu.Unlock()
	m := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if len(params) > 0 {
		m["params"] = params
	}
	if err := p.write(m); err != nil {
		return rpcMsg{}, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return rpcMsg{}, errors.New("connector process exited")
		}
		return r, nil
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return rpcMsg{}, ctx.Err()
	}
}

func (p *proc) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	b, _ := json.Marshal(params)
	r, err := p.raw(ctx, method, b)
	if err != nil {
		return nil, err
	}
	if len(r.Error) > 0 && string(r.Error) != "null" {
		return nil, fmt.Errorf("%s", r.Error)
	}
	return r.Result, nil
}

// probe: the spec's probe tool, else a fresh tools/list (proves only that the server answers).
func (p *proc) probe(ctx context.Context) {
	if p.spec.Probe == nil || p.spec.Probe.Tool == "" {
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, err := p.call(pctx, "tools/list", map[string]any{}); err != nil {
			p.set(func(s *Status) { s.State, s.Detail = StateError, err.Error() })
			return
		}
		p.set(func(s *Status) {
			if s.State != StateOK && s.State != StateNeedsAuth {
				s.State, s.Detail = StateRunning, "Answers; no probe set, so sign-in is verified by the first real tool call"
			}
		})
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	args := p.spec.Probe.Args
	if args == nil {
		args = map[string]any{}
	}
	res, err := p.call(pctx, "tools/call", map[string]any{"name": p.spec.Probe.Tool, "arguments": args})
	if err != nil {
		p.set(func(s *Status) { s.State, s.Detail = StateError, "Probe "+p.spec.Probe.Tool+" failed: "+err.Error() })
		return
	}
	p.observe(res, true)
}

// observe updates the status from a tools/call result (real traffic or a probe).
func (p *proc) observe(result json.RawMessage, isProbe bool) {
	var r struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(result, &r) != nil {
		return
	}
	var text strings.Builder
	for _, c := range r.Content {
		text.WriteString(c.Text)
		text.WriteString("\n")
	}
	t := text.String()
	if url, ok := AuthRequest(t, r.IsError); ok {
		self := strings.Contains(strings.ToLower(t), "automatically opened")
		p.mu.Lock()
		p.opened = self
		p.mu.Unlock()
		p.set(func(s *Status) {
			s.State, s.AuthURL = StateNeedsAuth, url
			s.Detail = "Sign-in required: click Sign in, finish it in the browser, then Check"
		})
		return
	}
	if r.IsError {
		if isProbe {
			p.set(func(s *Status) { s.State, s.Detail = StateError, "Probe failed: "+clip(t, 400) })
		}
		return
	}
	p.set(func(s *Status) {
		s.State, s.AuthURL = StateOK, ""
		if isProbe {
			s.Detail = "Probe " + p.spec.Probe.Tool + " succeeded"
		} else {
			s.Detail = "Last tool call succeeded"
		}
	})
}

var urlRe = regexp.MustCompile(`https?://[^\s)\]"'<>*]+`)

var authMarkers = []string{"action required", "authentication needed", "authentication required", "authorization url",
	"not authenticated", "please authenticate", "sign in required", "login required", "re-authenticate", "invalid_grant"}

// AuthRequest: the tool result asks the user to sign in; url = the sign-in link when there is one.
func AuthRequest(text string, isError bool) (string, bool) {
	low := strings.ToLower(text)
	hit := slices.ContainsFunc(authMarkers, func(m string) bool { return strings.Contains(low, m) })
	if !hit {
		return "", false
	}
	// A successful result merely mentioning these words (a document about auth) is not a request.
	if !isError && !strings.Contains(low, "action required") && !strings.Contains(low, "authorization url") {
		return "", false
	}
	for _, u := range urlRe.FindAllString(text, -1) {
		lu := strings.ToLower(u)
		if strings.Contains(lu, "auth") || strings.Contains(lu, "login") || strings.Contains(lu, "oauth") {
			return u, true
		}
	}
	return "", true
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// ---- proxy connections ----

// Hello: the first line a proxy sends.
type Hello struct {
	Spec Spec `json:"spec"`
}

func (h *Host) serve(c net.Conn) {
	defer c.Close()
	rd := bufio.NewReader(c)
	line, err := rd.ReadBytes('\n')
	if err != nil {
		return
	}
	var hello Hello
	if json.Unmarshal(line, &hello) != nil {
		return
	}
	var wmu sync.Mutex
	send := func(v any) {
		b, _ := json.Marshal(v)
		wmu.Lock()
		_, _ = c.Write(append(b, '\n'))
		wmu.Unlock()
	}
	reply := func(id json.RawMessage, result json.RawMessage, rerr json.RawMessage) {
		m := map[string]any{"jsonrpc": "2.0", "id": id}
		if len(rerr) > 0 && string(rerr) != "null" {
			m["error"] = rerr
		} else {
			if len(result) == 0 {
				result = json.RawMessage("{}")
			}
			m["result"] = result
		}
		send(m)
	}
	fail := func(id json.RawMessage, msg string) {
		e, _ := json.Marshal(map[string]any{"code": -32000, "message": msg})
		reply(id, nil, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := bufio.NewScanner(rd)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m rpcMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Method == "" || len(m.ID) == 0 {
			continue // notifications and responses from the client are not forwarded
		}
		go func(m rpcMsg) {
			p, err := h.get(ctx, hello.Spec)
			if err != nil {
				fail(m.ID, "Connector "+hello.Spec.ID+" is not running in Self IDE: "+err.Error()+". Open Settings → Workspaces → Integrations to check it.")
				return
			}
			if m.Method == "initialize" {
				p.mu.Lock()
				res := p.init
				p.mu.Unlock()
				reply(m.ID, res, nil)
				return
			}
			r, err := p.raw(ctx, m.Method, m.Params)
			if err != nil {
				fail(m.ID, err.Error())
				return
			}
			if m.Method == "tools/call" && len(r.Result) > 0 {
				p.observe(r.Result, false)
			}
			reply(m.ID, r.Result, r.Error)
		}(m)
	}
}

// RunProxy: `Self IDE --mcp-proxy`: pipes stdin/stdout of an agent's MCP client to the IDE's host.
// The spec comes in SELF_IDE_MCP_SPEC, the socket in SELF_IDE_MCP_SOCK.
func RunProxy(stdin *os.File, stdout *os.File) int {
	sock, raw := os.Getenv("SELF_IDE_MCP_SOCK"), os.Getenv("SELF_IDE_MCP_SPEC")
	var spec Spec
	if sock == "" || json.Unmarshal([]byte(raw), &spec) != nil {
		fmt.Fprintln(os.Stderr, "mcp-proxy: SELF_IDE_MCP_SOCK / SELF_IDE_MCP_SPEC are not set")
		return 2
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-proxy: Self IDE connector host is not reachable:", err)
		return 1
	}
	defer c.Close()
	b, _ := json.Marshal(Hello{Spec: spec})
	if _, err := c.Write(append(b, '\n')); err != nil {
		return 1
	}
	done := make(chan struct{})
	var mu sync.Mutex
	var secrets []string
	go func() {
		_ = copyHostToAgent(stdout, c, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), secrets...) })
		close(done)
	}()
	_ = copyAgentToHost(c, stdin, func(u []string) { mu.Lock(); secrets = append(secrets, u...); mu.Unlock() })
	if uc, ok := c.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}
	<-done
	return 0
}

func copyLines(dst interface{ Write([]byte) (int, error) }, src interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 64<<10)
	var n int64
	for {
		k, err := src.Read(buf)
		if k > 0 {
			if _, werr := dst.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
		}
		if err != nil {
			return n, err
		}
	}
}
