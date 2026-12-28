// Types shared by the renderer and the IPC contract (mirrored in Go).

export type ModelTier = 'heavy' | 'mid' | 'light'

/** One line of the `## Evidence report` block an agent writes at the end of a turn. */
export interface EvidenceItem {
  id: string
  requirement: string
  check: string
  result: 'pass' | 'fail' | 'not_run'
  proof: string
}

export type ModelEffort = 'low' | 'medium' | 'high' | 'xhigh' | 'max'

/** The five roles of the agent cascade: who leads, looks things up, implements, reviews, runs small work. */
export const AGENT_ROLES = ['supervisor', 'scout', 'executor', 'reviewer', 'utility'] as const
export type AgentRole = (typeof AGENT_ROLES)[number]

/** What one role runs on. Empty model/effort are inherited from the next lower level. */
export interface RoleBinding {
  /** Model id (alias or full id); '' = inherit the global binding. */
  model: string
  /** Reasoning effort; ''/absent = inherit. */
  effort?: ModelEffort | ''
  /** Thinking for OpenCode DeepSeek models; undefined = inherit, false = off. */
  thinking?: boolean
}

/** How the router chose the model of a turn. */
export interface RouteInfo {
  tier: ModelTier
  model: string
  effort?: string
  reason: string
  /** heuristic | fallback | sticky | the backend that classified: ollama:<model>, apple, claude:<model>. */
  source: string
  confidence: number
}

/** Local routing backends as the settings UI sees them (Go: small.Status). */
export interface RouterStatus {
  ollamaModel: string
  ollamaReady: boolean
  appleOn: boolean
  appleReady: boolean
  cloudModel: string
}

/**
 * 'auto': the IDE's unrestricted mode — edits and commands run without asking (the backend
 * passes the CLI's bypassPermissions: the CLI's own "auto" holds risky commands for its
 * safety classifier, which cannot answer in a headless turn).
 * 'default' | 'plan' | 'acceptEdits' | 'dontAsk' | 'bypassPermissions' map to the CLI as is.
 */
export type PermissionMode = 'auto' | 'default' | 'plan' | 'acceptEdits' | 'dontAsk' | 'bypassPermissions'

/** A pipeline stage run by a check agent (kind 'check'); Go: agentcfg.Stage. */
export interface PipelineStage {
  enabled: boolean
  /** Check agent; the post_check is deterministic and takes none. */
  agent?: string
  /** pre_check: 'block' (default) | 'warn'; post_check: 'report' (default) | 'fix' (the lead fixes failed project checks, re-checked after each fix). */
  on_fail?: 'block' | 'warn' | 'report' | 'fix'
}

/** A mode as a conveyor: pre_check → execution → post_check → gui_check (Go: agentcfg.Pipeline). */
export interface ModePipeline {
  pre_check?: PipelineStage
  execution?: {
    /** Lead agent id; '' = the lead whose agent file names the mode. */
    agent?: string
    /** Independent sub-tasks (disjoint file scopes) run at once in the one working tree. */
    parallel?: boolean
    max_parallel?: number
  }
  post_check?: PipelineStage
  /** After the post_check and in the final plan review: a check agent tests the UI through the GUI on the project's stand (.self_ide/stand.json). */
  gui_check?: PipelineStage
}

