import { create } from 'zustand'
import type { ConfigEvent, AgentEvent, AgentMode, Attachment, GuiView, SendRequest, AppSettings, Chat, ChatSummary, CustomCommand, KeymapOverrides, RateLimits } from '@shared/types'
import { effectiveKeymap, withOrderHotkeys } from '@shared/keymap'
import { projectMemoryFolder, scopeOf } from '@shared/defaults'
import { api, basename, errMsg, uid } from '@/lib/utils'
import { bus } from '@/lib/bus'

export type LeftTool = 'project' | 'git' | null

export interface TerminalTab {
  id: string
  title: string
}

/** One open project = one space. Each keeps its own layout, files, terminals and chats. */
export interface Space {
  id: string
  root: string
  name: string
  openFiles: string[]
  activeFile: string | null
  history: string[]
  historyIndex: number
  leftTool: LeftTool
  showTerminal: boolean
  showAgent: boolean
  terminals: TerminalTab[]
  activeTerminal: string | null
  activeChatId: string | null
  /** Empty placeholder chat: blocks auto-selecting history until the first real send. */
  draftChat?: boolean
  modeId: string
  /** GUI mode switch: Background (headless browser) or Live (DeskDive on the real screen); undefined = the mode's setting. */
  guiView?: GuiView
  /** Brain button: long-term memory on for messages from this project. */
  memoryOn?: boolean
  /** Fixed pixel sizes; change only by dragging. */
  /** Agent fills the whole workspace (editor, tree and terminal hidden). */
  agentFocus?: boolean
  /** Floating "Plans" mini-window (active plan progress + archive). */
  showPlans?: boolean
  leftWidth?: number
  agentWidth?: number
  terminalHeight?: number
}

export interface MemoryHealth {
  status: 'checking' | 'connected' | 'failed' | 'unconfigured'
  server?: string
  checkedAt: number
  error?: string
}

/** A message typed while the agent was busy (attachments are already saved). */
export interface QueuedPrompt {
  id: string
  text: string
  projectRoot: string
  modeId: string
  commandId?: string
  overrides?: SendRequest['overrides']
  guiView?: GuiView
  attachments: Attachment[]
  vars: SendRequest['vars']
  memory?: SendRequest['memory']
  integrations?: string[]
}

export type Overlay =
  | null
  | { kind: 'searchEverywhere' | 'gotoFile' | 'recentProjects' | 'recentFiles' }
  /** dir: search in this folder (the Directory tab), e.g. the folder focused in the project tree. */
  | { kind: 'findInFiles'; dir?: string }
  | { kind: 'settings'; section?: string }
  | { kind: 'commit' }
  | { kind: 'push' }
  /** A proposed or approved plan shown as a document (works from any screen). */
  | { kind: 'plan'; spaceId: string; itemId: string; text: string; path?: string }

export type View = 'ide' | 'agents'
export interface HubState {
  root: string | null
  chatId: string | null
  file: string | null
  line?: number | null
}

export const HUB_DASHBOARD_KEY = 'self_ide.hub.dashboard'
function loadHubDashboard(): boolean {
  try {
    return localStorage.getItem(HUB_DASHBOARD_KEY) === '1'
  } catch {
    return false
  }
}

