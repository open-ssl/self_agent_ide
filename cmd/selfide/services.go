package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"selfide/internal/agent"
	"selfide/internal/ai"
	"selfide/internal/claude"
	"selfide/internal/configwatch"
	"selfide/internal/fsx"
	"selfide/internal/gitx"
	"selfide/internal/macos"
	"selfide/internal/mcphost"
	"selfide/internal/ptyx"
	"selfide/internal/settings"
	"selfide/internal/shell"
	"selfide/internal/small"
	"selfide/internal/store"
	"selfide/internal/usage"
	"selfide/internal/workspaces"
)

type services struct {
	settings *settings.Service
	fs       *fsx.Service
	git      *gitx.Service
	pty      *ptyx.Manager
	claude   *claude.Adapter
	small    *small.Model
	sessions *agent.Manager
	usage    *usage.Service
	ai       *ai.Runner
	ws       *workspaces.Service
	config   *configwatch.Watcher
	// conns: the IDE-owned long-lived connector processes every agent reaches via --mcp-proxy.
	conns *mcphost.Host
	// envReady is released once the login-shell environment is loaded (PATH for git/claude).
	envReady sync.WaitGroup

	provMu    sync.Mutex
	provCache map[string]claude.ProviderInfo
}

func newServices(emit func(string, any)) *services {
	st := settings.New()
	cl := claude.NewAdapter(st.ClaudeBinary)
	claude.SetLoopLimitSource(func() map[string]any { p, _ := st.Get()["verificationLoopLimit"].(map[string]any); return p })
	claude.SetPromptSource(func() map[string]any { p, _ := st.Get()["prompts"].(map[string]any); return p })
	sm := small.New(cl, func() small.Config {
		g := st.Get()
		apple, _ := settings.Dig(g, "providers", "appleIntelligence", "enabled").(bool)
		model, _ := settings.Dig(g, "providers", "smallModel").(string)
		if model == "" {
			model = "haiku"
		}
		url, om, prefer := st.Ollama()
		// Apple Intelligence is always the fallback when Ollama is not running (if the helper is built).
		_ = apple
		return small.Config{Apple: true, Model: model, Ollama: small.Ollama{URL: url, Model: om}, PreferOllama: prefer, CloudFree: strings.HasPrefix(model, "opencode:") && modelIsFree(strings.TrimPrefix(model, "opencode:"))}
	})
	sm.SetCloud(func(prompt, model string, timeout time.Duration) (string, error) {
		if oc, ok := strings.CutPrefix(model, "opencode:"); ok {
			return workspaces.OpenCodeAsk(oc, prompt, timeout)
		}
		return cl.Ask(prompt, model, timeout)
	})
	sm.Validate = func(model string) error {
		if oc, ok := strings.CutPrefix(model, "opencode:"); ok {
			if !workspaces.OpenCodeHasModel(oc) {
				return errors.New("The light model " + model + " is no longer available in OpenCode. Pick another in Settings → General.")
			}
			return nil
		}
		if !cl.HasModel(model) {
			return errors.New("The light model " + model + " is no longer available in Claude. Pick another in Settings → General.")
		}
		return nil
	}
	sm.OnProblem = func(msg string) { emit(evtMenu, "modelMissing:"+msg) }
	s := &services{
		settings:  st,
		fs:        fsx.New(func(e fsx.ChangeEvent) { emit(evtFs, e) }),
		git:       gitx.New(),
		pty:       ptyx.New(func(e ptyx.Event) { emit(evtPty, e) }),
		claude:    cl,
		small:     sm,
		ai:        ai.New(),
		provCache: map[string]claude.ProviderInfo{},
	}
	s.usage = usage.New(cl, func(l claude.RateLimits) { emit(evtAgent, map[string]any{"type": "rateLimits", "limits": l}) })
	s.sessions = agent.New(cl, st, sm, func(e agent.Event) { emit(evtAgent, e) })
	s.sessions.OnLimits = s.usage.Observe
	s.usage.OnRefresh = s.sessions.SetLimits
	s.sessions.OnCost = s.usage.AddCost
	// Worker runs (scouts, executors, reviewers, map updater) are separate processes: count them like chat turns.
	workspaces.OnWorkerCost = func(model string, cost, in, out, cr, cw float64) {
		s.usage.AddCost([]claude.ModelCost{{Model: model, CostUSD: cost, InputTokens: in, OutputTokens: out, CacheRead: cr, CacheWrite: cw}})
	}
	s.ws = workspaces.New()
	// Hand edits of ~/.self_ide and <project>/.self_ide configs apply without a restart.
	s.config = configwatch.New(func(e configwatch.Event) { emit(evtConfig, e) })
	s.sessions.Workspaces = s.ws
	if self, err := os.Executable(); err == nil {
		s.sessions.SelfBin = self
	}
	s.startConnectors(emit)
	go askGUIPermissions(emit)
	// Terminals and git of a project run under its workspace's accounts.
	gitx.EnvFor = func(root string) []string { return workspaces.EnvList(s.ws.ForProject(root)) }
	s.envReady.Add(1)
	go func() {
		defer s.envReady.Done()
		shell.LoadLoginEnv()
		s.usage.Start()
	}()
	return s
}

