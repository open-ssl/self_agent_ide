package agent

import (
	"strings"
	"testing"

	"selfide/internal/claude"
)

func TestNoteHCacheAccumulates(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/hc")
	m.mu.Lock()
	defer m.mu.Unlock()
	noteHCache(m, c, `x
[hcache {"hits":1,"misses":2,"invalidated":1,"repeats":0,"calls":3,"local":"ollama:q","rawChars":8000,"outChars":800}]`)
	noteHCache(m, c, `[hcache {"hits":2,"misses":0,"invalidated":0,"repeats":1,"calls":2,"rawChars":0,"outChars":0}]`)
	h := c.HCache
	if h == nil || h.Hits != 3 || h.Misses != 2 || h.Invalidated != 1 || h.Calls != 5 || h.Local != "ollama:q" {
		t.Fatalf("%+v", h)
	}
	if len(c.LocalModels) != 1 {
		t.Fatalf("local use not recorded: %+v", c.LocalModels)
	}
}

func TestPromptBatchOnlyWithCodeIndex(t *testing.T) {
	md := claude.Mode{CodeIndex: true}
	if !strings.Contains(SystemBlocks(md, "x", false), "mcp__selfide__batch") {
		t.Fatal("batch rule missing")
	}
	if strings.Contains(SystemBlocks(claude.Mode{}, "x", false), "mcp__selfide__batch") {
		t.Fatal("batch rule without the tool")
	}
}
