package agent

import (
	"regexp"
	"slices"
	"strings"

	"selfide/internal/claude"
)

// The IDE's addition to the system prompt is a small core plus blocks that are added only when
// they apply: exploration rules when the agent has Read/Grep, the Bash rule when it has Bash,
// editing rules only in modes that may edit, the Safe block in Safe mode, and topic blocks
// (databases) only when the request is about them. Every block is re-read on every call.

const promptCore = `Be precise and economical: every tool result stays in your context and is re-read on every step.
If a tool call is blocked or denied, do not work around it through another tool; if the task needs it, stop and say what is needed.
Answer the user in plain words: do not cite code locations (file:line, line numbers) or quote code unless the user asks for it.`

// promptPlanFormat keeps the final plan parseable into checkbox steps (see parsePlanSource).
const promptPlanFormat = `Write the final plan with a "Steps" section: a numbered list (1., 2., ...; sub-steps 1.1., 1.2.). Every step answers "what to do": it starts with an action verb and is one action whose completion can be checked ("Add the X setting to Y", "Move Z into W"), in the plan's language. How to do it in code (files, functions) goes in the text under the step. Findings, the current state and reasons go in "Context"; questions for the user go in "Open questions"; risks and checks in "Risks" and "Verification". None of these are steps, and a step is never a question.`

// promptRestricted: read-only and plan modes (no Safe guard) stop early when the task needs more.
const promptRestricted = `This mode does not edit files. If the task needs edits or running something that writes files, say so after at most one quick check and name the mode that can do it, instead of exploring further.`

const promptExplore = `Exploration:
- Search with Grep (output_mode "files_with_matches" or "count" first; then content with head_limit ≤ 100 and a narrow path/glob; skip node_modules, dist, build, vendor, lockfiles).
- Large files (over ~500 lines or ~40 KB): never Read them whole. Grep for the symbols/settings you need (-n, head_limit), then Read only those ranges with offset/limit (≤ 200 lines each). A whole-file Read of such a file is blocked by the IDE.
- Read smaller files with a range (offset/limit) once you know where to look; read a whole file only when you need all of it. Do not re-read ranges you already have.
- Never use Bash (cat, sed, head, tail, grep, rg, awk, find) to read or search code: use Read, Grep and Glob.
- Search first, then read only the lines you need; no series of similar lookups in a row: stop exploring once you know where to act.`

// promptBatch: only when the IDE's batch/prepare tools are available.
const promptBatch = `Batching: gather independent reads, searches and symbol lookups with one mcp__selfide__batch call (ops: read/grep/symbol) instead of a chain of Read, Grep, sed or python calls. When you need the relevant parts of several files, call mcp__selfide__prepare (task + files): you get real lines with file:line and hashes. Results carry a key and are cached; "unchanged" means you already have it above. If prepare says the local selection is unavailable, verify with Read/Grep. Keep dependent steps (the first result decides the second) in separate calls; no extra calls just to warm the cache.`

const promptBash = `Bash is for running things (tests, builds, checks, queries), not for reading code. Combine related checks into one short command and print only the verdict (grep/tail/head the output, quiet flags, "&& echo OK"); never dump tens of KB of logs. Do not put long multi-line scripts into Bash arguments: write the script to a file and run it.`

// promptBashReadOnly: Safe/read-only modes cannot write a script file, so they must not be told to.
const promptBashReadOnly = `Bash is for read-only checks (listing, counting, queries), not for reading code. Combine related checks into one short command and print only the verdict; never dump tens of KB of output.`

const promptEdit = `Editing: change code with Edit (exact, small replacements); use Write only for new files or full rewrites. Do not re-read a file after editing it. Keep changes to what the task needs.`

const promptSafe = `Safe mode: read and diagnose only. Never change files, data, configuration or processes. Prefer the narrowest read-only command that answers the question.
If the task needs something this mode forbids (running a script, backtest, build or test that writes caches/reports, creating files, even in /tmp), do not look for workarounds and do not keep exploring to prepare for it: after at most one quick check of what is needed, stop and say in one line which mode can do it and what you would run. The IDE offers the switch.`

const promptDB = `Databases: select only the needed columns, filter and aggregate in SQL, add LIMIT; never print whole tables.`

