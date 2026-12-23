package workspaces

import "testing"

func TestOpenCodeTextKeepsOnlyWhatFollowsTheLastToolCall(t *testing.T) {
	stream := `{"type":"text","part":{"text":"I'll grep the slice first."}}
{"type":"tool_use","part":{"tool":"grep"}}
{"type":"text","part":{"text":"Now let me read the range."}}
{"type":"tool_use","part":{"tool":"read"}}
{"type":"tool_use","part":{"tool":"read"}}
{"type":"text","part":{"text":"Findings:"}}
{"type":"text","part":{"text":"- a.go:1 — x"}}
`
	if got, _ := openCodeText([]byte(stream)); got != "Findings:\n\n- a.go:1 — x" {
		t.Fatalf("narration must be dropped, a multi-part final message kept whole: %q", got)
	}
	endsOnTool := `{"type":"text","part":{"text":"partial thought"}}
{"type":"tool_use","part":{"tool":"read"}}
`
	if got, _ := openCodeText([]byte(endsOnTool)); got != "partial thought" {
		t.Fatalf("a run cut off on a tool call keeps what it said: %q", got)
	}
	if got, _ := openCodeText([]byte(`{"type":"text","part":{"text":"only answer"}}`)); got != "only answer" {
		t.Fatal(got)
	}
	if _, e := openCodeText([]byte(`{"type":"error","error":{"message":"boom"}}`)); e != "boom" {
		t.Fatal(e)
	}
}
