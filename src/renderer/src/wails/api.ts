// window.api: the Api contract (src/shared/api.ts), routed to the Go Bridge (bridge.go) and Wails events.
import { Call, Events } from '@wailsio/runtime'
import type { Api } from '@shared/api'
import { IPC_EVENTS } from '@shared/api'
import { parseJetBrainsKeymap } from '@shared/keymap'
import { applyAliases, parseAliases } from '@shared/aliasParser'
import { buildGitGrepArgs, buildGrepArgs, compileMatcher, MAX_HITS, normalizeSearchOptions, parseFileMask, parseGrepOutput } from '@shared/search'
import { CompletionCache, buildPrompt as buildCompletionPrompt, cleanCompletion } from '@shared/completionPrompt'
import type { CompletionRequest, CompletionResult, SearchHit, SearchOptions } from '@shared/types'

const invoke = <T = unknown>(channel: string, ...args: unknown[]): Promise<T> =>
  Call.ByName('main.Bridge.Invoke', channel, args) as Promise<T>

function invoker<T extends object>(ns: string, methods: string[]): T {
  const obj: Record<string, unknown> = {}
  for (const m of methods) obj[m] = (...args: unknown[]) => invoke(`${ns}.${m}`, ...args)
  return obj as T
}

function subscribe<E>(channel: string) {
  return (cb: (e: E) => void) => Events.On(channel, (ev: { data: E }) => cb(ev.data))
}

const rel = (root: string, p: string) => (p === root ? '' : p.startsWith(root + '/') ? p.slice(root.length + 1) : p)

async function search(root: string, query: string, opts: Partial<SearchOptions> = {}): Promise<SearchHit[]> {
  if (!query) return []
  const o = normalizeSearchOptions(opts)
  if (o.regex && !compileMatcher(query, o)) return []
  const dir = o.directory && o.directory.startsWith(root) ? o.directory : root
  const globs = parseFileMask(o.fileMask)
  type R = { out: string; noMatch: boolean }
  try {
    const r = await invoke<R>('fs.grep', true, root, buildGitGrepArgs(query, o, globs, rel(root, dir)))
    if (r.noMatch) return []
    return parseGrepOutput(r.out, root, query, o, true, MAX_HITS)
  } catch {
    // Not a git repo → plain grep.
    const r = await invoke<R>('fs.grep', false, dir, buildGrepArgs(query, o, globs)).catch(() => ({ out: '', noMatch: true }))
    return parseGrepOutput(r.out, dir, query, o, false, MAX_HITS)
  }
}

// Inline completions: at most one in flight; the
// backend runs the model, prompt/cache/cleanup stay here.
const completionCache = new CompletionCache(80)
let currentCompletion: string | null = null
async function complete(req: CompletionRequest): Promise<CompletionResult> {
  const none = { requestId: req.requestId, text: '' }
  try {
    const cfg = await invoke<{ enabled: boolean; apple: boolean }>('ai.enabled')
    if (!cfg.enabled || req.before.trim().length < 3) return none
    const key = CompletionCache.key(req.kind, req.before, req.after)
    const hit = completionCache.get(key)
    if (hit !== undefined) return { requestId: req.requestId, text: hit }
    currentCompletion = req.requestId
    let raw: string | null = null
    // Local models only (Apple Intelligence → Ollama); the subscription is never used here.
    raw = await invoke<string | null>('ai.runApple', req.requestId, buildCompletionPrompt(req))
    if (currentCompletion !== req.requestId) return none
    if (currentCompletion !== req.requestId || raw === null) return none
    currentCompletion = null
    const text = cleanCompletion(raw, req.before, req.kind)
    completionCache.set(key, text)
    return { requestId: req.requestId, text }
  } catch {
    return none
  }
}

const settings = invoker<Api['settings']>('settings', [
  'get', 'set', 'getModes', 'routerStatus', 'setModes', 'resetMode', 'getCommands', 'setCommands', 'getAgents', 'setAgent', 'resetAgent', 'getRules', 'setRules', 'getKeymap', 'setKeymap', 'getProject', 'setProject', 'addRecent'
])
settings.importKeymap = async () => {
  const xml = await invoke<string | null>('settings.pickKeymapXml')
  if (!xml) return null
  const merged = { ...(await settings.getKeymap()), ...parseJetBrainsKeymap(xml) }
  await settings.setKeymap(merged)
  return merged
}

const PRETTIER_PARSERS: Record<string, string> = {
  js: 'babel', jsx: 'babel', mjs: 'babel', cjs: 'babel',
  ts: 'typescript', tsx: 'typescript', mts: 'typescript', cts: 'typescript',
  json: 'json', jsonc: 'json', json5: 'json5',
  css: 'css', scss: 'scss', less: 'less',
  html: 'html', htm: 'html', vue: 'vue',
  md: 'markdown', markdown: 'markdown', mdx: 'mdx',
  yaml: 'yaml', yml: 'yaml', graphql: 'graphql', gql: 'graphql'
}

