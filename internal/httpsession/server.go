// Package httpsession is a generic stdio MCP connector (`Self IDE --mcp-http-session`) for an
// internal HTTP service that authenticates with a login call and a session cookie or token,
// instead of OAuth. It is one more connector kind under internal/mcphost's model (AGENTS.md,
// "Connectors"): the IDE hosts ONE long-lived process per configured instance, the login happens
// once in it, and every agent reaches the service only through its `request` tool — never by
// a hand-written script, a raw curl/ssh call or credentials pasted into a prompt.
//
// Configured per workspace integration like any other stdio server: the "server.env" of the
// Integration carries SELF_IDE_HTTP_SESSION (this package's JSON config below) and the
// credentials themselves come from the workspace's Keychain-backed Secrets (plain env vars named
// in loginEnv/passwordEnv), never written into the integration's own config file.
package httpsession

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config: SELF_IDE_HTTP_SESSION, one JSON object.
type Config struct {
	BaseURL string `json:"baseURL"`

	LoginPath   string `json:"loginPath"`
	LoginMethod string `json:"loginMethod"` // default POST
	// LoginBody: a JSON (or form) template; {{login}} and {{password}} are substituted, JSON-escaped.
	LoginBody   string `json:"loginBody"`
	LoginEnv    string `json:"loginEnv"`    // env var holding the login/username
	PasswordEnv string `json:"passwordEnv"` // env var holding the password

	// Cookie: the session cookie name to read from the login response and replay on every call.
	Cookie string `json:"cookie"`
	// TokenField / TokenHeader: alternative to a cookie — a dot path into the login response JSON
	// body, sent back as a header (default "Authorization", prefix "Bearer ").
	TokenField  string `json:"tokenField"`
	TokenHeader string `json:"tokenHeader"`
	TokenPrefix string `json:"tokenPrefix"`

	// MePath: optional cheap authenticated GET used to confirm a session is actually valid (the
	// probe / "Sign in" and "Check" buttons call it after logging in).
	MePath   string `json:"mePath"`
	MeMethod string `json:"meMethod"`

	// ReadOnly: when true (the default), `request` refuses any method but GET/HEAD. A read/compare
	// connector should not also be a write path into the service; set it false only when the task
	// genuinely needs writes and the owner accepts that.
	ReadOnly *bool `json:"readOnly"`

	TimeoutSec int `json:"timeoutSec"` // default 20
}

func (c Config) readOnly() bool { return c.ReadOnly == nil || *c.ReadOnly }

func (c Config) timeout() time.Duration {
	if c.TimeoutSec <= 0 {
		return 20 * time.Second
	}
	return time.Duration(c.TimeoutSec) * time.Second
}

func loadConfig() (Config, error) {
	var c Config
	raw := os.Getenv("SELF_IDE_HTTP_SESSION")
	if strings.TrimSpace(raw) == "" {
		return c, fmt.Errorf("SELF_IDE_HTTP_SESSION is not set")
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, fmt.Errorf("SELF_IDE_HTTP_SESSION: %w", err)
	}
	if c.BaseURL == "" || c.LoginPath == "" {
		return c, fmt.Errorf("SELF_IDE_HTTP_SESSION needs at least baseURL and loginPath")
	}
	if c.Cookie == "" && c.TokenField == "" {
		return c, fmt.Errorf("SELF_IDE_HTTP_SESSION needs cookie or tokenField")
	}
	return c, nil
}

// session: the one credential this process holds, in memory only (never written to disk; a
// restart of the IDE's connector host just logs in again from the same env secrets).
type session struct {
	cfg    Config
	client *http.Client

	cookie string // Cookie mode: the live session cookie value
	token  string // TokenField mode: the live token value
	have   bool
}

func newSession(cfg Config) *session {
	return &session{cfg: cfg, client: &http.Client{Timeout: cfg.timeout()}}
}

// login: posts the credentials and captures the resulting cookie or token. The credentials
// themselves are read fresh from the environment on every call, never cached beyond the request.
func (s *session) login() error {
	login := strings.TrimSpace(os.Getenv(s.cfg.LoginEnv))
	password := os.Getenv(s.cfg.PasswordEnv)
	if login == "" || password == "" {
		return fmt.Errorf("login required: the workspace secrets %s / %s are not set", s.cfg.LoginEnv, s.cfg.PasswordEnv)
	}
	body := s.cfg.LoginBody
	body = strings.ReplaceAll(body, "{{login}}", jsonEscape(login))
	body = strings.ReplaceAll(body, "{{password}}", jsonEscape(password))
	method := s.cfg.LoginMethod
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, joinURL(s.cfg.BaseURL, s.cfg.LoginPath), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("login required: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("login required: the service answered %d to the login call: %s", resp.StatusCode, clip(string(data), 300))
	}
	if s.cfg.Cookie != "" {
		for _, ck := range resp.Cookies() {
			if ck.Name == s.cfg.Cookie {
				s.cookie, s.have = ck.Value, true
			}
		}
		if !s.have {
			return fmt.Errorf("login required: the service did not set the %q cookie", s.cfg.Cookie)
		}
		return nil
	}
	var obj any
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("login required: the login response is not JSON: %w", err)
	}
	tok, ok := fieldAt(obj, s.cfg.TokenField)
	if !ok || tok == "" {
		return fmt.Errorf("login required: the login response has no field %q", s.cfg.TokenField)
	}
	s.token, s.have = tok, true
	return nil
}

func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}

