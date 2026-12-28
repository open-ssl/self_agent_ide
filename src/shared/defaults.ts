import type { AgentMode, AgentRole, AppSettings, CustomCommand, ModelTier, RoleBinding } from './types'

const READ_TOOLS = ['Read', 'Grep', 'Glob', 'LS']
const WRITE_TOOLS = ['Edit', 'Write', 'NotebookEdit', 'MultiEdit']

export const DEFAULT_BASH_ALLOWLIST = [
  'ls', 'cat', 'head', 'tail', 'less', 'grep', 'rg', 'find', 'wc', 'pwd', 'echo', 'date', 'whoami',
  'du', 'df', 'ps', 'top -l 1', 'stat', 'file', 'jq', 'sort', 'uniq', 'cut', 'awk', 'sed -n',
  'git status', 'git log', 'git diff', 'git show', 'git branch', 'git blame',
  'journalctl', 'kubectl get', 'kubectl describe', 'kubectl logs', 'docker ps', 'docker logs',
  'ssh', 'psql', 'mysql', 'sqlite3', 'curl -s', 'curl --silent'
]

const base = {
  builtin: true,
  pinned: true,
  allowedTools: [] as string[],
  disallowedTools: [] as string[],
  safeGuard: false,
  bashAllowlist: [] as string[],
  // '' = use the default heavy/light model from Settings → General.
  heavyModel: '',
  midModel: '',
  lightModel: '',
  // Skills cost context on every turn: off unless a mode needs them.
  skills: false,
  // Decision engine picks the tier per turn; a manual model override always wins.
  routing: 'auto' as const,
  // Role bindings: all inherit the global ones (a mode without `roles` stays on tiers).
  roles: {}
}