interface State {
  ready: boolean
  view: View
  hub: HubState
  /** Agents view shows the dashboard instead of a chat; persisted under HUB_DASHBOARD_KEY. */
  hubDashboard: boolean
  setHubDashboard(v: boolean): void
  spaces: Space[]
  activeSpaceId: string | null
  /** Projects shown side by side as zones (ordered). The active one is focused. Max 4. */
  zones: string[]
  settings: AppSettings | null
  modes: AgentMode[]
  commands: CustomCommand[]
  keymapOverrides: KeymapOverrides
  keymap: Record<string, string[]>
  chats: Record<string, Chat>
  chatLists: Record<string, ChatSummary[]>
  /** Messages waiting for a busy agent, per chat; sent as one message when it is free. */
  queued: Record<string, QueuedPrompt[]>
  /** Chats whose message was just sent and the backend has not answered yet (shows "Preparing…"). */
  sending: Record<string, boolean>
  setSending: (chatId: string, on: boolean) => void
  /** Bumped when a config file changed on disk; views that cache configs refetch on it. */
  configVersion: number
  applyConfigEvent(e: ConfigEvent): void
  /** Live state of the primary memory per project root (brain button). */
  memoryHealth: Record<string, MemoryHealth>
  checkMemory(root: string): Promise<MemoryHealth>
  toggleMemory(spaceId: string): Promise<void>
  /** Unsent composer text per chat, shared by every view of the chat (IDE panel, Agents view). */
  drafts: Record<string, string>
  setDraft(chatId: string, v: string | ((cur: string) => string)): void
  enqueuePrompt(chatId: string, q: QueuedPrompt): void
  removeQueued(chatId: string, id: string): void
  editQueued(chatId: string, id: string, text: string): void
  /** Queued message open in edit mode per chat: the queue is not sent until it is closed. */
  queueEditing: Record<string, string | undefined>
  setQueueEditing(chatId: string, id: string | null): void
  sendQueuedNow(chatId: string, id: string): Promise<void>
  sendAllQueuedNow(chatId: string): Promise<void>
  flushQueue(chatId: string): Promise<void>
  sendQueued(chatId: string, items: QueuedPrompt[]): Promise<void>
  flushing: Record<string, boolean>
  flushAgain: Record<string, boolean>
  rateLimits: RateLimits
  dirty: Record<string, boolean>
  /** Open files: does the editor text (unsaved edits included) differ from the last commit? */
  vsHead: Record<string, boolean>
  setVsHead(path: string, differs: boolean | undefined): void
  overlay: Overlay
  toasts: { id: string; text: string; level: 'info' | 'error' }[]

  init(): Promise<void>
  setView(v: View): void
  setHub(patch: Partial<HubState>): void
  openProject(root: string, newSpace?: boolean): Promise<void>
  closeSpace(id: string): void
  setActiveSpace(id: string): void
  toggleSplit(): void
  toggleZone(id: string): void
  updateSpace(id: string, patch: Partial<Space> | ((s: Space) => Partial<Space>)): void
  openFile(spaceId: string, path: string, opts?: { noHistory?: boolean }): void
  closeFile(spaceId: string, path: string): void
  setDirty(path: string, dirty: boolean): void
  reloadConfig(): Promise<void>
  setOverlay(o: Overlay): void
  toast(text: string, level?: 'info' | 'error'): void
  loadChats(root: string): Promise<void>
  /** Delete a chat and drop it from every list/selection immediately. */
  deleteChat(id: string, root: string): Promise<void>
  renameChat(id: string, root: string, title: string): Promise<void>
  archiveChat(id: string, root: string, archived: boolean): Promise<void>
  loadChat(id: string): Promise<void>
  applyAgentEvent(e: AgentEvent): void
}

const MAX_ZONES = 4
const LAYOUT_KEY = 'self_ide.spaces.v1'

function saveLayout(s: Pick<State, 'spaces' | 'activeSpaceId' | 'zones' | 'view' | 'hub'>) {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify({ spaces: s.spaces, activeSpaceId: s.activeSpaceId, zones: s.zones, view: s.view, hub: s.hub }))
  } catch {
    /* storage unavailable */
  }
}

function newSpace(root: string, modeId: string): Space {
  const termId = uid()
  return {
    id: uid(),
    root,
    name: basename(root),
    openFiles: [],
    activeFile: null,
    history: [],
    historyIndex: -1,
    leftTool: 'project',
    showTerminal: true,
    showAgent: true,
    terminals: [{ id: termId, title: 'Local' }],
    activeTerminal: termId,
    activeChatId: null,
    draftChat: true,
    modeId
  }
}

