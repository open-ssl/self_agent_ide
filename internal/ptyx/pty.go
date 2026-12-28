// Package ptyx: one PTY per terminal tab, output batched (~16ms).
package ptyx

import (
	"os"
	"sync"
	"time"
	"unicode/utf8"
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

// take removes and returns the terminal registered under id.
func (m *Manager) take(id string) *term {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.terms[id]
	delete(m.terms, id)
	return t
}

// finish flushes output and emits the exit event if t is still the current terminal for id.
func (m *Manager) finish(id string, t *term, code int) {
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
