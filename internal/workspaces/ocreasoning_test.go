package workspaces

import (
	"encoding/json"
	"testing"
)

func TestReasoningFor(t *testing.T) {
	cases := []struct {
		model    string
		thinking bool
		effort   string
		want     string
	}{
		{"opencode-go/deepseek-v4.1-flash", false, "", ReasoningNone},
		{"opencode-go/deepseek-v4.1-flash", false, "high", ReasoningNone}, // effort does nothing while thinking is off
		{"opencode:opencode-go/deepseek-v4.1-flash", true, "low", "low"},
		{"opencode-go/deepseek-v4.1-flash", true, "max", "high"},
		{"opencode-go/deepseek-v4.1-flash", true, "", ReasoningDefault},
		{"opencode/big-pickle", false, "", ReasoningDefault}, // not DeepSeek: untouched
	}
	for _, c := range cases {
		if got := ReasoningFor(c.model, c.thinking, c.effort); got != c.want {
			t.Errorf("%s thinking=%v effort=%q: %q, want %q", c.model, c.thinking, c.effort, got, c.want)
		}
	}
}

func TestReasoningConfig(t *testing.T) {
	cfg := ReasoningConfig(map[string]string{
		"opencode-go/deepseek-v4.1-flash": ReasoningNone,
		"opencode/big-pickle":             ReasoningNone,
		"opencode-go/deepseek-x":          ReasoningDefault,
	})
	b, _ := json.Marshal(cfg)
	const want = `{"provider":{"opencode-go":{"models":{"deepseek-v4.1-flash":{"options":{"reasoningEffort":"none"}}}}}}`
	if string(b) != want {
		t.Fatalf("%s\nwant %s", b, want)
	}
	if ReasoningConfig(map[string]string{"opencode/big-pickle": ReasoningNone}) != nil {
		t.Fatal("a non-DeepSeek model must not get the option")
	}
}
