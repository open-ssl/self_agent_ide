package hcache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func eng(t *testing.T) (*Engine, string) {
	root := t.TempDir()
	return &Engine{Root: root, Store: Store{Dir: t.TempDir()}, Session: &Session{}}, root
}

func write(t *testing.T, p, s string) {
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadHitAndInvalidate(t *testing.T) {
	e, root := eng(t)
	f := filepath.Join(root, "a.txt")
	write(t, f, "one\ntwo\n")
	r1 := e.Read("a.txt", 0, 0)
	if !strings.Contains(r1, "1\tone") || e.st.Misses != 1 {
		t.Fatalf("miss expected: %s %+v", r1, e.st)
	}
	e2 := &Engine{Root: root, Store: e.Store, Session: &Session{}}
	if r := e2.Read("a.txt", 0, 0); !strings.Contains(r, "(cached)") || e2.st.Hits != 1 {
		t.Fatalf("hit expected: %s %+v", r, e2.st)
	}
	if r := e2.Read("a.txt", 0, 0); !strings.Contains(r, "unchanged") || strings.Contains(r, "one") {
		t.Fatalf("repeat must be a pointer: %s", r)
	}
	write(t, f, "one\nCHANGED\n")
	e3 := &Engine{Root: root, Store: e.Store, Session: &Session{}}
	r := e3.Read("a.txt", 0, 0)
	if !strings.Contains(r, "CHANGED") || e3.st.Invalidated != 1 || e3.st.Hits != 0 {
		t.Fatalf("stale data served: %s %+v", r, e3.st)
	}
}

func TestPathEscape(t *testing.T) {
	e, _ := eng(t)
	if r := e.Read("../../etc/passwd", 0, 0); !strings.HasPrefix(r, "error:") {
		t.Fatal(r)
	}
}

func TestGrepInvalidatesOnNewFile(t *testing.T) {
	e, root := eng(t)
	write(t, filepath.Join(root, "a.go"), "func Foo() {}\n")
	if r := e.Grep("Foo", "", "*.go"); !strings.Contains(r, "a.go:1") {
		t.Fatal(r)
	}
	e2 := &Engine{Root: root, Store: e.Store, Session: &Session{}}
	if r := e2.Grep("Foo", "", "*.go"); !strings.Contains(r, "(cached)") {
		t.Fatal(r)
	}
	write(t, filepath.Join(root, "b.go"), "var Foo = 1\n")
	e3 := &Engine{Root: root, Store: e.Store, Session: &Session{}}
	if r := e3.Grep("Foo", "", "*.go"); !strings.Contains(r, "b.go:1") || e3.st.Invalidated != 1 {
		t.Fatalf("%s %+v", r, e3.st)
	}
}

func TestBatchFooter(t *testing.T) {
	e, root := eng(t)
	write(t, filepath.Join(root, "a.txt"), "x\n")
	out := e.Batch([]Op{{Op: "read", Path: "a.txt"}, {Op: "grep", Pattern: "x"}, {Op: "bogus"}})
	st, ok := ParseFooter(out)
	if !ok || st.Calls != 3 || st.Misses != 2 || !strings.Contains(out, "unknown op") {
		t.Fatalf("%s %+v", out, st)
	}
}

func big(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("line filler text number " + strings.Repeat("x", 20) + "\n")
	}
	return b.String()
}

func TestPrepareLocalModelSpansAndCache(t *testing.T) {
	e, root := eng(t)
	write(t, filepath.Join(root, "a.go"), big(300)+"func Target() {}\n")
	calls := 0
	e.Ask = func(ctx context.Context, p string) (string, string, error) {
		calls++
		return `{"spans":[{"file":"a.go","start":301,"end":301}]}`, "ollama:test", nil
	}
	out := e.Prepare("find Target", []string{"a.go"})
	st, _ := ParseFooter(out)
	if !strings.Contains(out, "301\tfunc Target") || st.Local != "ollama:test" || st.Fallback || st.RawChars <= st.OutChars {
		t.Fatalf("%s %+v", out, st)
	}
	e2 := &Engine{Root: root, Store: e.Store, Session: &Session{}, Ask: e.Ask}
	e2.Prepare("find Target", []string{"a.go"})
	if calls != 1 || e2.st.Hits != 1 {
		t.Fatalf("model must not run on a hit: calls=%d %+v", calls, e2.st)
	}
	write(t, filepath.Join(root, "a.go"), big(300)+"func Target2() {}\n")
	e3 := &Engine{Root: root, Store: e.Store, Session: &Session{}, Ask: e.Ask}
	e3.Prepare("find Target", []string{"a.go"})
	if calls != 2 {
		t.Fatalf("changed input must re-run the model: %d", calls)
	}
}

func TestPrepareFallbacks(t *testing.T) {
	for name, ask := range map[string]Asker{
		"none":    nil,
		"error":   func(context.Context, string) (string, string, error) { return "", "", errors.New("down") },
		"garbage": func(context.Context, string) (string, string, error) { return "sorry", "ollama:x", nil },
		"badspan": func(context.Context, string) (string, string, error) {
			return `{"spans":[{"file":"a.go","start":1,"end":99999}]}`, "ollama:x", nil
		},
	} {
		e, root := eng(t)
		e.Ask = ask
		write(t, filepath.Join(root, "a.go"), big(300)+"func Target() {}\n")
		out := e.Prepare("find Target", []string{"a.go"})
		st, _ := ParseFooter(out)
		if !st.Fallback || !strings.Contains(out, "func Target") || !strings.Contains(out, "NOTE:") {
			t.Fatalf("%s: %s %+v", name, out, st)
		}
		if _, ok := e.Store.Get(Sum("prepare", "find Target", map[bool]string{true: "ask"}[ask != nil]), "x"); ok {
			t.Fatal("fallback cached")
		}
	}
}

func TestPrepareSmallInputNoModel(t *testing.T) {
	e, root := eng(t)
	write(t, filepath.Join(root, "a.go"), "package a\n")
	e.Ask = func(context.Context, string) (string, string, error) { t.Fatal("model used"); return "", "", nil }
	if out := e.Prepare("x", []string{"a.go"}); !strings.Contains(out, "package a") {
		t.Fatal(out)
	}
	_ = time.Second
}
