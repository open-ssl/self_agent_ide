// Package ai runs inline-completion model calls on local models only (Apple Intelligence, then
// Ollama) — never the Claude subscription. Prompt building, cache and cleanup live in
// src/shared/completionPrompt.ts (renderer); here: at most one in-flight request, cancellable.
package ai

import (
	"context"
	"sync"
	"time"

	"selfide/internal/small"
)

const timeout = 8 * time.Second

type Runner struct {
	mu     sync.Mutex
	id     string
	cancel context.CancelFunc
}

func New() *Runner { return &Runner{} }

// begin cancels the previous request and starts a new slot.
func (r *Runner) begin(id string) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r.id, r.cancel = id, cancel
	return ctx
}

func (r *Runner) Cancel(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil && (id == "" || id == r.id) {
		r.cancel()
		r.cancel, r.id = nil, ""
	}
}

// Apple: on-device answer for a single-string prompt; ok=false if unavailable.
func (r *Runner) Apple(id, prompt string) (string, bool) {
	if !small.AppleSupported() {
		return "", false
	}
	s, err := small.AskApple(r.begin(id), prompt)
	return s, err == nil
}

// Local: Ollama when it is enabled (on) and running, otherwise Apple Intelligence (always tried when supported).
// ok=false when no local model can answer (the renderer then shows no ghost text).
func (r *Runner) Local(id, prompt string, o small.Ollama, on bool) (string, bool) {
	if on && o.Ready() {
		if s, err := o.Chat(r.begin(id), prompt, false, timeout); err == nil {
			return s, true
		}
	}
	return r.Apple(id, prompt)
}
