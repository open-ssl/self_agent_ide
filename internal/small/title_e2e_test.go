package small

import (
	"os"
	"testing"

	"selfide/internal/claude"
	"selfide/internal/settings"
	"selfide/internal/shell"
)

func TestE2ETitle(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	shell.LoadLoginEnv()
	st := settings.New()
	cl := claude.NewAdapter(st.ClaudeBinary)
	m := New(cl, func() Config { return Config{Model: "haiku"} })
	for _, q := range []string{"покажи потребление ресурсов этой IDE", "когда делаю cmd + backspace в консоле текстик не чистится по фразе", "add a dark mode toggle to settings page"} {
		t.Logf("%q → %q", q, m.Title("User: "+q))
	}
}
