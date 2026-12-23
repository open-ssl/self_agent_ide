package main

import (
	"encoding/json"

	"selfide/internal/bridge"
	"selfide/internal/ptyx"
	"selfide/internal/shell"
	"selfide/internal/workspaces"
)

func registerPtyShellHandlers(r *bridge.Registry, s *services) {
	type A = bridge.Args
	str := func(a A, i int) string { v, _ := bridge.Arg[string](a, i); return v }
	num := func(a A, i int) int { v, _ := bridge.Arg[int](a, i); return v }
	terminal := func() (cfg ptyx.Config, sh string) {
		b, _ := json.Marshal(s.settings.Terminal())
		_ = json.Unmarshal(b, &cfg)
		return cfg, cfg.Shell
	}

	r.Handle("pty.spawn", func(a A) (any, error) {
		s.envReady.Wait()
		cfg, _ := terminal()
		// The project's workspace accounts (GitHub, Google, secrets) apply in its terminals too.
		if env, _ := workspaces.Env(s.ws.ForProject(str(a, 1))); len(env) > 0 {
			merged := map[string]string{}
			for k, v := range env {
				merged[k] = v
			}
			for k, v := range cfg.Env {
				merged[k] = v
			}
			cfg.Env = merged
		}
		sh, err := s.pty.Spawn(str(a, 0), str(a, 1), num(a, 2), num(a, 3), cfg)
		if err != nil {
			return nil, err
		}
		return map[string]string{"shell": sh}, nil
	})
	r.Handle("pty.kill", func(a A) (any, error) { s.pty.Kill(str(a, 0)); return nil, nil })
	r.Handle("pty.write", func(a A) (any, error) { s.pty.Write(str(a, 0), str(a, 1)); return nil, nil })
	r.Handle("pty.resize", func(a A) (any, error) { s.pty.Resize(str(a, 0), num(a, 1), num(a, 2)); return nil, nil })

	r.Handle("shell.list", func(A) (any, error) { return shell.List(), nil })
	// Alias parsing/rewriting is in src/shared/aliasParser.ts (renderer); the backend does file I/O.
	r.Handle("shell.readRc", func(a A) (any, error) {
		_, sh := terminal()
		p, c := shell.ReadRc(str(a, 0), sh)
		return map[string]string{"path": p, "content": c}, nil
	})
	r.Handle("shell.writeRc", func(a A) (any, error) {
		_, sh := terminal()
		return nil, shell.WriteRc(str(a, 0), sh, str(a, 1))
	})
}
