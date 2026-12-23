package main

import (
	"context"
	"errors"
	"time"

	"selfide/internal/agent"
	"selfide/internal/bridge"
	"selfide/internal/claude"
	"selfide/internal/configwatch"
	"selfide/internal/mcphost"
	"selfide/internal/workspaces"
)

func registerWorkspaceHandlers(r *bridge.Registry, s *services) {
	type A = bridge.Args
	str := func(a A, i int) string { v, _ := bridge.Arg[string](a, i); return v }

	r.Handle("config.problems", func(a A) (any, error) {
		roots, _ := bridge.Arg[[]string](a, 0)
		return configwatch.Problems(roots), nil
	})
	r.Handle("workspaces.list", func(A) (any, error) { return s.ws.List(), nil })
	r.Handle("workspaces.save", func(a A) (any, error) {
		list, err := bridge.Arg[[]workspaces.Workspace](a, 0)
		if err != nil {
			return nil, err
		}
		if err := s.ws.Save(list); err != nil {
			return nil, err
		}
		if s.conns != nil { // an edited or removed connector stops; the new config starts on use
			s.conns.Sync(workspaces.Specs(s.ws.List()))
		}
		return nil, nil
	})
	// Connectors: honest status and sign-in, in the IDE's long-lived connector processes.
	conn := func(name string, f func(context.Context, mcphost.Spec) mcphost.Status) {
		r.Handle("integrations."+name, func(a A) (any, error) {
			if s.conns == nil {
				return nil, errors.New("the connector host is not running")
			}
			spec, err := s.connSpec(str(a, 0), str(a, 1))
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			return f(ctx, spec), nil
		})
	}
	conn("check", func(ctx context.Context, sp mcphost.Spec) mcphost.Status { return s.conns.Check(ctx, sp) })
	conn("signIn", func(ctx context.Context, sp mcphost.Spec) mcphost.Status { return s.conns.SignIn(ctx, sp) })
	conn("restart", func(ctx context.Context, sp mcphost.Spec) mcphost.Status { return s.conns.Restart(ctx, sp) })
	r.Handle("integrations.statuses", func(a A) (any, error) {
		w, ok := s.ws.Get(str(a, 0))
		out := []mcphost.Status{}
		if !ok || s.conns == nil {
			return out, nil
		}
		for _, in := range w.Integrations {
			if in.Server != nil {
				out = append(out, s.conns.Status(workspaces.Spec(w, in)))
			}
		}
		return out, nil
	})
	r.Handle("workspaces.forProject", func(a A) (any, error) { return s.ws.ForProject(str(a, 0)), nil })
	r.Handle("workspaces.claudeAccounts", func(A) (any, error) {
		s.envReady.Wait()
		bin, _ := s.claude.Binary()
		return workspaces.ClaudeAccounts(bin), nil
	})
	r.Handle("workspaces.addClaudeAccount", func(a A) (any, error) {
		acc, err := workspaces.AddClaudeAccount(str(a, 0))
		if err != nil {
			return nil, err
		}
		return map[string]any{"account": acc, "loginCommand": workspaces.LoginCommand(acc.ID)}, nil
	})
	r.Handle("workspaces.loginCommand", func(a A) (any, error) { return workspaces.LoginCommand(str(a, 0)), nil })
	r.Handle("workspaces.setSecret", func(a A) (any, error) {
		ws, name, val := str(a, 0), str(a, 1), str(a, 2)
		if ws == "" || val == "" {
			return nil, errors.New("workspace and value are required")
		}
		return nil, workspaces.SecretSet(ws, name, val)
	})
	r.Handle("workspaces.deleteSecret", func(a A) (any, error) { return nil, workspaces.SecretDelete(str(a, 0), str(a, 1)) })
	r.Handle("workspaces.hasSecret", func(a A) (any, error) {
		_, err := workspaces.SecretGet(str(a, 0), str(a, 1))
		return err == nil, nil
	})
	r.Handle("workspaces.installedPlugins", func(A) (any, error) { return claude.InstalledPlugins(), nil })
	r.Handle("workspaces.mcpSources", func(a A) (any, error) { return claude.MCPConfigs(str(a, 0)), nil })
	r.Handle("workspaces.route", func(a A) (any, error) {
		files, _ := bridge.Arg[[]string](a, 2)
		return s.sessions.RouteIntegrations(str(a, 0), str(a, 1), files), nil
	})
	r.Handle("agent.globalAllow", func(A) (any, error) { return s.sessions.GlobalAllow(), nil })
	r.Handle("agent.setGlobalAllow", func(a A) (any, error) {
		v, _ := bridge.Arg[agent.GlobalAllowView](a, 0)
		return nil, s.sessions.SetGlobalAllow(v)
	})
	r.Handle("agent.resolvePermission", func(a A) (any, error) {
		rules, _ := bridge.Arg[[]string](a, 3)
		return nil, s.sessions.ResolvePermission(str(a, 0), str(a, 1), str(a, 2), rules)
	})
	r.Handle("agent.setPlanText", func(a A) (any, error) { return s.sessions.SetPlanText(str(a, 0), str(a, 1)) })
	r.Handle("agent.setPlan", func(a A) (any, error) { return s.sessions.SetPlan(str(a, 0), str(a, 1), str(a, 2)) })
	r.Handle("agent.clearPlan", func(a A) (any, error) { return nil, s.sessions.ClearPlan(str(a, 0)) })
	r.Handle("agent.finishPlan", func(a A) (any, error) { return nil, s.sessions.FinishPlan(str(a, 0)) })
	r.Handle("agent.cancelPlan", func(a A) (any, error) {
		rb, _ := bridge.Arg[bool](a, 1)
		return s.sessions.CancelPlan(str(a, 0), rb)
	})
	r.Handle("agent.setOverrides", func(a A) (any, error) {
		o, _ := bridge.Arg[*agent.Overrides](a, 1)
		return nil, s.sessions.SetOverrides(str(a, 0), o)
	})
	r.Handle("agent.setPlanAuto", func(a A) (any, error) {
		on, _ := bridge.Arg[bool](a, 1)
		return nil, s.sessions.SetPlanAuto(str(a, 0), on)
	})
	r.Handle("agent.setPlanSkipReview", func(a A) (any, error) {
		on, _ := bridge.Arg[bool](a, 1)
		return nil, s.sessions.SetPlanSkipReview(str(a, 0), on)
	})
	r.Handle("agent.setFixDone", func(a A) (any, error) {
		done, _ := bridge.Arg[bool](a, 2)
		return nil, s.sessions.SetFixDone(str(a, 0), str(a, 1), done)
	})
	r.Handle("agent.deleteFix", func(a A) (any, error) { return nil, s.sessions.DeleteFix(str(a, 0), str(a, 1)) })
	r.Handle("agent.setFixAuto", func(a A) (any, error) {
		on, _ := bridge.Arg[bool](a, 1)
		return nil, s.sessions.SetFixAuto(str(a, 0), on)
	})
	r.Handle("agent.setPlanItem", func(a A) (any, error) { return nil, s.sessions.SetPlanItem(str(a, 0), str(a, 1), str(a, 2)) })
	r.Handle("agent.reviewPlan", func(a A) (any, error) { return nil, s.sessions.ReviewPlan(str(a, 0)) })
	r.Handle("agent.removePlanItem", func(a A) (any, error) { return nil, s.sessions.RemovePlanItem(str(a, 0), str(a, 1)) })
	r.Handle("agent.resolvePlanChange", func(a A) (any, error) {
		accept, _ := bridge.Arg[bool](a, 1)
		return nil, s.sessions.ResolvePlanChange(str(a, 0), accept)
	})
	r.Handle("agent.checklistDecision", func(a A) (any, error) { return nil, s.sessions.ChecklistDecision(str(a, 0), str(a, 1)) })
	r.Handle("agent.pinIntegration", func(a A) (any, error) {
		pin, _ := bridge.Arg[bool](a, 2)
		return nil, s.sessions.PinIntegration(str(a, 0), str(a, 1), pin)
	})
}
