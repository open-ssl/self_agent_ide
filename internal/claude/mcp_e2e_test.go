package claude

import (
	"os"
	"testing"
)

func TestE2EMCPList(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip()
	}
	l, err := NewAdapter(func() string { return "" }).MCPList(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range l {
		t.Logf("%-40s %-10s %-9s %s", e.Name, e.Group, e.Status, e.Type)
	}
}
