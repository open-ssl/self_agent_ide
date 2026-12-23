package agent

import (
	"os"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
	"selfide/internal/small"
)

// Real `claude` turn; run with SELFIDE_E2E=1.
func TestE2ETurn(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	shell.LoadLoginEnv()
	root := t.TempDir()
	st := settings.New()
	cl := claude.NewAdapter(st.ClaudeBinary)
	var events []Event
	m := New(cl, st, small.New(cl, func() small.Config { return small.Config{Model: "haiku"} }), func(e Event) { events = append(events, e) })
	c := m.NewChat(root)
	defer m.DeleteChat(c.ID)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: os.Getenv("E2E_TEXT"), ModeID: os.Getenv("E2E_MODE"), Overrides: &Overrides{Model: os.Getenv("E2E_MODEL")}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		st := c.Status
		m.mu.Unlock()
		if st != "running" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range c.Items {
		t.Logf("%s: %s", i.Kind, i.Text)
	}
	if c.Status != "idle" || c.SessionID == nil {
		t.Fatalf("status=%s session=%v", c.Status, c.SessionID)
	}
	last := c.Items[len(c.Items)-1]
	if last.Kind != "assistant" {
		t.Fatalf("last item %s", last.Kind)
	}
	t.Logf("events=%d context=%+v", len(events), c.Context)
}
