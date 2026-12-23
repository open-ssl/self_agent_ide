package smartbash

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"selfide/internal/toolout"
)

func TestShortOkIsRaw(t *testing.T) {
	r := Run(context.Background(), t.TempDir(), "echo hi", 10*time.Second, nil)
	if r.Source != "raw" || strings.TrimSpace(r.Output) != "hi" || r.Status != "ok" {
		t.Fatalf("%+v", r)
	}
}

func TestFailureRulesFallback(t *testing.T) {
	down := func(context.Context, string) (string, string, error) { return "", "", errors.New("off") }
	r := Run(context.Background(), t.TempDir(), "echo building; echo 'error: boom' >&2; exit 3", 10*time.Second, down)
	if r.Status != "failed" || r.ExitCode != 3 || r.Source != "rules" || len(r.Errors) != 1 || !strings.Contains(r.Tail, "boom") {
		t.Fatalf("%+v", r)
	}
}

func TestLongOutputSummarized(t *testing.T) {
	out := strings.Repeat("ok line\n", 1000) + "FAIL TestX\n"
	sum := func(context.Context, string) (string, string, error) {
		return `{"summary":"1 test failed","errors":["FAIL TestX"]}`, "ollama:qwen2.5:1.5b", nil
	}
	r := Compress(context.Background(), out, "failed", 1, sum)
	if r.Source != "ollama:qwen2.5:1.5b" || r.Summary != "1 test failed" || r.Tail == "" {
		t.Fatalf("%+v", r)
	}
	bad := func(context.Context, string) (string, string, error) { return "not json", "ollama:qwen2.5:1.5b", nil }
	if r := Compress(context.Background(), out, "failed", 1, bad); r.Source != "rules" {
		t.Fatalf("junk must fall back to rules: %+v", r)
	}
}

func TestLadderSummarizer(t *testing.T) {
	down := toolout.Stage{Level: "ollama", Ask: func(context.Context, string) (string, error) { return "", errors.New("down") }}
	junk := toolout.Stage{Level: "haiku", Ask: func(context.Context, string) (string, error) { return "no json here", nil }}
	good := toolout.Stage{Level: "sonnet", Ask: func(context.Context, string) (string, error) {
		return "Here you go:\n```json\n{\"summary\":\"tests failed\",\"errors\":[\"FAIL x\"]}\n```", nil
	}}
	out := strings.Repeat("progress 10%\nprogress 20%\n", 1000) + "FAIL x\n"
	r := Compress(context.Background(), out, "failed", 1, LadderSummarizer([]toolout.Stage{down, junk, good}))
	if r.Source != "sonnet" || r.Summary != "tests failed" || r.RawChars != len(out) {
		t.Fatalf("%+v", r)
	}
}
