// Package ptyx: one PTY per terminal tab, output batched (~16ms).
package ptyx

import (
	"os"
	"os/exec"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"

	"selfide/internal/shell"
	"selfide/internal/store"
)

type Event struct {
	ID   string  `json:"id"`
	Data *string `json:"data,omitempty"`
	Exit *int    `json:"exit,omitempty"`
}

type Config struct {
	Shell string            `json:"shell"`
	Args  []string          `json:"args"`
	Env   map[string]string `json:"env"`
}

type term struct {
	f   *os.File
	cmd *exec.Cmd
}

type Manager struct {
	mu    sync.Mutex
	terms map[string]*term
	buf   map[string][]byte
	timer *time.Timer
	emit  func(Event)
}

func New(emit func(Event)) *Manager {
	return &Manager{terms: map[string]*term{}, buf: map[string][]byte{}, emit: emit}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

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
	m.flush()
	m.mu.Lock()
	cur := m.terms[id] == t
	if cur {
		delete(m.terms, id)
	}
	m.mu.Unlock()
	if cur {
		m.emit(Event{ID: id, Exit: &code})
	}
}

func (m *Manager) queue(id string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buf[id] = append(m.buf[id], data...)
	if m.timer == nil {
		m.timer = time.AfterFunc(16*time.Millisecond, m.flush)
	}
}

// flush emits buffered output, keeping an incomplete trailing UTF-8 sequence for the next batch.
func (m *Manager) flush() {
	m.mu.Lock()
	m.timer = nil
	out := map[string]string{}
	for id, b := range m.buf {
		cut := len(b)
		for i := len(b) - 1; i >= 0 && i >= len(b)-3; i-- {
			if utf8.RuneStart(b[i]) {
				if !utf8.FullRune(b[i:]) {
					cut = i
				}
				break
			}
		}
		if cut > 0 {
			out[id] = string(b[:cut])
		}
		if cut < len(b) {
			m.buf[id] = append([]byte(nil), b[cut:]...)
		} else {
			delete(m.buf, id)
		}
	}
	m.mu.Unlock()
	for id, s := range out {
		s := s
		m.emit(Event{ID: id, Data: &s})
	}
}

func (m *Manager) get(id string) *term {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.terms[id]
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
	m.mu.Lock()
	t := m.terms[id]
	delete(m.terms, id)
	m.mu.Unlock()
	if t == nil {
		return
	}
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Signal(os.Interrupt)
		_ = t.cmd.Process.Kill()
	}
	_ = t.f.Close()
}

func (m *Manager) KillAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.terms))
	for id := range m.terms {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Kill(id)
	}
}
