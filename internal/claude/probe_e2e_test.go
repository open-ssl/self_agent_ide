package claude

import (
	"os"
	"testing"
)

func TestE2EProbe(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip()
	}
	ok, d, err := NewAdapter(func() string { return "" }).MCPProbe(repoRoot(t), "obsidian")
	t.Logf("ok=%v detail=%q err=%v", ok, d, err)
}
