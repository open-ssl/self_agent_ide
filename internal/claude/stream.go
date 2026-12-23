package claude

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type MCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Source string `json:"source,omitempty"`
}

type RateWindow struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    float64 `json:"resetsAt"`
}

type RateLimits struct {
	FiveHour *RateWindow `json:"fiveHour,omitempty"`
	SevenDay *RateWindow `json:"sevenDay,omitempty"`
}

// Merge overlays non-nil windows of o.
func (r RateLimits) Merge(o RateLimits) RateLimits {
	if o.FiveHour != nil {
		r.FiveHour = o.FiveHour
	}
	if o.SevenDay != nil {
		r.SevenDay = o.SevenDay
	}
	return r
}

// Event is one normalized stream event (ParsedEvent in streamParser.ts); Kind selects the fields.
type Event struct {
	Kind string // init | text | toolUse | toolResult | usage | rateLimits | permissionDenied | result

	SessionID     string
	Model         string
	Version       string
	MCPServers    []MCPServer
	SlashCommands []string
	Skills        []string
	Agents        []string

	ID              string
	Text            string
	Name            string
	Input           any
	ToolUseID       string
	Content         string
	IsError         bool
	ParentToolUseID string
	UsedTokens      float64
	Limits          RateLimits
	Tool            string
	Message         string
	ContextWindow   *float64
	ResultModel     *string

	// usage: token split of one API call (MsgID repeats on every content line of the message)
	// and the size of the content carried on this line, for the context breakdown.
	MsgID          string
	InputTokens    float64
	CacheRead      float64
	CacheWrite     float64
	OutputTokens   float64
	TextChars      int
	ThinkingChars  int
	ToolInputChars int
	// result: tool calls the CLI refused for lack of permission.
	Denials []Denial
	// result: total turn cost and per-model split (subagent models included).
	CostUSD    float64
	ModelUsage []ModelCost
	// toolResult: image and document blocks in the result.
	Images int
	Docs   int
	// toolResult of a background Agent/Task launch: the agent id its later notification carries.
	AsyncAgentID string
	// taskNotification: a background agent reported (TaskID, ToolUseID; Status completed|failed|killed;
	// Text: its summary/result).
	TaskID string
	Status string
}

type obj = map[string]any

// Denial is a tool call refused by the CLI's permission rules.
type Denial struct {
	Tool  string
	Input map[string]any
}

func str(v any) string  { s, _ := v.(string); return s }
func num(v any) float64 { f, _ := v.(float64); return f }

func contentToString(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, x := range v {
			m, _ := x.(obj)
			switch str(m["type"]) {
			case "text":
				b.WriteString(str(m["text"]))
			case "image":
				b.WriteString("[image]")
			}
		}
		return b.String()
	case nil:
		return ""
	}
	j, _ := json.Marshal(c)
	return string(j)
}

func countMedia(c any) (images, docs int) {
	arr, _ := c.([]any)
	for _, x := range arr {
		m, _ := x.(obj)
		switch str(m["type"]) {
		case "image":
			images++
		case "document":
			docs++
		}
	}
	return
}

func names(v any) []string {
	out := []string{}
	arr, _ := v.([]any)
	for _, x := range arr {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		} else if m, ok := x.(obj); ok && str(m["name"]) != "" {
			out = append(out, str(m["name"]))
		}
	}
	return out
}