const promptDBReadOnly = `Database access here is read-only: SELECT/SHOW/EXPLAIN only.`

const promptProcessed = `Older bulky results and spent arguments may be replaced by "[tool output processed by …]" / "[folded by Self IDE: …]" notes; re-run narrower for exact details.`

// dbTopic: ASCII words with \b; Cyrillic ones with letter boundaries (\b is ASCII-only in Go).
var dbTopic = regexp.MustCompile(`(?i)\b(sql|select|postgres\w*|psql|mysql|sqlite\w*|clickhouse|database|db)\b|(^|\P{L})(бд|баз[аеуы]\s+данных)(\P{L}|$)`)

// modeTools: the built-in tools the mode gives the agent (nil = the CLI default: all of them).
func modeTools(md claude.Mode) []string {
	tools := md.Tools
	if len(tools) == 0 {
		tools = md.AllowedTools
	}
	return tools
}

func hasTool(tools []string, name string) bool {
	if tools == nil {
		return true
	}
	return slices.ContainsFunc(tools, func(t string) bool { return t == name || strings.HasPrefix(t, name+"(") })
}

// SystemBlocks: the IDE's system prompt for one turn. processed: earlier results of this chat
// were already shrunk or folded.
func SystemBlocks(md claude.Mode, text string, processed bool) string {
	tools := modeTools(md)
	if slices.Contains(md.DisallowedTools, "Bash") {
		tools = slices.DeleteFunc(append(tools[:0:0], tools...), func(t string) bool { return t == "Bash" || strings.HasPrefix(t, "Bash(") })
		if md.Tools == nil && md.AllowedTools == nil {
			tools = []string{"Read", "Grep", "Glob", "LS", "Edit", "Write"}
		}
	}
	blocks := []string{promptCore}
	if hasTool(tools, "Read") || hasTool(tools, "Grep") {
		blocks = append(blocks, promptExplore)
	}
	if md.CodeIndex && (hasTool(tools, "Read") || hasTool(tools, "Grep")) {
		blocks = append(blocks, promptBatch)
	}
	if LightReads(md) {
		blocks = append(blocks, promptLightReads)
	}
	if hasTool(tools, "Bash") {
		if md.SafeGuard || readOnlyMode(md) {
			blocks = append(blocks, promptBashReadOnly)
		} else {
			blocks = append(blocks, promptBash)
		}
	}
	if md.SafeGuard {
		blocks = append(blocks, promptSafe)
	} else if readOnlyMode(md) {
		if hasTool(tools, "Read") || hasTool(tools, "Grep") || hasTool(tools, "Bash") {
			blocks = append(blocks, promptRestricted)
		}
	} else {
		blocks = append(blocks, promptEdit)
	}
	if md.PermissionMode == "plan" {
		blocks = append(blocks, promptPlanFormat)
	}
	if b := TurnBlocks(md, text); b != "" {
		blocks = append(blocks, b)
	}
	if processed {
		blocks = append(blocks, promptProcessed)
	}
	return strings.Join(blocks, "\n\n")
}

// TurnBlocks: guidance that depends on the message itself (database work). It goes into the
// message, not the system prompt: a system prompt that changes per message re-writes the whole
// conversation into the prompt cache. SystemBlocks with text "" leaves it out.
func TurnBlocks(md claude.Mode, text string) string {
	if !dbTopic.MatchString(text) {
		return ""
	}
	if md.SafeGuard || readOnlyMode(md) {
		return promptDB + "\n\n" + promptDBReadOnly
	}
	return promptDB
}

// promptLightReads: reading is the light tier's job in a supervisor mode.
const promptLightReads = `Reading goes to the light model: to explore code, find where something lives, read logs or files you will not edit, call the claude_ask tool of the selfide server with one self-contained question (it reads files and answers briefly) instead of Read/Grep yourself. Use Read yourself for the exact file you are about to edit and for any image or screenshot (Read shows images natively).`

// LightReads: the mode hands reading to claude_ask (a Claude lead of a supervisor mode with a light Claude tier).
func LightReads(md claude.Mode) bool {
	return md.Supervisor && !md.SafeGuard && md.LightModel != "" && backendOf(md.HeavyModel) != backendOpenCode && backendOf(md.LightModel) != backendOpenCode
}
