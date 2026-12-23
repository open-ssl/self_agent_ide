package workspaces

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Parallel executors: fake `claude` / `opencode` CLIs that misbehave the way real ones can (a child
// that keeps the pipes open, a multi-megabyte line, a hang) run many at a time. Nothing may block,
// leak a process, a file descriptor or a goroutine.

const fakeClaude = `#!/bin/bash
cat >/dev/null
sleep $FAKE_SLEEP &                      # a child that inherits stdout/stderr and outlives us
case "$FAKE_MODE" in
hang) sleep $FAKE_SLEEP ;;
huge) printf '{"type":"x","v":"'; head -c 10000000 /dev/zero | tr '\0' a; printf '"}\n' ;;
esac
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"working"},{"type":"tool_use","name":"Edit","input":{"file_path":"a.go"}}]}}'
echo '{"type":"result","result":"done","is_error":false}'
`

const fakeOpenCode = `#!/bin/bash
cat >/dev/null
sleep $FAKE_SLEEP &
case "$FAKE_MODE" in
hang) sleep $FAKE_SLEEP ;;
huge) printf '{"type":"tool_use","part":{"tool":"read","state":{"output":"'; head -c 10000000 /dev/zero | tr '\0' a; printf '"}}}\n' ;;
esac
echo '{"type":"tool_use","part":{"tool":"edit","state":{"input":{"filePath":"a.go"}}}}'
echo '{"type":"text","part":{"text":"done"}}'
`

func fakeCLIs(t *testing.T, sleep string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"claude": fakeClaude, "opencode": fakeOpenCode} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_SLEEP", sleep)
	t.Setenv(OpenCodeKeyEnv, "test-key")
}

func strays(sleep string) int {
	out, _ := exec.Command("pgrep", "-fx", "sleep "+sleep).Output()
	return len(strings.Fields(string(out)))
}

func openFDs() int {
	e, _ := os.ReadDir("/dev/fd")
	return len(e)
}

func settle(cond func() bool) bool {
	for i := 0; i < 100; i++ {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func runBoth(ctx context.Context, i int, timeout time.Duration) (string, bool) {
	if i%2 == 0 {
		return RunClaudeProgress(ctx, os.TempDir(), "sonnet", "task", false, timeout, func(Step) {})
	}
	return RunOpenCodeProgress(ctx, os.TempDir(), "opencode-go/x", "task", false, timeout, func(Step) {})
}

func TestParallelExecutorsDoNotBlockOrLeak(t *testing.T) {
	const sleep = "7311"
	fakeCLIs(t, sleep)
	t.Setenv("FAKE_MODE", "ok")
	baseG, baseFD := runtime.NumGoroutine(), openFDs()
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, failed := runBoth(context.Background(), i, 20*time.Second)
			if failed || !strings.Contains(out, "done") {
				t.Errorf("run %d: failed=%v out=%q", i, failed, out)
			}
		}(i)
	}
	wg.Wait()
	// The children that held the pipes (sleep) must not make a run wait for them or outlive it.
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("runs were blocked by children holding the pipes: %v", d)
	}
	if !settle(func() bool { return strays(sleep) == 0 }) {
		t.Errorf("%d child process(es) left behind", strays(sleep))
	}
	if !settle(func() bool { return openFDs() <= baseFD+2 }) {
		t.Errorf("file descriptors: %d → %d", baseFD, openFDs())
	}
	if !settle(func() bool { return runtime.NumGoroutine() <= baseG+2 }) {
		t.Errorf("goroutines: %d → %d", baseG, runtime.NumGoroutine())
	}
}

func TestStoppedExecutorsTakeTheirChildrenWithThem(t *testing.T) {
	const sleep = "7312"
	fakeCLIs(t, sleep)
	t.Setenv("FAKE_MODE", "hang")
	baseFD := openFDs()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, failed := runBoth(ctx, i, time.Minute); !failed {
				t.Errorf("run %d was stopped but reports success", i)
			}
		}(i)
	}
	time.Sleep(700 * time.Millisecond) // all started, all hanging
	if strays(sleep) == 0 {
		t.Fatal("the fake CLIs did not start")
	}
	t0 := time.Now()
	cancel()
	wg.Wait()
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("stopping took %v", d)
	}
	if !settle(func() bool { return strays(sleep) == 0 }) {
		t.Errorf("%d process(es) survived the stop", strays(sleep))
	}
	if !settle(func() bool { return openFDs() <= baseFD+2 }) {
		t.Errorf("file descriptors: %d → %d", baseFD, openFDs())
	}
}

func TestTimeoutKillsAHungExecutor(t *testing.T) {
	const sleep = "7313"
	fakeCLIs(t, sleep)
	t.Setenv("FAKE_MODE", "hang")
	t0 := time.Now()
	out, failed := RunOpenCodeProgress(context.Background(), os.TempDir(), "opencode-go/x", "task", false, 800*time.Millisecond, func(Step) {})
	if !failed || !strings.Contains(out, "timed out") || time.Since(t0) > 6*time.Second {
		t.Fatalf("failed=%v out=%q after %v", failed, out, time.Since(t0))
	}
	if !settle(func() bool { return strays(sleep) == 0 }) {
		t.Errorf("%d process(es) left after the timeout", strays(sleep))
	}
}

func TestHugeOutputLineNeitherBlocksNorGrowsMemory(t *testing.T) {
	const sleep = "7314"
	fakeCLIs(t, sleep)
	t.Setenv("FAKE_MODE", "huge")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			done := make(chan struct{})
			go func() {
				out, failed := runBoth(context.Background(), i, 30*time.Second)
				if failed || !strings.Contains(out, "done") {
					t.Errorf("run %d: failed=%v out=%.60q", i, failed, out)
				}
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Errorf("run %d blocked on a 10 MB line", i)
			}
		}(i)
	}
	wg.Wait()
	runtime.GC()
	runtime.ReadMemStats(&after)
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 64<<20 {
		t.Errorf("heap grew by %d MB after 8 runs with 10 MB lines", grew>>20)
	}
}

func TestLineWriterAndTailBuffer(t *testing.T) {
	var got []string
	lw := &lineWriter{max: 8, each: func(b []byte) { got = append(got, string(b)) }}
	lw.Write([]byte("ab\ncd"))
	lw.Write([]byte("ef\nTOOLONGLINE\nx"))
	lw.Write([]byte("y\nlast"))
	lw.Flush()
	if strings.Join(got, "|") != "ab|cdef|xy|last" {
		t.Fatalf("%q", got)
	}
	tb := &tailBuffer{max: 5}
	tb.Write([]byte("hello "))
	tb.Write([]byte("world"))
	if tb.String() != "world" {
		t.Fatalf("%q", tb.String())
	}
}
