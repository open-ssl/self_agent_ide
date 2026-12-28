//go:build !windows

package ptyx

import (
	"os"
	"os/exec"

	"github.com/creack/pty"

	"selfide/internal/shell"
	"selfide/internal/store"
)

type term struct {
	f   *os.File
	cmd *exec.Cmd
}

func (m *Manager) Spawn(id, cwd string, cols, rows int, cfg Config) (string, error) {
	m.Kill(id)
	sh := cfg.Shell
	if sh == "" || !exists(sh) {
		sh = shell.Detect()
	}
	if !exists(cwd) {
		cwd = store.Home()
	}
	cmd := exec.Command(sh, cfg.Args...)
	cmd.Dir = cwd
	env := os.Environ()
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}
	lang := os.Getenv("LANG")
	if lang == "" {
		lang = "en_US.UTF-8"
	}
	cmd.Env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=self_ide", "LANG="+lang)
	cmd.Env = append(cmd.Env, zshEnv(sh, env)...)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(max(cols, 2)), Rows: uint16(max(rows, 2))})
	if err != nil {
		return "", err
	}
	t := &term{f: f, cmd: cmd}
	m.mu.Lock()
	m.terms[id] = t
	m.mu.Unlock()
	go m.read(id, t)
	return sh, nil
}

func (m *Manager) read(id string, t *term) {
	b := make([]byte, 32*1024)
	for {
		n, err := t.f.Read(b)
		if n > 0 {
			m.queue(id, b[:n])
		}
		if err != nil {
			break
		}
	}
	code := 0
	if err := t.cmd.Wait(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	m.finish(id, t, code)
}

func (m *Manager) Write(id, data string) {
	if t := m.get(id); t != nil {
		_, _ = t.f.Write([]byte(data))
	}
}

func (m *Manager) Resize(id string, cols, rows int) {
	if t := m.get(id); t != nil {
		_ = pty.Setsize(t.f, &pty.Winsize{Cols: uint16(max(cols, 2)), Rows: uint16(max(rows, 2))})
	}
}

func (m *Manager) Kill(id string) {
	t := m.take(id)
	if t == nil {
		return
	}
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Signal(os.Interrupt)
		_ = t.cmd.Process.Kill()
	}
	_ = t.f.Close()
}
