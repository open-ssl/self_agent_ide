package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"selfide/internal/claude"
)

func modeByID(m *Manager, id string) claude.Mode {
	for _, md := range m.modes("/tmp/perm") {
		if md.ID == id {
			return md
		}
	}
	return claude.Mode{}
}

func lastPermission(c *Chat) *Item {
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Kind == "permission" {
			return c.Items[i]
		}
	}
	return nil
}

func TestPermissionOffers(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		if n == 0 { // Safe hook refusal + a CLI refusal
			return []claude.Event{
				{Kind: "toolUse", ID: "b1", Name: "Bash", Input: map[string]any{"command": "ssh h 'nginx -T'"}},
				{Kind: "toolResult", ToolUseID: "b1", IsError: true, Content: "PreToolUse:Bash hook error: [...]: Safe mode: ssh: Command \"nginx -T\" is not in the Safe mode allowlist [allowlist: nginx]"},
				{Kind: "result", Denials: []claude.Denial{{Tool: "Bash", Input: map[string]any{"command": "git push origin main"}}, {Tool: "WebFetch", Input: map[string]any{"url": "https://docs.example.com/x"}}}},
			}
		}
		return []claude.Event{{Kind: "text", ID: "ok" + itoa(n), Text: "done"}}
	}}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/perm")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/perm", Text: "check logs", ModeID: "safe"})
	waitIdle(t, m, c)
	p := lastPermission(c)
	if p == nil || len(p.Permission.Rules) != 3 {
		t.Fatalf("offer: %+v", p.Permission)
	}
	want := []string{"nginx", "Bash(git push:*)", "WebFetch(domain:docs.example.com)"}
	for i, r := range p.Permission.Rules {
		if r.Rule != want[i] {
			t.Fatalf("rule %d: %+v", i, r)
		}
	}
	// "Yes, always" with the first rule edited: stored in the mode, nothing runs (no shell, no
	// new agent turn); the agent is told with the next message.
	orig := runShell
	defer func() { runShell = orig }()
	ran := 0
	runShell = func(context.Context, string, string) ([]byte, error) { ran++; return nil, nil }
	if err := m.ResolvePermission(c.ID, p.ID, "always", []string{"nginx -T", "", ""}); err != nil {
		t.Fatal(err)
	}
	md := modeByID(m, "safe")
	if !slices.Contains(md.BashAllowlist, "nginx -T") || !slices.Contains(md.AllowedTools, "Bash(git push:*)") {
		t.Fatalf("mode: %v %v", md.BashAllowlist, md.AllowedTools)
	}
	time.Sleep(50 * time.Millisecond)
	if ran != 0 || len(f.all()) != 1 {
		t.Fatalf("nothing may run: shell %d, turns %d", ran, len(f.all()))
	}
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/perm", Text: "next", ModeID: "safe"})
	waitIdle(t, m, c)
	turns := f.all()
	if len(turns) != 2 || !strings.Contains(turns[1].Prompt, "allowed in this mode: nginx -T") || c.Carry != "" {
		t.Fatalf("next prompt: %q", turns[1].Prompt)
	}
	if m.ResolvePermission(c.ID, p.ID, "once", nil) == nil {
		t.Fatal("an answered offer cannot be answered again")
	}
}

func TestPermissionNeverAsk(t *testing.T) {
	deny := func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "result", Denials: []claude.Denial{{Tool: "WebSearch"}}}}
	}
	f := &fakeProvider{reply: deny}
	m := newTestManager(t, f)
	c := m.NewChat("/tmp/perm")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/perm", Text: "search", ModeID: "deep"})
	waitIdle(t, m, c)
	p := lastPermission(c)
	if err := m.ResolvePermission(c.ID, p.ID, "never", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.all()) != 1 || !slices.Contains(modeByID(m, "deep").PermissionIgnore, "WebSearch") {
		t.Fatal("never: no retry, rule ignored in the mode")
	}
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/perm", Text: "search again", ModeID: "deep"})
	waitIdle(t, m, c)
	if lastPermission(c).ID != p.ID {
		t.Fatal("an ignored rule must not be offered again")
	}
}
