package gui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRun records every command and answers with a canned result.
type fakeRun struct {
	calls  [][]string
	fail   map[string]error
	output map[string]string
}

func (f *fakeRun) run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if err := f.fail[name]; err != nil {
		return "", err
	}
	return f.output[name], nil
}

// withFake installs the fake runner for the test.
func withFake(t *testing.T, f *fakeRun) {
	t.Helper()
	oldRun := run
	run = f.run
	t.Cleanup(func() { run = oldRun })
}

// rpc sends the given requests through RunServer and returns the parsed reply lines.
func rpc(t *testing.T, reqs ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if code := RunServer(strings.NewReader(strings.Join(reqs, "\n")+"\n"), &out); code != 0 {
		t.Fatalf("RunServer exit code = %d, want 0", code)
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad reply line %q: %v", line, err)
		}
		replies = append(replies, m)
	}
	return replies
}

// Only the IDE-specific tools remain; screen input is DeskDive's.
func TestToolsListIsIDEOnly(t *testing.T) {
	replies := rpc(t, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools := replies[0]["result"].(map[string]any)["tools"].([]any)
	var got []string
	for _, x := range tools {
		got = append(got, x.(map[string]any)["name"].(string))
	}
	want := "gui_open_url,gui_launch_ide,gui_close_ide"
	if strings.Join(got, ",") != want {
		t.Fatalf("tools = %v, want %s", got, want)
	}
}

func TestOpenURLRejectsOtherSchemes(t *testing.T) {
	f := &fakeRun{}
	withFake(t, f)
	replies := rpc(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mcp__selfide-gui__gui_open_url","arguments":{"url":"javascript:alert(1)"}}}`)
	if replies[0]["result"].(map[string]any)["isError"] != true || len(f.calls) != 0 {
		t.Fatalf("must refuse: %v calls=%v", replies[0], f.calls)
	}
	replies = rpc(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gui_open_url","arguments":{"url":"https://example.com","browser":"Safari"}}}`)
	if replies[0]["result"].(map[string]any)["isError"] != false || strings.Join(f.calls[0], " ") != "open -a Safari https://example.com" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestCloseIDERefusesPathOutsideTemp(t *testing.T) {
	withFake(t, &fakeRun{})
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(home, "not-a-sandbox")
	if withinTemp(outside) {
		t.Fatalf("%s should not count as a temp dir", outside)
	}
	sandboxes.Lock()
	sandboxes.m[999999] = outside
	sandboxes.Unlock()
	if _, err := actionCloseIDE(999999); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("outside dir must not be touched")
	}
	sandboxes.Lock()
	_, stillKnown := sandboxes.m[999999]
	sandboxes.Unlock()
	if stillKnown {
		t.Fatal("the refused pid should be forgotten")
	}
}

func TestCloseIDERemovesTempDir(t *testing.T) {
	withFake(t, &fakeRun{})
	dir, err := os.MkdirTemp("", "selfide-gui-test-")
	if err != nil {
		t.Fatal(err)
	}
	if !withinTemp(dir) {
		t.Fatalf("%s should count as a temp dir", dir)
	}
	sandboxes.Lock()
	sandboxes.m[999998] = dir
	sandboxes.Unlock()
	if _, err := actionCloseIDE(999998); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s should be removed, stat err = %v", dir, err)
	}
}
