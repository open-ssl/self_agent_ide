package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Live context: the CLI writes every message to its session transcript
// (<config>/projects/<project>/<session>.jsonl) as the turn goes, so the IDE can show where the
// context goes while the agent is still working, not only after the result event.

// LiveItem: one large piece of the context.
type LiveItem struct {
	Kind   string  `json:"kind"` // tool_result | tool_input | user | assistant | thinking | image
	Tool   string  `json:"tool,omitempty"`
	Target string  `json:"target,omitempty"`
	Tokens float64 `json:"tokens"`
}

// LiveContext: what the session transcript holds right now.
type LiveContext struct {
	Path string `json:"path"`
	// Measured by the API (the last main-agent call): the context size the next call re-reads.
	LastContext float64 `json:"lastContext"`
	LastModel   string  `json:"lastModel,omitempty"`
	// Summed over the main agent's calls.
	Calls      int     `json:"calls"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	ToolCalls  int     `json:"toolCalls"`
	// Estimates from the content (chars/3.5), main chain only.
	Categories map[string]float64 `json:"categories"`
	ToolsIn    map[string]float64 `json:"toolsIn"`  // tool → its inputs
	ToolsOut   map[string]float64 `json:"toolsOut"` // tool → its results
	Images     int                `json:"images"`
	Top        []LiveItem         `json:"top"`
	// Sub-agents (sidechains): their own calls, not in the main context.
	SubCalls     int     `json:"subCalls"`
	SubCacheRead float64 `json:"subCacheRead"`
	UpdatedAt    int64   `json:"updatedAt"`
}

const liveTop = 12

// ParseLiveContext reads a CLI session transcript.
func ParseLiveContext(data []byte) LiveContext {
	lc := LiveContext{Categories: map[string]float64{}, ToolsIn: map[string]float64{}, ToolsOut: map[string]float64{}}
	type use struct{ tool, target string }
	uses := map[string]use{}
	seenMsg := map[string]bool{}
	var items []LiveItem
	add := func(cat string, it LiveItem) {
		lc.Categories[cat] += it.Tokens
		if it.Tokens >= 300 {
			items = append(items, it)
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var d struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Message     struct {
				ID      string          `json:"id"`
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
				Usage   *struct {
					Input      float64 `json:"input_tokens"`
					CacheRead  float64 `json:"cache_read_input_tokens"`
					CacheWrite float64 `json:"cache_creation_input_tokens"`
					Output     float64 `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &d) != nil || (d.Type != "user" && d.Type != "assistant") {
			continue
		}
		msg := d.Message
		// One API message is written as several lines (one per content block): count it once.
		if d.Type == "assistant" && msg.Usage != nil && (msg.ID == "" || !seenMsg[msg.ID]) {
			if msg.ID != "" {
				seenMsg[msg.ID] = true
			}
			u := msg.Usage
			if d.IsSidechain {
				lc.SubCalls++
				lc.SubCacheRead += u.CacheRead
			} else {
				lc.Calls++
				lc.CacheRead += u.CacheRead
				lc.CacheWrite += u.CacheWrite
				lc.Input += u.Input
				lc.Output += u.Output
				lc.LastContext = u.Input + u.CacheRead + u.CacheWrite
				lc.LastModel = msg.Model
			}
		}
		if d.IsSidechain {
			continue
		}
		var text string
		if json.Unmarshal(msg.Content, &text) == nil {
			add(CatUser, LiveItem{Kind: "user", Target: clip(oneLine(text), 80), Tokens: estTokens(len(text))})
			continue
		}
		var blocks []map[string]any
		if json.Unmarshal(msg.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			switch b["type"] {
			case "text":
				s, _ := b["text"].(string)
				cat, kind := CatAssistant, "assistant"
				if d.Type == "user" {
					cat, kind = CatUser, "user"
				}
				add(cat, LiveItem{Kind: kind, Target: clip(oneLine(s), 80), Tokens: estTokens(len(s))})
			case "thinking":
				s, _ := b["thinking"].(string)
				add(CatThinking, LiveItem{Kind: "thinking", Tokens: estTokens(len(s))})
			case "image":
				lc.Images++
				add(CatUser, LiveItem{Kind: "image", Tokens: imageTokens})
			case "tool_use":
				id, _ := b["id"].(string)
				name, _ := b["name"].(string)
				raw, _ := json.Marshal(b["input"])
				t := toolTarget(&Item{Input: b["input"]})
				uses[id] = use{name, t}
				lc.ToolCalls++
				tok := estTokens(len(raw))
				lc.ToolsIn[name] += tok
				add(CatToolInputs, LiveItem{Kind: "tool_input", Tool: name, Target: clip(oneLine(t), 80), Tokens: tok})
			case "tool_result":
				id, _ := b["tool_use_id"].(string)
				u := uses[id]
				if u.tool == "" {
					u.tool = "unknown"
				}
				n, imgs := resultSize(b["content"])
				tok := estTokens(n) + float64(imgs*imageTokens)
				lc.Images += imgs
				lc.ToolsOut[u.tool] += tok
				add(CatToolResults, LiveItem{Kind: "tool_result", Tool: u.tool, Target: clip(oneLine(u.target), 80), Tokens: tok})
			}
		}
	}
	// What the transcript does not hold (system prompt, tool schemas, CLAUDE.md, compaction
	// summaries): the measured size minus the content estimate.
	if lc.LastContext > 0 {
		sum := 0.0
		for _, v := range lc.Categories {
			sum += v
		}
		if rest := lc.LastContext - sum; rest > 0 {
			lc.Categories[CatSystem] = rest
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Tokens > items[j].Tokens })
	if len(items) > liveTop {
		items = items[:liveTop]
	}
	lc.Top = items
	return lc
}