export interface AgentMode {
  id: string
  label: string
  builtin?: boolean
  /** Heavy model id (alias like "opus" or a full id). '' = the default from General settings. */
  heavyModel: string
  /** Light model id. Used directly when supervisor=false and useLight=true, or for helper subagent. */
  lightModel: string
  /** Mid (executor) model id. '' = the default from General settings. Optional for older configs. */
  midModel?: string
  /** Supervisor: heavy model plans; light helper looks things up, mid implementer/reviewer edit and review. */
  supervisor: boolean
  /** When not a supervisor: which model runs the session. */
  primary: ModelTier
  /** Auto routing bounds. '' / absent = derived (Go claude.TierBounds): max = heavy for a heavy-led or
   *  supervisor mode, else one tier above the session's tier; min = mid in plan permission mode, else light. */
  minTier?: ModelTier | ''
  maxTier?: ModelTier | ''
  /** 'auto': the router picks tier and effort per turn by the request's difficulty. Default off. */
  routing?: 'off' | 'auto'
  /** Which model classifies the turn under Auto routing: auto chain, only Ollama, only Apple Intelligence, or only Claude. */
  routingBackend?: 'auto' | 'ollama' | 'apple' | 'claude'
  /** Code navigation tools find_symbol / outline (deterministic, no LLM) for the agent and its helper. */
  codeIndex?: boolean
  /** smart_bash tool: command output compressed by the local model (never in Safe or read-only modes). */
  smartBash?: boolean
  /** GUI control: the desktop through the bundled DeskDive connector (observe/act), plus sandboxed IDE launch and open URL (internal/gui). */
  gui?: boolean
  /** Default GUI view of the mode: 'background' = a headless browser, nothing on screen (default); 'live' = DeskDive on your real screen while you watch. The composer switch overrides it per chat. */
  guiView?: GuiView
  /** Text inserted before the user prompt. May be empty. */
  prefix: string
  /** Text inserted after the user prompt. May be empty. */
  suffix: string
  permissionMode: PermissionMode
  allowedTools: string[]
  disallowedTools: string[]
  /** Safe-mode guard: when enabled only allowlisted Bash commands run. */
  safeGuard: boolean
  bashAllowlist: string[]
  /** Effective hotkey (computed: custom, or by position among the modes shown on the panel). */
  hotkey?: string
  /** Set by the user; overrides the automatic ⌃N. */
  customHotkey?: string
  /** Show as a one-click button above the agent input. */
  pinned?: boolean
  /** One-line explanation shown in the mode menu. */
  description?: string
  /** Icon name for the mode menu (see MODE_ICONS in the renderer). */
  icon?: string
  /** Reasoning effort for this mode (--effort); undefined = CLI default. A per-chat choice overrides it. */
  effort?: 'low' | 'medium' | 'high' | 'xhigh' | 'max'
  /** Effort per tier (heavy: main agent/supervisor, mid: implementer & reviewer, light: helper). Overrides `effort` for that tier. */
  efforts?: Partial<Record<ModelTier, 'low' | 'medium' | 'high' | 'xhigh' | 'max'>>
  /** Thinking per tier for OpenCode DeepSeek models; undefined/false = off (the model sends no reasoning). */
  thinking?: Partial<Record<ModelTier, boolean>>
  /** Per-role overrides of the global role bindings (null = the role is off). Absent = legacy tier config. */
  roles?: Partial<Record<AgentRole, RoleBinding | null>>
  /** pre_check → execution → post_check; absent = execution only (one task at a time). */
  pipeline?: ModePipeline
  /** Explicit built-in tool set (--tools); empty = derived from allowed tools or the CLI default. */
  tools?: string[]
  /** The workspace's skills are available; otherwise all skills are off (--disable-slash-commands). */
  skills?: boolean
  /** Rules the user chose never to be offered again. */
  permissionIgnore?: string[]
  /** Workspace integrations always connected in this mode. */
  integrations?: string[]
  /** Other integrations may be connected for one turn (routing + request_integration). Default on. */
  onDemand?: boolean
  /** Inherited from another workspace's (or the global) mode; fields in overrides win. */
  extends?: { workspaceId: string; modeId: string }
  overrides?: Partial<AgentMode>
}

// ---------- Workspaces ----------
export type IntegrationPolicy = 'always' | 'onDemand' | 'off'

export interface Integration {
  id: string
  label: string
  /** MCP server as in .mcp.json: { command, args, env } or { type, url, headers }. */
  server: Record<string, unknown>
  /** One line for the on-demand catalog the agent sees. */
  summary: string
  policy: IntegrationPolicy
  triggers: { keywords: string[]; urls: string[]; files: string[] }
  tools?: string[]
  /** Cheap read-only tool call that proves the connector works, sign-in included. */
  probe?: { tool: string; args?: Record<string, unknown> }
}

/** Live state of a connector in the IDE's long-lived connector process. */
export type ConnectorState = 'stopped' | 'starting' | 'running' | 'ok' | 'needs-auth' | 'error'

export interface ConnectorStatus {
  workspace: string
  id: string
  state: ConnectorState
  detail?: string
  authUrl?: string
  tools: number
  /** false: a remote (url) connector the agent CLI dials itself. */
  managed: boolean
  checkedAt?: number
}

export interface Workspace {
  id: string
  name: string
  color?: string
  projects: string[]
  /** '' / undefined = the shared Claude login; otherwise an account id (own CLAUDE_CONFIG_DIR). */
  claudeAccount?: string
  /** Tier models of this workspace ('' = global default). midBackend 'opencode': mid is an opencode "provider/model". */
  models?: { heavy?: string; mid?: string; light?: string; midBackend?: 'claude' | 'opencode' | 'codex'; lightBackend?: 'claude' | 'opencode' | 'codex' }
  env?: Record<string, string>
  /** Env names whose values are stored in the macOS Keychain. */
  secrets?: string[]
  github?: { ghConfigDir?: string; gitName?: string; gitEmail?: string; sshKey?: string }
  google?: { credentialsPath?: string }
  integrations: Integration[]
  /** claude.ai connectors (Google Drive, …) the agents of this workspace may use. */
  claudeAi?: { enabled: boolean; allow: string[]; known: string[] }
  /** Enabled plugin ids; every other plugin is off for this workspace. */
  plugins: string[]
  /** Folders with skills (SKILL.md); available in modes that allow skills. */
  skillDirs: string[]
  /** Own modes; undefined = the global Agent Modes. */
  modes?: AgentMode[]
  defaultModeId?: string
}

export interface ClaudeAccount {
  id: string
  label: string
  configDir: string
  email?: string
  plan?: string
  loggedIn: boolean
}

export interface McpSource {
  name: string
  source: 'project' | 'local' | 'user' | 'file'
  server: Record<string, unknown>
}

