package opencode

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"selfide/internal/claude"
	"selfide/internal/store"
	"selfide/internal/workspaces"
)

// Backend runs agent turns whose lead model is an OpenCode model.
type Backend struct{}

// systemText: everything the Claude backend passes as --append-system-prompt.
func systemText(o claude.TurnOptions) string {
	var parts []string
	if o.Mode.Supervisor {
		parts = append(parts, SupervisorPrompt(o.Mode, ModelID(LeadModel(o.Mode, o.Model)), o.MCPInline))
	}
	parts = append(parts, claude.SystemRules()...)
	for _, s := range []string{o.MemoryInstructions, o.ExtraSystem} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

// Preview: the command line of a turn in this mode (Settings → Modes preview).
// lead: the turn's OpenCode model ("opencode:provider/model" or "provider/model").
func Preview(m claude.Mode, lead, mcpInline, system string) []string {
	lead = ModelID(lead)
	args := append([]string{"opencode"}, Args(m, lead, "")...)
	cfg := Config(m, lead, mcpInline, nil)
	if system != "" {
		cfg["instructions"] = []string{"<system prompt file>"}
	}
	b, _ := json.Marshal(cfg)
	return append([]string{"OPENCODE_CONFIG=" + string(b)}, args...)
}

// RunTurn runs one `opencode run` turn and reports claude.Event values to o.OnEvent.
func (Backend) RunTurn(o claude.TurnOptions) *claude.Turn {
	lead := ModelID(LeadModel(o.Mode, o.Model))
	if !strings.Contains(lead, "/") && IsModel(o.Mode.HeavyModel) {
		lead = ModelID(o.Mode.HeavyModel)
	}
	lead = workspaces.ResolveOpenCodeModel(lead)
	o.Mode.OpenCodeModel = workspaces.ResolveOpenCodeModel(o.Mode.OpenCodeModel)
	o.Mode.OpenCodeLightModel = workspaces.ResolveOpenCodeModel(o.Mode.OpenCodeLightModel)
	p := &Parser{Model: lead}
	var tmp string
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
	build := func() (*exec.Cmd, error) {
		bin, err := exec.LookPath("opencode")
		if err != nil {
			return nil, errors.New("opencode CLI is not installed or not in PATH")
		}
		dir, err := os.MkdirTemp("", "selfide-opencode-")
		if err != nil {
			return nil, err
		}
		tmp = dir
		var instr []string
		if sys := systemText(o); sys != "" {
			f := filepath.Join(dir, "system.md")
			if err := store.WriteAtomic(f, []byte(sys)); err != nil {
				return nil, err
			}
			instr = []string{f}
		}
		b, _ := json.MarshalIndent(Config(o.Mode, lead, o.MCPInline, instr), "", "  ")
		cfgPath := filepath.Join(dir, "opencode.json")
		if err := store.WriteAtomic(cfgPath, b); err != nil {
			return nil, err
		}
		cmd := exec.Command(bin, Args(o.Mode, lead, o.SessionID)...)
		cmd.Dir = o.Cwd
		cmd.Env = os.Environ()
		for k, v := range o.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if key, _ := workspaces.OpenCodeKey(o.Cwd); key != "" {
			cmd.Env = append(cmd.Env, workspaces.OpenCodeKeyEnv+"="+key)
		}
		cmd.Env = append(cmd.Env, "OPENCODE_CONFIG="+cfgPath)
		cmd.Stdin = strings.NewReader(o.Prompt)
		return cmd, nil
	}
	emit := func(e claude.Event) {
		if o.OnEvent != nil {
			o.OnEvent(e)
		}
	}
	t := claude.RunCmdTurn(build, func(l string) {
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
	go func() {
		<-t.Done()
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}()
	return t
}
