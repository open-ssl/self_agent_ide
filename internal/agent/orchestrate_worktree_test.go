package agent

import (
	"reflect"
	"testing"
)

func TestChangeLinesFindsMarkers(t *testing.T) {
	text := "done\nTEST-CHANGE: a_test.go | API renamed\nnoise TEST-CHANGE: x | y\n  TEST-CHANGE: b_test.go | new flag\n"
	want := []string{"a_test.go | API renamed", "b_test.go | new flag"}
	if got := testChangeLines(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestChangeLinesEmpty(t *testing.T) {
	if got := testChangeLines(""); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestWorktreeSetOnAgentCard(t *testing.T) {
	o := &orchestration{}
	o.wtPaths.Store("t1", "/tmp/wt/t1")
	it := &Item{Agent: &SubAgent{}}
	setAgentWorktree(o, "t1", it)
	if it.Agent.Worktree != "/tmp/wt/t1" {
		t.Fatalf("worktree = %q", it.Agent.Worktree)
	}
	other := &Item{Agent: &SubAgent{}}
	setAgentWorktree(o, "t2", other)
	if other.Agent.Worktree != "" {
		t.Fatalf("unexpected worktree %q", other.Agent.Worktree)
	}
}
