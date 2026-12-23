package workspaces

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func ws() Workspace {
	return Workspace{ID: "w", Name: "W", Integrations: []Integration{
		{ID: "figma", Policy: "onDemand", Server: map[string]any{"command": "x"}, Summary: "Figma designs", Triggers: Triggers{URLs: []string{"figma.com"}, Files: []string{"*.fig"}}},
		{ID: "notes", Policy: "onDemand", Server: map[string]any{"command": "y"}, Triggers: Triggers{Keywords: []string{"obsidian", "/замет\\w+/"}}},
		{ID: "always", Policy: "always", Server: map[string]any{"command": "z"}},
	}}
}

func TestRoute(t *testing.T) {
	w := ws()
	cases := map[string][]string{
		"look at https://www.figma.com/file/abc": {"figma"},
		"проверь заметки по проекту":             {"notes"},
		"open design.fig please":                 {"figma"},
		"plain question about the code":          nil,
		"use @notes and also Obsidian":           {"notes"},
	}
	for text, want := range cases {
		got := Route(w, text, nil)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: got %v want %v", text, got, want)
		}
	}
	if got := Route(w, "see attached", []string{"/tmp/a/mock.FIG"}); len(got) != 1 {
		t.Errorf("attachment glob: %v", got)
	}
}

func TestMCPConfigAndCatalog(t *testing.T) {
	w := ws()
	cfg, allowed := MCPConfig(w, []string{"figma"}, []Integration{w.Integrations[1]}, "/bin/ide", SelfOptions{})
	var parsed struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if json.Unmarshal([]byte(cfg), &parsed) != nil || parsed.MCPServers["figma"] == nil || parsed.MCPServers[SelfServer] == nil || parsed.MCPServers["notes"] != nil {
		t.Fatalf("cfg %s", cfg)
	}
	if strings.Join(allowed, ",") != "mcp__figma,"+RequestTool {
		t.Fatalf("allowed %v", allowed)
	}
	if p := CatalogPrompt([]Integration{w.Integrations[1]}); !strings.Contains(p, "- notes:") {
		t.Fatal(p)
	}
	if cfg, _ := MCPConfig(w, nil, nil, "/bin/ide", SelfOptions{}); cfg != "" {
		t.Fatal("nothing to load must give no --mcp-config")
	}
}

func TestSelfServerAnswersToolCall(t *testing.T) {
	t.Setenv("SELF_IDE_INTEGRATIONS", `[{"id":"figma","summary":"x"}]`)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"request_integration","arguments":{"id":"figma"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"request_integration","arguments":{"id":"nope"}}}`,
	}, "\n")
	var out bytes.Buffer
	RunSelfServer(strings.NewReader(in), &out)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 4 replies (notification gets none): %s", out.String())
	}
	if !strings.Contains(lines[0], `"2025-06-18"`) || !strings.Contains(lines[1], `"enum":["figma"]`) {
		t.Fatalf("%s\n%s", lines[0], lines[1])
	}
	if !strings.Contains(lines[2], `"isError":false`) || !strings.Contains(lines[3], `"isError":true`) {
		t.Fatalf("%s\n%s", lines[2], lines[3])
	}
}

func TestResolveModesInheritance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := New()
	global := func() []M { return []M{{"id": "code", "label": "Code", "prefix": "", "supervisor": true}} }
	other := Workspace{ID: "o", Name: "O", Modes: []M{{"id": "bug", "label": "Bug", "prefix": "find the bug"}}}
	if err := s.Save([]Workspace{defaultWorkspace(), other}); err != nil {
		t.Fatal(err)
	}
	me := Workspace{ID: "me", Name: "Me", Modes: []M{
		{"id": "c2", "extends": M{"workspaceId": "global", "modeId": "code"}, "overrides": M{"label": "My code"}},
		{"id": "b2", "extends": M{"workspaceId": "o", "modeId": "bug"}},
		{"id": "gone", "extends": M{"workspaceId": "o", "modeId": "missing"}},
	}}
	got := s.ResolveModes(me, global)
	if len(got) != 2 || got[0]["label"] != "My code" || got[0]["supervisor"] != true || got[1]["prefix"] != "find the bug" || got[1]["id"] != "b2" {
		t.Fatalf("%v", got)
	}
	if len(s.ResolveModes(Workspace{ID: "x"}, global)) != 1 {
		t.Fatal("no own modes = global")
	}
}

func TestSaveValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := New()
	a := Workspace{ID: "a", Name: "A", Projects: []string{"/p"}}
	b := Workspace{ID: "b", Name: "B", Projects: []string{"/p"}}
	if s.Save([]Workspace{defaultWorkspace(), a, b}) == nil {
		t.Fatal("a project in two workspaces must fail")
	}
	if s.Save([]Workspace{a}) == nil {
		t.Fatal("Default cannot be deleted")
	}
	if err := s.Save([]Workspace{defaultWorkspace(), a}); err != nil {
		t.Fatal(err)
	}
	if s.ForProject("/p/sub").ID != "a" || s.ForProject("/q").ID != DefaultID {
		t.Fatal("ForProject")
	}
}

func TestEnvAccounts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := Workspace{ID: "e", Name: "E", ClaudeAccount: "work", Env: map[string]string{"A": "1"},
		GitHub: &GitHubAccount{GHConfigDir: "~/gh-work", GitName: "N", GitEmail: "n@x", SSHKey: "~/.ssh/k"}, Google: &GoogleAccount{CredentialsPath: "/c.json"}}
	env, err := Env(w)
	if err != nil {
		t.Fatal(err)
	}
	if env["A"] != "1" || !strings.HasSuffix(env["CLAUDE_CONFIG_DIR"], "claude-accounts/work") || !strings.HasSuffix(env["GH_CONFIG_DIR"], "gh-work") ||
		!strings.Contains(env["GIT_SSH_COMMAND"], "IdentitiesOnly") || env["GOOGLE_APPLICATION_CREDENTIALS"] != "/c.json" {
		t.Fatalf("%v", env)
	}
	b, _ := os.ReadFile(env["GIT_CONFIG_GLOBAL"])
	if !strings.Contains(string(b), "email = n@x") {
		t.Fatal(string(b))
	}
}

func TestKeychainSecret(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1 (touches the login Keychain)")
	}
	const ws, name = "selfide-test", "TEST_SECRET"
	defer SecretDelete(ws, name)
	val := `va"l with spaces \ and quotes`
	if err := SecretSet(ws, name, val); err != nil {
		t.Fatal(err)
	}
	got, err := SecretGet(ws, name)
	if err != nil || got != val {
		t.Fatalf("%q %v", got, err)
	}
	env, err := Env(Workspace{ID: ws, Name: "T", Secrets: []string{name, "MISSING_ONE"}})
	if env[name] != val || err == nil || !strings.Contains(err.Error(), "MISSING_ONE") {
		t.Fatalf("%v %v", env, err)
	}
}
