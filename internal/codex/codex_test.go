package codex

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func TestModelID(t *testing.T) {
	for in, want := range map[string]string{"codex:gpt-5-codex": "gpt-5-codex", "codex:": "", "codex:default": "", "codex:o4-mini": "o4-mini"} {
		if got := ModelID(in); got != want {
			t.Errorf("ModelID(%q)=%q want %q", in, got, want)
		}
	}
	if !IsModel("codex:gpt-5") || IsModel("opencode:x") {
		t.Error("IsModel")
	}
	if len(Models()) != 4 {
		t.Error("Models")
	}
}

func TestMCPFlags(t *testing.T) {
	got := mcpFlags(`{"mcpServers":{"ide":{"command":"/bin/x","args":["a","b"],"env":{"K":"V"}},"remote":{"url":"http://x"}}}`)
	want := []string{"-c", `mcp_servers.ide.command="/bin/x"`, "-c", `mcp_servers.ide.args=["a","b"]`, "-c", `mcp_servers.ide.env={K="V"}`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if mcpFlags("") != nil || mcpFlags("{bad") != nil {
		t.Error("empty/bad")
	}
}

func parse(t *testing.T, file string) (*Parser, []claude.Event) {
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	p := &Parser{Model: "gpt-5"}
	var evs []claude.Event
	for _, l := range strings.Split(string(b), "\n") {
		evs = append(evs, p.Line(l)...)
	}
	return p, evs
}

func TestParserSession(t *testing.T) {
	p, evs := parse(t, "session.jsonl")
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	want := []string{"init", "thinking", "toolUse", "toolResult", "text", "usage"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v", kinds)
	}
	if evs[0].SessionID != "th_123" || evs[2].Name != "Bash" || evs[3].Content != "a.go\n" || evs[3].IsError || evs[4].Text != "Done." {
		t.Errorf("events %+v", evs)
	}
	if evs[5].InputTokens != 100 || evs[5].CacheRead != 40 || evs[5].OutputTokens != 7 {
		t.Errorf("usage %+v", evs[5])
	}
	if r := p.Result(0, ""); r.IsError || r.SessionID != "th_123" {
		t.Errorf("result %+v", r)
	}
	if r := p.Result(1, "boom"); !r.IsError {
		t.Error("exit code 1 must be an error")
	}
}

func TestParserFailed(t *testing.T) {
	p, _ := parse(t, "failed.jsonl")
	r := p.Result(1, "")
	if !r.IsError || !strings.Contains(r.Text, "401 unauthorized") || !strings.Contains(r.Text, "codex login") {
		t.Errorf("result %+v", r)
	}
}
