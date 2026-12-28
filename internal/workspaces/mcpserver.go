package workspaces

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"selfide/internal/hcache"
	"slices"
	"strings"
	"time"

	"selfide/internal/codeindex"
	"selfide/internal/small"
	"selfide/internal/smartbash"
	"selfide/internal/toolout"
)

// RunSelfServer is the IDE's stdio MCP server (`Self IDE --mcp-selfide`). request_integration
// answers right away, so the tool_use is closed in the session before the IDE resumes it with
// the integration connected. With SELF_IDE_CODE_ROOT it also serves find_symbol and outline.
func RunSelfServer(in io.Reader, out io.Writer) int {
	type item struct {
		ID      string `json:"id"`
		Summary string `json:"summary"`
	}
	var items []item
	_ = json.Unmarshal([]byte(os.Getenv("SELF_IDE_INTEGRATIONS")), &items)
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	codeRoot := os.Getenv("SELF_IDE_CODE_ROOT")
	bashRoot := os.Getenv("SELF_IDE_SMART_BASH_ROOT")
	askLocalOn := os.Getenv("SELF_IDE_ASK_LOCAL") == "1"
	ocRoot, ocModel := os.Getenv("SELF_IDE_OPENCODE_ROOT"), os.Getenv("SELF_IDE_OPENCODE_MODEL")
	ocLight := os.Getenv("SELF_IDE_OPENCODE_LIGHT_MODEL")
	ocReadOnly := os.Getenv("SELF_IDE_OPENCODE_READONLY") == "1"
	guiModel, guiRoot, guiCfg := os.Getenv("SELF_IDE_GUI_RUN_MODEL"), os.Getenv("SELF_IDE_GUI_ROOT"), os.Getenv("SELF_IDE_GUI_MCP")
	var guiTools []string
	for _, t := range strings.Split(os.Getenv("SELF_IDE_GUI_TOOLS"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			guiTools = append(guiTools, t)
		}
	}
	clRoot, clAsk, clRun := os.Getenv("SELF_IDE_CLAUDE_ROOT"), os.Getenv("SELF_IDE_CLAUDE_ASK_MODEL"), os.Getenv("SELF_IDE_CLAUDE_RUN_MODEL")
	// The output ladder is local only (Ollama → Apple); no cloud model ever sees tool output.
	stages := serverStages(os.Getenv)
	var summarize smartbash.Summarizer
	if len(stages) > 0 {
		summarize = smartbash.LadderSummarizer(stages)
	}
	var ask hcache.Asker
	if len(stages) > 0 {
		chain := toolout.Chain(stages, func(s string) bool { return strings.TrimSpace(s) != "" })
		ask = hcache.Asker(chain)
	}
	hsess := &hcache.Session{}
	hstore := hcache.Store{Dir: hcache.DefaultDir()}
	if d := os.Getenv("SELF_IDE_CACHE_DIR"); d != "" {
		hstore.Dir = d
	}
	enc := json.NewEncoder(out)
	reply := func(id any, result any) { _ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	fail := func(id any, code int, msg string) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue // notifications
		}
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2024-11-05"
			}
			reply(req.ID, map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": SelfServer, "version": "1"}})
		case "ping":
			reply(req.ID, map[string]any{})
		case "tools/list":
			tools := []any{}
			if len(ids) > 0 {
				tools = append(tools, map[string]any{
					"name":        "request_integration",
					"description": "Connect one of the workspace integrations listed in the system prompt. The current reply must end right after; the task continues with it connected.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{
						"id":     map[string]any{"type": "string", "enum": ids},
						"reason": map[string]any{"type": "string", "description": "Why it is needed, a few words"},
					}},
				})
			}
			if codeRoot != "" {
				tools = append(tools, map[string]any{
					"name":        "find_symbol",
					"description": "Find where a function, method, type, class or variable is declared in the project (Go, TS/JS, Python). Returns file:line and the declaration. Cheaper than grepping or reading files.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{
						"name": map[string]any{"type": "string", "description": "Exact name (a prefix is used when nothing matches exactly)"},
					}},
				}, map[string]any{
					"name": "batch",
					"description": "Run several INDEPENDENT reads/searches in one call instead of many small Read/Grep/Bash calls. ops: [{op:\"read\",path,offset?,limit?} | {op:\"grep\",pattern,path?,glob?} | {op:\"symbol\",name}]. " +
						"Results are cached by content hash (a changed file is always re-read); an item already returned this turn comes back as a short pointer. Do not put dependent steps in one batch.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"ops"}, "properties": map[string]any{
						"ops": map[string]any{"type": "array", "maxItems": 20, "items": map[string]any{"type": "object", "required": []string{"op"}, "properties": map[string]any{
							"op": map[string]any{"type": "string", "enum": []string{"read", "grep", "symbol"}}, "path": map[string]any{"type": "string"},
							"offset": map[string]any{"type": "number"}, "limit": map[string]any{"type": "number"},
							"pattern": map[string]any{"type": "string"}, "glob": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}}},
					}},
				}, map[string]any{
					"name": "prepare",
					"description": "Gather what a task needs from several files in one call: a local model picks the relevant line ranges and you get the real lines with file:line and hashes (raw data, never paraphrased). " +
						"If the local selection is unavailable it says so and returns keyword matches only: then verify with Read/Grep.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"task", "files"}, "properties": map[string]any{
						"task":  map[string]any{"type": "string", "description": "What you need to find out"},
						"files": map[string]any{"type": "array", "maxItems": 12, "items": map[string]any{"type": "string"}},
					}},
				}, map[string]any{
					"name":        "outline",
					"description": "List the declarations of one file with line numbers, to read only the part you need.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"file"}, "properties": map[string]any{
						"file": map[string]any{"type": "string", "description": "Path relative to the project root"},
					}},
				})
			}
			if bashRoot != "" {
				tools = append(tools, map[string]any{
					"name": "smart_bash",
					"description": "Run a shell command in the project and get compact output: short successful output as is; long or failed output as JSON {status, exitCode, summary, errors, tail}. " +
						"Prefer it over Bash for builds, tests, linters and logs with large output.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"command"}, "properties": map[string]any{
						"command":     map[string]any{"type": "string"},
						"timeout_sec": map[string]any{"type": "number", "description": "Default 120, max 600"},
					}},
				})
			}
			if askLocalOn {
				tools = append(tools, map[string]any{
					"name":        "ask_local",
					"description": "Ask the free on-device Apple model a simple self-contained question (rephrase, classify, short summary of text you pass in). It sees only the prompt, no files. Do not use it for code decisions.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"prompt"}, "properties": map[string]any{
						"prompt": map[string]any{"type": "string"},
					}},
				})
			}
			if ocRoot != "" && ocModel != "" {
				tools = append(tools, map[string]any{
					"name":        "opencode_review",
					"description": "Read-only review or in-depth analysis by the OpenCode mid model (" + ocModel + "): a diff, a module, a flow. Give a complete task; it reports findings with file:line and cannot edit.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
						"task": map[string]any{"type": "string"},
					}},
				})
			}
			if ocRoot != "" && ocModel != "" && !ocReadOnly {
				tools = append(tools, map[string]any{
					"name":        "opencode_run",
					"description": "Delegate a concrete, already-decided code change to the OpenCode agent (model " + ocModel + ") working in the project. Give a complete task; it edits files and returns its report. Check the result afterwards.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
						"task":        map[string]any{"type": "string"},
						"timeout_sec": map[string]any{"type": "number", "description": "Default 300, max 900"},
					}},
				})
			}
			if ocRoot != "" && ocLight != "" {
				tools = append(tools, map[string]any{
					"name":        "opencode_ask",
					"description": "Read-only lookup by a cheap OpenCode model (" + ocLight + "): find files, read and summarize code, short answers. It cannot edit.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
						"task": map[string]any{"type": "string"},
					}},
				})
			}
			if guiModel != "" && guiCfg != "" {
				tools = append(tools, map[string]any{
					"name":        "gui_run",
					"description": "Do a computer/browser task through the GUI tools (screen or headless browser) on a fast light model (" + guiModel + "). Give the complete task: the URL or app, every step, what to report back. It returns the result and what it saw; use it for every screen/browser action instead of doing steps yourself.",
					"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
						"task":        map[string]any{"type": "string"},
						"timeout_sec": map[string]any{"type": "number", "description": "Default 300, max 900"},
					}},
				})
			}
			tools = append(tools, claudeToolDefs(clRoot, clAsk, clRun)...)
			reply(req.ID, map[string]any{"tools": tools})
		case "tools/call":
			var p struct {
				Name      string `json:"name"`
				Arguments struct {
					ID      string      `json:"id"`
					Name    string      `json:"name"`
					File    string      `json:"file"`
					Ops     []hcache.Op `json:"ops"`
					Task    string      `json:"task"`
					Files   []string    `json:"files"`
					Command string      `json:"command"`
					Timeout float64     `json:"timeout_sec"`
					Prompt  string      `json:"prompt"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			text := "Unknown integration. Available: " + join(ids)
			isErr := true
			if askLocalOn && p.Name == "ask_local" {
				text, isErr = askLocal(p.Arguments.Prompt)
			} else if ocRoot != "" && ocModel != "" && p.Name == "opencode_review" {
				text, isErr = runOpenCode(ocRoot, ocModel, p.Arguments.Task, true, 300*time.Second)
			} else if ocRoot != "" && ocModel != "" && !ocReadOnly && p.Name == "opencode_run" {
				t := time.Duration(p.Arguments.Timeout) * time.Second
				if t <= 0 {
					t = 300 * time.Second
				}
				text, isErr = runOpenCode(ocRoot, ocModel, p.Arguments.Task, false, min(t, 900*time.Second))
			} else if ocRoot != "" && ocLight != "" && p.Name == "opencode_ask" {
				text, isErr = runOpenCode(ocRoot, ocLight, p.Arguments.Task, true, 180*time.Second)
			} else if guiModel != "" && guiCfg != "" && p.Name == "gui_run" {
				t := time.Duration(p.Arguments.Timeout) * time.Second
				if t <= 0 {
					t = 300 * time.Second
				}
				ctx := WithWorkerMCP(context.Background(), guiCfg, guiTools)
				text, isErr = RunClaude(ctx, guiRoot, guiModel, p.Arguments.Task, true, min(t, 900*time.Second))
			} else if clRoot != "" && clRun != "" && p.Name == "claude_run" {
				t := time.Duration(p.Arguments.Timeout) * time.Second
				if t <= 0 {
					t = 300 * time.Second
				}
				text, isErr = runClaude(clRoot, clRun, p.Arguments.Task, false, min(t, 900*time.Second))
			} else if clRoot != "" && clAsk != "" && p.Name == "claude_ask" {
				text, isErr = runClaude(clRoot, clAsk, p.Arguments.Task, true, 180*time.Second)
			} else if bashRoot != "" && p.Name == "smart_bash" {
				t := time.Duration(p.Arguments.Timeout) * time.Second
				if t <= 0 {
					t = 120 * time.Second
				}
				t = min(t, 600*time.Second)
				if strings.TrimSpace(p.Arguments.Command) == "" {
					text, isErr = "command is required", true
				} else {
					r := smartbash.Run(context.Background(), bashRoot, p.Arguments.Command, t, summarize)
					text, isErr = r.Text(), r.Status != "ok"
				}
			} else if codeRoot != "" && (p.Name == "batch" || p.Name == "prepare") {
				eng := &hcache.Engine{Root: codeRoot, Store: hstore, Session: hsess, Ask: ask, Symbols: func(root, name string) string {
					l, err := codeindex.FindSymbol(root, name, 20)
					if err != nil {
						return err.Error()
					}
					return codeindex.Format(l)
				}}
				text, isErr = "", false
				if p.Name == "batch" {
					text = eng.Batch(p.Arguments.Ops)
				} else {
					text = eng.Prepare(p.Arguments.Task, p.Arguments.Files)
				}
				if len(p.Arguments.Ops) == 0 && p.Name == "batch" {
					text, isErr = "ops is required", true
				}
			} else if codeRoot != "" && (p.Name == "find_symbol" || p.Name == "outline") {
				var list []codeindex.Symbol
				var err error
				if p.Name == "find_symbol" {
					list, err = codeindex.FindSymbol(codeRoot, p.Arguments.Name, 50)
				} else {
					list, err = codeindex.Outline(codeRoot, p.Arguments.File)
				}
				text, isErr = codeindex.Format(list), false
				if err != nil {
					text, isErr = err.Error(), true
				}
			} else if p.Name == "request_integration" && slices.Contains(ids, p.Arguments.ID) {
				text = "Connecting " + p.Arguments.ID + ". Stop now: end your reply with one short sentence. The task resumes automatically with " + p.Arguments.ID + " available."
				isErr = false
			}
			reply(req.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isErr})
		default:
			fail(req.ID, -32601, "method not found")
		}
	}
	return 0
}

func join(s []string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// serverStages: the local summarizer rungs smart_bash may use, from the server's env.
func serverStages(getenv func(string) string) []toolout.Stage {
	u, md := getenv("SELF_IDE_OLLAMA_URL"), getenv("SELF_IDE_OLLAMA_MODEL")
	return small.LocalLadder(small.Ollama{URL: u, Model: md}, u != "" || md != "", getenv("SELF_IDE_APPLE") == "1" && small.AppleSupported(), true)
}

// claudeToolDefs: claude_run / claude_ask for OpenCode-led turns ("" model = tool off).
func claudeToolDefs(root, ask, run string) []any {
	if root == "" {
		return nil
	}
	var out []any
	if run != "" {
		out = append(out, map[string]any{
			"name":        "claude_run",
			"description": "Delegate a concrete, already-decided code change to Claude Code (model " + run + ") working in the project. Give a complete task; it edits files and returns its report. Check the result afterwards.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
				"task":        map[string]any{"type": "string"},
				"timeout_sec": map[string]any{"type": "number", "description": "Default 300, max 900"},
			}},
		})
	}
	if ask != "" {
		out = append(out, map[string]any{
			"name":        "claude_ask",
			"description": "Read-only lookup by a light Claude model (" + ask + "): find files, read and summarize code, short answers. It cannot edit.",
			"inputSchema": map[string]any{"type": "object", "required": []string{"task"}, "properties": map[string]any{
				"task": map[string]any{"type": "string"},
			}},
		})
	}
	return out
}