export type AgentKind = 'lead' | 'role' | 'check'
export type AgentReasoningEffort = 'none' | 'low' | 'medium' | 'high'

/**
 * One agent's config file (~/.self_ide/agents/<id>.json; Go: internal/agentcfg). A lead runs the
 * modes it names (deterministically: one lead per mode); a role is a member of the supervisor team.
 */
export interface AgentConfig {
  id: string
  kind: AgentKind
  label: string
  description: string
  /** Off: the agent never runs; a role's work falls to the next role or the lead. */
  enabled: boolean
  /** A lead's per-turn instructions; a role's rules appended to every task (supervisor: planning rules). */
  prompt: string
  /** '' = the mode's model / General settings. */
  model: string
  /** '' = the mode's effort; none = lowest effort, thinking off. */
  reasoning_effort: AgentReasoningEffort | ''
  /** Lead only: the roles it may hand work to; [] = it works alone. */
  subagents?: AgentRole[]
  /** Built-in tools it may use (Claude CLI --tools); [] = the harness default; write tools never in read-only work. */
  tools?: string[]
  /** Roles and checks: hard limits of one run; 0/absent = the harness default. */
  timeout_sec?: number
  max_tool_calls?: number
  max_input_chars?: number
  max_report_chars?: number
  /** Mode / command ids: where it runs (a lead: the modes it leads); ['*'] = all, [] = none. */
  modes: string[]
  commands: string[]
  /** Read-only, from getAgents. */
  defaultPrompt?: string
  file?: string
  builtin?: boolean
  error?: string
}

export interface CustomCommand {
  id: string
  name: string // invoked as /name
  label: string
  prefix: string
  suffix: string
  /** Optional mode to force; otherwise the currently selected mode is used. */
  modeId?: string
  pinned: boolean
  /** 'prompt' (default) wraps your text; 'checklist' runs steps one by one. */
  kind?: 'prompt' | 'checklist'
  /** Checklist inputs: `/name value key=value`; the free text fills the first empty one. */
  inputs?: CommandInput[]
  /** Checked in the current workspace before anything runs. */
  preflight?: { integrations: string[]; skills: string[]; clis: string[] }
  steps?: CommandStep[]
}

export interface CommandInput {
  name: string
  label?: string
  required?: boolean
}

/** One step of a checklist command: its own turn with only these permissions. */
export interface CommandStep {
  id: string
  title: string
  /** Variables: {{input}} {{input.name}} {{steps.<id>.result}} {{workspace}} {{file}} {{selection}} {{branch}} */
  prompt: string
  /** Models and effort for the step; '' = the command's mode. */
  modeId?: string
  /** Built-in tools the step sees (--tools). */
  tools: string[]
  /** Run without asking (--allowedTools), e.g. Bash(git checkout:*). */
  allow: string[]
  /** '' = default: only what Allow lists. */
  permissionMode?: PermissionMode
  /** Workspace integrations connected for this step only. */
  integrations: string[]
  /** Tool names of those integrations (e.g. read-only ones); empty = all. */
  integrationTools?: string[]
  skills?: boolean
  confirm: 'auto' | 'ask'
  /** Model tier of the step's mode; unset = the mode's own session model. */
  tier?: ModelTier
  /** A step that reports failure is retried once on the heavy model. */
  escalateOnFail?: boolean
}

export type ChecklistStepStatus = 'pending' | 'waiting' | 'running' | 'done' | 'error' | 'skipped'

export interface ChecklistState {
  commandId: string
  label: string
  status: 'running' | 'waiting' | 'done' | 'failed' | 'stopped'
  inputs: Record<string, string>
  preflight: { kind: 'input' | 'integration' | 'skill' | 'cli'; name: string; ok: boolean; detail?: string }[]
  steps: { id: string; title: string; status: ChecklistStepStatus; confirm: 'auto' | 'ask'; grants: string[]; startedAt?: number; endedAt?: number; result?: string }[]
}

export interface TerminalSettings {
  /** Empty string = auto-detect the user's login shell. */
  shell: string
  args: string[]
  env: Record<string, string>
  fontSize: number
  aliasFile: string
}

export interface ProviderSettings {
  claude: { enabled: boolean; binaryPath: string; autoUpdate: boolean }
  appleIntelligence: { enabled: boolean }
  codex?: { enabled: boolean; binaryPath?: string }
  /** Default heavy model for modes that do not set their own. */
  heavyModel: string
  /** Default mid (executor) model: implementer/reviewer subagents and the router's mid tier. */
  midModel?: string
  /** Default light model: modes without their own, plus chat titles and commit messages. */
  smallModel: string
  /** Which providers' limits show in the status bar (Claude on by default, OpenCode off). */
  showLimits?: { claude?: boolean; opencode?: boolean; codex?: boolean }
  /** Which OpenCode catalogs appear in model pickers: the Go subscription, Zen or both (default). */
  openCodeModels?: 'both' | 'go' | 'zen'
  /** Local Ollama server (default http://localhost:11434). */
  ollamaUrl?: string
  /** Ollama model for titles, routing and smart_bash summaries (default qwen2.5:1.5b). */
  ollamaModel?: string
  /** Try Ollama first; falls back to Apple Intelligence / the light model when it is off. */
  preferOllama?: boolean
}

