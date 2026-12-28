package main

import (
	"encoding/json"
	"errors"
	"selfide/internal/small"
	"slices"
	"strings"

	"selfide/internal/agent"
	"selfide/internal/bridge"
	"selfide/internal/claude"
	"selfide/internal/codex"
	"selfide/internal/memory"
	"selfide/internal/workspaces"
)

func registerAgentHandlers(r *bridge.Registry, s *services) {
	type A = bridge.Args
	abs := bridge.AbsPath
	str := func(a A, i int) string { v, _ := bridge.Arg[string](a, i); return v }
	ss := s.sessions
	snap := func(c *agent.Chat, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return ss.Snapshot(c), nil
	}
	withRoot := func(fn func(string, A) (any, error)) bridge.Handler {
		return func(a A) (any, error) {
			p, err := abs(a, 0)
			if err != nil {
				return nil, err
			}
			s.envReady.Wait()
			return fn(p, a)
		}
	}

	r.Handle("agent.rollout", func(a A) (any, error) {
		req, err := bridge.Arg[agent.RolloutRequest](a, 0)
		if err != nil {
			return agent.RolloutResult{Error: err.Error()}, nil
		}
		return agent.DoRollout(req), nil
	})
	r.Handle("agent.rolloutPush", func(a A) (any, error) {
		confirmed, _ := bridge.Arg[bool](a, 2)
		return agent.DoRolloutPush(str(a, 0), str(a, 1), confirmed), nil
	})
	r.Handle("agent.listChats", withRoot(func(p string, _ A) (any, error) { return ss.ListChats(p), nil }))
	r.Handle("agent.getChat", func(a A) (any, error) { return snap(ss.GetChat(str(a, 0)), nil) })
	r.Handle("agent.newChat", withRoot(func(p string, _ A) (any, error) { return snap(ss.NewChat(p), nil) }))
	r.Handle("agent.deleteChat", func(a A) (any, error) { return nil, ss.DeleteChat(str(a, 0)) })
	r.Handle("agent.archiveChat", func(a A) (any, error) {
		v, _ := bridge.Arg[bool](a, 1)
		ss.ArchiveChat(str(a, 0), v)
		return nil, nil
	})
	r.Handle("agent.renameChat", func(a A) (any, error) {
		t := str(a, 1)
		if t == "" || len([]rune(t)) > 200 {
			return nil, errors.New("title must be 1–200 characters")
		}
		ss.RenameChat(str(a, 0), t)
		return nil, nil
	})
	r.Handle("agent.branch", func(a A) (any, error) { return snap(ss.BranchChat(str(a, 0), str(a, 1))) })
	r.Handle("agent.handover", func(a A) (any, error) { return snap(ss.Handover(str(a, 0))) })
	r.Handle("agent.detectTransition", func(a A) (any, error) {
		req, err := bridge.Arg[agent.TransitionRequest](a, 0)
		if err != nil {
			return nil, err
		}
		return ss.DetectTransition(req), nil
	})
	r.Handle("agent.handoffTo", func(a A) (any, error) {
		res, err := ss.HandoffTo(str(a, 0), str(a, 1), str(a, 2), str(a, 3))
		if err != nil {
			return nil, err
		}
		return map[string]any{"chat": ss.Snapshot(res.Chat), "prompt": res.Prompt}, nil
	})
	r.Handle("agent.liveContext", func(a A) (any, error) { return ss.LiveContext(str(a, 0)) })
	r.Handle("agent.trimHistory", func(a A) (any, error) { return ss.TrimHistory(str(a, 0)) })
	r.Handle("agent.resetContext", func(a A) (any, error) { return snap(ss.ResetContext(str(a, 0), str(a, 1))) })
	r.Handle("agent.send", func(a A) (any, error) {
		req, err := bridge.Arg[agent.SendRequest](a, 0)
		if err != nil {
			return nil, err
		}
		if req.ChatID == "" || req.ModeID == "" || len(req.ProjectRoot) == 0 || req.ProjectRoot[0] != '/' {
			return nil, errors.New("invalid send request")
		}
		s.envReady.Wait()
		return nil, ss.Send(req)
	})
	r.Handle("agent.interrupt", func(a A) (any, error) { ss.Interrupt(str(a, 0)); return nil, nil })
	r.Handle("agent.previewArgs", func(a A) (any, error) {
		root, err := abs(a, 1)
		if err != nil {
			return nil, err
		}
		return ss.PreviewArgs(str(a, 0), root), nil
	})
	r.Handle("agent.rateLimits", func(A) (any, error) { return ss.RateLimits(), nil })
	r.Handle("agent.saveAttachment", func(a A) (any, error) { return ss.SaveAttachment(str(a, 0), str(a, 1), str(a, 2)) })
	r.Handle("agent.capabilities", withRoot(func(p string, a A) (any, error) {
		refresh, _ := bridge.Arg[bool](a, 1)
		return ss.Capabilities(p, refresh), nil
	}))

	// MCP servers (the /mcp dialog and memory health checks)
	r.Handle("mcp.list", withRoot(func(p string, _ A) (any, error) {
		list, err := s.claude.MCPList(p)
		if err != nil {
			return nil, err
		}
		// Workspace integrations are the MCP servers the IDE's own agents connect for a turn:
		// show them next to the CLI ones so the MCP list reflects everything the IDE can use.
		ws := s.ws.ForProject(p)
		if list == nil {
			list = []claude.MCPEntry{}
		}
		for _, in := range ws.Integrations {
			if in.Policy == "off" || slices.ContainsFunc(list, func(e claude.MCPEntry) bool { return e.Name == in.ID }) {
				continue
			}
			typ := "http"
			if _, ok := in.Server["command"]; ok {
				typ = "stdio"
			}
			list = append(list, claude.MCPEntry{Name: in.ID, Target: in.Target(), Status: "connected", Group: "workspace", Type: typ})
		}
		return list, nil
	}))
	r.Handle("mcp.add", withRoot(func(p string, a A) (any, error) {
		req, err := bridge.Arg[claude.MCPAddRequest](a, 1)
		if err != nil {
			return nil, err
		}
		return nil, s.claude.MCPAdd(p, req)
	}))
	r.Handle("mcp.probe", withRoot(func(p string, a A) (any, error) {
		name := str(a, 1)
		var cfg map[string]any
		ws := s.ws.ForProject(p)
		for _, in := range ws.Integrations {
			if in.ID == name {
				cfg = in.Server
			}
		}
		ok, detail, err := s.claude.MCPProbe(p, name, cfg)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": ok, "detail": detail}, nil
	}))
	// OAuth sign-in: opens the browser and resolves when the redirect arrives (the UI waits).
	r.Handle("mcp.login", withRoot(func(p string, a A) (any, error) { return nil, s.claude.MCPLogin(p, str(a, 1)) }))
	r.Handle("mcp.setPlugin", func(a A) (any, error) {
		on, _ := bridge.Arg[bool](a, 1)
		return nil, s.claude.SetPluginEnabled(str(a, 0), on)
	})
	r.Handle("memory.vaults", func(A) (any, error) { return memory.Vaults(), nil })
	r.Handle("memory.check", func(a A) (any, error) {
		vault, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		if err := memory.Check(vault, str(a, 1)); err != nil {
			return map[string]any{"ok": false, "detail": err.Error()}, nil
		}
		return map[string]any{"ok": true, "detail": ""}, nil
	})
	r.Handle("mcp.remove", withRoot(func(p string, a A) (any, error) {
		return nil, s.claude.MCPRemove(p, str(a, 1), str(a, 2))
	}))

	// usage
	r.Handle("usage.get", func(A) (any, error) { s.envReady.Wait(); return s.usage.Get(), nil })
	r.Handle("usage.refresh", func(A) (any, error) { s.envReady.Wait(); return s.usage.Refresh() })

	// providers (only Claude Code for now)
	byID := func(id string) error {
		if id != "claude" {
			return errors.New("Provider " + id + " is not supported")
		}
		return nil
	}
	cached := func(refresh bool) claude.ProviderInfo {
		s.provMu.Lock()
		info, ok := s.provCache["claude"]
		s.provMu.Unlock()
		if ok && !refresh {
			return info
		}
		info = s.claude.Detect()
		s.provMu.Lock()
		s.provCache["claude"] = info
		s.provMu.Unlock()
		return info
	}
	// OpenCode: an optional provider for mid/light models; its key lives in env or the Keychain.
	// root: the active project, so a key in its .env counts too.
	openCode := func(root string) claude.ProviderInfo {
		s.envReady.Wait() // PATH from the login shell must be loaded before LookPath("opencode")
		installed, path, version, keySrc := workspaces.OpenCodeInfo(root)
		info := claude.ProviderInfo{ID: "opencode", Name: "OpenCode", Installed: installed, LoggedIn: keySrc != "", CheckedAt: nowMs()}
		if path != "" {
			info.Path = &path
		}
		if version != "" {
			info.Version = &version
		}
		if keySrc != "" {
			acc := "API key from " + keySrc
			info.Account = &acc
		}
		return info
	}
	codexInfo := func() claude.ProviderInfo {
		path, ok := codex.Installed()
		info := claude.ProviderInfo{ID: "codex", Name: "Codex", Installed: ok, CheckedAt: nowMs()}
		if ok {
			info.Binary = path
			info.Path = &path
			info.LoggedIn = codex.LoggedIn()
		}
		return info
	}
	r.Handle("providers.list", func(a A) (any, error) {
		s.envReady.Wait()
		return []claude.ProviderInfo{cached(false), openCode(str(a, 0)), codexInfo()}, nil
	})
	// What each connected provider reports about its use: Claude has quota windows (rateLimits,
	// shown from agent turns), OpenCode has spent tokens/cost per period and per model.
	r.Handle("providers.usage", func(a A) (any, error) {
		out := []map[string]any{{"id": "claude", "kind": "limits"}}
		if oc := openCode(str(a, 0)); oc.Installed {
			out = append(out, map[string]any{"id": "opencode", "kind": "spend", "connected": oc.LoggedIn, "usage": workspaces.OpenCodeUsageNow(), "quota": workspaces.OpenCodeQuotaNow(str(a, 0))})
		}
		return out, nil
	})
	r.Handle("providers.setKey", func(a A) (any, error) {
		if str(a, 0) == "codex" {
			return nil, errors.New("Codex uses ChatGPT sign-in (run `codex login`), no API key")
		}
		if str(a, 0) != "opencode" {
			return nil, errors.New("Provider " + str(a, 0) + " has no API key")
		}
		key := strings.TrimSpace(str(a, 1))
		var err error
		if key == "" {
			err = workspaces.SecretDelete(workspaces.OpenCodeKeyAccount, workspaces.OpenCodeKeyEnv)
		} else {
			err = workspaces.SecretSet(workspaces.OpenCodeKeyAccount, workspaces.OpenCodeKeyEnv, key)
		}
		if err != nil {
			return nil, err
		}
		return openCode(str(a, 2)), nil
	})
	r.Handle("providers.refresh", func(a A) (any, error) {
		if str(a, 0) == "opencode" {
			return openCode(str(a, 1)), nil
		}
		if err := byID(str(a, 0)); err != nil {
			return nil, err
		}
		return cached(true), nil
	})
	r.Handle("providers.checkUpdate", func(a A) (any, error) {
		if err := byID(str(a, 0)); err != nil {
			return nil, err
		}
		info := cached(false)
		info.LatestVersion = s.claude.CheckUpdate()
		info.CheckedAt = nowMs()
		s.provMu.Lock()
		s.provCache["claude"] = info
		s.provMu.Unlock()
		return info, nil
	})
	r.Handle("providers.update", func(a A) (any, error) {
		if err := byID(str(a, 0)); err != nil {
			return nil, err
		}
		return s.claude.Update()
	})
	// Prices and context sizes of the models the IDE offers: Claude and OpenCode's providers.
	r.Handle("providers.modelInfo", func(A) (any, error) {
		s.envReady.Wait()
		want := map[string]bool{"anthropic": true}
		on := s.ollamaOn()
		for _, id := range gateOllamaIDs(workspaces.OpenCodeModels(), on) {
			want[strings.SplitN(id, "/", 2)[0]] = true
		}
		if !on {
			delete(want, "ollama")
		}
		out := map[string]claude.ModelInfo{}
		for k, v := range claude.ModelInfos() {
			if want[strings.SplitN(k, "/", 2)[0]] {
				out[k] = v
			}
		}
		return gateOllamaMap(out, on), nil
	})
	r.Handle("providers.models", func(a A) (any, error) {
		if str(a, 0) == "codex" {
			out := []map[string]string{}
			for _, m := range codex.Models() {
				out = append(out, map[string]string{
					"id": m.ID, "name": m.Name, "label": m.Name, "weight": "any",
					"canonical": m.ID, "description": "",
				})
			}
			return out, nil
		}
		if str(a, 0) == "opencode" {
			s.envReady.Wait()
			on := s.ollamaOn()
			out := []map[string]string{}
			for _, m := range workspaces.OpenCodeModelList() {
				if !on && isOllamaID(m.ID) {
					continue
				}
				// label: the API's readable name ("DeepSeek V4.1 Flash 1017"); canonical: the
				// canonical id ("deepseek/deepseek-v4.1-flash-1017"), shown next to it.
				out = append(out, map[string]string{
					"id": m.ID, "label": m.Name, "weight": "any",
					"canonical": m.CanonicalID, "description": m.Description,
				})
			}
			return out, nil
		}
		if err := byID(str(a, 0)); err != nil {
			return nil, err
		}
		on := s.ollamaOn()
		out := []map[string]any{}
		for _, m := range s.claude.Models() {
			if id, _ := m["id"].(string); on || !isOllamaID(id) {
				out = append(out, m)
			}
		}
		return out, nil
	})

	// ai: the renderer builds prompts (src/shared/completionPrompt.ts); these only run models.
	r.Handle("ai.enabled", func(A) (any, error) {
		g := s.settings.Get()
		en, _ := g["autocomplete"].(map[string]any)["enabled"].(bool)
		apple, _ := g["providers"].(map[string]any)["appleIntelligence"].(map[string]any)["enabled"].(bool)
		return map[string]bool{"enabled": en, "apple": apple}, nil
	})
	r.Handle("ai.cancel", func(a A) (any, error) { s.ai.Cancel(str(a, 0)); return nil, nil })
	// ai.runApple (ai.run): one completion on a local model — Ollama when it is running, otherwise
	// Apple Intelligence (always, when the helper is built); nil = no local model. Never the cloud.
	runLocal := func(a A) (any, error) {
		url, model, on := s.settings.Ollama()
		out, ok := s.ai.Local(str(a, 0), str(a, 1), small.Ollama{URL: url, Model: model}, on)
		if !ok {
			return nil, nil
		}
		return out, nil
	}
	r.Handle("ai.runApple", runLocal)
	r.Handle("ai.run", runLocal)
}

var _ = json.Marshal

func nowMs() int64 { return timeNow().UnixMilli() }
