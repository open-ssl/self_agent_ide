package agent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"selfide/internal/claude"
	"selfide/internal/store"
	"selfide/internal/workspaces"
)

func TestStepOutcome(t *testing.T) {
	cases := []struct {
		in, out string
		ok      bool
	}{
		{"Fixed it.\n\nSTEP: done", "Fixed it.", true},
		{"Could not commit.\n**STEP: failed — branch creation blocked**", "Could not commit.\n\nSTEP: failed — branch creation blocked", false},
		{"No marker at all", "No marker at all", true},
		{"STEP: failed early\nretried\n`STEP: done`", "STEP: failed early\nretried", true},
	}
	for _, c := range cases {
		got, ok := stepOutcome(c.in)
		if got != c.out || ok != c.ok {
			t.Errorf("%q → %q %v", c.in, got, ok)
		}
	}
}

func TestParseInputsAndRender(t *testing.T) {
	in := parseInputs([]CommandInput{{Name: "url", Required: true}, {Name: "base"}}, `https://jira/X-1 base=dev`)
	if in["url"] != "https://jira/X-1" || in["base"] != "dev" || in[""] != "https://jira/X-1 base=dev" {
		t.Fatalf("%v", in)
	}
	got := renderStep("Bug {{input.url}} from {{ input.base }}; found: {{steps.find.result}} {{steps.x}} {{unknown}} on {{branch}}", in, map[string]string{"find": "NPE in A.go"}, "W", Vars{Branch: "main"})
	if got != "Bug https://jira/X-1 from dev; found: NPE in A.go {{steps.x}} {{unknown}} on main" {
		t.Fatal(got)
	}
}

// A 3-step checklist: pre-flight, a confirmation, and per-step permissions on every turn.
func TestChecklistGrantsPerStep(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "s" + itoa(n), Text: "result of step " + itoa(n)}}
	}}
	m := newTestManager(t, f)
	root := t.TempDir()
	ws := workspaces.NewAt(store.AppDir() + "/ws.json")
	m.Workspaces = ws
	_ = ws.Save([]workspaces.Workspace{{ID: workspaces.DefaultID, Name: "Default", Integrations: []workspaces.Integration{
		{ID: "jira", Label: "Jira", Policy: "onDemand", Server: map[string]any{"command": "jira-mcp"}},
	}}})
	_ = store.WriteJSON(store.AppDir()+"/commands.json", []map[string]any{{
		"id": "bug", "name": "bug", "label": "Fix bug", "prefix": "", "suffix": "", "pinned": true, "kind": "checklist",
		"inputs":    []map[string]any{{"name": "url", "required": true}},
		"preflight": map[string]any{"clis": []string{"sh"}},
		"steps": []map[string]any{
			{"id": "find", "title": "Read the ticket", "prompt": "Open {{input.url}}", "tools": []string{}, "allow": []string{},
				"integrations": []string{"jira"}, "integrationTools": []string{"get_issue"}, "confirm": "auto"},
			{"id": "fix", "title": "Fix", "prompt": "Fix: {{steps.find.result}}", "tools": []string{"Read", "Edit", "Grep"}, "allow": []string{"Edit"},
				"permissionMode": "acceptEdits", "integrations": []string{}, "confirm": "ask"},
			{"id": "pr", "title": "PR", "prompt": "Push", "tools": []string{"Bash"}, "allow": []string{"Bash(git push:*)", "Bash(gh pr create:*)"}, "integrations": []string{}, "confirm": "auto"},
		},
	}})
	c := m.NewChat(root)
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "/bug https://jira/X-1", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	// Step 2 asks first: wait for it, then continue.
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		st := c.Items[1].Checklist
		waiting := st.Status == "waiting"
		m.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never waited: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: root, Text: "meanwhile", ModeID: "code"}); err == nil {
		t.Fatal("a message must not run while a checklist runs")
	}
	if err := m.ChecklistDecision(c.ID, "continue"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, c)

	turns := f.all()
	if len(turns) != 3 {
		t.Fatalf("turns %d", len(turns))
	}
	// Step 1: only the Jira MCP with its read tool, default permissions, nothing else.
	if !strings.Contains(turns[0].MCPInline, `"jira"`) || !slices.Contains(turns[0].ExtraAllowedTools, "mcp__jira__get_issue") || turns[0].Mode.PermissionMode != "default" || len(turns[0].Mode.Tools) != 0 {
		t.Fatalf("step 1: %+v", turns[0])
	}
	if !strings.Contains(turns[0].Prompt, "Open https://jira/X-1") || strings.Contains(turns[0].MCPInline, workspaces.SelfServer) {
		t.Fatal(turns[0].Prompt)
	}
	// Step 2: edit tools, no MCP; sees step 1's result.
	if turns[1].MCPInline != "" || turns[1].Mode.PermissionMode != "acceptEdits" || turns[1].ModeGuard == nil || !slices.Equal(turns[1].ModeGuard.Allow, []string{"Read", "Edit", "Grep"}) || !strings.Contains(turns[1].Prompt, "Fix: result of step 0") {
		t.Fatalf("step 2: %+v", turns[1])
	}
	// Step 3: Bash limited to push and gh pr create; every step resumes the same session.
	if !slices.Equal(turns[2].Mode.AllowedTools, []string{"Bash(git push:*)", "Bash(gh pr create:*)"}) || turns[2].SessionID != "sess-1" || turns[1].SessionID != "sess-1" {
		t.Fatalf("step 3: %+v", turns[2])
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := c.Items[1].Checklist
	if st.Status != "done" || c.Status != "idle" {
		t.Fatalf("%+v status=%s", st, c.Status)
	}
	for _, s := range st.Steps {
		if s.Status != "done" || s.Result == "" {
			t.Fatalf("%+v", s)
		}
	}
	for _, i := range c.Items {
		if i.Kind == "user" && i.Text != "/bug https://jira/X-1" {
			t.Fatalf("steps must not add user messages: %q", i.Text)
		}
	}
}

