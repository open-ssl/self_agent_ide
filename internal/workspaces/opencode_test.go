package workspaces

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestParseOpenCodeModels(t *testing.T) {
	got := parseOpenCodeModels([]byte(`{"object":"list","data":[{"id":"big-pickle","type":"chat"},{"id":"embed-x","type":"embedding"},{"id":"mimo-v2.6-flash-free"}]}`))
	if strings.Join(got, ",") != "opencode/big-pickle,opencode/mimo-v2.6-flash-free" {
		t.Fatal(got)
	}
	if parseOpenCodeModels([]byte("nope")) != nil {
		t.Fatal("bad json must give nil")
	}
}

func TestOpenCodeText(t *testing.T) {
	out, e := openCodeText([]byte(`{"type":"step_start","part":{}}
{"type":"text","part":{"type":"text","text":"ok hi"}}
{"type":"step_finish","part":{}}`))
	if out != "ok hi" || e != "" {
		t.Fatal(out, e)
	}
	if _, e := openCodeText([]byte(`{"type":"error","error":{"type":"provider.no-route","message":"Model unavailable: x"}}`)); e != "Model unavailable: x" {
		t.Fatal(e)
	}
}

// The opencode_ask/opencode_run tool path against the real CLI (free model).
func TestE2ERunOpenCode(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	if _, err := exec.LookPath("opencode"); err != nil {
		t.Skip("no opencode")
	}
	out, failed := runOpenCode(t.TempDir(), "opencode/big-pickle", "-reply with just the word ok", true, 90*time.Second)
	if failed || !strings.Contains(strings.ToLower(out), "ok") {
		t.Fatalf("failed=%v %q", failed, out)
	}
	if len(OpenCodeModels()) == 0 {
		t.Fatal("no models from the API")
	}
}

func TestResolveOpenCodeModel(t *testing.T) {
	ocModels.Lock()
	savedList, savedAt, savedGo, savedInfo := ocModels.list, ocModels.at, ocModels.go_, ocModels.info
	ocModels.list, ocModels.at, ocModels.go_, ocModels.info = []string{"opencode-go/a", "opencode/a", "opencode/b"}, time.Now(), map[string]bool{"a": true}, map[string]OpenCodeModel{}
	ocModels.Unlock()
	defer func() {
		ocModels.Lock()
		ocModels.list, ocModels.at, ocModels.go_, ocModels.info = savedList, savedAt, savedGo, savedInfo
		ocModels.Unlock()
	}()
	for in, want := range map[string]string{"opencode/a": "opencode-go/a", "opencode/b": "opencode/b", "opencode-go/a": "opencode-go/a", "ollama/q": "ollama/q"} {
		if got := ResolveOpenCodeModel(in); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

// Real call: a saved Zen id must reach the Go subscription as a non-lead tier (opencode_ask path).
func TestE2EOpenCodeAskGo(t *testing.T) {
	if os.Getenv("SELFIDE_E2E") == "" {
		t.Skip("set SELFIDE_E2E=1")
	}
	out, err := OpenCodeAsk("opencode/deepseek-v4.1-flash", "reply just: ok", 2*time.Minute)
	if err != nil || !strings.Contains(strings.ToLower(out), "ok") {
		t.Fatalf("%q %v", out, err)
	}
}
