package toolout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func stage(level string, calls *[]string, f func() (string, error)) Stage {
	return Stage{Level: level, Timeout: time.Second, Ask: func(ctx context.Context, p string) (string, error) {
		*calls = append(*calls, level)
		return f()
	}}
}

// The ladder climbs ollama → haiku → sonnet and stops at the first usable answer; the heavy
// model is never a rung.
func TestLadderFallback(t *testing.T) {
	big := strings.Repeat("compiling module x\nerror: something broke in pkg/a.go:12\n", 400) + "unique tail"
	for name, tc := range map[string]struct {
		ollama, haiku, sonnet func() (string, error)
		want                  string
		calls                 int
	}{
		"ollama answers":   {ok("ollama sum"), ok("x"), ok("x"), "ollama", 1},
		"ollama down":      {fail, ok("haiku sum"), ok("x"), "haiku", 2},
		"haiku unusable":   {fail, ok(big + big), ok("sonnet sum"), "sonnet", 3},
		"all fail → clip":  {fail, fail, fail, LevelDeterministic, 3},
		"ollama times out": {slow, ok("haiku sum"), ok("x"), "haiku", 2},
	} {
		var calls []string
		st := []Stage{stage("ollama", &calls, tc.ollama), stage("haiku", &calls, tc.haiku), stage("sonnet", &calls, tc.sonnet)}
		st[0].Timeout = 50 * time.Millisecond
		r := Process(context.Background(), "Bash", big, true, st)
		if r.Level != tc.want || len(calls) != tc.calls || !strings.HasPrefix(r.Text, Marker) || r.Saved() <= 0 {
			t.Errorf("%s: level %s, calls %v, saved %d", name, r.Level, calls, r.Saved())
		}
		for _, c := range calls {
			if c == "opus" {
				t.Fatal("opus must never process output")
			}
		}
	}
}

func ok(s string) func() (string, error) { return func() (string, error) { return s, nil } }
func fail() (string, error)              { return "", errors.New("down") }
func slow() (string, error)              { time.Sleep(200 * time.Millisecond); return "late", nil }

func TestShortStaysAndNoDoubleProcessing(t *testing.T) {
	if r := Process(context.Background(), "Bash", "ok\n", false, nil); r.Level != LevelNone || r.Text != "ok\n" {
		t.Fatalf("short: %+v", r)
	}
	r := Process(context.Background(), "Bash", strings.Repeat("line\n", 5000), false, nil)
	if r.Level != LevelDeterministic || len(r.Text) > 200 {
		t.Fatalf("repeats collapse without a model: %d %q", len(r.Text), r.Text)
	}
	if again := Process(context.Background(), "Bash", r.Text, false, nil); again.Level != LevelNone {
		t.Fatal("a processed result is not processed again")
	}
}

func TestGrepAndReadLimits(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&b, "src/a%d.go:%d:func X()\n", i, i)
		fmt.Fprintf(&b, "node_modules/lib/i%d.js:1:func X()\n", i)
	}
	g := Prefilter("Grep", b.String())
	if n := strings.Count(g, "\n") + 1; n > GrepMax+2 || strings.Contains(g, "node_modules/lib") || !strings.Contains(g, "380 more matches") || !strings.Contains(g, "500 matches in generated") {
		t.Fatalf("grep: %d lines\n%s", n, g[len(g)-300:])
	}
	var f strings.Builder
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&f, "%6d\tline %d\n", i, i)
	}
	rd := Prefilter("Read", f.String())
	if n := strings.Count(rd, "\n") + 1; n > ReadMax+1 || !strings.Contains(rd, "offset/limit") || !strings.Contains(rd, "line 3000") {
		t.Fatalf("read: %d lines", n)
	}
}

func TestAnsiStripped(t *testing.T) {
	if s := Prefilter("Bash", "\x1b[31merror\x1b[0m"); s != "error" {
		t.Fatalf("%q", s)
	}
}