// ParseLine converts one stream-json line into events. Unknown types are ignored.
func ParseLine(line string) []Event {
	var o obj
	if json.Unmarshal([]byte(line), &o) != nil {
		return nil
	}
	parent := str(o["parent_tool_use_id"])
	var out []Event
	switch str(o["type"]) {
	case "system":
		switch str(o["subtype"]) {
		case "init":
			e := Event{Kind: "init", SessionID: str(o["session_id"]), Model: str(o["model"]), Version: str(o["claude_code_version"]),
				MCPServers: []MCPServer{}, SlashCommands: names(o["slash_commands"]), Skills: names(o["skills"]), Agents: names(o["agents"])}
			if arr, ok := o["mcp_servers"].([]any); ok {
				for _, x := range arr {
					m, _ := x.(obj)
					e.MCPServers = append(e.MCPServers, MCPServer{str(m["name"]), str(m["status"]), str(m["source"])})
				}
			}
			out = append(out, e)
		case "task_notification":
			out = append(out, Event{Kind: "taskNotification", TaskID: str(o["task_id"]), ToolUseID: str(o["tool_use_id"]),
				Status: str(o["status"]), Text: firstNonEmpty(str(o["summary"]), str(o["result"]))})
		case "compact_boundary":
			out = append(out, Event{Kind: "compact"})
		case "permission_denied":
			out = append(out, Event{Kind: "permissionDenied", Tool: str(o["tool_name"]), Message: str(o["message"])})
		}
	case "assistant":
		msg, _ := o["message"].(obj)
		content, _ := msg["content"].([]any)
		var textN, thinkN, toolN int
		for i, x := range content {
			b, _ := x.(obj)
			switch str(b["type"]) {
			case "text":
				textN += len([]rune(str(b["text"])))
				if t := str(b["text"]); t != "" {
					suffix := fmt.Sprint(i)
					if u := str(o["uuid"]); u != "" {
						suffix = u
					}
					out = append(out, Event{Kind: "text", ID: str(msg["id"]) + ":" + suffix, Text: t, ParentToolUseID: parent})
				}
			case "thinking":
				thinkN += len([]rune(str(b["thinking"])))
				// Redacted / signature-only blocks carry no text: skip them.
				if t := str(b["thinking"]); strings.TrimSpace(t) != "" {
					out = append(out, Event{Kind: "thinking", ID: str(msg["id"]) + ":think:" + fmt.Sprint(i), Text: t, ParentToolUseID: parent})
				}
			case "tool_use":
				in, _ := json.Marshal(b["input"])
				toolN += len([]rune(str(b["name"]))) + len([]rune(string(in)))
				out = append(out, Event{Kind: "toolUse", ID: str(b["id"]), Name: str(b["name"]), Input: b["input"], ParentToolUseID: parent, Model: str(msg["model"])})
			}
		}
		if u, ok := msg["usage"].(obj); ok {
			used := num(u["input_tokens"]) + num(u["cache_creation_input_tokens"]) + num(u["cache_read_input_tokens"]) + num(u["output_tokens"])
			out = append(out, Event{Kind: "usage", UsedTokens: used, Model: str(msg["model"]), ParentToolUseID: parent,
				MsgID: str(msg["id"]), InputTokens: num(u["input_tokens"]), CacheRead: num(u["cache_read_input_tokens"]),
				CacheWrite: num(u["cache_creation_input_tokens"]), OutputTokens: num(u["output_tokens"]),
				TextChars: textN, ThinkingChars: thinkN, ToolInputChars: toolN})
		}
	case "user":
		msg, _ := o["message"].(obj)
		if content, ok := msg["content"].([]any); ok {
			for _, x := range content {
				b, _ := x.(obj)
				if str(b["type"]) == "tool_result" {
					isErr, _ := b["is_error"].(bool)
					imgs, docs := countMedia(b["content"])
					txt := contentToString(b["content"])
					out = append(out, Event{Kind: "toolResult", ToolUseID: str(b["tool_use_id"]), Content: txt, IsError: isErr, ParentToolUseID: parent, Images: imgs, Docs: docs,
						AsyncAgentID: AsyncAgentID(txt)})
				} else if str(b["type"]) == "text" {
					out = append(out, parseNotifications(str(b["text"]))...)
				}
			}
		} else if t, ok := msg["content"].(string); ok {
			out = append(out, parseNotifications(t)...)
		}
	case "rate_limit_event":
		info, _ := o["rate_limit_info"].(obj)
		w, _ := info["unifiedWindows"].(obj)
		var l RateLimits
		if f, ok := w["five_hour"].(obj); ok {
			l.FiveHour = &RateWindow{num(f["utilization"]), num(f["resetsAt"])}
		}
		if s, ok := w["seven_day"].(obj); ok {
			l.SevenDay = &RateWindow{num(s["utilization"]), num(s["resetsAt"])}
		}
		out = append(out, Event{Kind: "rateLimits", Limits: l})
	case "result":
		isErr, _ := o["is_error"].(bool)
		e := Event{Kind: "result", IsError: isErr, Text: str(o["result"]), SessionID: str(o["session_id"])}
		if arr, ok := o["permission_denials"].([]any); ok {
			for _, x := range arr {
				d, _ := x.(obj)
				in, _ := d["tool_input"].(obj)
				e.Denials = append(e.Denials, Denial{Tool: str(d["tool_name"]), Input: in})
			}
		}
		// The main model is the one with the largest context window; subagent models appear too.
		mu, _ := o["modelUsage"].(obj)
		keys := make([]string, 0, len(mu))
		for k := range mu {
			keys = append(keys, k)
		}
		e.CostUSD = num(o["total_cost_usd"])
		for _, k := range keys {
			m, _ := mu[k].(obj)
			e.ModelUsage = append(e.ModelUsage, ModelCost{Model: k, InputTokens: num(m["inputTokens"]),
				OutputTokens: num(m["outputTokens"]), CacheRead: num(m["cacheReadInputTokens"]),
				CacheWrite: num(m["cacheCreationInputTokens"]), CostUSD: num(m["costUSD"])})
		}
		sort.Slice(e.ModelUsage, func(a, b int) bool { return e.ModelUsage[a].Model < e.ModelUsage[b].Model })
		cw := func(k string) float64 { m, _ := mu[k].(obj); return num(m["contextWindow"]) }
		cost := func(k string) float64 { m, _ := mu[k].(obj); return num(m["costUSD"]) }
		// The session model has the largest window; on equal windows (opus and sonnet both 1M)
		// the one that did the most work is the session, not a sub-agent.
		sort.SliceStable(keys, func(a, b int) bool {
			if wa, wb := cw(keys[a]), cw(keys[b]); wa != wb {
				return wa > wb
			}
			return cost(keys[a]) > cost(keys[b])
		})
		if len(keys) > 0 {
			k := keys[0]
			e.ResultModel = &k
			if m, _ := mu[k].(obj); m != nil {
				if v, ok := m["contextWindow"].(float64); ok {
					e.ContextWindow = &v
				}
			}
		}
		out = append(out, e)
	}
	return out
}

