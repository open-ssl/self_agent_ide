package mcphost

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a fake stdio MCP server (FAKE_MCP=1): it appends a line to
// FAKE_STARTS per start and answers tools/call with a sign-in request until FAKE_AUTH exists.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_MCP") == "1" {
		fakeServer()
		return
	}
	os.Exit(m.Run())
}

func fakeServer() {
	f, _ := os.OpenFile(os.Getenv("FAKE_STARTS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	f.WriteString("start\n")
	f.Close()
	sc := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil || m["id"] == nil {
			continue
		}
		res := map[string]any{}
		switch m["method"] {
		case "initialize":
			res = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			res = map[string]any{"tools": []any{map[string]any{"name": "read", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			if _, err := os.Stat(os.Getenv("FAKE_AUTH")); err == nil {
				res = map[string]any{"content": []any{map[string]any{"type": "text", "text": "file contents"}}}
			} else {
				res = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": "**ACTION REQUIRED: Google Authentication Needed**\nAuthorization URL: https://accounts.example.com/o/oauth2/auth?x=1"}}}
			}
		}
		out.Encode(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": res})
	}
}

func setup(t *testing.T) (*Host, Spec, string, string) {
	t.Helper()
	dir := t.TempDir()
	self, _ := os.Executable()
	starts, auth := filepath.Join(dir, "starts"), filepath.Join(dir, "auth")
	spec := Spec{Workspace: "w", ID: "fake", Server: map[string]any{"command": self, "env": map[string]any{
		"FAKE_MCP": "1", "FAKE_STARTS": starts, "FAKE_AUTH": auth}}, Probe: &Probe{Tool: "read"}}
	sock := filepath.Join(os.TempDir(), "mcphost-test-"+filepath.Base(dir)+".sock")
	h := &Host{Sock: sock}
	if err := h.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, spec, starts, auth
}

// client: what an agent's --mcp-proxy sends through the socket.
type client struct {
	c  net.Conn
	sc *bufio.Scanner
}

func dial(t *testing.T, h *Host, s Spec) *client {
	c, err := net.Dial("unix", h.Sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	b, _ := json.Marshal(Hello{Spec: s})
	c.Write(append(b, '\n'))
	return &client{c, bufio.NewScanner(c)}
}

func (cl *client) req(t *testing.T, id int, method string, params any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	cl.c.SetDeadline(time.Now().Add(20 * time.Second))
	cl.c.Write(append(b, '\n'))
	if !cl.sc.Scan() {
		t.Fatalf("%s: no response", method)
	}
	var m map[string]any
	json.Unmarshal(cl.sc.Bytes(), &m)
	if got, _ := m["id"].(float64); int(got) != id {
		t.Fatalf("%s: id %v, want %d", method, m["id"], id)
	}
	return m
}

func TestAgentsShareOneLongLivedProcessAndStatusIsHonest(t *testing.T) {
	h, spec, starts, auth := setup(t)
	if st := h.Status(spec); st.State != StateStopped || !st.Managed {
		t.Fatalf("before use: %+v", st)
	}
	a := dial(t, h, spec)
	a.req(t, 7, "initialize", map[string]any{})
	if tl := a.req(t, 8, "tools/list", map[string]any{}); !strings.Contains(toJSON(tl), `"read"`) {
		t.Fatalf("tools/list: %v", tl)
	}
	if st := h.Status(spec); st.State != StateRunning {
		t.Fatalf("started, not verified: %+v", st)
	}
	// A real call that asks for sign-in flips the status, with the link.
	a.req(t, 9, "tools/call", map[string]any{"name": "read", "arguments": map[string]any{}})
	st := h.Status(spec)
	if st.State != StateNeedsAuth || !strings.HasPrefix(st.AuthURL, "https://accounts.example.com/") {
		t.Fatalf("needs auth: %+v", st)
	}
	// The user signs in (the long-lived process got the token); Check verifies with the probe.
	os.WriteFile(auth, []byte("1"), 0o600)
	if st := h.Check(context.Background(), spec); st.State != StateOK {
		t.Fatalf("after sign-in: %+v", st)
	}
	// A second agent (another model, another turn) reuses the same process.
	b := dial(t, h, spec)
	b.req(t, 1, "initialize", map[string]any{})
	if r := b.req(t, 2, "tools/call", map[string]any{"name": "read", "arguments": map[string]any{}}); !strings.Contains(toJSON(r), "file contents") {
		t.Fatalf("second agent: %v", r)
	}
	a.c.Close()
	b.c.Close()
	time.Sleep(100 * time.Millisecond)
	if data, _ := os.ReadFile(starts); strings.Count(string(data), "start") != 1 {
		t.Fatalf("connector started %d times, want 1 long-lived process", strings.Count(string(data), "start"))
	}
	if st := h.Status(spec); st.State != StateOK {
		t.Fatalf("outlives the agents: %+v", st)
	}
}

func TestSyncStopsRemovedConnector(t *testing.T) {
	h, spec, _, _ := setup(t)
	h.Check(context.Background(), spec)
	h.Sync(nil)
	if st := h.Status(spec); st.State != StateStopped {
		t.Fatalf("after sync: %+v", st)
	}
}

func TestRemoteIsNotHosted(t *testing.T) {
	h := &Host{}
	if st := h.Status(Spec{ID: "r", Server: map[string]any{"type": "http", "url": "https://x"}}); st.Managed {
		t.Fatalf("remote: %+v", st)
	}
}

func TestAuthRequest(t *testing.T) {
	if _, ok := AuthRequest("Here is a document about authentication needed for SSO", false); ok {
		t.Fatal("successful content mentioning auth is not a sign-in request")
	}
	if u, ok := AuthRequest("Error: not authenticated. Open https://id.example.com/login?s=1 to sign in", true); !ok || u != "https://id.example.com/login?s=1" {
		t.Fatalf("got %q %v", u, ok)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