export interface RecentProject {
  path: string
  name: string
  openedAt: number
  /** 'self_ide' or a JetBrains product name like 'WebStorm'. */
  source: string
  exists: boolean
}

export interface AppSettings {
  /** Model routing: opt-in log of router decisions (~/.self_ide/routing-log.jsonl) for a future local router. */
  routing?: { logDecisions: boolean }
  /** Images in the agent's context: downscaled/recompressed locally, duplicates blocked. */
  images?: ImageSettings
  editorFontSize: number
  formatOnSave: boolean
  /** Ask before deleting a chat (off by default). */
  confirmDeleteChat: boolean
  /** Messages sent while the agent works are queued and sent together when it is free. */
  queuePrompts: boolean
  /** Scroll the chat to the newest message right after sending. */
  scrollOnSend: boolean
  uiFontSize: number
  terminal: TerminalSettings
  /** System prompts of the supervisor cascade (see DEFAULT_SETTINGS.prompts). */
  prompts?: Record<'supervisor' | 'supervisorLite' | 'helper' | 'implementer' | 'reviewer', string>
  providers: ProviderSettings
  /** Global role bindings of the agent cascade; a mode's `roles` overrides them. */
  roles?: Partial<Record<AgentRole, RoleBinding>>
  recentProjects: string[]
  /** Paths removed from the welcome list (including JetBrains ones). */
  hiddenRecents: string[]
  importJetBrainsRecents: boolean
  /** Inline AI ghost-text completions (Tab to accept). */
  autocomplete: AutocompleteSettings
  /** Long-term memory for agents (MCP servers such as Obsidian). */
  memory: MemorySettings
  /** Offer a new chat before sending when the chat's context exceeds this many thousand tokens (0 = never). */
  newChatAtK?: number
  /** Suggest a handover after this many tool calls in one thread (0 = never). Default 120. */
  handoverAtToolCalls?: number
  /** Max failed attempts with the same inputs (same failing check, no new info) before the agent stops and says it does not know how to solve it. */
  verificationLoopLimit?: { lead: number; subagent: number }
  /** Cap of the auto-compaction point in tokens: min(window × 0.87, this). 0 = no cap. Default 220000. */
  maxCompactTokens?: number
  /** Soft warning threshold in tokens; 0/unset = min(160000, 75% of the compaction point). */
  softWarnTokens?: number
  /** Stage transitions detected from the message (Go internal/agent/transition.go). */
  stageTransitions?: StageTransitionSettings
  /** Research → coding mode switch with a large context: offer a briefing, make it automatically, or never. */
  briefOnPhaseSwitch?: 'ask' | 'auto' | 'off'
  /** Auto plan (rocket): what is sent after each turn and when it stops. */
  planAuto?: { prompt?: string; limitPct?: number; maxIdleTurns?: number }
}

/** Blocked calls of a turn, offered to be allowed in the mode. */
export interface PermissionAsk {
  modeId: string
  modeLabel: string
  rules: { kind: 'bash' | 'tool'; rule: string; command: string; reason?: string }[]
  status: 'pending' | 'always' | 'global' | 'once' | 'no' | 'never' | 'expired'
  /** The agent is waiting on this card (asked mid-turn); the answer lets it continue. */
  live?: boolean
}

/** A config file changed on disk (applied live) or was rejected as invalid. */
export interface ConfigEvent {
  file: string
  path: string
  scope: 'global' | 'project'
  root?: string
  ok: boolean
  error?: string
}

export interface PlanItem {
  /** Hierarchical number: 1, 1.1, 1.1.1 */
  num: string
  text: string
  depth: number
  state: 'todo' | 'done' | 'skipped' | 'deferred'
}

/** The chat's primary plan; its progress file is the source of truth. */
export interface PlanDecision {
  item: string
  phase: string
  question: string
  answer: string
  at: number
}

export interface ChatPlan {
  path: string
  source: string
  title: string
  items: PlanItem[]
  /** Rocket: the IDE sends the next item after every turn. */
  auto: boolean
  /** The rocket is on for this dialog; while auto is paused (the agent waits, a stop) the user's next message resumes it. */
  armed?: boolean
  /** The owner switched the final review off for this plan. */
  skipReview?: boolean
  /** The final review of the completed plan runs now; reviewStep: what the reviewer is doing. */
  reviewing?: boolean
  reviewStep?: string
  /** Every final review, oldest first; verify is the latest one. */
  reviews?: { status: string; text?: string; at: number }[]
  /** Questions about the feature that auto mode answered itself (the first option), oldest first. */
  decisions?: PlanDecision[]
  status: 'active' | 'done' | 'cancelled'
  note?: string
  lastDone?: string[]
  idleTurns: number
  /** A change the agent proposed; auto waits for Add / Reject. */
  proposal?: string
  updatedAt: number
  /** Final check of the completed plan: items, artifacts and the whole diff since the plan was accepted. */
  verify?: { status: 'pass' | 'fail' | 'none' | 'error'; text?: string; at: number }
}

