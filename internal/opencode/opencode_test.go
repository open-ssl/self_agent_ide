package opencode

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func parseFile(t *testing.T, name string) (*Parser, []claude.Event) {
	t.Helper()
	contextWindow = func(string) float64 { return 200000 }
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := &Parser{Model: "opencode/big-pickle"}
	var out []claude.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		out = append(out, p.Line(sc.Text())...)
	}
	return p, out
}

// The renderer iterates the capability lists of an init event; a nil slice serializes as null.
func TestInitEventListsAreNeverNil(t *testing.T) {
	_, evs := parseFile(t, "tool.jsonl")
	for _, e := range evs {
		if e.Kind != "init" {
			continue
		}
		b, _ := json.Marshal(e)
		for _, k := range []string{"SlashCommands", "Skills", "Agents"} {
			if strings.Contains(string(b), `"`+k+`":null`) {
				t.Fatalf("%s is nil: %s", k, b)
			}
		}
		return
	}
	t.Fatal("no init event")
}

func kinds(evs []claude.Event) string {
	var k []string
	for _, e := range evs {
		k = append(k, e.Kind)
	}
	return strings.Join(k, ",")
}

func TestParseToolTurn(t *testing.T) {
	p, evs := parseFile(t, "tool.jsonl")
	if got := kinds(evs); got != "init,toolUse,toolResult,usage,text,usage" {
		t.Fatal(got)
	}
	if evs[0].SessionID != "ses_d9982ea34ffeA41gt167ea56D7" || evs[0].Model != "opencode/big-pickle" {
		t.Fatalf("init %+v", evs[0])
	}
	if evs[1].Name != "Bash" || evs[2].ToolUseID != evs[1].ID || evs[2].Content != "hello world\n" || evs[2].IsError {
		t.Fatalf("tool %+v %+v", evs[1], evs[2])
	}
	if in, _ := evs[1].Input.(map[string]any); in["command"] != "cat a.txt" {
		t.Fatalf("input %+v", evs[1].Input)
	}
	if u := evs[3]; u.InputTokens != 5507 || u.CacheRead != 2560 || u.OutputTokens != 120 || u.UsedTokens != 5507+2560+120 {
		t.Fatalf("usage %+v", u)
	}
	r := p.Result(0, "")
	if r.IsError || r.SessionID == "" || r.ResultModel == nil || *r.ResultModel != "opencode/big-pickle" || r.ContextWindow == nil || len(r.ModelUsage) != 1 {
		t.Fatalf("result %+v", r)
	}
	if mu := r.ModelUsage[0]; mu.InputTokens != 5507+137 || mu.CacheRead != 2560+8064 {
		t.Fatalf("model usage %+v", mu)
	}
}

func TestParseDeniedAndSubagent(t *testing.T) {
	_, evs := parseFile(t, "denied.jsonl")
	if evs[2].Kind != "toolResult" || !evs[2].IsError || !strings.Contains(evs[2].Content, "Permission denied") {
		t.Fatalf("denied %+v", evs[2])
	}
	_, evs = parseFile(t, "subagent.jsonl")
	var task *claude.Event
	for i := range evs {
		if evs[i].Kind == "toolUse" && evs[i].Name == "Task" {
			task = &evs[i]
		}
	}
	if task == nil {
		t.Fatal("subagent call not mapped to Task")
	}
	if in, _ := task.Input.(map[string]any); in["subagent_type"] != "general" {
		t.Fatalf("subagent input %+v", task.Input)
	}
}

func TestParseError(t *testing.T) {
	p, evs := parseFile(t, "error.jsonl")
	if kinds(evs) != "init" {
		t.Fatal(kinds(evs))
	}
	r := p.Result(1, "")
	if !r.IsError || !strings.Contains(r.Text, "Model unavailable") {
		t.Fatalf("%+v", r)
	}
	if r := (&Parser{}).Result(1, "boom"); !r.IsError || r.Text != "boom" {
		t.Fatalf("%+v", r)
	}
}

func TestConfigAndArgs(t *testing.T) {
	md := claude.Mode{HeavyModel: "opencode:opencode/big-pickle", Supervisor: true, PermissionMode: "acceptEdits",
		LightModel: "haiku", MidModel: "sonnet", OpenCodeLightModel: "opencode/mimo", DisallowedTools: []string{"WebFetch"}}
	cfg := Config(md, "opencode/big-pickle", `{"mcpServers":{"selfide":{"command":"/bin/ide","args":["--mcp-selfide"],"env":{"A":"1"}},"gh":{"type":"http","url":"https://x","headers":{"H":"v"}}}}`, []string{"/tmp/s.md"})
	b, _ := json.Marshal(cfg)
	s := string(b)
	for _, want := range []string{`"selfide":{"command":["/bin/ide","--mcp-selfide"],"enabled":true,"environment":{"A":"1"},"type":"local"}`,
		`"gh":{"enabled":true,"headers":{"H":"v"},"type":"remote","url":"https://x"}`, `"webfetch":"deny"`, `"model":"opencode/mimo"`, `"instructions":["/tmp/s.md"]`} {
		if !strings.Contains(s, want) {
			t.Errorf("config lacks %s:\n%s", want, s)
		}
	}
	// a Claude mid tier under an OpenCode lead falls back to the lead: no implementer of its own
	if strings.Contains(s, "sonnet") || strings.Contains(s, "haiku") || strings.Contains(s, "opencode:") {
		t.Fatalf("Claude or prefixed ids in opencode config: %s", s)
	}
	a := strings.Join(Args(md, "opencode/big-pickle", "ses_1"), " ")
	if a != "run --standalone --format json -m opencode/big-pickle --session ses_1 --auto" {
		t.Fatal(a)
	}
	safe := claude.Mode{SafeGuard: true, BashAllowlist: []string{"git status"}}
	if a := strings.Join(Args(safe, "x/y", ""), " "); strings.Contains(a, "--auto") {
		t.Fatal("Safe must not auto-approve:", a)
	}
	pb, _ := json.Marshal(Permission(safe))
	ps := string(pb)
	if !strings.HasPrefix(strings.SplitN(ps, `"shell":`, 2)[1], `{"*":"deny","git status":"allow","git status *":"allow"`) ||
		!strings.Contains(ps, `"*\u0026\u0026*":"deny"`) || !strings.Contains(ps, `"edit":"deny"`) {
		t.Fatal(ps)
	}
	if p := Preview(md, "opencode:opencode/big-pickle", "", "sys"); p[1] != "opencode" || !strings.HasPrefix(p[0], "OPENCODE_CONFIG=") {
		t.Fatal(p)
	}
}

