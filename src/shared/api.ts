import type { BlameLine, ConnectorStatus, CommitDetails,
  LiveContext,
  OutgoingInfo, McpServer, McpAddRequest,
  AgentConfig, AgentEvent, AgentMode, AppSettings, RouterStatus, Chat, ChatSummary, StageTransition, CustomCommand, DirEntry, FsChangeEvent,
  GitStatus, KeymapOverrides, RecentProject, ProjectCapabilities, Attachment, SearchOptions, SearchHit, CommitOptions, UsageInfo, ModelOption, ModelPrice, ProviderUsage, ProjectSettings, ProviderInfo, RateLimits, CompletionRequest, CompletionResult, SendRequest, ShellAlias,
  Workspace, ClaudeAccount, McpSource, ChatPlan, PlanItem, ConfigEvent, PermissionAsk, GlobalAllow, PromptRule, PromptRules
} from './types'

/** Everything the renderer can call. Implemented by the Go backend (handlers*.go), installed by wails/api.ts. */
export interface Api {
  app: {
    pickFolder(): Promise<string | null>
    homeDir(): Promise<string>
    openExternal(url: string): Promise<void>
    recentProjects(): Promise<RecentProject[]>
    removeRecent(path: string): Promise<void>
    revealInFinder(path: string): Promise<void>
    /** Open with the default macOS app (what a double click in Finder does). */
    openPath(path: string): Promise<void>
    newProject(): Promise<string | null>
    cloneRepository(url: string): Promise<string | null>
    /** Start macOS built-in Dictation in the focused text field. */
    startDictation(): Promise<void>
    /** Own dictation: start recording the microphone (no system dictation UI or sounds). */
    dictationStart(lang: string): Promise<void>
    /** Transcript so far while recording (partial results). */
    dictationPartial(): Promise<string>
    /** Stop recording and return the transcribed text; lang = settings language ('ru' | 'en' | '' = system). */
    dictationStop(lang: string): Promise<string>
    dictationCancel(): Promise<void>
    /** UI scale (1 = 100%) via the web view's zoom, so Monaco/xterm hit-testing stays correct. */
    setZoom(factor: number): Promise<void>
  }
  settings: {
    get(): Promise<AppSettings>
    set(s: AppSettings): Promise<void>
    getModes(projectRoot?: string): Promise<AgentMode[]>
    routerStatus(): Promise<RouterStatus>
    setModes(modes: AgentMode[]): Promise<void>
    resetMode(id: string): Promise<AgentMode | null>
    getCommands(projectRoot?: string): Promise<CustomCommand[]>
    setCommands(cmds: CustomCommand[]): Promise<void>
    /** Agent files: the mode leads and the team roles (missing built-in files are created with the defaults). */
    getAgents(): Promise<AgentConfig[]>
    setAgent(a: AgentConfig): Promise<void>
    resetAgent(id: string): Promise<AgentConfig>
    /** General prompt rules (~/.self_ide/rules.json); read by the agents on every request. */
    getRules(): Promise<PromptRules>
    setRules(rules: PromptRule[]): Promise<void>
    getKeymap(): Promise<KeymapOverrides>
    setKeymap(k: KeymapOverrides): Promise<void>
    importKeymap(): Promise<KeymapOverrides | null>
    getProject(root: string): Promise<ProjectSettings>
    setProject(root: string, s: ProjectSettings): Promise<void>
    addRecent(root: string): Promise<void>
  }
  fs: {
    list(dir: string): Promise<DirEntry[]>
    read(path: string): Promise<string>
    write(path: string, content: string): Promise<void>
    create(path: string, isDir: boolean): Promise<void>
    rename(from: string, to: string): Promise<void>
    /** Image file as a data: URL (attachment previews). */
    dataUrl(path: string): Promise<string>
    /** Put an image file on the system clipboard (native pasteboard). */
    copyImage(path: string): Promise<void>
    /** Same for an image given as a base64 data: URL (not yet uploaded attachments). */
    copyImageData(dataUrl: string): Promise<void>
    /** Copy a file or folder; the destination must not exist. */
    copy(from: string, to: string): Promise<void>
    /** Moves to Trash; resolves with the path inside the Trash (for undo). */
    remove(path: string): Promise<string>
    /** File paths on the system clipboard and its change counter. */
    clipboardFiles(): Promise<{ paths: string[] | null; change: number }>
    allFiles(root: string): Promise<string[]>
    search(root: string, query: string, opts?: Partial<SearchOptions>): Promise<SearchHit[]>
    watch(root: string): Promise<void>
    unwatch(root: string): Promise<void>
    exists(path: string): Promise<boolean>
    /** Format content with the matching tool (Prettier, ruff/black, gofmt, …). content=null on failure. */
    format(path: string, content: string): Promise<{ content: string | null; tool: string | null; error?: string }>
  }
  git: {
    status(root: string): Promise<GitStatus>
    ignored(root: string): Promise<string[]>
    diff(root: string, path: string, staged: boolean): Promise<{ original: string; modified: string }>
    stage(root: string, paths: string[]): Promise<void>
    unstage(root: string, paths: string[]): Promise<void>
    discard(root: string, paths: string[]): Promise<void>
    commit(root: string, message: string, amend: boolean): Promise<string>
    commitWith(root: string, message: string, opts: CommitOptions): Promise<string>
    messageHistory(root: string): Promise<string[]>
    branches(root: string): Promise<{ current: string | null; all: string[] }>
    checkout(root: string, branch: string, create: boolean): Promise<void>
    push(root: string): Promise<string>
    outgoing(root: string): Promise<OutgoingInfo>
    pushWith(root: string, opts: { tags: boolean; noVerify: boolean }): Promise<string>
    pull(root: string): Promise<string>
    log(root: string, limit: number): Promise<{ hash: string; message: string; author: string; date: string }[]>
    /** Who last changed each line of the working-tree file (hash of zeros = not committed). */
    blame(root: string, rel: string): Promise<BlameLine[]>
    commitDetails(root: string, hash: string): Promise<CommitDetails>
    /** File content at a revision ('' when it did not exist there). */
    fileAt(root: string, rev: string, rel: string): Promise<string>
    init(root: string): Promise<void>
  }
  pty: {
    spawn(id: string, cwd: string, cols: number, rows: number): Promise<{ shell: string }>
    write(id: string, data: string): void
    resize(id: string, cols: number, rows: number): void
    kill(id: string): Promise<void>
  }
  shell: {
    list(): Promise<string[]>
    aliases(file: string): Promise<{ path: string; aliases: ShellAlias[] }>
    saveAliases(file: string, aliases: { name: string; value: string }[]): Promise<void>
  }
  agent: {
    listChats(projectRoot: string): Promise<ChatSummary[]>
    /** Merge a task worktree and roll it out in one step; never pushes. */
    rollout(req: RolloutRequest): Promise<RolloutResult>
    /** Push a branch; refused unless the user confirmed. */
    rolloutPush(root: string, branch: string, confirmed: boolean): Promise<RolloutResult>
    getChat(chatId: string): Promise<Chat | null>
    newChat(projectRoot: string): Promise<Chat>
    deleteChat(chatId: string): Promise<void>
    renameChat(chatId: string, title: string): Promise<void>
    archiveChat(chatId: string, archived: boolean): Promise<void>
    /** New chat in the same project with history up to and including itemId. */
    branch(chatId: string, itemId: string): Promise<Chat>
    /** New chat in the same project, seeded with a short handover briefing of this one. */
    handover(chatId: string): Promise<Chat>
    /** Stage detector for a message about to be sent (local only; starts no turn). */
    detectTransition(req: { chatId: string; projectRoot: string; modeId: string; text: string }): Promise<StageTransition>
    /** Compact briefing → new chat for modeId, linked from this one; returns its first message. */
    handoffTo(chatId: string, projectRoot: string, modeId: string, text: string): Promise<{ chat: Chat; prompt: string }>
    /** Replace old bulky tool results in the chat's CLI session with stubs. Skipped for providers without a Claude CLI transcript (OpenCode). */
    trimHistory(chatId: string): Promise<{ results: number; chars: number; tokens: number; skipped?: boolean }>
    /** Context breakdown read from the CLI session transcript now (also while the agent runs). */
    liveContext(chatId: string): Promise<LiveContext>
    /** Restart the agent context from a briefing (next message starts a fresh session seeded with it). */
    resetContext(chatId: string, brief: string): Promise<Chat>
    send(req: SendRequest): Promise<void>
    interrupt(chatId: string): Promise<void>
    previewArgs(modeId: string, projectRoot: string): Promise<string[]>
    rateLimits(): Promise<RateLimits>
    /** Save a pasted/dropped file (base64) for a chat; returns its absolute path. */
    saveAttachment(chatId: string, name: string, base64: string): Promise<string>
    capabilities(projectRoot: string, refresh?: boolean): Promise<ProjectCapabilities>
    /** Make a plan the chat's primary one: a file path, or '' for the chat's latest plan. */
    setPlan(chatId: string, projectRoot: string, path: string): Promise<ChatPlan>
    /** Make an approved plan's text (Plans window) the chat's primary plan. */
    setPlanText(chatId: string, text: string): Promise<ChatPlan>
    clearPlan(chatId: string): Promise<void>
    /** Mark the plan done now (open items stay as they are). */
    finishPlan(chatId: string): Promise<void>
    /** Run the plan reviewer now on the items already done (partial review; the plan stays open). */
    reviewPlan(chatId: string): Promise<void>
    /** Remove an item (with its sub-items) from the plan. */
    removePlanItem(chatId: string, num: string): Promise<void>
    /** Stop the plan; rollback = stash uncommitted work and reset the branch to the plan's start. Resolves with what was done. */
    cancelPlan(chatId: string, rollback: boolean): Promise<string>
    /** Rocket: follow the plan automatically until it is complete. */
    setPlanAuto(chatId: string, on: boolean): Promise<void>
    setPlanSkipReview(chatId: string, skip: boolean): Promise<void>
    /** The chat's model picker changed: the IDE's own next turns (auto plan, continuations) follow it. */
    setOverrides(chatId: string, overrides: SendRequest['overrides'] | null): Promise<void>
    /** Rocket for coding-mode corrections: keep sending the open ones until all are closed. */
    setFixAuto(chatId: string, on: boolean): Promise<void>
    /** Marks one correction done or open by hand. */
    setFixDone(chatId: string, fixId: string, done: boolean): Promise<void>
    /** Removes one correction; fixId "" clears all of them. */
    deleteFix(chatId: string, fixId: string): Promise<void>
    setPlanItem(chatId: string, num: string, state: PlanItem['state']): Promise<void>
    resolvePlanChange(chatId: string, accept: boolean): Promise<void>
    /** Answer an offer to allow blocked calls: always (into the mode) · once (retry) · no · never (don't ask). */
    resolvePermission(chatId: string, itemId: string, choice: PermissionAsk['status'], rules: string[]): Promise<void>
    /** Rules allowed in all modes (~/.self_ide/permissions.json). */
    globalAllow(): Promise<GlobalAllow>
    setGlobalAllow(v: GlobalAllow): Promise<void>
    /** Answer a checklist step that waits for confirmation. */
    checklistDecision(chatId: string, decision: 'continue' | 'skip' | 'stop'): Promise<void>
    /** Keep an integration connected on every turn of the chat (or stop). */
    pinIntegration(chatId: string, integrationId: string, pin: boolean): Promise<void>
  }
  config: {
    /** Config files that are invalid right now (their last valid version, or defaults, is used). */
    problems(projectRoots: string[]): Promise<ConfigEvent[]>
  }
  workspaces: {
    list(): Promise<Workspace[]>
    save(list: Workspace[]): Promise<void>
    forProject(projectRoot: string): Promise<Workspace>
    claudeAccounts(): Promise<ClaudeAccount[]>
    addClaudeAccount(label: string): Promise<{ account: ClaudeAccount; loginCommand: string }>
    loginCommand(accountId: string): Promise<string>
    setSecret(workspaceId: string, name: string, value: string): Promise<void>
    deleteSecret(workspaceId: string, name: string): Promise<void>
    hasSecret(workspaceId: string, name: string): Promise<boolean>
    installedPlugins(): Promise<string[]>
    mcpSources(projectRoot: string): Promise<McpSource[]>
    /** Integrations the message would connect (composer chips). */
    route(projectRoot: string, text: string, files: string[]): Promise<string[]>
  }
  integrations: {
    /** Current status of every connector of the workspace (does not start anything). */
    statuses(workspaceId: string): Promise<ConnectorStatus[]>
    /** Start if needed and verify with the connector's probe. */
    check(workspaceId: string, id: string): Promise<ConnectorStatus>
    /** Start the sign-in flow inside the long-lived connector process. */
    signIn(workspaceId: string, id: string): Promise<ConnectorStatus>
    restart(workspaceId: string, id: string): Promise<ConnectorStatus>
  }
  memory: {
    /** Obsidian vaults known to Obsidian, the open one first. */
    vaults(): Promise<{ path: string; name: string; open: boolean }[]>
    /** Vault exists and its memory folder is writable. */
    check(vault: string, folder: string): Promise<{ ok: boolean; detail: string }>
  }
  mcp: {
    list(projectRoot: string): Promise<McpServer[]>
    add(projectRoot: string, req: McpAddRequest): Promise<void>
    remove(projectRoot: string, name: string, scope: string): Promise<void>
    /** Real reachability: also dials the host:port the server talks to (e.g. Obsidian REST API). */
    probe(projectRoot: string, name: string): Promise<{ ok: boolean; detail: string }>
    /** OAuth sign-in in the browser; resolves when it finishes. */
    login(projectRoot: string, name: string): Promise<void>
    /** Turns the Claude Code plugin behind a server ("plugin:<ns>:<server>") or a plugin id on or off. */
    setPlugin(name: string, enabled: boolean): Promise<void>
  }
  usage: {
    get(): Promise<UsageInfo>
    /** Re-reads account info; limits come only from real agent turns. */
    refresh(): Promise<UsageInfo>
  }
  providers: {
    /** projectRoot: the active project (OpenCode also reads OPENCODE_API_KEY from its .env). */
    list(projectRoot?: string): Promise<ProviderInfo[]>
    refresh(id: string, projectRoot?: string): Promise<ProviderInfo>
    checkUpdate(id: string): Promise<ProviderInfo>
    update(id: string): Promise<string>
    models(id: string): Promise<ModelOption[]>
    /** "provider/model" → price and context (Claude and OpenCode's providers). */
    modelInfo(): Promise<Record<string, ModelPrice>>
    /** Usage per connected provider (Claude limits come from rateLimits). */
    usage(projectRoot?: string): Promise<ProviderUsage[]>
    /** Saves the provider's API key in the Keychain ('' removes it). OpenCode only. */
    setKey(id: string, key: string, projectRoot?: string): Promise<ProviderInfo>
  }
  ai: {
    /** Inline ghost-text completion. Never rejects; empty text = no suggestion. */
    complete(req: CompletionRequest): Promise<CompletionResult>
    cancel(requestId: string): Promise<void>
  }
  on: {
    agent(cb: (e: AgentEvent) => void): () => void
    pty(cb: (e: { id: string; data?: string; exit?: number }) => void): () => void
    fs(cb: (e: FsChangeEvent) => void): () => void
    menu(cb: (action: string) => void): () => void
    /** A config file in ~/.self_ide or <project>/.self_ide was edited. */
    config(cb: (e: ConfigEvent) => void): () => void
    /** A connector's status changed in the IDE's connector host. */
    integrations(cb: (e: ConnectorStatus) => void): () => void
  }
}

export const IPC_EVENTS = {
  agent: 'evt:agent',
  pty: 'evt:pty',
  fs: 'evt:fs',
  menu: 'evt:menu',
  config: 'evt:config',
  integrations: 'evt:integrations'
} as const

export interface RolloutRequest {
  root: string
  worktreePath: string
  testsGreen: boolean
  acceptancePassed: boolean
  requireAcceptance: boolean
  targetOverride?: string
}

export interface RolloutResult {
  branch: string
  merged: boolean
  conflict: boolean
  error: string
}