/** A memory store = an MCP server the agent reads before and writes to after a task. */
export interface MemoryStore {
  id: string
  name: string
  /** vault: an Obsidian vault folder used directly (no plugin needed); mcp: an MCP server. */
  kind?: 'vault' | 'mcp'
  /** Vault folder (kind = vault). */
  path?: string
  /** MCP server name as in `claude mcp list` (e.g. "obsidian"). */
  server: string
  /** Folder (or note prefix) where results are written. */
  folder: string
  /** Extra instructions; empty = the default ones. */
  instructions: string
}

/** A group of projects that share read access to their memories. */
export interface MemoryScope {
  id: string
  name: string
  /** Project roots in this scope. */
  projects: string[]
}

export interface MemorySettings {
  /** Master switch: when off, the agent gets no memory instructions at all (system prompt) and the brain button does nothing. */
  enabled?: boolean
  stores: MemoryStore[]
  /** Project groups: memory is readable across the scope, written per project. */
  scopes?: MemoryScope[]
  /** The store used when memory is switched on. */
  primaryId: string | null
}

/** Memory sent with one agent message. */
export interface MemoryRequest {
  /** Vault folder the agent may read and write (kind = vault). */
  path?: string
  server: string
  folder: string
  instructions: string
}

export interface AutocompleteSettings {
  enabled: boolean
  editor: boolean
  agent: boolean
  forms: boolean
}

export type CompletionKind = 'prose' | 'prompt' | 'commit' | 'code'
export interface CompletionRequest {
  kind: CompletionKind
  before: string
  after: string
  path?: string
  language?: string
  requestId: string
}
export interface CompletionResult {
  requestId: string
  text: string
}

export interface ProjectSettings {
  /** Project-level overrides; undefined means "inherit global". */
  defaultModeId?: string
  additionalAllowedTools: string[]
  mcpConfigPath?: string
}

export type KeymapOverrides = Record<string, string[]>

// ---------- File system ----------
export interface DirEntry {
  name: string
  path: string
  isDir: boolean
}

export interface FsChangeEvent {
  root: string
  kind: 'add' | 'change' | 'unlink' | 'addDir' | 'unlinkDir'
  path: string
}

// ---------- Git ----------
export interface GitFileStatus {
  path: string
  index: string
  workingDir: string
  staged: boolean
}

export interface GitStatus {
  isRepo: boolean
  branch: string | null
  ahead: number
  behind: number
  files: GitFileStatus[]
}

// ---------- Agent ----------
export interface ContextUsage {
  usedTokens: number
  contextWindow: number | null
  model: string | null
  /** Breakdown by category, turns and sub-agents (absent in older chats). */
  breakdown?: ContextBreakdown
}

/** Token split of API calls as reported by the CLI. */
export interface CacheStats {
  input: number
  cacheRead: number
  cacheWrite: number
  output: number
}

export type ContextCategory =
  | 'system'
  | 'user'
  | 'assistant'
  | 'thinking'
  | 'toolInputs'
  | 'toolResults'
  | 'attachments'
  | 'handbacks'
  | 'summary'
  | 'untracked'

export interface ContextConsumer {
  label: string
  category: ContextCategory
  tokens: number
  turn: number
}

export interface ContextTurnStat {
  turn: number
  /** The user message this turn answers. */
  itemId?: string
  ts: number
  prompt: string
  calls: number
  startCtx: number
  endCtx: number
  growth: Partial<Record<ContextCategory, number>>
  cache: CacheStats
  compacted?: boolean
  /** Tokens of old tool results trimmed from the session right before this turn. */
  trimmed?: number
  toolCalls: number
  subagents: number
  integrations?: string[]
  /** CLI-reported cost of the turn (USD) and its split per model. */
  costUSD?: number
  models?: ModelCost[] | null
  /** Set when the router chose the model. */
  route?: RouteInfo
}

export interface ModelCost {
  model: string
  inputTokens: number
  outputTokens: number
  cacheRead: number
  cacheWrite: number
  costUSD: number
}

export interface SubagentContextStat {
  itemId: string
  type: string
  description: string
  model?: string
  turn: number
  calls: number
  peakContext: number
  cache: CacheStats
  /** Tokens its answer added to the main agent's context. */
  handback: number
  status: string
}

/** Main agent's context split (measured totals, estimated per category). */
export interface ToolOutputUse {
  results: number
  rawChars: number
  outChars: number
}

export interface LiveContextItem {
  kind: 'tool_result' | 'tool_input' | 'user' | 'assistant' | 'thinking' | 'image'
  tool?: string
  target?: string
  tokens: number
}

