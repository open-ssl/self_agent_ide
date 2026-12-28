package agent

import "testing"

func newStats(scope ...string) *taskStats {
	return &taskStats{Tools: map[string]int{}, scope: scope}
}

func TestIdleIgnoresScopeReads(t *testing.T) {
	s := newStats("internal/a.go", "internal/b.go")
	for i := 0; i < 60; i++ {
		if s.add("read", map[string]any{"filePath": "/repo/internal/a.go"}, true) {
			t.Fatalf("scope read counted as idle at step %d", i)
		}
	}
	if s.idle != 0 {
		t.Fatalf("idle = %d, want 0", s.idle)
	}
	// Reads outside the scope still count.
	stopped := false
	for i := 0; i < 40 && !stopped; i++ {
		stopped = s.add("read", map[string]any{"filePath": "/repo/other.go"}, true)
	}
	if !stopped || !s.Stalled {
		t.Fatal("reads outside scope must stall the task")
	}
}

func TestIdleLimitScalesWithScope(t *testing.T) {
	for n, want := range map[int]int{0: execExploreLimit, 1: 18, 2: 24, 4: 36, 5: 40, 8: 40} {
		if got := execIdleLimit(n); got != want {
			t.Errorf("execIdleLimit(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestJunkAllowlist(t *testing.T) {
	junk := []string{"make test", "make build", "make dmg", "go test ./...", "go test -count=1 ./...", "pnpm test", "pnpm install", "pnpm build", "ls -la ~/.self_ide"}
	ok := []string{"git status", "git diff --stat", "git log --oneline -5", "go test ./internal/agent/...", "go test ./internal/agent -run TestX", "make typecheck", "pnpm vitest run a.test.ts"}
	for _, c := range junk {
		if !junkRe.MatchString(c) {
			t.Errorf("%q should be junk", c)
		}
	}
	for _, c := range ok {
		if junkRe.MatchString(c) {
			t.Errorf("%q should be allowed", c)
		}
	}
	if execJunkLimit != 4 {
		t.Fatalf("execJunkLimit = %d, want 4", execJunkLimit)
	}
	s := newStats()
	for i := 0; i < execJunkLimit-1; i++ {
		if s.add("shell", map[string]any{"command": "make test"}, true) {
			t.Fatal("stopped before the junk limit")
		}
	}
	if !s.add("shell", map[string]any{"command": "make test"}, true) || !s.Junk {
		t.Fatal("junk limit must stop the task")
	}
}
