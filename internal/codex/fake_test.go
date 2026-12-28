package codex

import (
	"context"
	"os"
	"testing"
	"time"

	"selfide/internal/claude"
)

func TestRunLimitedAndTurnWithFakeBinary(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncat >/dev/null\necho '{\"type\":\"thread.started\",\"thread_id\":\"t1\"}'\necho '{\"type\":\"item.completed\",\"item\":{\"id\":\"1\",\"type\":\"agent_message\",\"text\":\"hello\"}}'\necho '{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":3}}'\n"
	if err := os.WriteFile(dir+"/codex", []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	text, failed, _ := RunLimited(context.Background(), t.TempDir(), "codex:default", "hi", true, 5*time.Second)
	if failed || text != "hello" {
		t.Fatal(text, failed)
	}
	var kinds []string
	var sid string
	turn := Backend{}.RunTurn(claude.TurnOptions{Prompt: "hi", Cwd: t.TempDir(), OnEvent: func(e claude.Event) {
		kinds = append(kinds, e.Kind)
		if e.SessionID != "" {
			sid = e.SessionID
		}
	}})
	<-turn.Done()
	if len(kinds) == 0 || kinds[len(kinds)-1] != "result" || sid != "t1" {
		t.Fatal(kinds, sid)
	}
}
