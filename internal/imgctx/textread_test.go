package imgctx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLargeTextReadBlocked(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "backtest.py")
	_ = os.WriteFile(big, []byte(strings.Repeat("x = 1  # some setting\n", 2300)), 0o644)
	small := filepath.Join(dir, "small.py")
	_ = os.WriteFile(small, []byte(strings.Repeat("y = 2\n", 400)), 0o644)

	in := HookInput{ToolName: "Read"}
	in.ToolInput.FilePath = big
	if d := Decide(in, Options{}); !strings.Contains(d.Block, "offset/limit") {
		t.Fatalf("whole read of a large file not blocked: %+v", d)
	}
	in.ToolInput.Limit, in.ToolInput.Offset = float64(150), float64(990)
	if d := Decide(in, Options{}); d.Block != "" {
		t.Fatalf("ranged read blocked: %+v", d)
	}
	in = HookInput{ToolName: "Read"}
	in.ToolInput.FilePath = small
	if d := Decide(in, Options{}); d.Block != "" {
		t.Fatalf("small file blocked: %+v", d)
	}
}

func TestRepeatReadBlockedWithinTurn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	f := filepath.Join(dir, "a.py")
	_ = os.WriteFile(f, []byte(strings.Repeat("a\n", 300)), 0o644)
	rd := func(off, lim any) HookInput {
		in := HookInput{SessionID: "s1", ToolName: "Read"}
		in.ToolInput.FilePath, in.ToolInput.Offset, in.ToolInput.Limit = f, off, lim
		return in
	}
	if d := decideRepeat(rd(float64(100), float64(50)), "t1"); d.Block != "" {
		t.Fatalf("first read blocked: %+v", d)
	}
	if d := decideRepeat(rd(float64(110), float64(20)), "t1"); d.Block == "" {
		t.Fatal("sub-range re-read not blocked")
	}
	if d := decideRepeat(rd(float64(140), float64(40)), "t1"); d.Block != "" {
		t.Fatalf("new lines blocked: %+v", d)
	}
	// Another turn: older results may have been shrunk, re-reading is allowed.
	if d := decideRepeat(rd(float64(110), float64(20)), "t2"); d.Block != "" {
		t.Fatalf("next turn blocked: %+v", d)
	}
	// Whole-file read covers every later range in the turn.
	if d := decideRepeat(rd(nil, nil), "t3"); d.Block != "" {
		t.Fatal(d.Block)
	}
	if d := decideRepeat(rd(float64(5), float64(5)), "t3"); d.Block == "" {
		t.Fatal("range after a whole read not blocked")
	}
	// The file changed (an edit): reading again is allowed.
	_ = os.WriteFile(f, []byte(strings.Repeat("b\n", 301)), 0o644)
	if d := decideRepeat(rd(float64(5), float64(5)), "t3"); d.Block != "" {
		t.Fatalf("changed file blocked: %+v", d)
	}
}

func TestBroadSearchBlocked(t *testing.T) {
	g := func(tool, pat, mode string, hl any) HookDecision {
		in := HookInput{ToolName: tool}
		in.ToolInput.Pattern, in.ToolInput.OutputMode, in.ToolInput.HeadLimit = pat, mode, hl
		return Decide(in, Options{})
	}
	if g("Glob", "backtest_data_*/**", "", nil).Block == "" || g("Glob", "**/*", "", nil).Block == "" {
		t.Fatal("match-everything glob not blocked")
	}
	if d := g("Glob", "**/*XAU*5m*.csv", "", nil); d.Block != "" {
		t.Fatalf("narrow glob blocked: %+v", d)
	}
	if g("Grep", "foo", "content", nil).Block == "" {
		t.Fatal("content grep without head_limit not blocked")
	}
	if d := g("Grep", "foo", "content", float64(60)); d.Block != "" {
		t.Fatal(d.Block)
	}
	one := filepath.Join(t.TempDir(), "x.py")
	_ = os.WriteFile(one, []byte("def a(): pass\n"), 0o644)
	in := HookInput{ToolName: "Grep"}
	in.ToolInput.Pattern, in.ToolInput.OutputMode, in.ToolInput.Path = "def", "content", one
	if d := Decide(in, Options{}); d.Block != "" {
		t.Fatalf("single-file grep blocked: %s", d.Block)
	}
	if d := g("Grep", "foo", "files_with_matches", nil); d.Block != "" {
		t.Fatal(d.Block)
	}
}
