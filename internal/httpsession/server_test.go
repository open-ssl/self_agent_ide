package httpsession

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// rpc: send one JSON-RPC call to a server loop running over the given pipes and read its reply.
func call(t *testing.T, w *bufio.Writer, r *bufio.Reader, id int, method string, params map[string]any) map[string]any {
	t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, _ := json.Marshal(req)
	if _, err := w.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
	_ = w.Flush()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("bad reply %q: %v", line, err)
	}
	return resp
}

func startServer(t *testing.T, cfg Config) (*bufio.Writer, *bufio.Reader) {
	t.Helper()
	b, _ := json.Marshal(cfg)
	t.Setenv("SELF_IDE_HTTP_SESSION", string(b))
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() { RunServer(inR, outW) }()
	return bufio.NewWriter(inW), bufio.NewReader(outR)
}

func TestLoginCookieAndReloginOn401(t *testing.T) {
	var logins int32
	var sessionCookie = "tok-1"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&logins, 1)
		if n == 2 {
			sessionCookie = "tok-2"
		}
		http.SetCookie(w, &http.Cookie{Name: "sc_session", Value: sessionCookie})
		w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/api/v1/data", func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("sc_session")
		if err != nil || ck.Value != sessionCookie {
			w.WriteHeader(401)
			w.Write([]byte("no"))
			return
		}
		w.Write([]byte(`{"hello":"world"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("TEST_LOGIN", "manager@example.com")
	t.Setenv("TEST_PASSWORD", "secret")
	cfg := Config{
		BaseURL: srv.URL, LoginPath: "/api/auth/login", LoginBody: `{"login":"{{login}}","password":"{{password}}"}`,
		LoginEnv: "TEST_LOGIN", PasswordEnv: "TEST_PASSWORD", Cookie: "sc_session",
	}
	w, r := startServer(t, cfg)
	call(t, w, r, 0, "initialize", map[string]any{})

	resp := call(t, w, r, 1, "tools/call", map[string]any{"name": requestTool, "arguments": map[string]any{"method": "GET", "path": "/api/v1/data"}})
	result := resp["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("first call failed: %+v", result)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "HTTP 200") || !strings.Contains(text, "world") {
		t.Fatalf("unexpected: %s", text)
	}
	if atomic.LoadInt32(&logins) != 1 {
		t.Fatalf("expected one login, got %d", logins)
	}

	// The server rotates the session: the next call gets 401 once, the connector re-logs-in
	// transparently and the caller sees a clean 200.
	sessionCookie = "ROTATED"
	resp2 := call(t, w, r, 2, "tools/call", map[string]any{"name": requestTool, "arguments": map[string]any{"method": "GET", "path": "/api/v1/data"}})
	result2 := resp2["result"].(map[string]any)
	if result2["isError"] == true {
		t.Fatalf("relogin call failed: %+v", result2)
	}
	if atomic.LoadInt32(&logins) != 2 {
		t.Fatalf("expected a relogin, got %d logins", logins)
	}
}

func TestReadOnlyBlocksWrites(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sc_session", Value: "t"})
		w.Write([]byte("{}"))
	}))
	defer srv.Close()
	t.Setenv("TEST_LOGIN", "u")
	t.Setenv("TEST_PASSWORD", "p")
	cfg := Config{BaseURL: srv.URL, LoginPath: "/login", LoginBody: "{}", LoginEnv: "TEST_LOGIN", PasswordEnv: "TEST_PASSWORD", Cookie: "sc_session"}
	w, r := startServer(t, cfg)
	call(t, w, r, 0, "initialize", map[string]any{})
	resp := call(t, w, r, 1, "tools/call", map[string]any{"name": requestTool, "arguments": map[string]any{"method": "POST", "path": "/api/v1/data"}})
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("a write must be blocked by default: %+v", result)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "read-only") {
		t.Fatalf("unexpected: %s", text)
	}
}

func TestMissingCredentialsReportLoginRequired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) }))
	defer srv.Close()
	os.Unsetenv("TEST_LOGIN2")
	os.Unsetenv("TEST_PASSWORD2")
	cfg := Config{BaseURL: srv.URL, LoginPath: "/login", LoginBody: "{}", LoginEnv: "TEST_LOGIN2", PasswordEnv: "TEST_PASSWORD2", Cookie: "sc_session"}
	w, r := startServer(t, cfg)
	call(t, w, r, 0, "initialize", map[string]any{})
	resp := call(t, w, r, 1, "tools/call", map[string]any{"name": ensureTool, "arguments": map[string]any{}})
	result := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("expected an error: %+v", result)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(strings.ToLower(text), "login required") {
		t.Fatalf("the mcphost host recognizes this exact phrase to show Sign-in required: %s", text)
	}
}
