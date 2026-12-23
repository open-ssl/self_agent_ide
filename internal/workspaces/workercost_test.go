package workspaces

import (
	"os/exec"
	"testing"
)

func TestStreamClaudeReportsWorkerCost(t *testing.T) {
	var got []float64
	prev := OnWorkerCost
	OnWorkerCost = func(model string, cost, in, out, cr, cw float64) { got = append(got, cost, in+out+cr+cw) }
	defer func() { OnWorkerCost = prev }()
	line := `{"type":"result","result":"done","is_error":false,"modelUsage":{"claude-sonnet-5-5":{"inputTokens":10,"outputTokens":20,"cacheReadInputTokens":300,"cacheCreationInputTokens":40,"costUSD":0.25}}}`
	cmd := exec.Command("sh", "-c", "printf '%s\\n' '"+line+"'")
	out, err := streamClaude(cmd, nil, func(Step) {})
	if err != nil || out != "done" {
		t.Fatalf("%q %v", out, err)
	}
	if len(got) != 2 || got[0] != 0.25 || got[1] != 370 {
		t.Fatalf("worker cost not reported: %v", got)
	}
}
