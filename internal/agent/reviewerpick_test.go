package agent

import "testing"

func TestPickCrossFamily(t *testing.T) {
	cands := []string{"opus", "opencode:opencode-go/kimi-k3", "opencode:opencode/gpt-5.5"}
	if got := pickCrossFamily([]string{"opus"}, cands); got != "opencode:opencode-go/kimi-k3" {
		t.Fatalf("got %q", got)
	}
	if got := pickCrossFamily([]string{"opus", "opencode:opencode-go/kimi-k3"}, cands); got != "opencode:opencode/gpt-5.5" {
		t.Fatalf("got %q", got)
	}
	if got := pickCrossFamily([]string{"sonnet"}, []string{"opus"}); got != "" {
		t.Fatalf("same family must not be picked, got %q", got)
	}
}

func TestScopeLineRanges(t *testing.T) {
	if f := sharedScope([]string{"a.go:1-10"}, []string{"a.go:20-30"}); f != "" {
		t.Fatalf("disjoint ranges of one file must not conflict, got %q", f)
	}
	if f := sharedScope([]string{"a.go:1-25"}, []string{"a.go:20-30"}); f != "a.go" {
		t.Fatalf("overlapping ranges must conflict, got %q", f)
	}
	if f := sharedScope([]string{"a.go"}, []string{"a.go:20-30"}); f != "a.go" {
		t.Fatalf("whole file vs range must conflict, got %q", f)
	}
}
