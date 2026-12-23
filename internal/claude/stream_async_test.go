package claude

import "testing"

func TestParseAsyncAgentLaunchAndNotifications(t *testing.T) {
	launch := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"Async agent launched successfully.\nagentId: a3f9c2 (This is an internal ID for your use, do not mention it to the user.)\nThe agent is working in the background. You will be notified automatically when it completes."}]}]}}`
	evs := ParseLine(launch)
	if len(evs) != 1 || evs[0].Kind != "toolResult" || evs[0].AsyncAgentID != "a3f9c2" {
		t.Fatalf("launch: %+v", evs)
	}
	sync := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"Found 3 files"}]}}`
	if e := ParseLine(sync); e[0].AsyncAgentID != "" {
		t.Fatalf("sync result marked async: %+v", e)
	}
	// Injected user message (string content).
	note := `{"type":"user","message":{"role":"user","content":"<task-notification>\n<task-id>a3f9c2</task-id>\n<tool-use-id>toolu_1</tool-use-id>\n<status>completed</status>\n<summary>Agent \"Explore\" completed</summary>\n<result>All good</result>\n</task-notification>"}}`
	evs = ParseLine(note)
	if len(evs) != 1 || evs[0].Kind != "taskNotification" || evs[0].TaskID != "a3f9c2" || evs[0].ToolUseID != "toolu_1" || evs[0].Status != "completed" || evs[0].Text != "All good" {
		t.Fatalf("notification: %+v", evs)
	}
	// Text-block content, failed.
	note2 := `{"type":"user","message":{"content":[{"type":"text","text":"<task-notification><task-id>b1</task-id><status>failed</status><summary>boom</summary></task-notification>"}]}}`
	if e := ParseLine(note2); len(e) != 1 || e[0].Status != "failed" || e[0].TaskID != "b1" || e[0].Text != "boom" {
		t.Fatalf("failed notification: %+v", e)
	}
	// System event form.
	sys := `{"type":"system","subtype":"task_notification","task_id":"a3f9c2","tool_use_id":"toolu_1","status":"completed","summary":"done"}`
	if e := ParseLine(sys); len(e) != 1 || e[0].Kind != "taskNotification" || e[0].TaskID != "a3f9c2" || e[0].Text != "done" {
		t.Fatalf("system notification: %+v", e)
	}
}