const DRAFT_PREFIX = 'self_ide.draft.'
function loadDrafts(): Record<string, string> {
  const out: Record<string, string> = {}
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i)
      if (k?.startsWith(DRAFT_PREFIX)) out[k.slice(DRAFT_PREFIX.length)] = localStorage.getItem(k) ?? ''
    }
  } catch {
    /* ignore */
  }
  return out
}
// Drafts are written to disk in batches; anything pending is flushed before the window closes.
const pendingDrafts = new Map<string, string>()
let draftTimer: ReturnType<typeof setTimeout> | null = null
function flushDrafts() {
  if (draftTimer) clearTimeout(draftTimer)
  draftTimer = null
  try {
    for (const [id, t] of pendingDrafts) t ? localStorage.setItem(DRAFT_PREFIX + id, t) : localStorage.removeItem(DRAFT_PREFIX + id)
  } catch {
    /* ignore */
  }
  pendingDrafts.clear()
}
function saveDraftLater(chatId: string, text: string) {
  pendingDrafts.set(chatId, text)
  if (!draftTimer) draftTimer = setTimeout(flushDrafts, 300)
}
if (typeof window !== 'undefined') window.addEventListener('beforeunload', flushDrafts)

export const useApp = create<State>((set, get) => ({
  configVersion: 0,
  async applyConfigEvent(e) {
    if (!e.ok) {
      get().toast(`${e.file}: ${e.error ?? 'invalid'}. The last valid version stays in use.`, 'error')
      return
    }
    await get().reloadConfig()
    set({ configVersion: get().configVersion + 1 })
    get().toast(`Config applied: ${e.file}`)
  },
  ready: false,
  view: 'ide',
  hub: { root: null, chatId: null, file: null, line: null },
  hubDashboard: loadHubDashboard(),
  setHubDashboard(v) {
    set({ hubDashboard: v })
    try {
      localStorage.setItem(HUB_DASHBOARD_KEY, v ? '1' : '0')
    } catch {
      /* ignore */
    }
  },
  spaces: [],
  activeSpaceId: null,
  zones: [],
  settings: null,
  modes: [],
  commands: [],
  keymapOverrides: {},
  keymap: effectiveKeymap({}),
  chats: {},
  chatLists: {},
  rateLimits: {},
  dirty: {},
  overlay: null,
  toasts: [],
  vsHead: {},

  async init() {
    await get().reloadConfig()
    let restored: Partial<State> = {}
    try {
      restored = JSON.parse(localStorage.getItem(LAYOUT_KEY) || '{}')
    } catch {
      /* ignore */
    }
    const spaces: Space[] = []
    for (const s of restored.spaces ?? []) {
      if (await api.fs.exists(s.root)) {
        // Terminals are processes: they cannot be restored, start a fresh one per space.
        const t = uid()
        spaces.push({ ...newSpace(s.root, s.modeId), ...s, terminals: [{ id: t, title: 'Local' }], activeTerminal: t })
        void api.fs.watch(s.root)
      }
    }
    const active = spaces.find((s) => s.id === restored.activeSpaceId)?.id ?? spaces[0]?.id ?? null
    let zones = (restored.zones ?? []).filter((z) => spaces.some((s) => s.id === z)).slice(0, MAX_ZONES)
    if (active && !zones.includes(active)) zones = [active]
    const view: View = restored.view === 'agents' ? 'agents' : 'ide'
    const hub: HubState = { root: restored.hub?.root ?? null, chatId: restored.hub?.chatId ?? null, file: null, line: null }
    set({ spaces, activeSpaceId: active, zones, view, hub, ready: true, rateLimits: await api.agent.rateLimits() })
    spaces.forEach((s) => void get().loadChats(s.root))
  },

  setView(view) {
    set({ view })
    saveLayout(get())
  },

  setHub(patch) {
    set({ hub: { ...get().hub, ...patch } })
    saveLayout(get())
  },

  async openProject(root, inNewSpace = true) {
    const existing = get().spaces.find((s) => s.root === root)
    if (existing) {
      get().setActiveSpace(existing.id)
      // Keep the Agents view on the same project and its chat selection.
      set({ hub: { ...get().hub, root: existing.root, chatId: existing.activeChatId } })
      saveLayout(get())
      return
    }
    const modeId = get().modes.find((m) => m.id === 'code')?.id ?? get().modes[0]?.id ?? 'code'
    const space = newSpace(root, modeId)
    const { spaces, activeSpaceId } = get()
    const next = inNewSpace || !activeSpaceId ? [...spaces, space] : spaces.map((s) => (s.id === activeSpaceId ? space : s))
    // A new project starts on a fresh draft chat: drop the old project's chat from the Agents view.
    set({ spaces: next, hub: { ...get().hub, root, chatId: null } })
    get().setActiveSpace(space.id) // opens in the focused zone
    saveLayout(get())
    void api.fs.watch(root)
    void api.settings.addRecent(root)
    void get().loadChats(root)
  },

  closeSpace(id) {
    const s = get().spaces.find((x) => x.id === id)
    if (!s) return
    s.terminals.forEach((t) => void api.pty.kill(t.id))
    void api.fs.unwatch(s.root)
    const spaces = get().spaces.filter((x) => x.id !== id)
    const activeSpaceId = get().activeSpaceId === id ? (spaces[spaces.length - 1]?.id ?? null) : get().activeSpaceId
    let zones = get().zones.filter((z) => z !== id)
    if (activeSpaceId && !zones.includes(activeSpaceId)) zones = [activeSpaceId]
    // A closed project leaves the Agents view too: drop its selection there, or the hub would reopen it.
    const hub = get().hub.root === s.root ? { ...get().hub, root: null, chatId: null } : get().hub
    set({ spaces, activeSpaceId, zones, hub })
    saveLayout(get())
  },

  setActiveSpace(id) {
    // A project already in a zone just gets focus; otherwise it replaces the focused zone.
    const { zones, activeSpaceId } = get()
    if (zones.includes(id)) set({ activeSpaceId: id })
    else {
      const i = zones.indexOf(activeSpaceId ?? '')
      set({ activeSpaceId: id, zones: i >= 0 ? zones.map((z, j) => (j === i ? id : z)) : [id] })
    }
    saveLayout(get())
  },

  toggleSplit() {
    const { spaces, activeSpaceId, zones } = get()
    if (zones.length > 1) set({ zones: activeSpaceId ? [activeSpaceId] : [] })
    else {
      const other = spaces.find((s) => s.id !== activeSpaceId)
      if (!other) return get().toast('Open another project to show it in a second zone')
      set({ zones: [...zones, other.id] })
    }
    saveLayout(get())
  },

  toggleZone(id) {
    const { zones, activeSpaceId } = get()
    if (zones.includes(id)) {
      if (zones.length === 1) return
      const next = zones.filter((z) => z !== id)
      set({ zones: next, activeSpaceId: activeSpaceId === id ? next[0] : activeSpaceId })
    } else {
      if (zones.length >= MAX_ZONES) return get().toast(`Up to ${MAX_ZONES} zones`)
      set({ zones: [...zones, id], activeSpaceId: id })
    }
    saveLayout(get())
  },

  updateSpace(id, patch) {
    set({ spaces: get().spaces.map((s) => (s.id === id ? { ...s, ...(typeof patch === 'function' ? patch(s) : patch) } : s)) })
    saveLayout(get())
  },

  openFile(spaceId, path, opts) {
    get().updateSpace(spaceId, (s) => {
      const history = opts?.noHistory ? s.history : [...s.history.slice(0, s.historyIndex + 1), path].slice(-100)
      return {
        // Opening a file means showing it: the agent-only layout has no editor.
        agentFocus: false,
        openFiles: s.openFiles.includes(path) ? s.openFiles : [...s.openFiles, path],
        activeFile: path,
        history,
        historyIndex: opts?.noHistory ? s.historyIndex : history.length - 1
      }
    })
  },

  closeFile(spaceId, path) {
    get().updateSpace(spaceId, (s) => {
      const idx = s.openFiles.indexOf(path)
      const openFiles = s.openFiles.filter((f) => f !== path)
      const activeFile = s.activeFile === path ? (openFiles[Math.min(idx, openFiles.length - 1)] ?? null) : s.activeFile
      return { openFiles, activeFile }
    })
    // The editor panel frees the Monaco model once no tab shows the file anymore.
    bus.emit('fileClosed', { spaceId, path })
  },

  setVsHead(path, differs) {
    if (get().vsHead[path] === differs) return
    const next = { ...get().vsHead }
    if (differs === undefined) delete next[path]
    else next[path] = differs
    set({ vsHead: next })
  },

  setDirty(path, dirty) {
    if (!!get().dirty[path] === dirty) return
    set({ dirty: { ...get().dirty, [path]: dirty } })
  },

  async reloadConfig() {
    const root = get().spaces.find((s) => s.id === get().activeSpaceId)?.root
    const [settings, modes, commands, keymapOverrides] = await Promise.all([
      api.settings.get(),
      api.settings.getModes(root),
      api.settings.getCommands(root),
      api.settings.getKeymap()
    ])
    // "UI font" scales the whole interface (13px = 100%), like UI scale in JetBrains IDEs.
    void api.app.setZoom(Math.min(2, Math.max(0.5, (settings.uiFontSize || 13) / 13)))
    // Modes keep '' (= Default) model fields as stored; resolution to global models happens at display/run time, so global changes are not frozen into modes.json.
    set({ settings, modes: withOrderHotkeys(modes), commands, keymapOverrides, keymap: effectiveKeymap(keymapOverrides) })
  },

  setOverlay(overlay) {
    set({ overlay })
  },

  toast(text, level = 'info') {
    const id = uid()
    set({ toasts: [...get().toasts, { id, text, level }] })
    setTimeout(() => set({ toasts: get().toasts.filter((t) => t.id !== id) }), level === 'error' ? 8000 : 4000)
  },

  async deleteChat(id, root) {
    await api.agent.deleteChat(id)
    const st = get()
    const chats = { ...st.chats }
    delete chats[id]
    const lists = { ...st.chatLists, [root]: (st.chatLists[root] ?? []).filter((c) => c.id !== id) }
    set({
      chats,
      chatLists: lists,
      spaces: st.spaces.map((s) => (s.activeChatId === id ? { ...s, activeChatId: lists[root]?.[0]?.id ?? null } : s)),
      hub: st.hub.chatId === id ? { ...st.hub, chatId: lists[root]?.[0]?.id ?? null } : st.hub
    })
    saveLayout(get())
  },

  async archiveChat(id, root, archived) {
    await api.agent.archiveChat(id, archived)
    const st = get()
    const list = (st.chatLists[root] ?? []).map((c) => (c.id === id ? { ...c, archived: archived || undefined } : c))
    const next = list.find((c) => !c.archived)?.id ?? null
    set({
      chatLists: { ...st.chatLists, [root]: list },
      hub: archived && st.hub.chatId === id ? { ...st.hub, chatId: next } : st.hub
    })
  },

  async renameChat(id, root, title) {
    const t = title.trim()
    if (!t) return
    await api.agent.renameChat(id, t)
    const st = get()
    set({
      chats: st.chats[id] ? { ...st.chats, [id]: { ...st.chats[id], title: t } } : st.chats,
      chatLists: { ...st.chatLists, [root]: (st.chatLists[root] ?? []).map((c) => (c.id === id ? { ...c, title: t } : c)) }
    })
  },

  queued: {},
  queueEditing: {},
  flushing: {},
  flushAgain: {},
  sending: {},
  setSending: (chatId, on) => set((s) => ({ sending: { ...s.sending, [chatId]: on } })),
  drafts: loadDrafts(),
  setDraft(chatId, v) {
    const cur = get().drafts[chatId] ?? ''
    const next = typeof v === 'function' ? v(cur) : v
    if (next === cur) return
    set({ drafts: { ...get().drafts, [chatId]: next } })
    saveDraftLater(chatId, next)
  },
  memoryHealth: {},
  async checkMemory(root) {
    let mem = get().settings?.memory
    // Zero setup: no memory yet → use the Obsidian vault Obsidian itself knows about.
    if (!mem?.stores.length) {
      const vault = (await api.memory.vaults().catch(() => []))[0]
      const st = get().settings
      if (vault && st) {
        const store = { id: uid(), name: vault.name, kind: 'vault' as const, path: vault.path, server: '', folder: 'MCP Memory', instructions: '' }
        mem = { stores: [store], primaryId: store.id }
        await api.settings.set({ ...st, memory: mem }).catch(() => {})
        await get().reloadConfig()
        get().toast(`Memory set up: Obsidian vault "${vault.name}", notes go to "MCP Memory"`)
      }
    }
    let store = mem?.stores.find((s) => s.id === mem!.primaryId) ?? mem?.stores[0]
    // Obsidian through the MCP server needs the Local REST API plugin running; the vault folder
    // itself works whenever it exists. Switch such a memory to the vault once.
    if (store && store.kind !== 'vault' && /obsidian/i.test(store.server)) {
      const vault = (await api.memory.vaults().catch(() => []))[0]
      const st = get().settings
      if (vault && st && mem) {
        const moved = { ...store, kind: 'vault' as const, path: vault.path, name: vault.name }
        mem = { ...mem, stores: mem.stores.map((s) => (s.id === moved.id ? moved : s)) }
        await api.settings.set({ ...st, memory: mem }).catch(() => {})
        await get().reloadConfig()
        store = moved
        get().toast(`Memory now uses the Obsidian vault "${vault.name}" directly — no plugin needed`)
      }
    }
    const set1 = (h: MemoryHealth) => (set({ memoryHealth: { ...get().memoryHealth, [root]: h } }), h)
    if (store?.kind === 'vault' && store.path) {
      const project = get().spaces.find((s) => s.root === root)?.name ?? basename(root)
      const r = await api.memory.check(store.path, projectMemoryFolder(store.folder, project, scopeOf(mem?.scopes, root))).catch((e) => ({ ok: false, detail: errMsg(e) }))
      return set1({ status: r.ok ? 'connected' : 'failed', server: store.name, checkedAt: Date.now(), error: r.ok ? undefined : r.detail })
    }
    if (!store?.server) return set1({ status: 'unconfigured', checkedAt: Date.now() })
    set1({ ...(get().memoryHealth[root] ?? {}), status: 'checking', server: store.server, checkedAt: Date.now() })
    try {
      // "Connected" in Claude Code only means the MCP process started; probe also dials what it
      // talks to (for Obsidian: the Local REST API), so a closed Obsidian shows as not working.
      const r = await api.mcp.probe(root, store.server)
      return set1({ status: r.ok ? 'connected' : 'failed', server: store.server, checkedAt: Date.now(), error: r.ok ? undefined : r.detail || 'not connected' })
    } catch (e) {
      return set1({ status: 'failed', server: store.server, checkedAt: Date.now(), error: errMsg(e) })
    }
  },
  async toggleMemory(spaceId) {
    const sp = get().spaces.find((s) => s.id === spaceId)
    if (!sp) return
    if (!get().settings?.memory?.enabled && !sp.memoryOn) {
      get().toast('Long-term memory is off: turn it on in Settings → Memory first', 'error')
      get().setOverlay({ kind: 'settings', section: 'memory' })
      return
    }
    const on = !sp.memoryOn
    get().updateSpace(spaceId, { memoryOn: on })
    if (!on) return
    const h = await get().checkMemory(sp.root)
    if (h.status === 'unconfigured') {
      get().toast('Memory is not set up yet: add a memory (MCP server) in Settings → Memory', 'error')
      get().setOverlay({ kind: 'settings', section: 'memory' })
    } else if (h.status === 'failed') {
      get().toast(`Memory "${h.server}" is not reachable (${h.error}). Check it in Settings → Memory or /mcp`, 'error')
    }
  },
  enqueuePrompt(chatId, q) {
    set({ queued: { ...get().queued, [chatId]: [...(get().queued[chatId] ?? []), q] } })
  },
  setQueueEditing(chatId, id) {
    set({ queueEditing: { ...get().queueEditing, [chatId]: id ?? undefined } })
    // The edit is closed (saved, cancelled or the row removed): send what waited for it.
    if (!id && (get().queued[chatId]?.length ?? 0) > 0 && (get().chats[chatId]?.status ?? 'idle') !== 'running') void get().flushQueue(chatId)
  },
  removeQueued(chatId, id) {
    set({ queued: { ...get().queued, [chatId]: (get().queued[chatId] ?? []).filter((q) => q.id !== id) } })
  },
  editQueued(chatId, id, text) {
    set({ queued: { ...get().queued, [chatId]: (get().queued[chatId] ?? []).map((q) => (q.id === id ? { ...q, text } : q)) } })
  },
  async sendQueuedNow(chatId, id) {
    // A queued message is being edited: do not interrupt the agent and send anything yet.
    if (get().queueEditing[chatId]) return
    const all = get().queued[chatId] ?? []
    const item = all.find((q) => q.id === id)
    if (!item) return
    // Make it the only queued item, stop the running turn; the status event flushes it.
    set({ queued: { ...get().queued, [chatId]: [item] } })
    if (get().chats[chatId]?.status === 'running') {
      try {
        await api.agent.interrupt(chatId)
      } catch (e) {
        get().toast(errMsg(e), 'error')
      }
    } else await get().flushQueue(chatId)
    // Other queued items stay queued after it.
    const rest = all.filter((q) => q.id !== id)
    if (rest.length) set({ queued: { ...get().queued, [chatId]: [...(get().queued[chatId] ?? []), ...rest] } })
  },
  async sendAllQueuedNow(chatId) {
    if (get().queueEditing[chatId] || !(get().queued[chatId] ?? []).length) return
    // Stop the running turn; the status event flushes the whole queue as one new message.
    if (get().chats[chatId]?.status === 'running') {
      try {
        await api.agent.interrupt(chatId)
      } catch (e) {
        get().toast(errMsg(e), 'error')
      }
    } else await get().flushQueue(chatId)
  },
  async flushQueue(chatId) {
    // One flush at a time per chat: a second status event must not send the same queue twice.
    if (get().flushing[chatId]) {
      get().flushAgain[chatId] = true
      return
    }
    // While a queued message is being edited, nothing is sent; the flush starts when the edit closes.
    if (get().queueEditing[chatId]) return
    const items = get().queued[chatId] ?? []
    if (!items.length) return
    set({ flushing: { ...get().flushing, [chatId]: true }, flushAgain: { ...get().flushAgain, [chatId]: false }, queued: { ...get().queued, [chatId]: [] } })
    try {
      await get().sendQueued(chatId, items)
    } finally {
      const again = get().flushAgain[chatId]
      set({ flushing: { ...get().flushing, [chatId]: false }, flushAgain: { ...get().flushAgain, [chatId]: false } })
      if (again) void get().flushQueue(chatId)
    }
  },
  async sendQueued(chatId, items) {
    const first = items[0]
    // One message: texts in the order typed. A command applies only when it was queued alone.
    const req: SendRequest = {
      chatId,
      projectRoot: first.projectRoot,
      text: items.map((q) => q.text.trim()).filter(Boolean).join('\n\n'),
      modeId: items[items.length - 1].modeId,
      commandId: items.length === 1 ? first.commandId : undefined,
      overrides: items[items.length - 1].overrides,
      guiView: items[items.length - 1].guiView,
      attachments: items.flatMap((q) => q.attachments),
      vars: first.vars,
      memory: items[items.length - 1].memory,
      // Each queued message chose its integrations; the merged one connects all of them.
      integrations: items.some((q) => q.integrations) ? Array.from(new Set(items.flatMap((q) => q.integrations ?? []))) : undefined
    }
    if (get().settings?.scrollOnSend !== false) bus.emit('chatSent', { spaceId: '', chatId })
    // The backend says the agent is still working for a moment after its status turned idle
    // (the process is exiting): wait and try again instead of dropping the message.
    const busy = /still working/i
    for (let attempt = 0; ; attempt++) {
      try {
        await api.agent.send(req)
        void get().loadChats(first.projectRoot)
        return
      } catch (e) {
        if (busy.test(errMsg(e)) && attempt < 20) {
          await new Promise((r) => setTimeout(r, 150 + attempt * 100))
          continue
        }
        // Failed: put the messages back. A busy agent is no error: the message just stays queued.
        set({ queued: { ...get().queued, [chatId]: [...items, ...(get().queued[chatId] ?? [])] } })
        if (!busy.test(errMsg(e))) get().toast(errMsg(e), 'error')
        return
      }
    }
  },

  async loadChats(root) {
    const list = await api.agent.listChats(root)
    set({ chatLists: { ...get().chatLists, [root]: list } })
  },

  async loadChat(id) {
    const chat = await api.agent.getChat(id)
    if (chat) set({ chats: { ...get().chats, [id]: chat } })
  },

  applyAgentEvent(e) {
    if (e.type === 'rateLimits') return set({ rateLimits: e.limits })
    const chat = get().chats[e.chatId]
    const patchList = (patch: Partial<ChatSummary>) => {
      const lists = { ...get().chatLists }
      for (const root of Object.keys(lists)) lists[root] = lists[root].map((c) => (c.id === e.chatId ? { ...c, ...patch, updatedAt: Date.now() } : c))
      set({ chatLists: lists })
    }
    if (e.type === 'status') patchList({ status: e.status, phase: e.phase || undefined })
    // The agent is free: send queued messages once its process has really let go (the backend may
    // announce the status again when it exits; flushQueue retries a few times meanwhile).
    // Queued messages go out only when the agent is idle and no queued message is being edited.
    if (e.type === 'status' && e.status !== 'running' && get().queued[e.chatId]?.length && !get().queueEditing[e.chatId]) setTimeout(() => void get().flushQueue(e.chatId), 0)
    if (e.type === 'title') patchList({ title: e.title })
    if (e.type === 'fixes') patchList({ fixAuto: e.fixAuto })
    if (!chat) return
    let next: Chat = chat
    switch (e.type) {
      case 'item':
        // The real user item replaces the optimistic one shown at send.
        next = { ...chat, items: [...(e.item.kind === 'user' ? chat.items.filter((i) => !i.id.startsWith('pending:')) : chat.items), e.item] }
        break
      case 'itemUpdate':
        next = { ...chat, items: chat.items.map((i) => (i.id === e.id ? ({ ...i, ...e.patch } as typeof i) : i)) }
        break
      case 'status':
        next = { ...chat, status: e.status, phase: e.phase || undefined }
        break
      case 'session':
        next = { ...chat, sessionId: e.sessionId }
        break
      case 'context':
        next = { ...chat, context: e.context }
        break
      case 'title':
        next = { ...chat, title: e.title }
        break
      case 'route':
        next = { ...chat, route: e.route, routeTier: e.route.tier }
        break
      case 'pinnedIntegrations':
        next = { ...chat, pinnedIntegrations: e.ids }
        break
      case 'localModels':
        next = { ...chat, localModels: e.localModels }
        break
      case 'toolOutput':
        next = { ...chat, toolOutput: e.toolOutput }
        break
      case 'sessionStats':
        next = { ...chat, sessionToolCalls: e.sessionToolCalls, folded: e.folded }
        break
      case 'images':
        next = { ...chat, images: e.images }
        break
      case 'plan':
        next = { ...chat, plan: e.plan }
        break
      case 'fixes':
        next = { ...chat, fixes: e.fixes, fixAuto: e.fixAuto }
        break
    }
    set({ chats: { ...get().chats, [e.chatId]: next } })
  }
}))

export const activeSpace = () => {
  const s = useApp.getState()
  return s.spaces.find((x) => x.id === s.activeSpaceId) ?? null
}
