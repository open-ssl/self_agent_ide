// Package opencode: the OpenCode backend of an agent turn (`opencode run --format json`).
// Its events are translated into claude.Event so the chat, context stats and usage work unchanged.
package opencode

import (
	"encoding/json"
	"strings"

	"selfide/internal/claude"
)

type obj = map[string]any

func str(v any) string { s, _ := v.(string); return s }
func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// Parser turns `opencode run --format json` lines into claude.Event values. The format is not
// documented (samples: testdata/); unknown line types are ignored.
type Parser struct {
	// Model: the "provider/model" the turn runs on (opencode does not repeat it per line).
	Model string

	inited  bool
	session string
	cost    float64
	usage   claude.ModelCost
	errText string
	// size of the content of the current message, for the context breakdown
	textN, toolN, thinkN int
}

// toolNames: opencode tool ids → the Claude names the UI and context stats know.
var toolNames = map[string]string{
	"shell": "Bash", "bash": "Bash", "read": "Read", "edit": "Edit", "write": "Write", "patch": "Edit",
	"multiedit": "MultiEdit", "grep": "Grep", "glob": "Glob", "list": "LS", "webfetch": "WebFetch",
	"websearch": "WebSearch", "todowrite": "TodoWrite", "todoread": "TodoRead", "task": "Task", "subagent": "Task",
}

// ToolName maps an opencode tool id to the IDE's name; MCP tools ("server_tool") stay as they are.
func ToolName(t string) string {
	if n, ok := toolNames[t]; ok {
		return n
	}
	return t
}

// toolInput renames opencode's camelCase arguments to the ones the UI shows (file_path…).
func toolInput(tool string, in any) any {
	m, ok := in.(obj)
	if !ok {
		return in
	}
	out := obj{}
	for k, v := range m {
		switch k {
		case "filePath":
			k = "file_path"
		case "oldString":
			k = "old_string"
		case "newString":
			k = "new_string"
		case "agent":
			if tool == "subagent" || tool == "task" {
				k = "subagent_type"
			}
		case "subagentType":
			k = "subagent_type"
		}
		out[k] = v
	}
	return out
}

// Line parses one line; a session id first seen yields an init event.
func (p *Parser) Line(line string) []claude.Event {
	var o obj
	if json.Unmarshal([]byte(line), &o) != nil {
		return nil
	}
	var out []claude.Event
	if sid := str(o["sessionID"]); sid != "" && !p.inited {
		p.inited, p.session = true, sid
		// Empty, non-nil lists: the renderer iterates them (null crashes the slash menu).
		out = append(out, claude.Event{
			Kind: "init", SessionID: sid, Model: p.Model,
			MCPServers: []claude.MCPServer{}, SlashCommands: []string{}, Skills: []string{}, Agents: []string{},
		})
	}
	part, _ := o["part"].(obj)
	switch str(o["type"]) {
	case "text":
		t := str(part["text"])
		p.textN += len([]rune(t))
		if strings.TrimSpace(t) != "" {
			out = append(out, claude.Event{Kind: "text", ID: str(part["messageID"]) + ":" + str(part["id"]), Text: t})
		}
	case "reasoning":
		t := str(part["text"])
		p.thinkN += len([]rune(t))
		if strings.TrimSpace(t) != "" {
			out = append(out, claude.Event{Kind: "thinking", ID: str(part["messageID"]) + ":" + str(part["id"]), Text: t})
		}
	case "tool_use":
		tool := str(part["tool"])
		st, _ := part["state"].(obj)
		id := str(part["id"])
		if id == "" {
			id = str(part["callID"])
		}
		in, _ := json.Marshal(st["input"])
		p.toolN += len(tool) + len(in)
		out = append(out, claude.Event{Kind: "toolUse", ID: id, Name: ToolName(tool), Input: toolInput(tool, st["input"])})
		switch str(st["status"]) {
		case "completed":
			out = append(out, claude.Event{Kind: "toolResult", ToolUseID: id, Content: str(st["output"])})
		case "error":
			out = append(out, claude.Event{Kind: "toolResult", ToolUseID: id, Content: str(st["error"]), IsError: true})
		}
	case "step_finish":
		tk, _ := part["tokens"].(obj)
		cache, _ := tk["cache"].(obj)
		in, outT := num(tk["input"]), num(tk["output"])+num(tk["reasoning"])
		cr, cw := num(cache["read"]), num(cache["write"])
		p.cost += num(part["cost"])
		p.usage.InputTokens += in
		p.usage.OutputTokens += outT
		p.usage.CacheRead += cr
		p.usage.CacheWrite += cw
		out = append(out, claude.Event{Kind: "usage", UsedTokens: in + cr + cw + outT, Model: p.Model, MsgID: str(part["messageID"]),
			InputTokens: in, CacheRead: cr, CacheWrite: cw, OutputTokens: outT, TextChars: p.textN, ThinkingChars: p.thinkN, ToolInputChars: p.toolN})
		p.textN, p.thinkN, p.toolN = 0, 0, 0
	case "error":
		e, _ := o["error"].(obj)
		msg := str(e["message"])
		if d, ok := e["data"].(obj); ok && msg == "" {
			msg = str(d["message"])
		}
		if msg == "" {
			msg = str(e["type"])
		}
		if msg == "" {
			msg = "OpenCode error"
		}
		p.errText = strings.TrimSpace(p.errText + "\n" + msg)
	}
	return out
}

// Result: the closing event of the turn (opencode emits none): cost, tokens, model and window.
// code is the process exit code; a non-zero code or an error line makes it an error result.
func (p *Parser) Result(code int, stderr string) claude.Event {
	e := claude.Event{Kind: "result", SessionID: p.session, CostUSD: p.cost}
	if p.Model != "" {
		mdl := p.Model
		e.ResultModel = &mdl
		u := p.usage
		u.Model, u.CostUSD = p.Model, p.cost
		e.ModelUsage = []claude.ModelCost{u}
		if cw := ContextWindow(p.Model); cw > 0 {
			e.ContextWindow = &cw
		}
	}
	if p.errText != "" || code != 0 {
		e.IsError = true
		e.Text = p.errText
		if e.Text == "" {
			e.Text = strings.TrimSpace(stderr)
		}
		if e.Text == "" {
			e.Text = "opencode exited with an error"
		}
	}
	return e
}

// contextWindow is replaceable in tests (models.dev is fetched over the network).
var contextWindow = func(model string) float64 { return claude.ModelInfos()[strings.ToLower(model)].Context }

// ContextWindow of an OpenCode "provider/model" from the models.dev catalog (0 = unknown).
func ContextWindow(model string) float64 { return contextWindow(model) }
