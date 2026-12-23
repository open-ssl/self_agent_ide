package agent

import (
	"selfide/internal/claude"
	"selfide/internal/hcache"
)

// Shapes mirror src/shared/types.ts (Chat, ChatItem, AgentEvent, ...).

type Attachment struct {
	Path   string   `json:"path"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Size   float64  `json:"size"`
	Width  *float64 `json:"width,omitempty"`
	Height *float64 `json:"height,omitempty"`
}

type SubAgent struct {
	Type        string  `json:"type"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
	StartedAt   int64   `json:"startedAt"`
	EndedAt     int64   `json:"endedAt,omitempty"`
	Tokens      float64 `json:"tokens,omitempty"`
	Model       string  `json:"model,omitempty"`
	Worktree    string  `json:"worktree,omitempty"` // git worktree the executor task runs in
	// Background (run_in_background) agents: the launch result is not the end; the agent stays
	// running until its task notification (matched by AgentID or ToolUseID) or the next turn ends.
	Async     bool   `json:"async,omitempty"`
	AgentID   string `json:"agentId,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
}

// Item is the ChatItem union flattened; Kind selects the fields.
type Item struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Text   string `json:"text,omitempty"`
	ModeID string `json:"modeId,omitempty"`
	// ChatLink: the chat this one continued in (stage handoff).
	ChatLink    string       `json:"chatLink,omitempty"`
	SentPrompt  string       `json:"sentPrompt,omitempty"`
	Ts          int64        `json:"ts"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Name        string       `json:"name,omitempty"`
	Input       any          `json:"input,omitempty"`
	Model       string       `json:"model,omitempty"`
	Result      *string      `json:"result,omitempty"`
	IsError     *bool        `json:"isError,omitempty"`
	ParentID    string       `json:"parentId,omitempty"`
	Agent       *SubAgent    `json:"agent,omitempty"`
	Level       string       `json:"level,omitempty"`
	// Detail: extra text of a system item shown on hover (e.g. which corrections were closed).
	Detail string `json:"detail,omitempty"`
	// Integration: a system item announcing an on-demand connection (offers "pin to chat").
	Integration string `json:"integration,omitempty"`
	// Permission: an offer to allow blocked commands in the mode (kind "permission").
	Permission *PermissionAsk `json:"permission,omitempty"`
	// Checklist: a checklist command's live progress (kind "checklist").
	Checklist *ChecklistState `json:"checklist,omitempty"`
}

type ContextUsage struct {
	UsedTokens    float64  `json:"usedTokens"`
	ContextWindow *float64 `json:"contextWindow"`
	Model         *string  `json:"model"`
	// Breakdown by category, sub-agents and turns (absent in chats from older versions).
	Breakdown *ContextBreakdown `json:"breakdown,omitempty"`
}