// Real `opencode run` on a free model; skipped without the CLI or in -short.
func TestE2ERun(t *testing.T) {
	if testing.Short() || os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	var evs []claude.Event
	turn := Backend{}.RunTurn(claude.TurnOptions{Cwd: t.TempDir(), Prompt: "reply just: ok", Mode: claude.Mode{HeavyModel: "opencode:opencode/deepseek-v4.1-flash"},
		OnEvent: func(e claude.Event) { evs = append(evs, e) }, OnStderr: func(string) {}})
	<-turn.Done()
	if turn.Err != nil || len(evs) == 0 || evs[0].Kind != "init" || evs[len(evs)-1].Kind != "result" || evs[len(evs)-1].IsError {
		t.Fatalf("%v %+v", turn.Err, evs)
	}
}

func TestSystemTextMentionsClaudeTools(t *testing.T) {
	o := claude.TurnOptions{Mode: claude.Mode{Supervisor: true}, MCPInline: `{"mcpServers":{"selfide":{"env":{"SELF_IDE_CLAUDE_ASK_MODEL":"haiku"}}}}`}
	if !strings.Contains(systemText(o), "claude_ask") {
		t.Fatal("supervisor text lacks claude tools")
	}
	o.Mode.Supervisor = false
	if strings.Contains(systemText(o), "claude_ask") {
		t.Fatal("non-supervisor got claude tools note")
	}
}

func TestParseReasoning(t *testing.T) {
	p := &Parser{Model: "m"}
	var th []claude.Event
	for _, l := range []string{
		`{"type":"reasoning","sessionID":"s","part":{"id":"p1","messageID":"msg","text":"think hard"}}`,
		`{"type":"reasoning","sessionID":"s","part":{"id":"p2","messageID":"msg","text":"  "}}`,
	} {
		for _, e := range p.Line(l) {
			if e.Kind == "thinking" {
				th = append(th, e)
			}
		}
	}
	if len(th) != 1 || th[0].Text != "think hard" {
		t.Fatalf("reasoning: %+v", th)
	}
}

func TestConfigReasoningOffByDefault(t *testing.T) {
	m := claude.Mode{Supervisor: true, OpenCodeModel: "opencode-go/deepseek-v4.1-flash", OpenCodeLightModel: "opencode-go/deepseek-v4.1-flash"}
	b, _ := json.Marshal(Config(m, "opencode-go/deepseek-v4.1-flash", "", nil))
	if !strings.Contains(string(b), `"reasoningEffort":"none"`) {
		t.Fatalf("DeepSeek must run without reasoning unless the mode turns it on: %s", b)
	}
	m.Thinking = map[string]bool{"heavy": true}
	m.Efforts = map[string]string{"heavy": "low"}
	m.Supervisor = false
	b, _ = json.Marshal(Config(m, "opencode-go/deepseek-v4.1-flash", "", nil))
	if !strings.Contains(string(b), `"reasoningEffort":"low"`) {
		t.Fatalf("thinking on with effort low: %s", b)
	}
}

func TestSafePermissionAllowAll(t *testing.T) {
	b, err := json.Marshal(SafePermission([]string{"ls", "*"}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"shell":{"*":"allow"`) || strings.Count(s, `"*":`) != 1 {
		t.Fatalf("one allow-all rule expected: %s", s)
	}
	for _, chain := range []string{`"*\u0026\u0026*"`, `"*|*"`, `"*;*"`, `"*$(*"`} {
		if strings.Contains(s, chain) {
			t.Fatalf("%s must not be denied when all commands are allowed: %s", chain, s)
		}
	}
	for _, hard := range []string{`"*\u003e*":"deny"`, `"*sudo*":"deny"`, `"*rm *":"deny"`} {
		if !strings.Contains(s, hard) {
			t.Fatalf("%s must stay: %s", hard, s)
		}
	}
	// Without "*" nothing changes: chains stay denied.
	b, _ = json.Marshal(SafePermission([]string{"ls"}))
	if !strings.Contains(string(b), `"*\u0026\u0026*":"deny"`) || !strings.Contains(string(b), `"*":"deny"`) {
		t.Fatalf("%s", b)
	}
}