func TestChecklistPreflightFails(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	m.Workspaces = workspaces.NewAt(store.AppDir() + "/ws.json")
	_ = store.WriteJSON(store.AppDir()+"/commands.json", []map[string]any{{
		"id": "x", "name": "x", "kind": "checklist", "prefix": "", "suffix": "",
		"inputs":    []map[string]any{{"name": "url", "required": true}},
		"preflight": map[string]any{"clis": []string{"definitely-not-a-cli-xyz", "test -n ''"}, "skills": []string{"nope"}},
		"steps":     []map[string]any{{"id": "a", "title": "A", "prompt": "a", "integrations": []string{"figma"}, "confirm": "auto"}},
	}})
	c := m.NewChat("/tmp/pf")
	if err := m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/pf", Text: "/x", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	if len(f.all()) != 0 {
		t.Fatal("nothing may run after a failed pre-flight")
	}
	st := c.Items[1].Checklist
	var failed []string
	for _, p := range st.Preflight {
		if !p.OK {
			failed = append(failed, p.Kind+":"+p.Name)
		}
	}
	want := []string{"input:url", "integration:figma", "skill:nope", "cli:definitely-not-a-cli-xyz", "cli:test -n ''"}
	if st.Steps[0].Status != "skipped" || st.Status != "failed" || strings.Join(failed, ",") != strings.Join(want, ",") || c.Items[2].Level != "error" {
		t.Fatalf("%v %+v", failed, st)
	}
}

func TestChecklistStop(t *testing.T) {
	f := &fakeProvider{}
	m := newTestManager(t, f)
	_ = store.WriteJSON(store.AppDir()+"/commands.json", []map[string]any{{
		"id": "s", "name": "s", "kind": "checklist", "prefix": "", "suffix": "",
		"steps": []map[string]any{{"id": "a", "title": "A", "prompt": "a", "confirm": "ask"}, {"id": "b", "title": "B", "prompt": "b", "confirm": "auto"}},
	}})
	c := m.NewChat("/tmp/stop")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/stop", Text: "/s", ModeID: "code"})
	time.Sleep(50 * time.Millisecond)
	m.Interrupt(c.ID) // ⌘. while waiting for confirmation
	waitIdle(t, m, c)
	st := c.Items[1].Checklist
	if st.Status != "stopped" || st.Steps[0].Status != "skipped" || st.Steps[1].Status != "skipped" || len(f.all()) != 0 {
		t.Fatalf("%+v turns=%d", st, len(f.all()))
	}
}

func TestChecklistStepReportsFailure(t *testing.T) {
	f := &fakeProvider{reply: func(n int, o claude.TurnOptions) []claude.Event {
		return []claude.Event{{Kind: "text", ID: "f" + itoa(n), Text: "Push was rejected.\nSTEP: failed — no permission to push"}}
	}}
	m := newTestManager(t, f)
	_ = store.WriteJSON(store.AppDir()+"/commands.json", []map[string]any{{
		"id": "p", "name": "p", "kind": "checklist", "prefix": "", "suffix": "",
		"steps": []map[string]any{{"id": "a", "title": "A", "prompt": "a", "confirm": "auto"}, {"id": "b", "title": "B", "prompt": "b", "confirm": "auto"}},
	}})
	c := m.NewChat("/tmp/fail")
	_ = m.Send(SendRequest{ChatID: c.ID, ProjectRoot: "/tmp/fail", Text: "/p", ModeID: "code"})
	waitIdle(t, m, c)
	st := c.Items[1].Checklist
	if st.Status != "failed" || st.Steps[0].Status != "error" || st.Steps[1].Status != "skipped" || len(f.all()) != 1 || c.Status != "error" {
		t.Fatalf("%+v turns=%d status=%s", st, len(f.all()), c.Status)
	}
	if !strings.Contains(st.Steps[0].Result, "no permission to push") {
		t.Fatal(st.Steps[0].Result)
	}
}
