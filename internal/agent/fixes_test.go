package agent

import (
	"strings"
	"sync"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/settings"
)

// The rocket keeps the chat "running" while it goes on with the next iteration: an idle status
// between iterations used to make the composer flush a queued message into a chat that was busy
// again a moment later ("The agent is still working in this chat").
func TestFixAutoQueuedMessageIsNotRejected(t *testing.T) {
	f := &fakeProvider{}
	f.reply = func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "t" + itoa(n), Text: "nothing closed yet"}}
	}
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	var mu sync.Mutex
	var rejected []string
	sent := false
	var m *Manager
	m = New(f, settings.New(), nil, func(e Event) {
		// The composer queues a message while the rocket runs and sends it on an idle status.
		if e["type"] != "status" || e["status"] != "idle" {
			return
		}
		mu.Lock()
		if sent {
			mu.Unlock()
			return
		}
		sent = true
		mu.Unlock()
		go func() {
			if err := m.Send(SendRequest{ChatID: e["chatId"].(string), ProjectRoot: root, Text: "typed while the rocket runs", ModeID: "code"}); err != nil {
				mu.Lock()
				rejected = append(rejected, err.Error())
				mu.Unlock()
			}
		}()
	})
	t.Cleanup(m.FlushAll)
	c := m.NewChat(root)
	m.mu.Lock()
	c.Fixes = append(c.Fixes, &Fix{ID: "1", Text: "Fix the rocket"})
	m.mu.Unlock()
	if err := m.SetFixAuto(c.ID, true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)
	mu.Lock()
	defer mu.Unlock()
	if len(rejected) > 0 {
		t.Fatalf("the queued message must not be rejected: %v", rejected)
	}
	var queued bool
	for _, o := range f.all() {
		if strings.Contains(o.Prompt, "typed while the rocket runs") {
			queued = true
		}
	}
	if !queued {
		t.Fatalf("the queued message never ran: %d turns", len(f.all()))
	}
	if c.FixAuto {
		t.Fatalf("auto corrections must stop with no correction closed in %d turns", fixStuckLimit)
	}
}