// shutdown stops child processes so no orphaned claude/shell processes survive the IDE.
func (s *services) shutdown() {
	if s.conns != nil {
		s.conns.Close()
	}
	s.sessions.InterruptAll()
	s.pty.KillAll()
	s.sessions.FlushAll()
	s.fs.Dispose()
}

// modelIsFree: the model catalog lists the OpenCode model at $0 in and out.
func modelIsFree(id string) bool {
	i, ok := claude.ModelInfos()[id]
	return ok && i.Input == 0 && i.Output == 0
}

// startConnectors runs the connector host. On failure agents fall back to starting stdio
// connectors themselves (ProxySock stays "") and the UI shows the error.
func (s *services) startConnectors(emit func(string, any)) {
	dir := filepath.Join(store.AppDir(), "run")
	_ = os.MkdirAll(dir, 0o700)
	if self, err := os.Executable(); err == nil {
		workspaces.DeskDiveBin = workspaces.FindDeskDive(self)
	}
	h := &mcphost.Host{
		Sock: filepath.Join(dir, fmt.Sprintf("connectors-%d.sock", os.Getpid())),
		Env: func(id string) map[string]string {
			w, ok := s.ws.Get(id)
			if !ok {
				return nil
			}
			env, _ := workspaces.Env(w)
			return env
		},
		OnStatus: func(st mcphost.Status) { emit(evtIntegrations, st) },
		OpenURL:  func(u string) { _ = exec.Command("open", u).Start() },
	}
	if err := h.Listen(); err != nil {
		emit(evtMenu, "toast:Connector host failed to start: "+err.Error())
		return
	}
	s.conns = h
	workspaces.ProxySock = h.Sock
}

// connSpec: the host spec of a workspace integration.
func (s *services) connSpec(wsID, id string) (mcphost.Spec, error) {
	w, ok := s.ws.Get(wsID)
	if !ok {
		return mcphost.Spec{}, errors.New("workspace not found: " + wsID)
	}
	in := w.Integration(id)
	if in == nil || in.Server == nil {
		return mcphost.Spec{}, errors.New("integration not found: " + id)
	}
	return workspaces.Spec(w, *in), nil
}

// askGUIPermissions: GUI mode drives the desktop through DeskDive, a child of this app, so macOS
// asks the user about Screen Recording and Accessibility for Self IDE. The system dialogs are
// shown once, at the first start without the grants; later starts only remind where to enable them.
func askGUIPermissions(emit func(string, any)) {
	if macos.PrivacyStatus().Complete() {
		return
	}
	// Every start without the grants shows the system dialogs again (macOS shows each only while it
	// is undecided) and opens the matching Settings pane, so nothing has to be found by hand.
	cur := macos.RequestPrivacy()
	if !cur.ScreenRecording {
		_ = macos.OpenPrivacySettings(true)
	} else if !cur.Accessibility {
		_ = macos.OpenPrivacySettings(false)
	}
	emit(evtMenu, "toast:GUI mode needs Screen Recording and Accessibility for Self IDE: switch them on in the window that opened, then restart the app.")
}

var timeNow = time.Now
