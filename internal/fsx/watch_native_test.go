package fsx

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestNativeKind(t *testing.T) {
	cases := []struct {
		flags  uint32
		exists bool
		want   string
	}{
		{fseCreated, true, "add"},
		{fseCreated | 0x1000, true, "add"},
		{0x1000, true, "change"},
		{fseRemoved, false, "unlink"},
		{fseCreated | fseRemoved, true, "change"},
		{fseRenamed, true, "add"},
		{fseRenamed, false, "unlink"},
		{fseCreated | fseIsDir, true, "addDir"},
		{fseRemoved | fseIsDir, false, "unlinkDir"},
		{fseIsDir | 0x1000, true, ""},
	}
	for _, c := range cases {
		if got := nativeKind(c.flags, c.exists); got != c.want {
			t.Errorf("flags %#x exists %v: %q, want %q", c.flags, c.exists, got, c.want)
		}
	}
}

func openFDs(t *testing.T) int {
	es, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skip("no /dev/fd")
	}
	return len(es)
}

// A project with thousands of files costs no descriptors per file, and changes still arrive.
func TestNativeWatchManyFiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("FSEvents is macOS only")
	}
	root := t.TempDir()
	data := filepath.Join(root, "scan_data")
	_ = os.Mkdir(data, 0o755)
	for i := 0; i < 3000; i++ {
		_ = os.WriteFile(filepath.Join(data, fmt.Sprintf("f%d.csv", i)), []byte("x"), 0o644)
	}
	var mu sync.Mutex
	var got []ChangeEvent
	ws := newWatchers(func(e ChangeEvent) { mu.Lock(); got = append(got, e); mu.Unlock() })
	before := openFDs(t)
	if err := ws.watch(root); err != nil {
		t.Fatal(err)
	}
	defer ws.closeAll()
	if ws.m[root].fw != nil {
		t.Fatal("expected the native backend on macOS")
	}
	time.Sleep(300 * time.Millisecond)
	if after := openFDs(t); after-before > 20 {
		t.Fatalf("descriptors grew by %d for 3000 files", after-before)
	}
	p := filepath.Join(root, "new.txt")
	_ = os.WriteFile(p, []byte("hi"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "node_modules.txt"), nil, 0o644)
	_ = os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "x", "i.js"), nil, 0o644)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		found := false
		for _, e := range got {
			if e.Path == p && e.Kind == "add" {
				found = true
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	ok := false
	for _, e := range got {
		if e.Path == p && e.Kind == "add" {
			ok = true
		}
		if filepath.Base(filepath.Dir(e.Path)) == "x" {
			t.Fatalf("ignored dir reported: %+v", e)
		}
	}
	if !ok {
		t.Fatalf("no add event for %s: %+v", p, got)
	}
}