func fieldAt(v any, path string) (string, bool) {
	for _, k := range strings.Split(path, ".") {
		if k == "" {
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			return "", false
		}
		v, ok = m[k]
		if !ok {
			return "", false
		}
	}
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	}
	return "", false
}

func joinURL(base, p string) string {
	base = strings.TrimRight(base, "/")
	if p == "" {
		return base
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return base + p
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---- requests ----

type reqArgs struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// do runs one authenticated call, logging in first if no session is held yet and once more,
// transparently, if the service answers 401/403 (the session expired): the caller never sees
// an auth failure as long as the credentials are still valid.
func (s *session) do(a reqArgs) (status int, body string, err error) {
	method := strings.ToUpper(a.Method)
	if method == "" {
		method = http.MethodGet
	}
	if s.cfg.readOnly() && method != http.MethodGet && method != http.MethodHead {
		return 0, "", fmt.Errorf("this connector is read-only: %s is not allowed (ask the owner to set readOnly:false if a write is really needed)", method)
	}
	if !s.have {
		if err := s.login(); err != nil {
			return 0, "", err
		}
	}
	status, body, err = s.one(method, a)
	if err != nil {
		return 0, "", err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if err := s.login(); err != nil {
			return 0, "", err
		}
		status, body, err = s.one(method, a)
		if err != nil {
			return 0, "", err
		}
	}
	return status, body, nil
}

func (s *session) one(method string, a reqArgs) (int, string, error) {
	u := joinURL(s.cfg.BaseURL, a.Path)
	if len(a.Query) > 0 {
		q := url.Values{}
		for k, v := range a.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode()
	}
	var reader io.Reader
	if a.Body != "" {
		reader = strings.NewReader(a.Body)
	}
	req, err := http.NewRequest(method, u, reader)
	if err != nil {
		return 0, "", err
	}
	if a.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range a.Headers {
		req.Header.Set(k, v)
	}
	if s.cfg.Cookie != "" && s.cookie != "" {
		req.AddCookie(&http.Cookie{Name: s.cfg.Cookie, Value: s.cookie})
	}
	if s.cfg.TokenField != "" && s.token != "" {
		h := s.cfg.TokenHeader
		if h == "" {
			h = "Authorization"
		}
		req.Header.Set(h, s.cfg.TokenPrefix+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return resp.StatusCode, clip(string(data), 20000), nil
}

// ensureLogin: the probe tool. Always re-logs-in (the owner clicked "Sign in" or "Check" because
// something looked wrong) and, when configured, confirms with one authenticated GET.
func (s *session) ensureLogin() (string, error) {
	if err := s.login(); err != nil {
		return "", err
	}
	if s.cfg.MePath == "" {
		return "Logged in.", nil
	}
	method := s.cfg.MeMethod
	if method == "" {
		method = http.MethodGet
	}
	status, body, err := s.one(method, reqArgs{Method: method, Path: s.cfg.MePath})
	if err != nil {
		return "", fmt.Errorf("login required: logged in, but %s failed: %w", s.cfg.MePath, err)
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("login required: logged in, but %s answered %d: %s", s.cfg.MePath, status, clip(body, 300))
	}
	return "Logged in: " + clip(body, 500), nil
}

// ---- JSON-RPC (MCP) stdio loop ----

const requestTool = "request"
const ensureTool = "ensure_login"

// RunServer: the stdio MCP server. One process per workspace integration, kept alive by
// internal/mcphost; `s` (and its session) is this one connector's whole state.
func RunServer(in io.Reader, out io.Writer) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "http-session: "+err.Error())
		return 1
	}
	s := newSession(cfg)
	enc := json.NewEncoder(out)
	reply := func(id any, result any) { _ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	toolErr := func(id any, msg string) {
		reply(id, map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": msg}}})
	}
	toolOK := func(id any, text string) {
		reply(id, map[string]any{"content": []map[string]any{{"type": "text", "text": text}}})
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		switch req.Method {
		case "initialize":
			reply(req.ID, map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "http-session", "version": "1"}})
		case "ping":
			reply(req.ID, map[string]any{})
		case "tools/list":
			reply(req.ID, map[string]any{"tools": []any{
				map[string]any{
					"name":        requestTool,
					"description": "Make one authenticated HTTP call to the connector's service (logs in first if needed, re-logs-in once on a 401/403).",
					"inputSchema": map[string]any{"type": "object", "required": []string{"method", "path"}, "properties": map[string]any{
						"method":  map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}},
						"path":    map[string]any{"type": "string", "description": "Path (and query string) relative to the connector's base URL"},
						"query":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
						"headers": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
						"body":    map[string]any{"type": "string", "description": "Raw request body (JSON string), only for a write method"},
					}},
				},
				map[string]any{
					"name":        ensureTool,
					"description": "Log in (again) and confirm the session works. Called by Check / Sign in; an agent normally never needs it.",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				},
			}})
		case "tools/call":
			var p struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			switch p.Name {
			case requestTool:
				var a reqArgs
				_ = json.Unmarshal(p.Args, &a)
				status, body, err := s.do(a)
				if err != nil {
					toolErr(req.ID, err.Error())
					continue
				}
				toolOK(req.ID, fmt.Sprintf("HTTP %d\n%s", status, body))
			case ensureTool:
				text, err := s.ensureLogin()
				if err != nil {
					toolErr(req.ID, err.Error())
					continue
				}
				toolOK(req.ID, text)
			default:
				toolErr(req.ID, "unknown tool: "+p.Name)
			}
		}
	}
	return 0
}