/** Context read from the CLI session transcript (Go agent.LiveContext). */
export interface LiveContext {
  path: string
  /** Measured by the API at the last main-agent call. */
  lastContext: number
  lastModel?: string
  calls: number
  cacheRead: number
  cacheWrite: number
  input: number
  output: number
  toolCalls: number
  /** Estimated from content; "system" = measured minus what the transcript holds. */
  categories: Record<string, number>
  toolsIn: Record<string, number>
  toolsOut: Record<string, number>
  images: number
  top: LiveContextItem[]
  subCalls: number
  subCacheRead: number
  updatedAt: number
}

/** Image/duplicate handling counters (Go imgctx.Stats). */
export interface ImageStats {
  shrunk: number
  /** Base64 chars kept out by shrinking. */
  savedChars: number
  /** Repeated images, documents or identical tool results not kept twice. */
  duplicates: number
  dupChars: number
  /** Oversized images that could not be shrunk. */
  warnings: number
  unsupported?: number
}

export interface ImageUse {
  /** Inside turns (the Read hook), cumulative for the CLI session. */
  hook: ImageStats
  /** Post-turn transcript pass, summed over turns. */
  transcript: ImageStats
}

/** Limits for images entering the agent's context (processed locally, no model). */
export interface ImageSettings {
  enabled: boolean
  /** Longest side in pixels; larger images are downscaled. */
  maxSide: number
  /** JPEG quality 1–100. */
  quality: number
  /** Warn about images whose base64 is still larger than this. */
  maxBase64Chars: number
}

export interface LocalModelUse {
  calls: number
  /** Tokens processed locally (estimated). */
  tokens: number
  /** Cloud tokens avoided (estimated). */
  saved: number
}

/** Main agent's context split (measured totals, estimated per category). */
export interface ContextBreakdown {
  categories: Partial<Record<ContextCategory, number>>
  tools: Record<string, number>
  top: ContextConsumer[] | null
  lastCall: CacheStats
  totals: CacheStats
  calls: number
  turns: ContextTurnStat[] | null
  subagents: SubagentContextStat[] | null
  compactions?: number
  /** Tokens of old tool results trimmed from the session in total. */
  trimmed?: number
  /** Whole-session cost (USD) and per-model cost. */
  costUSD?: number
  modelCost?: Record<string, number>
  /** Per model (main + subagents): requests and tokens. */
  modelStats?: Record<string, { requests: number; input: number; output: number; cacheRead: number; cacheWrite: number }>
}

export interface RateLimitWindow {
  utilization: number // 0..1
  resetsAt: number // unix seconds
}

export interface RateLimits {
  fiveHour?: RateLimitWindow
  sevenDay?: RateLimitWindow
}

export type ChatItem =
  | { kind: 'user'; id: string; text: string; modeId: string; sentPrompt: string; ts: number; attachments?: Attachment[] }
  | { kind: 'assistant'; id: string; text: string; ts: number }
  /** A complete reasoning block; parentId nests it under a sub-agent's Task item. */
  | { kind: 'thinking'; id: string; text: string; ts: number; parentId?: string }
  | { kind: 'tool'; id: string; name: string; input: unknown; result?: string; isError?: boolean; ts: number; parentId?: string; agent?: SubAgentInfo; model?: string }
  | { kind: 'system'; id: string; text: string; level: 'info' | 'error' | 'warning' | 'handover' | 'review'; ts: number; integration?: string; name?: string; chatLink?: string; detail?: string }
  | { kind: 'checklist'; id: string; text: string; ts: number; checklist: ChecklistState }
  | { kind: 'permission'; id: string; text: string; ts: number; permission: PermissionAsk }

/** What the provider CLI exposes in a project: from the last session `init` event, or `claude mcp list`. */
export interface ProjectCapabilities {
  mcpServers: { name: string; status: string; source?: string }[]
  slashCommands: string[]
  skills: string[]
  agents: string[]
  /** 'session' = from a real init event; 'probe' = MCP list only (commands appear after the first message). */
  origin: 'session' | 'probe' | 'local'
  updatedAt: number
}

/** Sub-agent spawned by the main agent via the Task/Agent tool. */
export interface SubAgentInfo {
  type: string
  description: string
  status: 'running' | 'done' | 'error'
  startedAt: number
  endedAt?: number
  tokens?: number
  model?: string
  /** Git worktree the executor task runs in. */
  worktree?: string
  /** Launched in the background: running until its task notification arrives. */
  async?: boolean
  agentId?: string
  toolUseId?: string
}

export type AgentStatus = 'idle' | 'running' | 'error'

export interface ChatSummary {
  id: string
  title: string
  projectRoot: string
  sessionId: string | null
  updatedAt: number
  status: AgentStatus
  /** What a running chat does besides the agent's turn (e.g. "checking corrections"). */
  phase?: string
  /** Whether auto-fixes are on (keeps checking-corrections chats active). */
  fixAuto?: boolean
  /** Removed from the active chat list; still listed and searchable in the project's chat history. */
  archived?: boolean
  /** Progress of the latest turn (Agents dashboard). */
  activity?: string
  steps?: number
  turnStartedAt?: number
  context?: ContextUsage | null
}