export const DEFAULT_MODES: AgentMode[] = [
  // Each mode is run by the lead agent of the same id (~/.self_ide/agents/<id>.json): the agent
  // fixes the model, reasoning effort and sub-agents. Routing is off: the same mode always runs the same way.
  {
    ...base,
    id: 'fast',
    icon: 'zap',
    description: 'Direct and fast: one agent, minimal effort, no sub-agents',
    label: 'Fast',
    pipeline: { execution: { agent: 'fast' } },
    supervisor: false,
    codeIndex: true,
    smartBash: true,
    primary: 'mid',
    routing: 'off',
    efforts: { mid: 'low' },
    prefix: '',
    suffix: '',
    permissionMode: 'auto',
    hotkey: 'ctrl+3'
  },
  {
    ...base,
    id: 'code',
    icon: 'code',
    description: 'Main development mode: the agent works directly; executors only for independent parts',
    label: 'Code',
    pipeline: {
      pre_check: { enabled: false, agent: 'analyst', on_fail: 'block' },
      execution: { agent: 'code', parallel: true, max_parallel: 3 },
      post_check: { enabled: true, on_fail: 'fix' },
      gui_check: { enabled: true, agent: 'gui-tester', on_fail: 'fix' }
    },
    supervisor: true,
    codeIndex: true,
    smartBash: true,
    primary: 'heavy',
    minTier: 'mid' as const,
    routing: 'off',
    efforts: { heavy: 'medium' as const, mid: 'medium' as const, light: 'low' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'auto',
    hotkey: 'ctrl+4'
  },
  {
    ...base,
    id: 'factory',
    icon: 'code',
    description: 'Foreman: you hand over tasks, it splits them among executors, validates each result independently and brings back only accepted results and exceptions',
    label: 'Factory',
    pipeline: {
      pre_check: { enabled: false, agent: 'analyst', on_fail: 'block' },
      execution: { agent: 'factory', parallel: true, max_parallel: 3 },
      post_check: { enabled: true, on_fail: 'fix' },
      gui_check: { enabled: true, agent: 'gui-tester', on_fail: 'fix' }
    },
    supervisor: true,
    codeIndex: true,
    smartBash: true,
    primary: 'heavy',
    minTier: 'mid' as const,
    routing: 'off',
    efforts: { heavy: 'medium' as const, mid: 'medium' as const, light: 'low' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'auto',
    hotkey: 'ctrl+8'
  },
  {
    ...base,
    id: 'deep',
    icon: 'brain',
    description: 'Deep read-only analysis and research; plain conclusions, no file retelling',
    label: 'Deep',
    pipeline: { execution: { agent: 'deep' } },
    supervisor: true,
    codeIndex: true,
    primary: 'heavy',
    routing: 'off',
    efforts: { heavy: 'high' as const, mid: 'medium' as const, light: 'low' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'default',
    allowedTools: READ_TOOLS,
    disallowedTools: WRITE_TOOLS,
    hotkey: 'ctrl+2'
  },
  {
    ...base,
    id: 'bug',
    icon: 'bug',
    description: 'Fix one bug: locate the cause, minimal fix, one check',
    label: 'Bug',
    pipeline: {
      pre_check: { enabled: false, agent: 'analyst', on_fail: 'block' },
      execution: { agent: 'bug', parallel: true, max_parallel: 3 },
      post_check: { enabled: true, on_fail: 'fix' }
    },
    supervisor: true,
    codeIndex: true,
    smartBash: true,
    primary: 'heavy',
    routing: 'off',
    efforts: { heavy: 'medium' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'auto',
    hotkey: 'ctrl+6'
  },
  {
    ...base,
    id: 'plan',
    icon: 'scroll',
    description: 'Designs a plan before any edit; nothing is changed',
    label: 'Plan',
    pipeline: { execution: { agent: 'plan', parallel: true, max_parallel: 4 } },
    supervisor: true,
    codeIndex: true,
    primary: 'heavy',
    routing: 'off',
    efforts: { heavy: 'high' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'plan',
    hotkey: 'ctrl+1'
  },
  {
    ...base,
    id: 'gui',
    icon: 'hand',
    description: 'Tests a running system like a user: Background (headless browser, default) or Live (your real screen, DeskDive), switched in the composer',
    label: 'GUI',
    pipeline: { execution: { agent: 'gui' } },
    supervisor: false,
    gui: true,
    guiView: 'background' as const,
    primary: 'light',
    routing: 'off',
    efforts: { light: 'low' as const, mid: 'medium' as const },
    prefix: '',
    suffix: '',
    permissionMode: 'auto',
    hotkey: 'ctrl+7'
  },
  {
    ...base,
    id: 'safe',
    icon: 'shield',
    description: 'Read-only: logs, SELECT queries, server state — never deletes or changes anything',
    label: 'Safe',
    pinned: false,
    supervisor: false,
    primary: 'heavy',
    // Hidden mode with the guard hook: no lead agent, fixed model (no per-turn router).
    routing: 'off',
    prefix:
      'SAFE MODE. Deleting, overwriting or modifying anything is forbidden: files, database data, configuration, processes. Only reading is allowed (logs, SELECT queries, inspecting state).',
    suffix: '',
    permissionMode: 'default',
    allowedTools: [...READ_TOOLS, 'Bash'],
    disallowedTools: WRITE_TOOLS,
    safeGuard: true,
    bashAllowlist: DEFAULT_BASH_ALLOWLIST,
    hotkey: 'ctrl+5'
  }
]

const STEP_READ = ['Read', 'Grep', 'Glob', 'LS']

/** Built-in cost cascade: the heavy model plans, the mid model implements and reviews. */
export const DEFAULT_COMMANDS: CustomCommand[] = [
  {
    id: 'plan-act',
    name: 'plan-act',
    label: 'Plan → Act → Review',
    prefix: '',
    suffix: '',
    pinned: false,
    kind: 'checklist',
    inputs: [{ name: 'task', label: 'Task', required: true }],
    steps: [
      {
        id: 'plan',
        title: 'Plan (heavy model)',
        prompt:
          'Task: {{input.task}}\n\nStudy the code and write a concrete implementation plan: files to change, exact changes per file, tests to add or run, risks. Do not modify files.',
        tier: 'heavy',
        tools: STEP_READ,
        allow: STEP_READ,
        integrations: [],
        confirm: 'auto'
      },
      {
        id: 'act',
        title: 'Implement (mid model)',
        prompt: 'Implement this plan exactly; run the relevant tests.\n\n{{steps.plan.result}}',
        tier: 'mid',
        escalateOnFail: true,
        tools: [...STEP_READ, 'Edit', 'Write', 'Bash'],
        allow: [...STEP_READ, 'Edit', 'Write'],
        permissionMode: 'acceptEdits',
        integrations: [],
        confirm: 'auto'
      },
      {
        id: 'review',
        title: 'Review the diff (mid model)',
        prompt: 'Review the uncommitted changes (git diff) against the plan for bugs and missed cases. Report concrete findings briefly; do not modify files.\n\nPlan:\n{{steps.plan.result}}',
        tier: 'mid',
        tools: [...STEP_READ, 'Bash'],
        allow: [...STEP_READ, 'Bash(git diff:*)', 'Bash(git status:*)'],
        integrations: [],
        confirm: 'auto'
      }
    ]
  }
]

export const DEFAULT_SETTINGS: AppSettings = {
  editorFontSize: 15,
  formatOnSave: false,
  confirmDeleteChat: false,
  queuePrompts: true,
  memory: { enabled: false, stores: [], primaryId: null },
  scrollOnSend: true,
  uiFontSize: 13,
  terminal: {
    shell: '', // '' = auto-detect (see ShellService.detectShell)
    args: ['-l'],
    env: {},
    fontSize: 13,
    aliasFile: '' // '' = rc file of the detected shell
  },
  providers: {
    claude: { enabled: true, binaryPath: '', autoUpdate: true },
    appleIntelligence: { enabled: true },
    heavyModel: 'opus',
    midModel: 'sonnet',
    smallModel: 'haiku',
    ollamaUrl: 'http://localhost:11434',
    // '' = Ollama is not configured; it is used only when the user picks a model and turns it on.
    ollamaModel: '',
    preferOllama: false,
    showLimits: { claude: true, opencode: false, codex: true }
  },
  // Global role bindings: '' model = the provider default (supervisor = heavy, scout/utility = light,
  // executor/reviewer = mid); a mode's `roles` overrides them.
  roles: {
    supervisor: { model: '', effort: 'high' },
    scout: { model: '', effort: 'high' },
    executor: { model: '', effort: 'medium' },
    reviewer: { model: '', effort: 'medium' },
    utility: { model: '', effort: 'low', thinking: false }
  },
  // System prompts of the supervisor cascade. Editable in Settings → Agent Prompts; saved to settings.json.
  // Placeholders: {lead} {helper} {implementer} {reviewer} {readRule}.
  prompts: {
    supervisor:
      '{lead}: you only lead — plan, delegate and check the results; the lower tiers do the work, details of each change are worked out by them. Split the task into groups of related steps (shared files or data dependencies). Use as few calls as possible: give each group, with the shared context and all its steps, to {implementer}. Independent groups run in parallel; groups must not touch the same files. Do not write code yourself except hard debugging that no tier can do. Lookups, file search and summarization go to {helper}. Accept results by diff and tests through {reviewer} without re-reading whole files; fix yourself only what they could not. Attached images: give the subagent that needs one its file path instead of reading it yourself; read an image yourself only when several subagents need what it shows, then pass them the relevant details as text.',
    supervisorLite:
      'You are the supervisor: you lead and check the results; the lower tiers do the work. Lookups, file search and code summarization go to {helper}; in-depth analysis of a part of the code (a module, a flow, a diff) goes to {reviewer}. Give each a complete, self-contained task, run independent ones in parallel, check their findings instead of redoing the work, and keep the decisions and the final answer yourself.',
    helper:
      'You are a fast helper. Do the small task you are given, return a concise factual answer. Do not modify files. {readRule}',
    implementer:
      'You are an implementer. You receive a group of related steps: work out the details, apply all of them, run the relevant tests, and report the changed files and the result briefly. If the group needs a design decision that changes the plan, stop and say so. {readRule}',
    reviewer:
      'You are a code reviewer and analyst. Review the given change for correctness bugs and missed cases, or analyze the given part of the code in depth. Report concrete findings briefly; do not modify files. {readRule}'
  },
  recentProjects: [],
  hiddenRecents: [],
  importJetBrainsRecents: true,
  autocomplete: { enabled: true, editor: true, agent: true, forms: true },
  routing: { logDecisions: false },
  handoverAtToolCalls: 120,
  verificationLoopLimit: { lead: 3, subagent: 2 },
  images: { enabled: true, maxSide: 1280, quality: 80, maxBase64Chars: 400_000 }
}

/** Known context windows used only when the CLI does not report one. */
export const FALLBACK_CONTEXT_WINDOW = 200_000

/** Fill '' (= default) heavy/light models of a mode from the global settings. */
export function resolveModeModels<T extends { heavyModel: string; lightModel: string; midModel?: string }>(
  m: T,
  providers: { heavyModel?: string; midModel?: string; smallModel?: string } | undefined
): T {
  return {
    ...m,
    heavyModel: m.heavyModel || providers?.heavyModel || '',
    midModel: m.midModel || providers?.midModel || '',
    lightModel: m.lightModel || providers?.smallModel || ''
  }
}

/** Tier each role falls back to when no role model is set (legacy tier mapping). */
const ROLE_TIERS: Record<AgentRole, ModelTier> = {
  supervisor: 'heavy',
  scout: 'mid',
  executor: 'mid',
  reviewer: 'mid',
  utility: 'light'
}

const AGENT_ROLES: AgentRole[] = ['supervisor', 'scout', 'executor', 'reviewer', 'utility']

/**
 * Role bindings of a mode: the legacy tier models of the mode (already resolved with
 * resolveModeModels) → the global role bindings → the mode's own role bindings.
 * Empty model/effort are inherited, null disables the role. A mode without `roles`
 * is legacy and gets no global bindings applied. Returns a new object; inputs are not mutated.
 */
export function resolveModeRoles(
  mode: AgentMode,
  globals: Partial<Record<AgentRole, RoleBinding>> | undefined
): Partial<Record<AgentRole, RoleBinding | null>> {
  if (!mode.roles) return {}
  const legacy: Record<ModelTier, string> = { heavy: mode.heavyModel, mid: mode.midModel || '', light: mode.lightModel }
  const out: Partial<Record<AgentRole, RoleBinding | null>> = {}
  for (const role of AGENT_ROLES) {
    const override = mode.roles[role]
    if (override === null) {
      out[role] = null
      continue
    }
    const global = globals?.[role]
    const model = override?.model || global?.model || legacy[ROLE_TIERS[role]]
    const effort = override?.effort || global?.effort
    const thinking = override?.thinking ?? global?.thinking
    const binding: RoleBinding = { model }
    if (effort) binding.effort = effort
    if (thinking !== undefined) binding.thinking = thinking
    out[role] = binding
  }
  return out
}

/** What the agent is told when memory is on. {server} and {folder} are filled in. */
export const DEFAULT_MEMORY_INSTRUCTIONS =
  'Long-term memory: the MCP server "{server}" is your persistent memory. Before you start, search it for notes relevant to this task and use what you find. ' +
  'When you finish, write a short summary of the result (what was done, decisions, important files and commands) as a note in the "{write}" folder using the tools of that server; search "{read}" first, it is the memory available to this project. ' +
  'If the memory server is unavailable, say so explicitly.'

/** Vault memory: the agent works with the Markdown files directly (Read/Grep/Glob/Write). */
export const DEFAULT_VAULT_INSTRUCTIONS =
  'Long-term memory: an Obsidian vault (Markdown notes). Before you start, search "{vault}/{read}/" (Grep/Glob, then Read) for notes relevant to this task and use what you find. ' +
  'When you finish, write a short summary of the result (what was done, decisions, important files and commands) as a new Markdown note in "{vault}/{write}/" named "YYYY-MM-DD <short topic>.md". ' +
  'Write only there; do not read or change notes outside "{vault}/{read}/" unless asked. ' +
  'Use only the built-in Read, Grep, Glob and Write tools on these exact file paths; do NOT use any MCP server (including Obsidian MCP) for this memory, even if other instructions say so.'

const safeName = (s: string) => s.replace(/[\\/:*?"<>|]/g, '_')

/**
 * Memory folders of a project: it writes to "<folder>[/<scope>]/<project>" and reads its scope
 * ("<folder>/<scope>", shared by the scope's projects) or only its own folder without a scope.
 */
export function memoryFolders(folder: string, project: string, scope?: string): { read: string; write: string } {
  const base = folder || 'MCP Memory'
  if (!scope) return { read: `${base}/${safeName(project)}`, write: `${base}/${safeName(project)}` }
  return { read: `${base}/${safeName(scope)}`, write: `${base}/${safeName(scope)}/${safeName(project)}` }
}

/** Where a project writes (kept for callers that need one folder). */
export const projectMemoryFolder = (folder: string, project: string, scope?: string) => memoryFolders(folder, project, scope).write

export function memoryText(m: { kind?: string; path?: string; server: string; folder: string; instructions: string }, project: string, scope?: string): string {
  const tpl = m.instructions.trim() || (m.kind === 'vault' ? DEFAULT_VAULT_INSTRUCTIONS : DEFAULT_MEMORY_INSTRUCTIONS)
  const f = memoryFolders(m.folder, project, scope)
  return tpl
    .replaceAll('{server}', m.server)
    .replaceAll('{vault}', m.path ?? '')
    .replaceAll('{read}', f.read)
    .replaceAll('{write}', f.write)
    .replaceAll('{folder}/{project}', f.write)
    .replaceAll('{project}', project)
    .replaceAll('{scope}', scope ?? '')
    .replaceAll('{folder}', f.write)
}

/** The scope a project belongs to, if any. */
export function scopeOf(scopes: { name: string; projects: string[] }[] | undefined, root: string): string | undefined {
  return scopes?.find((s) => s.projects.includes(root))?.name
}