// resultSize: text chars and image count of a tool_result's content.
func resultSize(c any) (int, int) {
	switch v := c.(type) {
	case string:
		return len(v), 0
	case []any:
		n, imgs := 0, 0
		for _, x := range v {
			blk, _ := x.(map[string]any)
			switch blk["type"] {
			case "image":
				imgs++
			case "text":
				s, _ := blk["text"].(string)
				n += len(s)
			default:
				b, _ := json.Marshal(blk)
				n += len(b)
			}
		}
		return n, imgs
	}
	return 0, 0
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// LiveContext reads the chat's CLI session transcript now (works while the turn runs).
func (m *Manager) LiveContext(chatID string) (LiveContext, error) {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil {
		m.mu.Unlock()
		return LiveContext{}, errors.New("Chat not found")
	}
	sid, root := sessionIDOf(c), c.ProjectRoot
	m.mu.Unlock()
	if sid == "" {
		return LiveContext{}, errors.New("No CLI session yet: it appears once the agent starts the first turn")
	}
	path := m.sessionFile(root, sid)
	if path == "" {
		return LiveContext{}, errors.New("The CLI session file was not found")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return LiveContext{}, err
	}
	lc := ParseLiveContext(data)
	lc.Path = path
	lc.UpdatedAt = now()
	return lc, nil
}

// Report formats a LiveContext for the terminal (`Self IDE --context-report <session.jsonl>`).
func (lc LiveContext) Report() string {
	var b strings.Builder
	k := func(v float64) string { return fmtK(v) }
	b.WriteString("Context now (last main call, measured): " + k(lc.LastContext) + " tokens")
	if lc.LastModel != "" {
		b.WriteString(" · " + lc.LastModel)
	}
	b.WriteString("\nMain agent: " + strconv.Itoa(lc.Calls) + " API calls, " + strconv.Itoa(lc.ToolCalls) + " tool calls · cache read " + k(lc.CacheRead) +
		" · cache write " + k(lc.CacheWrite) + " · uncached " + k(lc.Input) + " · output " + k(lc.Output) + "\n")
	if lc.SubCalls > 0 {
		b.WriteString("Sub-agents: " + strconv.Itoa(lc.SubCalls) + " calls · cache read " + k(lc.SubCacheRead) + "\n")
	}
	b.WriteString("\nBy category (estimated from content):\n")
	for _, kv := range sortedMap(lc.Categories) {
		b.WriteString("  " + pad(kv.k, 14) + k(kv.v) + "\n")
	}
	b.WriteString("\nTool results by tool:\n")
	for _, kv := range sortedMap(lc.ToolsOut) {
		b.WriteString("  " + pad(kv.k, 14) + k(kv.v) + "  (inputs " + k(lc.ToolsIn[kv.k]) + ")\n")
	}
	if lc.Images > 0 {
		b.WriteString("Images: " + strconv.Itoa(lc.Images) + "\n")
	}
	b.WriteString("\nLargest items:\n")
	for _, it := range lc.Top {
		name := it.Kind
		if it.Tool != "" {
			name += " " + it.Tool
		}
		b.WriteString("  " + pad(k(it.Tokens), 8) + pad(name, 24) + it.Target + "\n")
	}
	return b.String()
}

type kv struct {
	k string
	v float64
}

func sortedMap(m map[string]float64) []kv {
	var out []kv
	for k, v := range m {
		if v > 0 {
			out = append(out, kv{k, v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].v > out[j].v })
	return out
}

func fmtK(v float64) string {
	if v >= 1_000_000 {
		return strconv.FormatFloat(v/1_000_000, 'f', 1, 64) + "M"
	}
	if v >= 1000 {
		return strconv.FormatFloat(v/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(int(v))
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len(s))
}
