package claude

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// MCPEntry is one server from `claude mcp list` (+ scope/type from `claude mcp get`).
type MCPEntry struct {
	Name   string `json:"name"`
	Target string `json:"target"` // command line or URL
	Status string `json:"status"` // connected | needs-auth | failed | unknown
	Group  string `json:"group"`  // user | project | local | claude.ai | plugin | other
	Type   string `json:"type,omitempty"`
}

func (a *Adapter) mcpCmd(ctx context.Context, cwd string, args ...string) (string, error) {
	bin, err := a.Binary()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"mcp"}, args...)...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return string(out), errors.New(msg)
	}
	return string(out), nil
}

func mcpStatus(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "connected") && !strings.Contains(l, "not connected"):
		return "connected"
	case strings.Contains(l, "auth"):
		return "needs-auth"
	case strings.Contains(l, "fail") || strings.Contains(l, "✘") || strings.Contains(l, "error"):
		return "failed"
	}
	return "unknown"
}

var scopeRe = regexp.MustCompile(`(?m)^\s*Scope:\s*(\w+)`)
var typeRe = regexp.MustCompile(`(?m)^\s*Type:\s*(\w+)`)

// MCPList lists servers with live health (the CLI connects to each; takes a few seconds).
func (a *Adapter) MCPList(cwd string) ([]MCPEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := a.mcpCmd(ctx, cwd, "list")
	if err != nil && out == "" {
		return nil, err
	}
	res := []MCPEntry{}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		i := strings.Index(l, ": ")
		j := strings.LastIndex(l, " - ")
		if i <= 0 || j <= i {
			continue
		}
		e := MCPEntry{Name: l[:i], Target: strings.TrimSpace(l[i+2 : j]), Status: mcpStatus(l[j+3:]), Group: "other"}
		switch {
		case strings.HasPrefix(e.Name, "claude.ai "):
			e.Group = "claude.ai"
		case strings.HasPrefix(e.Name, "plugin:"):
			e.Group = "plugin"
		}
		res = append(res, e)
	}
	// Scope and transport of configurable servers (no secrets are read from this output).
	var wg sync.WaitGroup
	for i := range res {
		if res[i].Group != "other" {
			continue
		}
		wg.Add(1)
		go func(e *MCPEntry) {
			defer wg.Done()
			o, _ := a.mcpCmd(ctx, cwd, "get", e.Name)
			if m := scopeRe.FindStringSubmatch(o); m != nil {
				e.Group = strings.ToLower(m[1])
			}
			if m := typeRe.FindStringSubmatch(o); m != nil {
				e.Type = strings.ToLower(m[1])
			}
		}(&res[i])
	}
	wg.Wait()
	return res, nil
}

// MCPAddRequest mirrors the "Add server" form.
type MCPAddRequest struct {
	Name      string   `json:"name"`
	Transport string   `json:"transport"` // stdio | http | sse
	Target    string   `json:"target"`    // command (stdio) or URL
	Args      []string `json:"args"`
	Env       []string `json:"env"`     // KEY=value
	Headers   []string `json:"headers"` // "Name: value"
	Scope     string   `json:"scope"`   // local | user | project
}

var mcpNameRe = regexp.MustCompile(`^[\w.-]+$`)

func (a *Adapter) MCPAdd(cwd string, r MCPAddRequest) error {
	if !mcpNameRe.MatchString(r.Name) {
		return errors.New("Name may contain letters, digits, '.', '_' and '-' only")
	}
	if strings.TrimSpace(r.Target) == "" {
		return errors.New("Command or URL is required")
	}
	args := []string{"add", "-s", orDefault(r.Scope, "local"), "-t", orDefault(r.Transport, "stdio")}
	for _, e := range r.Env {
		if e = strings.TrimSpace(e); e != "" {
			args = append(args, "-e", e)
		}
	}
	for _, h := range r.Headers {
		if h = strings.TrimSpace(h); h != "" {
			args = append(args, "-H", h)
		}
	}
	args = append(args, r.Name)
	if r.Transport == "http" || r.Transport == "sse" {
		args = append(args, r.Target)
	} else {
		args = append(append(args, "--", r.Target), r.Args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := a.mcpCmd(ctx, cwd, args...)
	return err
}

func (a *Adapter) MCPRemove(cwd, name, scope string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"remove", name}
	if scope == "user" || scope == "project" || scope == "local" {
		args = append(args, "-s", scope)
	}
	_, err := a.mcpCmd(ctx, cwd, args...)
	return err
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

var (
	envLineRe = regexp.MustCompile(`(?m)^\s+([A-Z0-9_]+)=(\S+)`)
	urlRe     = regexp.MustCompile(`https?://([A-Za-z0-9.\-]+|\[[0-9a-fA-F:]+\])(?::(\d+))?`)
)

// MCPProbe checks that what a server talks to is reachable, beyond "the process started".
// It dials HOST/PORT pairs from the server's environment and URLs from its command or env
// (e.g. Obsidian's Local REST API behind mcp-obsidian). Only host:port values are used.
// Workspace integrations are not in Claude Code: their config (command, args, env) is probed directly.
func (a *Adapter) MCPProbe(cwd, name string, ws ...map[string]any) (ok bool, detail string, err error) {
	if len(ws) > 0 && ws[0] != nil {
		return probeConfig(ws[0])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := a.mcpCmd(ctx, cwd, "get", name)
	if err != nil {
		return false, "", err
	}
	if mcpStatus(out) != "connected" && !strings.Contains(strings.ToLower(out), "connected") {
		return false, "server is not connected in Claude Code", nil
	}
	env := map[string]string{}
	for _, m := range envLineRe.FindAllStringSubmatch(out, -1) {
		env[m[1]] = m[2]
	}
	return probeTargets(out, env)
}

// probeConfig probes a workspace integration config ({command,args,env} or {type,url,headers}).
func probeConfig(cfg map[string]any) (bool, string, error) {
	if u, _ := cfg["url"].(string); u != "" {
		return probeTargets(u, nil)
	}
	cmd, _ := cfg["command"].(string)
	if strings.TrimSpace(cmd) == "" {
		return false, "integration has no command or url", nil
	}
	line := cmd
	if args, ok := cfg["args"].([]any); ok {
		for _, a := range args {
			if s, ok := a.(string); ok {
				line += " " + s
			}
		}
	}
	env := map[string]string{}
	if m, ok := cfg["env"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				env[k] = s
			}
		}
	}
	return probeTargets(line, env)
}

func probeTargets(text string, env map[string]string) (bool, string, error) {
	var targets []string
	for k, v := range env {
		if !strings.HasSuffix(k, "_HOST") {
			continue
		}
		if port := env[strings.TrimSuffix(k, "_HOST")+"_PORT"]; port != "" {
			targets = append(targets, net.JoinHostPort(v, port))
		}
	}
	for _, m := range urlRe.FindAllStringSubmatch(text, -1) {
		host, port := strings.Trim(m[1], "[]"), m[2]
		if port == "" {
			port = "443"
			if strings.HasPrefix(m[0], "http://") {
				port = "80"
			}
		}
		targets = append(targets, net.JoinHostPort(host, port))
	}
	for _, t := range targets {
		c, err := net.DialTimeout("tcp", t, 2*time.Second)
		if err != nil {
			return false, t + " is not reachable (is the app behind the server running?)", nil
		}
		_ = c.Close()
	}
	return true, "", nil
}