/** Formatting: Prettier (standalone, lazy) here, other tools in Go. */
async function format(path: string, content: string): Promise<{ content: string | null; tool: string | null; error?: string }> {
  const name = path.slice(path.lastIndexOf('/') + 1)
  const ext = name.includes('.') ? name.slice(name.lastIndexOf('.') + 1).toLowerCase() : ''
  const parser = PRETTIER_PARSERS[ext] ?? (/^\.?(prettierrc|babelrc|eslintrc)$/.test(name) ? 'json' : undefined)
  if (!parser) return invoke('fs.formatExternal', path, content)
  try {
    const [prettier, ...plugins] = await Promise.all([
      import('prettier/standalone'),
      import('prettier/plugins/babel'),
      import('prettier/plugins/estree'),
      import('prettier/plugins/typescript'),
      import('prettier/plugins/postcss'),
      import('prettier/plugins/html'),
      import('prettier/plugins/markdown'),
      import('prettier/plugins/yaml'),
      import('prettier/plugins/graphql')
    ])
    const config = await invoke<Record<string, unknown>>('fs.prettierConfig', path).catch(() => ({}))
    const out = await prettier.format(content, { ...config, parser, filepath: path, plugins: plugins as never })
    return { content: out, tool: 'Prettier' }
  } catch (e) {
    return { content: null, tool: 'Prettier', error: String((e as Error).message ?? e).split('\n')[0] }
  }
}

const fs = invoker<Api['fs']>('fs', ['list', 'read', 'write', 'create', 'rename', 'copy', 'dataUrl', 'copyImage', 'copyImageData', 'remove', 'clipboardFiles', 'allFiles', 'watch', 'unwatch', 'exists'])
fs.search = search
fs.format = format

export const api: Api = {
  app: invoker('app', ['pickFolder', 'homeDir', 'openExternal', 'recentProjects', 'removeRecent', 'revealInFinder', 'openPath', 'newProject', 'cloneRepository', 'startDictation', 'dictationStart', 'dictationPartial', 'dictationStop', 'dictationCancel', 'setZoom']),
  settings,
  fs,
  git: invoker('git', ['status', 'ignored', 'diff', 'stage', 'unstage', 'discard', 'commit', 'branches', 'checkout', 'push', 'outgoing', 'pushWith', 'pull', 'log', 'init', 'commitWith', 'messageHistory', 'blame', 'commitDetails', 'fileAt']),
  pty: {
    spawn: (id, cwd, cols, rows) => invoke('pty.spawn', id, cwd, cols, rows),
    // Fire-and-forget for keystrokes.
    write: (id, data) => void invoke('pty.write', id, data).catch(() => {}),
    resize: (id, cols, rows) => void invoke('pty.resize', id, cols, rows).catch(() => {}),
    kill: (id) => invoke('pty.kill', id)
  },
  shell: {
    list: () => invoke('shell.list'),
    aliases: async (file) => {
      const r = await invoke<{ path: string; content: string }>('shell.readRc', file)
      return { path: r.path, aliases: parseAliases(r.content) }
    },
    saveAliases: async (file, aliases) => {
      const r = await invoke<{ path: string; content: string }>('shell.readRc', file)
      await invoke('shell.writeRc', file, applyAliases(r.content, aliases, r.path.endsWith('.fish')))
    }
  },
  agent: invoker('agent', ['listChats', 'rollout', 'rolloutPush', 'getChat', 'newChat', 'deleteChat', 'renameChat', 'archiveChat', 'branch', 'resetContext', 'handover', 'detectTransition', 'handoffTo', 'liveContext', 'trimHistory', 'send', 'interrupt', 'previewArgs', 'rateLimits', 'saveAttachment', 'capabilities', 'pinIntegration', 'checklistDecision', 'setPlan', 'setPlanText', 'clearPlan', 'finishPlan', 'reviewPlan', 'removePlanItem', 'cancelPlan', 'setPlanAuto', 'setPlanSkipReview', 'setOverrides', 'setFixAuto', 'setFixDone', 'deleteFix', 'setPlanItem', 'resolvePlanChange', 'resolvePermission', 'globalAllow', 'setGlobalAllow']),
  config: invoker('config', ['problems']),
  workspaces: invoker('workspaces', ['list', 'save', 'forProject', 'claudeAccounts', 'addClaudeAccount', 'loginCommand', 'setSecret', 'deleteSecret', 'hasSecret', 'installedPlugins', 'mcpSources', 'route']),
  integrations: invoker('integrations', ['statuses', 'check', 'signIn', 'restart']),
  memory: invoker('memory', ['vaults', 'check']),
  mcp: invoker('mcp', ['list', 'add', 'remove', 'probe', 'login', 'setPlugin']),
  usage: invoker('usage', ['get', 'refresh']),
  providers: invoker('providers', ['list', 'refresh', 'checkUpdate', 'update', 'models', 'setKey', 'modelInfo', 'usage']),
  ai: {
    complete,
    cancel: async (id) => {
      if (currentCompletion === id) currentCompletion = null
      await invoke('ai.cancel', id)
    }
  },
  on: {
    agent: subscribe(IPC_EVENTS.agent),
    pty: subscribe(IPC_EVENTS.pty),
    fs: subscribe(IPC_EVENTS.fs),
    menu: subscribe(IPC_EVENTS.menu),
    config: subscribe(IPC_EVENTS.config),
    integrations: subscribe(IPC_EVENTS.integrations)
  }
}

;(window as unknown as { api: Api }).api = api