// ModelCost is one model's share of a turn, from the result event's modelUsage.
type ModelCost struct {
	Model        string  `json:"model"`
	InputTokens  float64 `json:"inputTokens"`
	OutputTokens float64 `json:"outputTokens"`
	CacheRead    float64 `json:"cacheRead"`
	CacheWrite   float64 `json:"cacheWrite"`
	CostUSD      float64 `json:"costUSD"`
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

var (
	reAsyncLaunch = regexp.MustCompile(`(?i)async agent launched`)
	reAgentID     = regexp.MustCompile(`(?i)agent_?id:\s*([A-Za-z0-9_\-]+)`)
	reNotif       = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
)

// AsyncAgentID: the agent id of a background Agent/Task launch result ("Async agent launched
// successfully. agentId: …"); "" for a normal (finished) agent result.
func AsyncAgentID(content string) string {
	if !reAsyncLaunch.MatchString(content) {
		return ""
	}
	if m := reAgentID.FindStringSubmatch(content); m != nil {
		return m[1]
	}
	return "?"
}

func tag(body, name string) string {
	re := regexp.MustCompile(`(?s)<` + name + `>(.*?)</` + name + `>`)
	if m := re.FindStringSubmatch(body); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// parseNotifications: <task-notification> blocks the CLI injects as user messages when a
// background agent finishes.
func parseNotifications(text string) []Event {
	var out []Event
	for _, m := range reNotif.FindAllStringSubmatch(text, -1) {
		b := m[1]
		out = append(out, Event{Kind: "taskNotification", TaskID: firstNonEmpty(tag(b, "task-id"), tag(b, "agent-id")),
			ToolUseID: tag(b, "tool-use-id"), Status: tag(b, "status"), Text: firstNonEmpty(tag(b, "result"), tag(b, "summary"))})
	}
	return out
}
