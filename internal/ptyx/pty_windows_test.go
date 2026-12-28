//go:build windows

package ptyx

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type collector struct {
	mu   sync.Mutex
	out  strings.Builder
	exit chan int
}

func newCollector() *collector { return &collector{exit: make(chan int, 4)} }

func (c *collector) emit(e Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.Data != nil {
		c.out.WriteString(*e.Data)
	}
	if e.Exit != nil {
		c.exit <- *e.Exit
	}
}

func (c *collector) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.String()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestConPTYEchoAndExit(t *testing.T) {
	c := newCollector()
	m := New(c.emit)
	if _, err := m.Spawn("echo", "", 80, 24, Config{Shell: "cmd.exe", Args: []string{"/c", "echo SELFIDE_OK"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "output", func() bool { return strings.Contains(c.text(), "SELFIDE_OK") })
	select {
	case <-c.exit:
	case <-time.After(10 * time.Second):
		t.Fatal("no exit event")
	}
}

func TestConPTYResizeAndKill(t *testing.T) {
	c := newCollector()
	m := New(c.emit)
	if _, err := m.Spawn("sh", "", 80, 24, Config{Shell: "cmd.exe"}); err != nil {
		t.Fatal(err)
	}
	m.Resize("sh", 120, 30)
	m.Write("sh", "echo RESIZED\r\n")
	waitFor(t, "output after resize", func() bool { return strings.Contains(c.text(), "RESIZED") })
	m.Kill("sh")
	select {
	case <-c.exit:
	case <-time.After(5 * time.Second):
		t.Fatal("Kill did not end the process within 5s")
	}
}
