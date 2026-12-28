package codex

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"

	"selfide/internal/claude"
)

// Backend runs agent turns whose lead model is a Codex model.
type Backend struct{}

const loginHint = "run `codex login` and sign in with ChatGPT"

func systemText(o claude.TurnOptions) string {
	parts := append([]string{}, claude.SystemRules()...)
	for _, s := range []string{o.MemoryInstructions, o.ExtraSystem} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

// mcpFlags converts the Claude --mcp-config JSON's stdio servers into `-c mcp_servers.*` flags.
func mcpFlags(inline string) []string {
	var cfg struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if inline == "" || json.Unmarshal([]byte(inline), &cfg) != nil {
		return nil
	}
	names := make([]string, 0, len(cfg.Servers))
	for n := range cfg.Servers {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		s := cfg.Servers[n]
		cmd, _ := s["command"].(string)
		if cmd == "" {
			continue
		}
		key := "mcp_servers." + n
		if strings.ContainsAny(n, " .\"") {
			key = "mcp_servers." + strconv.Quote(n)
		}
		out = append(out, "-c", key+".command="+strconv.Quote(cmd))
		if a, ok := s["args"].([]any); ok && len(a) > 0 {
			q := make([]string, 0, len(a))
			for _, x := range a {
				v, _ := x.(string)
				q = append(q, strconv.Quote(v))
			}
			out = append(out, "-c", key+".args=["+strings.Join(q, ",")+"]")
		}
		if env, ok := s["env"].(map[string]any); ok && len(env) > 0 {
			ks := make([]string, 0, len(env))
			for k := range env {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			kv := make([]string, 0, len(ks))
			for _, k := range ks {
				v, _ := env[k].(string)
				kv = append(kv, k+"="+strconv.Quote(v))
			}
			out = append(out, "-c", key+".env={"+strings.Join(kv, ",")+"}")
		}
	}
	return out
}

func args(o claude.TurnOptions, lead string) []string {
	var a []string
	if o.SessionID != "" {
		a = []string{"exec", "resume", o.SessionID, "--json", "--skip-git-repo-check"}
	} else {
		a = []string{"exec", "--json", "--skip-git-repo-check", "-s", "workspace-write"}
	}
	if lead != "" {
		a = append(a, "-m", lead)
	}
	if o.SessionID == "" {
		a = append(a, "-C", o.Cwd)
	}
	a = append(a, mcpFlags(o.MCPInline)...)
	return append(a, "-")
}

// RunTurn runs one `codex exec` turn and reports claude.Event values to o.OnEvent.
func (Backend) RunTurn(o claude.TurnOptions) *claude.Turn {
	lead := ModelID(LeadModel(o.Mode, o.Model))
	p := &Parser{Model: lead}
	var errMu sync.Mutex
	var errBuf strings.Builder
	onStderr := func(s string) {
		errMu.Lock()
		if errBuf.Len() < 4000 {
			errBuf.WriteString(s)
		}
		errMu.Unlock()
		if o.OnStderr != nil {
			o.OnStderr(s)
		}
	}
	emit := func(e claude.Event) {
		if o.OnEvent != nil {
			o.OnEvent(e)
		}
	}
	build := func() (*exec.Cmd, error) {
		bin, ok := Installed()
		if !ok {
			return nil, errors.New("codex CLI is not installed (npm i -g @openai/codex)")
		}
		prompt := o.Prompt
		if o.SessionID == "" {
			if sys := systemText(o); sys != "" {
				prompt = sys + "\n\n" + prompt
			}
		}
		cmd := exec.Command(bin, args(o, lead)...)
		cmd.Dir = o.Cwd
		cmd.Env = os.Environ()
		for k, v := range o.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.Stdin = strings.NewReader(prompt)
		return cmd, nil
	}
	return claude.RunCmdTurn(build, func(l string) {
		for _, e := range p.Line(l) {
			emit(e)
		}
	}, onStderr, func(code int) {
		errMu.Lock()
		se := errBuf.String()
		errMu.Unlock()
		if code >= 0 {
			emit(p.Result(code, se))
		}
	})
}