/** A correction typed in a coding mode; closed when the agent's report shows it done. */
export interface Fix {
  id: string
  text: string
  done: boolean
  /** Evidence from the agent's report, when closed. */
  report?: string
  ts: number
  doneAt?: number
}

export interface Chat extends ChatSummary {
  /** Corrections of this chat (coding modes), open and closed. */
  fixes?: Fix[]
  fixAuto?: boolean
  /** Set when the user renamed the chat: automatic titles never overwrite it. */
  titleLocked?: boolean
  /** Model that led the last turn ("opencode:provider/model" = OpenCode backend); its backend owns sessionId. */
  leadModel?: string
  /** What a running chat does besides the agent's turn (e.g. "checking corrections"). */
  phase?: string
  items: ChatItem[]
  context: ContextUsage | null
  /** Transcript of a branched-from conversation; prepended to the first prompt, then cleared. */
  seed?: string
  /** Integrations connected on every turn of this chat. */
  pinnedIntegrations?: string[]
  /** Calls answered by local models (Ollama, Apple Intelligence), keyed by "purpose · source". Free. */
  localModels?: Record<string, LocalModelUse>
  /** Tool results shrunk by the Tool Output Processor, by level (deterministic, ollama, light/mid model). */
  toolOutput?: Record<string, ToolOutputUse>
  /** Images shrunk and duplicate objects kept out of the context. */
  images?: ImageUse
  /** Main-agent tool calls in this thread. */
  sessionToolCalls?: number
  /** Spent tool-call arguments folded out of the CLI session. */
  folded?: { calls: number; chars: number }
  /** Tier the router last chose for this chat. */
  routeTier?: ModelTier
  /** Last router decision (live, not persisted). */
  route?: RouteInfo
  plan?: ChatPlan | null
}

export type AgentEvent =
  | { type: 'item'; chatId: string; item: ChatItem }
  | { type: 'itemUpdate'; chatId: string; id: string; patch: Partial<ChatItem> }
  | { type: 'status'; chatId: string; status: AgentStatus; phase?: string }
  | { type: 'session'; chatId: string; sessionId: string }
  | { type: 'context'; chatId: string; context: ContextUsage }
  | { type: 'rateLimits'; limits: RateLimits }
  | { type: 'title'; chatId: string; title: string }
  | { type: 'pinnedIntegrations'; chatId: string; ids: string[] }
  | { type: 'route'; chatId: string; route: RouteInfo }
  | { type: 'localModels'; chatId: string; localModels: Record<string, LocalModelUse> }
  | { type: 'toolOutput'; chatId: string; toolOutput: Record<string, ToolOutputUse> }
  | { type: 'sessionStats'; chatId: string; sessionToolCalls: number; folded: { calls: number; chars: number } }
  | { type: 'images'; chatId: string; images: ImageUse }
  | { type: 'plan'; chatId: string; plan: ChatPlan | null }
  | { type: 'fixes'; chatId: string; fixes: Fix[]; fixAuto: boolean }

export interface SearchOptions {
  matchCase: boolean
  wholeWords: boolean
  regex: boolean
  /** Comma-separated globs like "*.ts, *.py"; empty = all files. */
  fileMask: string
  /** Absolute directory to search in; empty = project root. */
  directory: string
}

export interface SearchHit {
  path: string
  line: number
  column: number
  length: number
  text: string
}

export interface CommitOptions {
  amend: boolean
  signOff: boolean
  author?: string
  /** Paths (relative to root) to commit; they are staged first. Empty = what is already staged. */
  paths: string[]
  push: boolean
  /** Files committed partially (some changes left out): path → exact content to commit. */
  partial?: Record<string, string>
}

export interface UsageInfo {
  /** Whose subscription these limits are (e.g. "Anthropic"). */
  provider?: string
  account: string | null
  name: string | null
  plan: string | null
  limits: RateLimits
  /** When the limits were last observed (ms). */
  updatedAt: number | null
}

/** Per-chat overrides chosen in the composer; undefined = take from the mode. */
export type GuiView = 'background' | 'live'

export interface ChatOverrides {
  model?: string
  effort?: 'low' | 'medium' | 'high' | 'xhigh' | 'max'
  /** DeepSeek thinking for this chat; undefined = the mode's setting (off by default). */
  thinking?: boolean
}

/** A file attached to a message (pasted, dropped or uploaded). Saved under ~/.self_ide/attachments. */
export interface Attachment {
  path: string
  name: string
  kind: 'image' | 'file'
  size: number
  width?: number
  height?: number
}

export interface SendRequest {
  chatId: string
  /** Long-term memory for this message (brain button on). */
  memory?: MemoryRequest
  attachments?: Attachment[]
  overrides?: ChatOverrides
  projectRoot: string
  text: string
  modeId: string
  commandId?: string
  vars: PromptVars
  /** Integrations chosen in the composer for this turn; undefined = routed from the text. */
  integrations?: string[]
  /** GUI mode: how the agent works this turn (the composer switch). Undefined = the mode's setting. */
  guiView?: GuiView
}

