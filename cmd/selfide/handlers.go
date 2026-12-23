package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"selfide/internal/agentcfg"
	"selfide/internal/bridge"
	"selfide/internal/gitx"
	"selfide/internal/macos"
	"selfide/internal/projects"
	"selfide/internal/rules"
	"selfide/internal/settings"
	"selfide/internal/store"
)

type M = map[string]any

var httpRe = regexp.MustCompile(`^https?://`)

// registerHandlers registers every IPC channel of the Api contract (src/shared/api.ts).
func registerHandlers(app *application.App, s *services) *bridge.Registry {
	r := bridge.NewRegistry()
	h := r.Handle
	type A = bridge.Args
	abs := bridge.AbsPath
	str := func(a A, i int) (string, error) { return bridge.Arg[string](a, i) }
	none := func(err error) (any, error) { return nil, err }
	win := func() application.Window { return app.Window.Current() }
	st := s.settings

	// ---------- app ----------
	h("app.pickFolder", func(A) (any, error) {
		p, err := app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).AttachToWindow(win()).PromptForSingleSelection()
		// Esc / Cancel is not an error: the caller just gets no folder.
		if err != nil || p == "" {
			return nil, nil
		}
		return p, nil
	})
	h("app.homeDir", func(A) (any, error) { return store.Home(), nil })
	h("app.openExternal", func(a A) (any, error) {
		u, err := str(a, 0)
		if err != nil {
			return nil, err
		}
		if !httpRe.MatchString(u) {
			return nil, errors.New("Only http(s) links")
		}
		return none(app.Browser.OpenURL(u))
	})
	h("app.recentProjects", func(A) (any, error) {
		cfg := st.Get()
		var jb []projects.Recent
		if b, _ := cfg["importJetBrainsRecents"].(bool); b {
			jb = projects.JetBrains()
		}
		return projects.Merge(strs(cfg["recentProjects"]), jb, strs(cfg["hiddenRecents"])), nil
	})
	h("app.removeRecent", func(a A) (any, error) {
		p, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		return none(st.RemoveRecent(p))
	})
	h("app.setZoom", func(a A) (any, error) {
		f, err := bridge.Arg[float64](a, 0)
		if err != nil || f < 0.5 || f > 2 {
			return nil, errors.New("zoom must be between 0.5 and 2")
		}
		if w := win(); w != nil {
			w.SetZoom(f)
		}
		return nil, nil
	})
	h("app.openPath", func(a A) (any, error) {
		p, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		return none(macos.Open(p))
	})
	h("app.revealInFinder", func(a A) (any, error) {
		p, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		return none(macos.Reveal(p))
	})
	h("app.newProject", func(A) (any, error) {
		p, err := app.Dialog.SaveFile().SetMessage("New Project").SetButtonText("Create").CanCreateDirectories(true).AttachToWindow(win()).PromptForSingleSelection()
		if err != nil || p == "" {
			return nil, err
		}
		if err := os.Mkdir(p, 0o755); err != nil {
			return nil, err
		}
		_ = s.git.Init(p)
		return p, nil
	})
	h("app.cloneRepository", func(a A) (any, error) {
		u, err := str(a, 0)
		if err != nil || len(u) < 3 {
			return nil, errors.New("invalid repository URL")
		}
		dir, err := app.Dialog.OpenFile().SetTitle("Clone To").SetButtonText("Clone Here").CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).AttachToWindow(win()).PromptForSingleSelection()
		if err != nil || dir == "" {
			return nil, err
		}
		parts := strings.Split(strings.TrimRight(u, "/"), "/")
		target := filepath.Join(dir, strings.TrimSuffix(parts[len(parts)-1], ".git"))
		if err := gitx.Clone(u, target); err != nil {
			return nil, err
		}
		return target, nil
	})

	// ---------- settings ----------
	h("settings.get", func(A) (any, error) { return st.Get(), nil })
	h("settings.set", func(a A) (any, error) {
		v, err := bridge.Arg[M](a, 0)
		if err != nil || v == nil {
			return nil, errors.New("settings must be an object")
		}
		return none(st.Set(v))
	})
	h("settings.routerStatus", func(a A) (any, error) {
		return s.sessions.RouterStatus(), nil
	})
	// With a project root: the modes of its workspace; without: the global list (Agent Modes editor).
	h("settings.getModes", func(a A) (any, error) {
		root, _ := str(a, 0)
		if root == "" {
			return st.GetModes(""), nil
		}
		return s.sessions.ModesFor(root), nil
	})
	h("settings.setModes", func(a A) (any, error) {
		v, err := bridge.Arg[[]M](a, 0)
		if err != nil {
			return nil, err
		}
		for _, m := range v {
			if id, _ := m["id"].(string); id == "" {
				return nil, errors.New("mode without id")
			}
		}
		return none(st.SetModes(v))
	})
	h("settings.resetMode", func(a A) (any, error) {
		id, err := str(a, 0)
		if err != nil {
			return nil, err
		}
		return st.ResetMode(id)
	})
	h("settings.getCommands", func(a A) (any, error) { root, _ := str(a, 0); return st.GetCommands(root), nil })
	h("settings.setCommands", func(a A) (any, error) {
		v, err := bridge.Arg[[]M](a, 0)
		if err != nil {
			return nil, err
		}
		for _, c := range v {
			id, _ := c["id"].(string)
			name, _ := c["name"].(string)
			if id == "" || name == "" {
				return nil, errors.New("command needs id and name")
			}
		}
		return none(st.SetCommands(v))
	})
	// Agent files (~/.self_ide/agents/<id>.json): lead agents of the modes and the team roles. A
	// broken file shows its error and runs on the defaults.
	h("settings.getAgents", func(A) (any, error) {
		_, _ = agentcfg.List() // writes the missing built-in files with the defaults
		out := []M{}
		for _, id := range agentcfg.IDs() {
			a, err := agentcfg.Get(id)
			b, _ := json.Marshal(a)
			m := M{}
			_ = json.Unmarshal(b, &m)
			m["defaultPrompt"], m["file"], m["builtin"] = agentcfg.Default(id).Prompt, agentcfg.Path(id), agentcfg.Builtin(id)
			if err != nil {
				m["error"] = err.Error()
			}
			out = append(out, m)
		}
		return out, nil
	})
	h("settings.setAgent", func(a A) (any, error) {
		v, err := bridge.Arg[agentcfg.Agent](a, 0)
		if err != nil {
			return nil, err
		}
		return none(agentcfg.Save(v))
	})
	h("settings.resetAgent", func(a A) (any, error) {
		id, err := str(a, 0)
		if err != nil {
			return nil, err
		}
		return agentcfg.Reset(id)
	})
	// General prompt rules (~/.self_ide/rules.json): read on every request. A broken file shows its
	// error and the last valid version stays in use.
	h("settings.getRules", func(A) (any, error) {
		list, err := rules.List()
		out := M{"file": rules.Path(), "rules": list}
		if err != nil {
			out["error"] = err.Error()
		}
		defs := []rules.Rule{}
		for _, id := range rules.IDs {
			defs = append(defs, rules.Default(id))
		}
		out["defaults"] = defs
		return out, nil
	})
	h("settings.setRules", func(a A) (any, error) {
		v, err := bridge.Arg[[]rules.Rule](a, 0)
		if err != nil {
			return nil, err
		}
		return none(rules.Save(v))
	})
	h("settings.getKeymap", func(A) (any, error) { return st.GetKeymap(), nil })
	h("settings.setKeymap", func(a A) (any, error) {
		v, err := bridge.Arg[map[string][]string](a, 0)
		if err != nil {
			return nil, err
		}
		return none(st.SetKeymap(v))
	})
	// The renderer parses the XML (src/shared/keymap.ts) and merges it; see src/renderer/src/wails/api.ts.
	h("settings.pickKeymapXml", func(A) (any, error) {
		p, err := app.Dialog.OpenFile().AddFilter("IDE keymap", "*.xml").CanChooseFiles(true).AttachToWindow(win()).PromptForSingleSelection()
		if err != nil || p == "" {
			return nil, err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	})
	h("settings.getProject", func(a A) (any, error) {
		root, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		return st.GetProject(root), nil
	})
	h("settings.setProject", func(a A) (any, error) {
		root, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		v, err := bridge.Arg[M](a, 1)
		if err != nil || v == nil {
			return nil, errors.New("project settings must be an object")
		}
		return none(st.SetProject(root, v))
	})
	h("settings.addRecent", func(a A) (any, error) {
		root, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		return none(st.AddRecent(root))
	})

	registerFsHandlers(r, s)
	registerGitHandlers(r, s)
	registerPtyShellHandlers(r, s)
	registerAgentHandlers(r, s)
	registerWorkspaceHandlers(r, s)
	registerPending(r)
	return r
}

func strs(v any) []string {
	arr, _ := v.([]any)
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

var _ = settings.Dig