type Chat struct {
	// Overrides: the model picker of the chat as it is now (set by every user message and by the
	// picker itself). Turns the IDE sends by itself (auto plan, continuations, review fixes) use it,
	// so a model switched mid-plan applies from the next auto turn, not only to the next typed message.
	Overrides    *Overrides `json:"overrides,omitempty"`
	OverridesSet bool       `json:"overridesSet,omitempty"`
	// postBase: the working tree when the current request began (pipeline post_check diffs against it).
	postBase *treeSnap `json:"-"`
	// scouted: the scouts already read the project for this chat (they run once, not on every message).
	scouted bool `json:"-"`
	// fixBase: the working tree when the current turn began (a correction closes only after file changes).
	fixBase *treeSnap `json:"-"`
	// fixClosedNow: the corrections the last check closed (reopened when the post_check fails).
	fixClosedNow []string `json:"-"`
	// mapLine: the system map's last reported state (a changed line is worth a chat note);
	// mapFail: nodes the map updater could not rewrite, per "unit:node".
	mapLine string         `json:"-"`
	mapFail map[string]int `json:"-"`
	// memory: the memory setting of the user's last message; turns the IDE sends by itself (auto
	// plan, continuations) without one use it, so memory stays on for the whole session.
	memory      *MemoryRequest `json:"-"`
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	ProjectRoot string         `json:"projectRoot"`
	SessionID   *string        `json:"sessionId"`
	// ClaudeAccount: the workspace Claude account that owns SessionID ("" = shared login).
	ClaudeAccount string `json:"claudeAccount,omitempty"`
	// LeadModel: the model that led the last turn; its backend owns SessionID.
	LeadModel string `json:"leadModel,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
	Status    string `json:"status"`
	// Phase: what a running chat is doing besides the agent's own turn ("checking corrections").
	Phase       string        `json:"phase,omitempty"`
	Archived    bool          `json:"archived,omitempty"`
	TitleLocked bool          `json:"titleLocked,omitempty"`
	Items       []*Item       `json:"items"`
	Context     *ContextUsage `json:"context"`
	Seed        string        `json:"seed,omitempty"`
	// Carry: notes for the agent's next message (e.g. output of commands the IDE ran after approval).
	Carry string `json:"carry,omitempty"`
	// Plan: the chat's primary plan (shown above the chat, followed in auto mode).
	Plan *ChatPlan `json:"plan,omitempty"`
	// Fixes: corrections typed in a coding mode, closed by a light model from the agent's report.
	Fixes   []*Fix `json:"fixes,omitempty"`
	FixAuto bool   `json:"fixAuto,omitempty"` // rocket: keep sending the open corrections
	// fixStuck: turns in a row in which no correction was closed (not persisted).
	fixStuck int
	// PinnedIntegrations stay connected on every turn of this chat.
	PinnedIntegrations []string `json:"pinnedIntegrations,omitempty"`
	// LocalModels: calls answered by local models (Ollama, Apple Intelligence) in this chat,
	// keyed by "purpose · source". They cost nothing; Saved estimates the cloud tokens avoided.
	LocalModels map[string]*LocalUse `json:"localModels,omitempty"`
	// HCache: totals of the local hash cache / batch / prepare tools in this chat (hits, misses,
	// invalidations, calls batched, raw vs returned chars).
	HCache *hcache.Stats `json:"hcache,omitempty"`
	// ToolOutput: tool results the Tool Output Processor shrank, by level (deterministic,
	// ollama, the light/mid model).
	ToolOutput map[string]*ToolOutUse `json:"toolOutput,omitempty"`
	// Images: images shrunk and duplicate objects kept out of the context.
	Images *ImageUse `json:"images,omitempty"`
	// SessionToolCalls: tool calls of the main agent in this thread (sub-agents excluded).
	SessionToolCalls int `json:"sessionToolCalls,omitempty"`
	// Folded: spent tool-call arguments folded out of the CLI session.
	Folded FoldStats `json:"folded"`
	// ToolCallsWarned: the handover hint for the tool-call limit was shown.
	ToolCallsWarned bool `json:"toolCallsWarned,omitempty"`
	// RouteTier: the tier the router last chose (kept across turns: switching models drops the cache).
	RouteTier string `json:"routeTier,omitempty"`
	// Prefix: what the CLI session's cached prompt prefix was built from (see stablePrefix).
	Prefix *PrefixSnap `json:"prefix,omitempty"`
	// TitleRefined: the title was re-made from the first answer (and again from the plan).
	TitleRefined bool `json:"titleRefined,omitempty"`
}

type Summary struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	ProjectRoot string  `json:"projectRoot"`
	SessionID   *string `json:"sessionId"`
	UpdatedAt   int64   `json:"updatedAt"`
	Status      string  `json:"status"`
	Phase       string  `json:"phase,omitempty"`
	FixAuto     bool    `json:"fixAuto,omitempty"`
	Archived    bool    `json:"archived,omitempty"`
	// Progress for the Agents dashboard.
	Activity      string        `json:"activity,omitempty"`
	Steps         int           `json:"steps"`
	TurnStartedAt int64         `json:"turnStartedAt,omitempty"`
	Context       *ContextUsage `json:"context,omitempty"`
}

type Capabilities struct {
	MCPServers    []claude.MCPServer `json:"mcpServers"`
	SlashCommands []string           `json:"slashCommands"`
	Skills        []string           `json:"skills"`
	Agents        []string           `json:"agents"`
	Origin        string             `json:"origin"`
	UpdatedAt     int64              `json:"updatedAt"`
}

type Overrides struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Thinking: the composer's switch for OpenCode (DeepSeek) models; nil = the mode's setting (off by default).
	Thinking *bool `json:"thinking,omitempty"`
}

type MemoryRequest struct {
	// Path: an Obsidian vault used directly (added as a readable/writable dir for the agent).
	Path         string `json:"path"`
	Server       string `json:"server"`
	Folder       string `json:"folder"`
	Instructions string `json:"instructions"`
}

type SendRequest struct {
	ChatID      string         `json:"chatId"`
	Memory      *MemoryRequest `json:"memory"`
	Attachments []Attachment   `json:"attachments"`
	Overrides   *Overrides     `json:"overrides"`
	ProjectRoot string         `json:"projectRoot"`
	Text        string         `json:"text"`
	ModeID      string         `json:"modeId"`
	// GUIView: GUI mode, set by the composer switch: "background" | "live"; "" = the mode's setting.
	GUIView   string `json:"guiView"`
	CommandID string `json:"commandId"`
	Vars      Vars   `json:"vars"`
	// Integrations: chosen in the composer for this turn (nil = route the text locally).
	Integrations *[]string `json:"integrations"`
	// continueWith: internal resume after request_integration.
	continueWith string
	// step: internal, one step of a checklist command.
	step *stepTurn
	// planContinue: internal, the auto-plan prompt for the next item.
	planContinue string
	// orchRound: internal, the supervisor plan→report round (0 = the user's message).
	orchRound int
	// reconDone: internal, the lead's turn after scouts that all finished: its file reading is off.
	reconDone bool
	// prechecked: internal, the pipeline's pre_check verdict (the execution turn of the same message).
	prechecked *precheck
	// postFixed: internal, the lead's fix turn after a failed post_check (no second post_check).
	postFixed bool
	// postRound: internal, how many automatic fix rounds after failed checks this request chain had.
	postRound int
	// allow: internal, rules allowed for this turn only (a retry after "Yes").
	allow *allowOnce
}

// Event = AgentEvent; marshalled as-is.
type Event map[string]any

// RouteInfo: how the router chose the model of a turn (shown in the chat and the context panel).
type LocalUse struct {
	Calls  int     `json:"calls"`
	Tokens float64 `json:"tokens"` // processed locally (prompt + answer, estimated)
	Saved  float64 `json:"saved"`  // cloud tokens avoided (estimated)
}

type RouteInfo struct {
	Tier       string  `json:"tier"`
	Model      string  `json:"model"`
	Effort     string  `json:"effort,omitempty"`
	Reason     string  `json:"reason"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
	// Override: the model the user picked in the composer (the turn runs on it).
	Override string `json:"override,omitempty"`
	// Direct: a simple request in a supervisor mode: the lead handles it itself, no plan, no executors.
	Direct bool `json:"direct,omitempty"`
	// Requested: the --model the turn was launched with (compare with the log's actualModel).
	Requested string `json:"requestedModel,omitempty"`
}