export interface PromptVars {
  selection?: string
  file?: string
  branch?: string
}

// ---------- Providers ----------
export interface ProviderInfo {
  id: string
  name: string
  installed: boolean
  version: string | null
  path: string | null
  account: string | null
  plan: string | null
  loggedIn: boolean
  /** Binary path reported by the backend (Codex). */
  binary?: string
  error?: string
  latestVersion?: string | null
  checkedAt: number
}

/** Price (USD per 1M tokens; -1 = unknown) and context window, from models.dev. */
export interface ModelPrice {
  input: number
  output: number
  context: number
}

/** Spend of a provider without a quota (OpenCode): a period's totals. */
export interface UsagePeriod {
  prompts: number
  tokensIn: number
  tokensOut: number
  costUSD: number
}

/** What one provider reports about its use: quota windows (Claude) or spend (OpenCode). */
export interface ProviderUsage {
  id: string
  kind: 'limits' | 'spend'
  connected?: boolean
  /** OpenCode Go plan windows, percent 0..100. */
  quota?: { rolling?: { percent: number; resetsAt: string }; weekly?: { percent: number; resetsAt: string }; monthly?: { percent: number; resetsAt: string } } | null
  usage?: { today: UsagePeriod; month: UsagePeriod; models: { provider: string; model: string; tokens: number; costUSD: number }[] } | null
}

export interface ModelOption {
  id: string
  label: string
  /** Codex models: readable name from the backend. */
  name?: string
  weight: 'heavy' | 'light' | 'any'
  /** One-line description shown in the model picker. */
  description?: string
  /** OpenCode models: the API's canonical id ("deepseek/deepseek-v4.1-flash-1017"). */
  canonical?: string
}

// ---------- Shell ----------
export interface ShellAlias {
  name: string
  value: string
  line: number
  /** Name is not a usable alias word (e.g. contains a space): shown, never rewritten. */
  readonly?: boolean
}

export interface McpServer {
  name: string
  /** Command line (stdio) or URL. */
  target: string
  status: 'connected' | 'needs-auth' | 'failed' | 'unknown'
  /** user | project | local | claude.ai | plugin | workspace | other */
  group: string
  type?: string
}

export interface McpAddRequest {
  name: string
  transport: 'stdio' | 'http' | 'sse'
  target: string
  args: string[]
  env: string[]
  headers: string[]
  scope: 'local' | 'user' | 'project'
}

export interface OutgoingInfo {
  branch: string
  remote: string
  remoteBranch: string
  /** No upstream yet; the push sets it. */
  newBranch: boolean
  commits: { hash: string; subject: string; files: { status: string; path: string }[] }[]
}

/** settings.stageTransitions: what happens when a message moves the work to another stage. */
export interface StageTransitionSettings {
  /** off | ask (one click, default) | auto (leaving a Safe mode is always asked). */
  mode?: 'off' | 'ask' | 'auto'
  /** auto: a new compact chat when this one is large (default) | always | never (switch in place). */
  handoff?: 'auto' | 'always' | 'never'
  /** "Large" for handoff auto: context tokens (default 30000) or tool calls (default 30). */
  handoffMinTokens?: number
  handoffMinCalls?: number
  /** Target modes ('' = the first mode that can do it). */
  actMode?: string
  planMode?: string
}

/** The detector's decision for a message (agent.detectTransition). */
export interface StageTransition {
  action: 'stay' | 'switch_mode' | 'handoff_new_chat'
  from: string
  fromLabel: string
  to?: string
  toLabel?: string
  intent?: 'act' | 'plan' | 'run' | ''
  reason: string
  source: string
  confidence: number
  /** Ask even under the auto policy (the switch drops a Safe mode's guard). */
  confirm?: boolean
  /** How much machinery the message needs; a matching custom command is only offered. */
  profile?: TaskProfile
}

/** The task-profile detector's decision (single pass / composite / a custom command). */
export interface TaskProfile {
  kind: 'single' | 'composite' | 'command'
  reason: string
  source: string
  confidence: number
  command?: string
  commandLabel?: string
}

export interface BlameLine {
  line: number
  hash: string
  author: string
  /** Unix seconds. */
  date: number
  summary: string
}

export interface CommitDetails {
  hash: string
  author: string
  email: string
  /** Branches and tags pointing at the commit. */
  refs: string[]
  date: string
  message: string
  parent: string
  files: { status: string; path: string; from?: string }[]
}

/** Rules allowed in every mode: allowAll = any shell command runs without asking. */
export interface GlobalAllow {
  allowAll: boolean
  bashAllowlist: string[]
  allowedTools: string[]
}

/** A general prompt rule every agent turn gets (access, speed, verification loop). {limit} = the loop limit. */
export interface PromptRule {
  id: string
  label: string
  description: string
  enabled: boolean
  text: string
}

export interface PromptRules {
  file: string
  rules: PromptRule[]
  defaults: PromptRule[]
  /** The file is invalid: the last valid version is in use. */
  error?: string
}
