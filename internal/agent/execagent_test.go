package agent

import "testing"

func TestExecToolMapsOpenCodeToChatTools(t *testing.T) {
	n, in := execTool("read", map[string]any{"filePath": "a.go"})
	if n != "Read" || in["file_path"] != "a.go" {
		t.Fatalf("%s %v", n, in)
	}
	if n, _ := execTool("shell", map[string]any{"command": "ls"}); n != "Bash" {
		t.Fatal(n)
	}
	if n, _ := execTool("Edit", nil); n != "Edit" {
		t.Fatal("Claude names stay")
	}
}

func TestFinishExecutorEndsTheCard(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/x")
	it := &Item{Kind: "tool", ID: "a1", Name: "Agent", Agent: &SubAgent{Status: "running"}}
	m.mu.Lock()
	m.finishExecutor(c, it, "done text", false)
	m.mu.Unlock()
	if it.Agent.Status != "done" || it.Agent.EndedAt == 0 || it.Result == nil || *it.Result != "done text" {
		t.Fatalf("%+v", it)
	}
	it.Agent.Status = "running"
	m.mu.Lock()
	m.finishExecutor(c, it, "boom", true)
	m.mu.Unlock()
	if it.Agent.Status != "error" {
		t.Fatal(it.Agent.Status)
	}
}
