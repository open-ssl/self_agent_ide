package codex

import (
	"encoding/json"
	"strconv"
	"strings"

	"selfide/internal/claude"
)

type obj = map[string]any

func str(v any) string { s, _ := v.(string); return s }
func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// Parser turns `codex exec --json` lines into claude.Event values; unknown lines are ignored.
type Parser struct {
	Model string

	session string
	usage   claude.ModelCost
	errText string
	textN   int
	thinkN  int
	toolN   int
	seq     int
}

// Line parses one JSONL line.
func (p *Parser) Line(line string) []claude.Event {
	var o obj
	if json.Unmarshal([]byte(line), &o) != nil {
		return nil
	}
	var out []claude.Event
	switch str(o["type"]) {
	case "thread.started":
		if sid := str(o["thread_id"]); sid != "" && p.session == "" {
			p.session = sid
			out = append(out, claude.Event{
				Kind: "init", SessionID: sid, Model: p.Model,
				MCPServers: []claude.MCPServer{}, SlashCommands: []string{}, Skills: []string{}, Agents: []string{},
			})
		}
	case "item.completed":
		it, _ := o["item"].(obj)
		out = p.item(it)
	case "turn.completed":
		u, _ := o["usage"].(obj)
		in, cr, ot := num(u["input_tokens"]), num(u["cached_input_tokens"]), num(u["output_tokens"])
		p.usage.InputTokens += in
		p.usage.CacheRead += cr
		p.usage.OutputTokens += ot
		out = append(out, claude.Event{Kind: "usage", UsedTokens: in + ot, Model: p.Model,
			InputTokens: in, CacheRead: cr, OutputTokens: ot,
			TextChars: p.textN, ThinkingChars: p.thinkN, ToolInputChars: p.toolN})
		p.textN, p.thinkN, p.toolN = 0, 0, 0
	case "turn.failed":
		e, _ := o["error"].(obj)
		p.addErr(str(e["message"]))
	case "error":
		p.addErr(str(o["message"]))
	}
	return out
}

func (p *Parser) addErr(msg string) {
	if msg == "" {
		msg = "Codex error"
	}
	if !strings.Contains(p.errText, msg) {
		p.errText = strings.TrimSpace(p.errText + "\n" + msg)
	}
}

func (p *Parser) item(it obj) []claude.Event {
	id := str(it["id"])
	if id == "" {
		p.seq++
		id = "item_" + strconv.Itoa(p.seq)
	}
	tool := func(name string, in any) claude.Event {
		b, _ := json.Marshal(in)
		p.toolN += len(name) + len(b)
		return claude.Event{Kind: "toolUse", ID: id, Name: name, Input: in}
	}
	switch str(it["type"]) {
	case "agent_message":
		t := str(it["text"])
		p.textN += len([]rune(t))
		if strings.TrimSpace(t) != "" {
			return []claude.Event{{Kind: "text", ID: id, Text: t}}
		}
	case "reasoning":
		t := str(it["text"])
		p.thinkN += len([]rune(t))
		if strings.TrimSpace(t) != "" {
			return []claude.Event{{Kind: "thinking", ID: id, Text: t}}
		}
	case "command_execution":
		res := claude.Event{Kind: "toolResult", ToolUseID: id, Content: str(it["aggregated_output"])}
		if c, ok := it["exit_code"].(float64); ok && c != 0 {
			res.IsError = true
		}
		return []claude.Event{tool("Bash", obj{"command": str(it["command"])}), res}
	case "file_change":
		var files []string
		if ch, ok := it["changes"].([]any); ok {
			for _, c := range ch {
				if m, ok := c.(obj); ok {
					files = append(files, str(m["path"]))
				}
			}
		}
		in := obj{"file_path": strings.Join(files, ", "), "changes": it["changes"]}
		failed := str(it["status"]) == "failed"
		return []claude.Event{tool("Edit", in), {Kind: "toolResult", ToolUseID: id, Content: str(it["status"]), IsError: failed}}
	case "mcp_tool_call":
		res := claude.Event{Kind: "toolResult", ToolUseID: id, IsError: str(it["status"]) == "failed"}
		if r, ok := it["result"]; ok && r != nil {
			b, _ := json.Marshal(r)
			res.Content = string(b)
		}
		if e, ok := it["error"].(obj); ok {
			res.Content, res.IsError = str(e["message"]), true
		}
		return []claude.Event{tool(str(it["server"])+"_"+str(it["tool"]), it["arguments"]), res}
	case "web_search":
		return []claude.Event{tool("WebSearch", obj{"query": str(it["query"])}), {Kind: "toolResult", ToolUseID: id}}
	case "todo_list":
		return []claude.Event{tool("TodoWrite", obj{"todos": it["items"]}), {Kind: "toolResult", ToolUseID: id}}
	case "error":
		p.addErr(str(it["message"]))
	}
	return nil
}

// Result: the closing event of the turn. Error when a failure was reported or code != 0.
func (p *Parser) Result(code int, stderr string) claude.Event {
	e := claude.Event{Kind: "result", SessionID: p.session}
	if p.Model != "" {
		mdl := p.Model
		e.ResultModel = &mdl
		u := p.usage
		u.Model = p.Model
		e.ModelUsage = []claude.ModelCost{u}
	}
	if p.errText != "" || code != 0 {
		e.IsError = true
		e.Text = p.errText
		tail := strings.TrimSpace(stderr)
		if r := []rune(tail); len(r) > 800 {
			tail = string(r[len(r)-800:])
		}
		if e.Text == "" {
			e.Text = tail
		}
		if e.Text == "" {
			e.Text = "codex exited with an error"
		}
		low := strings.ToLower(e.Text + " " + tail)
		if strings.Contains(low, "not logged in") || strings.Contains(low, "auth") || strings.Contains(low, "401") || strings.Contains(low, "sign in") || strings.Contains(low, "login") {
			e.Text += "\n" + loginHint
		}
	}
	return e
}
