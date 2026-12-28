import { projectChatsInSidebar, withoutIds, runningThenOpen, isAwaitingUser } from '@shared/hubChats'
import { askConfirm } from '@/components/PromptHost'
import { askText } from '@/components/PromptHost'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Bot, ChevronDown, ChevronRight, ExternalLink, History, LayoutDashboard, MessageSquarePlus, PanelLeftClose, PanelLeftOpen, Pencil, Plus, Search, X } from 'lucide-react'
import type { ChatSummary, RecentProject } from '@shared/types'
import { api, basename, cn, errMsg } from '@/lib/utils'
import { isUnseen, markSeen, useSeen } from '@/lib/seen'
import { bus } from '@/lib/bus'
import { monaco } from '@/lib/monaco'
import { languageFor } from '@/lib/languages'
import { useApp } from '@/store/app'
import { Badge } from '@/layout/TitleBar'
import { groupByWorkspace, useWorkspaceRepos, useWorkspaces, workspaceOf } from '@/lib/workspaces'
import { AgentPanel } from '@/agent/AgentPanel'
import { PlansWindow } from '@/agent/PlansWindow'
import { Button } from '@/components/ui/button'

import { OPEN_KEY, loadReviewFilter, saveReviewFilter, selectSidebarChats, withOpenChat, type OpenEntry } from './selectSidebarChats'
import { modKey } from '@/lib/platform'

const COLLAPSE_KEY ='self_ide.hub.collapsed.v1'

function relTime(t: number) {
  const s = Math.max(0, (Date.now() - t) / 1000)
  if (s < 60) return 'now'
  if (s < 3600) return `${Math.floor(s / 60)}m`
  if (s < 86400) return `${Math.floor(s / 3600)}h`
  if (s < 86400 * 30) return `${Math.floor(s / 86400)}d`
  return new Date(t).toLocaleDateString()
}

function StatusDot({ status }: { status: ChatSummary['status'] }) {
  return (
    <span
      className={cn(
        'h-2 w-2 shrink-0 rounded-full',
        status === 'running' ? 'animate-pulse bg-success' : status === 'error' ? 'bg-destructive' : 'bg-muted-foreground/40'
      )}
    />
  )
}

interface Project {
  root: string
  name: string
}

const HUB_ROOTS_KEY = 'self_ide.hub.projects'
function loadHubRoots(): string[] {
  try {
    return JSON.parse(localStorage.getItem(HUB_ROOTS_KEY) || '[]')
  } catch {
    return []
  }
}
function saveHubRoots(r: string[]) {
  try {
    localStorage.setItem(HUB_ROOTS_KEY, JSON.stringify(r))
  } catch {
    /* ignore */
  }
}

/**
 * Chats shown in the sidebar per project. `pinned` = opened from history: stays until closed.
 * Unpinned = the project's working chat: replaced when a new chat is started.
 */
const LAST_KEY = 'self_ide.hub.last.v1'
function loadJson<T>(key: string, fallback: T): T {
  try {
    return { ...fallback, ...JSON.parse(localStorage.getItem(key) || '{}') }
  } catch {
    return fallback
  }
}
function saveJson(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v))
  } catch {
    /* storage unavailable */
  }
}

function loadCollapsed(): Record<string, boolean> {
  try {
    return JSON.parse(localStorage.getItem(COLLAPSE_KEY) || '{}')
  } catch {
    return {}
  }
}

/** Full-window mode focused on agent conversations across all projects. */
export function AgentsHub() {
  const spaces = useApp((s) => s.spaces)
  const chatLists = useApp((s) => s.chatLists)
  const activeSpaceId = useApp((s) => s.activeSpaceId)
  const seenMap = useSeen((s) => s)
  const hub = useApp((s) => s.hub)
  const setHub = useApp((s) => s.setHub)
  const [recent, setRecent] = useState<RecentProject[]>([])
  const [q, setQ] = useState('')
  const [historyOpen, setHistoryOpen] = useState(false)
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>(loadCollapsed)
  const [openMap, setOpenMap] = useState<Record<string, OpenEntry[]>>(() => loadJson(OPEN_KEY, {}))
  const [lastUsed, setLastUsed] = useState<Record<string, string>>(() => loadJson(LAST_KEY, {}))
  const dashboard = useApp((s) => s.hubDashboard)
  const setDashboard = useApp((s) => s.setHubDashboard)
  const updateOpen = useCallback((root: string, fn: (cur: OpenEntry[]) => OpenEntry[]) => {
    setOpenMap((m) => {
      const next = { ...m, [root]: fn(m[root] ?? []) }
      saveJson(OPEN_KEY, next)
      return next
    })
  }, [])
  /** Make a chat visible in the sidebar. A fresh (empty) chat replaces the working chat. */
  const ensureOpen = useCallback(
    (root: string, id: string, fresh?: boolean) => {
      setLastUsed((m) => {
        const next = { ...m, [root]: id }
        saveJson(LAST_KEY, next)
        return next
      })
      // A chat stays in the sidebar until the user closes it: new chats do not replace each other.
      void fresh
      updateOpen(root, (cur) => withOpenChat(cur, id))
    },
    [updateOpen]
  )

  useEffect(() => {
    void api.app.recentProjects().then(setRecent, () => setRecent([]))
  }, [])

  // Projects here are exactly the projects open in the IDE: opening or closing one in either
  // place shows up in the other.
  const roots = useMemo(() => spaces.map((s) => s.root), [spaces])
  const addRoot = async (root: string) => {
    if (!useApp.getState().spaces.some((s) => s.root === root)) await useApp.getState().openProject(root, true)
  }
  const removeRoot = async (root: string) => {
    const st = useApp.getState()
    const sp = st.spaces.find((s) => s.root === root)
    if (!sp) return
    if ((st.chatLists[root] ?? []).some((c) => c.status === 'running') && !(await askConfirm('Close Project', 'An agent is running in this project. Close it?', 'Close'))) return
    if (st.hub.root === root) setHub({ root: null, chatId: null })
    st.closeSpace(sp.id)
  }
  // Projects added to the Agents view before it followed the IDE: open them once.
  useEffect(() => {
    const old = loadHubRoots()
    if (!old.length) return
    saveHubRoots([])
    void (async () => {
      for (const r of old) if (!useApp.getState().spaces.some((s) => s.root === r) && (await api.fs.exists(r).catch(() => false))) await useApp.getState().openProject(r, true)
    })()
  }, [])
  const projects = useMemo<Project[]>(() => roots.map((root) => ({ root, name: spaces.find((s) => s.root === root)?.name ?? basename(root) })), [roots, spaces])
  const [picker, setPicker] = useState(false)
  // Sidebar: hideable and resizable; remembered across restarts.
  const [side, setSideState] = useState<{ width: number; hidden: boolean }>(() => {
    try {
      return { width: 300, hidden: false, ...JSON.parse(localStorage.getItem('self_ide.hub.side') || '{}') }
    } catch {
      return { width: 300, hidden: false }
    }
  })
  const setSide = (patch: Partial<{ width: number; hidden: boolean }>) =>
    setSideState((cur) => {
      const next = { ...cur, ...patch }
      try {
        localStorage.setItem('self_ide.hub.side', JSON.stringify(next))
      } catch {
        /* ignore */
      }
      return next
    })
  const sideHidden = side.hidden
  // Every entry into the Agents view (⌘4, the button) starts with the chats panel collapsed; ⌘B opens it.
  useEffect(() => {
    setSide({ hidden: true })
    return useApp.subscribe((st, prev) => {
      if (st.view === 'agents' && prev.view !== 'agents') setSide({ hidden: true })
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  // Hover panel over the collapsed project strip.
  const [peek, setPeek] = useState(false)
  const peekTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const showPeek = () => {
    if (peekTimer.current) clearTimeout(peekTimer.current)
    setPeek(true)
  }
  const hidePeek = () => {
    peekTimer.current = setTimeout(() => setPeek(false), 180)
  }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (modKey(e) && !e.shiftKey && !e.altKey && e.code === 'KeyB' && useApp.getState().view === 'agents') {
        e.preventDefault()
        setSideState((cur) => {
          const next = { ...cur, hidden: !cur.hidden }
          try {
            localStorage.setItem('self_ide.hub.side', JSON.stringify(next))
          } catch {
            /* ignore */
          }
          return next
        })
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [])
  useEffect(() => {
    if (!picker) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setPicker(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [picker])
  const addAndStart = async (root: string) => {
    await addRoot(root)
    setPicker(false)
    const list = await api.agent.listChats(root).catch(() => [])
    if (list.length) void select(root, list[0].id)
    else void newChat(root)
  }

  // Load chat lists for every listed project; refresh periodically and on agent activity.
  const rootsKey = projects.map((p) => p.root).join('\n')
  useEffect(() => {
    const roots = rootsKey ? rootsKey.split('\n') : []
    const refresh = () => roots.forEach((r) => void useApp.getState().loadChats(r).catch(() => {}))
    refresh()
    const t = setInterval(refresh, 10_000)
    let pending: ReturnType<typeof setTimeout> | null = null
    const off = api.on.agent((e) => {
      if (e.type !== 'status' && e.type !== 'title') return
      if (pending) clearTimeout(pending)
      pending = setTimeout(refresh, 500)
    })
    return () => {
      clearInterval(t)
      if (pending) clearTimeout(pending)
      off()
    }
  }, [rootsKey])

  const closeChat = (root: string, id: string) => {
    const rest = (groups.find((g) => g.project.root === root)?.chats ?? []).filter((c) => c.id !== id)
    updateOpen(root, (cur) => {
      const base = cur.length ? cur : rest.map((c) => ({ id: c.id, pinned: false }))
      return base.filter((e) => e.id !== id)
    })
    if (useApp.getState().hub.chatId === id) {
      const next = rest[0]?.id ?? null
      if (next) void select(root, next)
      else setHub({ chatId: null })
    }
  }

  const toggleCollapsed = (root: string) => {
    const next = { ...collapsed, [root]: !collapsed[root] }
    setCollapsed(next)
    try {
      localStorage.setItem(COLLAPSE_KEY, JSON.stringify(next))
    } catch {
      /* storage unavailable */
    }
  }

  const needle = q.trim().toLowerCase()
  const match = useCallback((c: ChatSummary, p: Project) => !needle || c.title.toLowerCase().includes(needle) || p.name.toLowerCase().includes(needle), [needle])
  const groups = useMemo(
    () =>
      projects.map((p) => {
        const all = [...(chatLists[p.root] ?? [])].sort((a, b) => b.updatedAt - a.updatedAt)
        if (needle) return { project: p, all, chats: all.filter((c) => match(c, p)) }
        const chats = selectSidebarChats({ all, entries: openMap[p.root], lastUsedId: lastUsed[p.root], isUnseen: (c) => isUnseen(seenMap, c) })
        return { project: p, all, chats }
      }),
    [projects, chatLists, match, needle, openMap, lastUsed, seenMap]
  )
  const active = useMemo(() => groups.flatMap((g) => g.chats.filter((c) => !isAwaitingUser(c)).map((c) => ({ chat: c, project: g.project }))), [groups])
  // Running chats are shown once, in the Active section: their group rows would repeat them.
  const activeIds = useMemo(() => new Set(active.map((a) => a.chat.id)), [active])
  const workspacesList = useWorkspaces()
  // History: every chat of every project (open, closed, archived), newest first, filtered by the search.
  const history = useMemo(
    () =>
      groups
        .flatMap((g) =>
          g.all
            .filter((c) => !needle || (c.title || 'Untitled').toLowerCase().includes(needle) || g.project.name.toLowerCase().includes(needle))
            .map((chat) => ({ chat, project: g.project, workspace: workspaceOf(workspacesList, g.project.root) }))
        )
        .sort((x, y) => y.chat.updatedAt - x.chat.updatedAt),
    [groups, needle, workspacesList]
  )

  // Sidebar order for ⌃⇥ cycling.
  const order = useMemo(() => {
    const seen = new Set<string>()
    const out: { root: string; id: string }[] = []
    const push = (root: string, id: string) => !seen.has(id) && (seen.add(id), out.push({ root, id }))
    active.forEach((a) => push(a.project.root, a.chat.id))
    groups.forEach((g) => !collapsed[g.project.root] && g.chats.forEach((c) => push(g.project.root, c.id)))
    return out
  }, [active, groups, collapsed])

  const select = useCallback(
    async (root: string, chatId: string | null) => {
      setHub({ root, chatId })
      if (chatId) {
        markSeen(chatId)
        ensureOpen(root, chatId)
        setDashboard(false)
      }
      const st = useApp.getState()
      let space = st.spaces.find((s) => s.root === root)
      if (!space) {
        await st.openProject(root, true)
        space = useApp.getState().spaces.find((s) => s.root === root)
      }
      if (space) {
        // Make it the current project so the title bar (project, branch) and status bar follow.
        if (useApp.getState().activeSpaceId !== space.id) useApp.getState().setActiveSpace(space.id)
        if (chatId) useApp.getState().updateSpace(space.id, { activeChatId: chatId })
      }
    },
    [setHub, ensureOpen] // eslint-disable-line react-hooks/exhaustive-deps
  )

  const newChat = useCallback(
    async (root: string) => {
      try {
        const targetRoot = root
        const c = await api.agent.newChat(targetRoot)
        useApp.setState((s) => ({ chats: { ...s.chats, [c.id]: c } }))
        ensureOpen(targetRoot, c.id, true)
        await useApp.getState().loadChats(targetRoot)
        await select(targetRoot, c.id)
        const sp = useApp.getState().spaces.find((s) => s.root === targetRoot)
        if (sp) setTimeout(() => bus.emit('focusComposer', { spaceId: sp.id }), 50)
      } catch (e) {
        useApp.getState().toast(errMsg(e), 'error')
      }
    },
    [select, ensureOpen]
  )

  // Restore the selection after reload: make sure the project has a space.
  useEffect(() => {
    if (hub.root && !useApp.getState().spaces.some((s) => s.root === hub.root)) void select(hub.root, hub.chatId)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const space = spaces.find((s) => s.root === hub.root)
  // Project the sidebar's "New chat" button starts the chat in: the current one, else the only open one.
  const newChatRoot = (spaces.find((s) => s.id === activeSpaceId) ?? space ?? spaces[0])?.root

  // Keep the hub selection in sync when the chat is switched inside AgentPanel.
  useEffect(() => {
    if (space && space.activeChatId && space.activeChatId !== hub.chatId) {
      setHub({ chatId: space.activeChatId })
      ensureOpen(space.root, space.activeChatId)
    }
  }, [space?.activeChatId]) // eslint-disable-line react-hooks/exhaustive-deps

  // Hub keyboard: ⌃⇥ / ⌃⇧⇥ cycle chats, ⌘N new chat in the current project.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (useApp.getState().overlay) return
      if (e.ctrlKey && !e.metaKey && !e.altKey && e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        if (!order.length) return
        const i = order.findIndex((o) => o.id === useApp.getState().hub.chatId)
        const n = order.length
        const next = order[i < 0 ? 0 : (i + (e.shiftKey ? -1 : 1) + n) % n]
        void select(next.root, next.id)
      } else if (modKey(e) && !e.altKey && !e.shiftKey && e.code === 'KeyN' && useApp.getState().view === 'agents') {
        const root = useApp.getState().hub.root
        if (!root) return
        e.preventDefault()
        e.stopPropagation()
        void newChat(root)
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [order, select, newChat])

  // Files clicked in tool cards open in the right-hand viewer.
  useEffect(
    () =>
      bus.on('reveal', (p) => {
        const st = useApp.getState()
        if (st.view !== 'agents') return
        const sp = st.spaces.find((s) => s.id === p.spaceId)
        const path = p.path as string
        const abs = path.startsWith('/') || !sp ? path : `${sp.root}/${path}`
        st.setHub({ file: abs, line: (p.line as number) ?? 1 })
      }),
    []
  )

  // Side panel: projects grouped by workspace, or one flat list of chats.
  const [grouping, setGroupingState] = useState<'workspaces' | 'chats'>(() => (localStorage.getItem('self_ide.hub.grouping') === 'chats' ? 'chats' : 'workspaces'))
  const setGrouping = (g: 'workspaces' | 'chats') => {
    setGroupingState(g)
    try {
      localStorage.setItem('self_ide.hub.grouping', g)
    } catch {
      /* ignore */
    }
  }
  const wsGroups = useMemo(() => groupByWorkspace(workspacesList, groups, (g) => g.project.root), [workspacesList, groups])
  const flatChats = useMemo(
    () =>
      groups
        .flatMap((g) => g.chats.map((chat) => ({ chat, project: g.project, workspace: workspaceOf(workspacesList, g.project.root) })))
        // Chats of one project stay together (in project order), newest first inside a project.
        .sort((x, y) => groups.findIndex((g) => g.project.root === x.project.root) - groups.findIndex((g) => g.project.root === y.project.root) || y.chat.updatedAt - x.chat.updatedAt),
    [groups, workspacesList]
  )

  // One project with its chats in the side panel.
  const projectBlock = ({ project, all, chats }: (typeof groups)[number]) => {
            if (needle && !chats.length) return null
            // Projects are never collapsed: their chats always show under the project header.
            const isCollapsed = false
            const runningN = all.filter((c) => c.status === 'running').length
            return (
              <div key={project.root} className="mb-1">
                <div className="group flex items-center gap-1.5 px-2 py-1 hover:bg-accent/50">
                  <Badge name={project.name} size={18} />
                  <span className="min-w-0 flex-1 truncate font-medium" title={project.root}>
                    {project.name}
                  </span>
                  <span className="shrink-0 text-[11px] text-muted-foreground">
                    {runningN > 0 && <span className="text-success">● {runningN}</span>}
                  </span>
                  <button
                    title="New chat"
                    aria-label="New chat"
                    className="rounded-md border border-border bg-background/60 p-1 text-foreground hover:bg-primary hover:text-primary-foreground"
                    onClick={(e) => (e.stopPropagation(), void newChat(project.root))}
                  >
                    <Plus className="h-4 w-4" strokeWidth={2.5} />
                  </button>
                  <button
                    title="Close project"
                    className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-background hover:text-foreground group-hover:opacity-100"
                    onClick={(e) => (e.stopPropagation(), void removeRoot(project.root))}
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </div>
                {!isCollapsed && (
                  <>
                    {projectChatsInSidebar(chats, activeIds, grouping).map((c) => (
                      <ChatRow key={c.id} chat={c} selected={hub.chatId === c.id} onClick={() => void select(project.root, c.id)} onClose={needle ? undefined : () => closeChat(project.root, c.id)} />
                    ))}
                  </>
                )}
              </div>
            )
            }

  return (
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {sideHidden && (
        <div className="flex w-11 shrink-0 flex-col items-center gap-1 border-r border-border bg-panel py-2">
          <button title="Show chats panel (⌘B)" className="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setSide({ hidden: false })}>
            <PanelLeftOpen className="h-4 w-4" />
          </button>
          <div className="my-1 h-px w-6 bg-border" />
          <div className="relative flex flex-col items-center gap-1" onMouseEnter={showPeek} onMouseLeave={hidePeek}>
            {projects.map((p) => {
              const runningN = (chatLists[p.root] ?? []).filter((c) => c.status === 'running').length
              return (
                <button key={p.root} className={cn('relative rounded', hub.root === p.root && 'ring-2 ring-primary ring-offset-1 ring-offset-panel')} onClick={() => setSide({ hidden: false })}>
                  <Badge name={p.name} size={26} />
                  {runningN > 0 && <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full border border-panel bg-success" />}
                </button>
              )
            })}
            {/* Hover: every open project with its chats, like the IDE's project strip. */}
            {peek && (
              <div className="absolute left-9 top-0 z-[80] max-h-[80vh] w-[340px] overflow-auto rounded-lg border border-border bg-panel p-1 text-[13px] shadow-2xl" onMouseEnter={showPeek} onMouseLeave={hidePeek}>
                <div className="px-2 pb-1 pt-1.5 text-[11px] font-semibold text-muted-foreground">Projects and chats</div>
                {projects.map((p) => {
                  // Same active (open) chats as the side panel.
                  const chats = groups.find((g) => g.project.root === p.root)?.chats ?? []
                  return (
                    <div key={p.root} className="mb-1">
                      <div className="flex items-center gap-2 rounded px-2 py-1 font-medium">
                        <Badge name={p.name} size={18} />
                        <span className="min-w-0 flex-1 truncate" title={p.root}>{p.name}</span>
                        <button title="New chat" className="rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => (setPeek(false), void newChat(p.root))}>
                          <Plus className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      {chats.slice(0, 8).map((c) => (
                        <div
                          key={c.id}
                          className={cn('group flex cursor-default items-center gap-2 rounded py-1 pl-8 pr-2 hover:bg-accent', hub.chatId === c.id && 'bg-primary/15')}
                          onClick={() => (setPeek(false), void select(p.root, c.id))}
                        >
                          <StatusDot status={c.status} />
                          <span className="min-w-0 flex-1 truncate">{c.title || 'Untitled'}</span>
                          <span className="shrink-0 text-[11px] text-muted-foreground group-hover:hidden">{relTime(c.updatedAt)}</span>
                          <button
                            title="Close (stays in chat history)"
                            className="hidden shrink-0 rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground group-hover:block"
                            onClick={(e) => (e.stopPropagation(), closeChat(p.root, c.id))}
                          >
                            <X className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      ))}
                      {!chats.length && <div className="py-1 pl-8 text-[12px] text-muted-foreground">No chats yet</div>}
                      {chats.length > 8 && <div className="py-0.5 pl-8 text-[11px] text-muted-foreground">+{chats.length - 8} more — open the panel (⌘B)</div>}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      )}
      <aside className={cn('relative flex shrink-0 flex-col border-r border-border bg-panel', sideHidden && 'hidden')} style={{ width: side.width }}>
        <div className="space-y-2 p-2">
          <div className="flex gap-1.5">
            <button
              className="flex h-8 min-w-0 flex-1 items-center justify-center gap-1.5 rounded-md border border-dashed border-border text-[13px] text-muted-foreground hover:border-primary hover:text-foreground"
              onClick={() => setPicker((v) => !v)}
            >
              <Plus className="h-3.5 w-3.5" /> Add project
            </button>
            <button
              title="New chat (⌘N)"
              aria-label="New chat"
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-40"
              disabled={!newChatRoot}
              onClick={() => {
                setHistoryOpen(false)
                void newChat(newChatRoot!)
              }}
            >
              <MessageSquarePlus className="h-4 w-4" />
            </button>
            <button
              title="History"
              aria-label="Chat history"
              className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-md hover:bg-accent hover:text-foreground', historyOpen ? 'bg-accent text-foreground' : 'text-muted-foreground')}
              onClick={() => setHistoryOpen((v) => !v)}
            >
              <History className="h-4 w-4" />
            </button>
            <button
              title="Dashboard"
              className={cn('flex h-8 w-8 shrink-0 items-center justify-center rounded-md hover:bg-accent hover:text-foreground', dashboard ? 'bg-primary text-primary-foreground hover:bg-primary' : 'text-muted-foreground')}
              onClick={() => setDashboard(!dashboard)}
            >
              <LayoutDashboard className="h-4 w-4" />
            </button>
            <button title="Hide chats panel (⌘B)" className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setSide({ hidden: true })}>
              <PanelLeftClose className="h-4 w-4" />
            </button>
          </div>
          {picker && (
            <>
              {/* Click anywhere outside the list (or Esc) closes it. */}
              <div className="fixed inset-0 z-20" onMouseDown={() => setPicker(false)} />
              <ProjectPicker recent={recent} spaces={spaces} added={roots} onPick={(r) => void addAndStart(r)} onClose={() => setPicker(false)} className="absolute left-2 right-2 top-12 z-30" />
            </>
          )}
          <div className="flex h-8 items-center gap-2 rounded-md border border-border bg-background px-2">
            <Search className="h-3.5 w-3.5 text-muted-foreground" />
            <input
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder={historyOpen ? 'Search chat history' : 'Search chats and projects'}
              className="min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-muted-foreground"
            />
            {q && (
              <button className="text-muted-foreground hover:text-foreground" onClick={() => setQ('')}>
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
          <div className="flex rounded-md border border-border p-0.5 text-[12px]">
            {(['workspaces', 'chats'] as const).map((g) => (
              <button
                key={g}
                className={cn('flex-1 rounded px-2 py-0.5', grouping === g ? 'bg-accent text-foreground' : 'text-muted-foreground hover:text-foreground')}
                onClick={() => setGrouping(g)}
              >
                {g === 'workspaces' ? 'By workspace' : 'Chats only'}
              </button>
            ))}
          </div>
        </div>
        <div className="min-h-0 flex-1 overflow-auto pb-2 text-[13px]">
          {historyOpen ? (
            // History: every chat of every project (closed and archived included), newest first.
            <div className="mb-2">
              <div className="px-3 py-1 text-[11px] text-muted-foreground">History · {history.length}</div>
              {history.map(({ chat, project, workspace }) => (
                <ChatRow
                  key={chat.id}
                  chat={chat}
                  selected={hub.chatId === chat.id}
                  onClick={() => {
                    setHistoryOpen(false)
                    void select(project.root, chat.id)
                  }}
                  badge={project.name}
                  where={workspace ? `${workspace.name} · ${project.name}` : project.name}
                />
              ))}
              {!history.length && <div className="px-3 py-2 text-[12px] text-muted-foreground">No chats found</div>}
            </div>
          ) : null}
          {!historyOpen && grouping === 'chats' && active.length > 0 && (
            <div className="mb-2">
              <div className="flex items-center gap-1.5 px-3 py-1 text-[11px] text-muted-foreground">
                <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-success" />
                Active · {active.length}
              </div>
              {active.map(({ chat, project }) => (
                <ChatRow key={chat.id} chat={chat} selected={hub.chatId === chat.id} onClick={() => void select(project.root, chat.id)} badge={project.name} where={project.name} />
              ))}
            </div>
          )}
          {historyOpen ? null : grouping === 'chats' ? (
            // Chats only: every open chat, newest first, labelled with its project (and workspace).
            <>
            {flatChats.some(({ chat }) => !activeIds.has(chat.id)) && (
              <div className="px-3 py-1 text-[11px] text-muted-foreground">Awaiting</div>
            )}
            {flatChats.filter(({ chat }) => !activeIds.has(chat.id)).map(({ chat, project, workspace }) => (
              <ChatRow
                key={chat.id}
                chat={chat}
                selected={hub.chatId === chat.id}
                onClick={() => void select(project.root, chat.id)}
                badge={project.name}
                where={workspace ? `${workspace.name} · ${project.name}` : project.name}
                onClose={needle ? undefined : () => closeChat(project.root, chat.id)}
              />
            ))}
            </>
          ) : (
            wsGroups.map(({ workspace, items }) =>
              !workspace ? (
                <div key="_rest">{items.map((g) => <div key={g.project.root}>{projectBlock(g)}</div>)}</div>
              ) : (
                <div key={workspace.id} className="mb-1">
                  <div className="flex cursor-default items-center gap-1.5 px-2 py-1 text-[11px] text-muted-foreground hover:bg-accent/50" onClick={() => toggleCollapsed('ws:' + workspace.id)}>
                    {collapsed['ws:' + workspace.id] ? <ChevronRight className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
                    <span className="h-2 w-2 rounded-full" style={{ background: workspace.color || 'hsl(var(--muted-foreground))' }} />
                    <span className="min-w-0 flex-1 truncate">{workspace.name}</span>
                    <span className="font-normal normal-case">{items.length} {items.length === 1 ? 'project' : 'projects'}</span>
                  </div>
                  {!collapsed['ws:' + workspace.id] && <div className="ml-2 border-l border-border/60">{items.map((g) => <div key={g.project.root}>{projectBlock(g)}</div>)}</div>}
                </div>
              )
            )
          )}
          {!projects.length && <div className="px-3 py-4 text-[12px] text-muted-foreground">Add a project, then start a chat in it.</div>}
        </div>
        {/* Drag the right edge to resize. */}
        <div
          className="absolute -right-1 top-0 z-10 h-full w-2 cursor-col-resize hover:bg-primary/40"
          onPointerDown={(e) => {
            e.preventDefault()
            const x0 = e.clientX
            const w0 = side.width
            document.body.style.cursor = 'col-resize'
            const move = (ev: PointerEvent) => setSide({ width: Math.round(Math.min(560, Math.max(200, w0 + ev.clientX - x0))) })
            const up = () => {
              document.body.style.cursor = ''
              window.removeEventListener('pointermove', move)
              window.removeEventListener('pointerup', up)
            }
            window.addEventListener('pointermove', move)
            window.addEventListener('pointerup', up)
          }}
        />
      </aside>

      <main className="relative flex min-w-0 flex-1 flex-col">
        {/* Plans window of the shown chat's project, below the agent header. */}
        {space && hub.chatId && !dashboard && space.showPlans && <PlansWindow space={space} className="top-10" />}
        {dashboard && projects.length ? (
          <Dashboard groups={groups} grouping={grouping} onSelect={(r, id) => void select(r, id)} onNew={(r) => void newChat(r)} defaultRoot={newChatRoot} onClose={() => setDashboard(false)} />
        ) : space && hub.chatId ? (
          <>
            <AgentPanel key={space.id} space={space} embedded onCloseChat={() => closeChat(space.root, hub.chatId!)} />
          </>
        ) : (
          projects.length ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center text-[13px] text-muted-foreground">
              <div>Pick a chat on the left or start a new one</div>
              {newChatRoot && (
                <button className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 hover:bg-accent hover:text-foreground" onClick={() => void newChat(newChatRoot)}>
                  <MessageSquarePlus className="h-3.5 w-3.5" /> New chat
                </button>
              )}
              <button className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 hover:bg-accent hover:text-foreground" onClick={() => setDashboard(true)}>
                <LayoutDashboard className="h-3.5 w-3.5" /> Open dashboard
              </button>
              <button className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 hover:bg-accent hover:text-foreground" onClick={() => { setHistoryOpen(true); setSide({ hidden: false }) }}>
                <History className="h-3.5 w-3.5" /> Open history
              </button>
            </div>
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6">
              <div className="text-[15px] font-medium">Pick a project to work with agents</div>
              <div className="text-[12px] text-muted-foreground">Add a project and start a chat.</div>
              <ProjectPicker recent={recent} spaces={spaces} added={roots} onPick={(r) => void addAndStart(r)} className="w-[440px]" />
            </div>
          )
        )}
      </main>

      {hub.file && <FileViewer file={hub.file} line={hub.line ?? 1} onClose={() => setHub({ file: null, line: null })} />}
    </div>
  )
}

/** Searchable list of open + recent projects, plus "Browse…" for any folder. */
function ProjectPicker({
  recent,
  spaces,
  added,
  onPick,
  onClose,
  className
}: {
  recent: RecentProject[]
  spaces: { root: string; name: string }[]
  added: string[]
  onPick(root: string): void
  onClose?(): void
  className?: string
}) {
  const [q, setQ] = useState('')
  // Repositories inside workspace folders come first: a folder of repos is one click per repo.
  const repos = useWorkspaceRepos(added)
  const items = useMemo(() => {
    const seen = new Set(added)
    const out: { root: string; name: string; workspace?: string }[] = []
    for (const r of repos) if (!seen.has(r.root)) (seen.add(r.root), out.push({ root: r.root, name: r.name, workspace: r.workspace.name }))
    for (const s of spaces) if (!seen.has(s.root)) (seen.add(s.root), out.push({ root: s.root, name: s.name }))
    for (const r of recent) if (r.exists && !seen.has(r.path)) (seen.add(r.path), out.push({ root: r.path, name: r.name || basename(r.path) }))
    const n = q.toLowerCase()
    return out.filter((p) => !n || p.name.toLowerCase().includes(n) || p.root.toLowerCase().includes(n))
  }, [recent, spaces, added, q, repos])
  return (
    <div className={cn('overflow-hidden rounded-lg border border-border bg-panel shadow-xl', className)} onKeyDown={(e) => e.key === 'Escape' && onClose?.()}>
      <div className="flex items-center gap-2 border-b border-border px-2.5">
        <Search className="h-3.5 w-3.5 text-muted-foreground" />
        <input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Find a project" className="h-9 min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-muted-foreground" />
      </div>
      <div className="max-h-72 overflow-auto py-1">
        {items.map((p) => (
          <div key={p.root} className="flex cursor-default items-center gap-2 px-2.5 py-1.5 hover:bg-accent" onClick={() => onPick(p.root)} title={p.root}>
            <Badge name={p.name} size={18} />
            <span className="min-w-0 flex-1 truncate text-[13px]">{p.name}</span>
            <span className="max-w-[45%] truncate text-[11px] text-muted-foreground">{p.workspace ? `${p.workspace} · ` : ''}{p.root.replace(/^\/Users\/[^/]+/, '~')}</span>
          </div>
        ))}
        {!items.length && <div className="px-3 py-2 text-[12px] text-muted-foreground">No other projects</div>}
      </div>
      <button
        className="flex w-full items-center gap-1.5 border-t border-border px-2.5 py-2 text-[13px] text-muted-foreground hover:bg-accent hover:text-foreground"
        onClick={async () => {
          const dir = await api.app.pickFolder()
          if (dir) onPick(dir)
        }}
      >
        <Plus className="h-3.5 w-3.5" /> Browse…
      </button>
    </div>
  )
}

function ChatRow({ chat, selected, onClick, badge, where, onClose }: { chat: ChatSummary; selected: boolean; onClick: () => void; badge?: string; where?: string; onClose?: () => void }) {
  const rename = async (e: React.MouseEvent) => {
    e.stopPropagation()
    const t = await askText('Rename chat', chat.title)
    if (t) await useApp.getState().renameChat(chat.id, chat.projectRoot, t)
  }
  return (
    <div
      className={cn('group flex cursor-default items-center gap-2 py-1 pl-7 pr-2', selected ? 'bg-primary/20 text-foreground' : 'hover:bg-accent')}
      onClick={onClick}
      title={chat.title}
    >
      <StatusDot status={chat.status} />
      {badge && <Badge name={badge} size={16} />}
      <span className="min-w-0 flex-1">
        <span className="block truncate">{chat.title || 'Untitled'}</span>
        {where && <span className="block truncate text-[11px] text-muted-foreground">{where}</span>}
      </span>
      <span className="shrink-0 text-[11px] text-muted-foreground group-hover:hidden">{relTime(chat.updatedAt)}</span>
      <span className="hidden shrink-0 items-center gap-0.5 group-hover:flex">
        <button title="Rename" className="rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground" onClick={rename}>
          <Pencil className="h-3.5 w-3.5" />
        </button>
        {onClose && (
          <button title="Close (stays in chat history)" className="rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground" onClick={(e) => (e.stopPropagation(), onClose())}>
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </span>
    </div>
  )
}

function fmtDuration(ms: number) {
  const s = Math.max(0, Math.floor(ms / 1000))
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}

/** Live progress of every open/running chat, grouped by project. */
function Dashboard({
  groups,
  grouping,
  onSelect,
  onNew,
  defaultRoot,
  onClose
}: {
  groups: { project: Project; all: ChatSummary[]; chats: ChatSummary[] }[]
  grouping: 'workspaces' | 'chats'
  onSelect: (root: string, id: string) => void
  onNew: (root: string) => void
  defaultRoot?: string
  onClose: () => void
}) {
  const workspacesList = useWorkspaces()
  const wsGroups = useMemo(() => groupByWorkspace(workspacesList, groups, (g) => g.project.root), [workspacesList, groups])
  // Chats whose agent finished after you last opened them: results waiting to be read. They are
  // shown only in their own section, not a second time among the project cards.
  const seen = useSeen()
  const unseen = useMemo(
    () =>
      groups
        .flatMap((g) => g.all.filter((c) => !c.archived && isUnseen(seen, c)).map((chat) => ({ chat, project: g.project })))
        .sort((x, y) => y.chat.updatedAt - x.chat.updatedAt),
    [groups, seen]
  )
  const unseenIds = useMemo(() => new Set(unseen.map((u) => u.chat.id)), [unseen])
  const flat = useMemo(
    () =>
      groups
        .flatMap((g) => withoutIds(runningThenOpen(g.all, g.chats), unseenIds).map((chat) => ({ chat, project: g.project, workspace: workspaceOf(workspacesList, g.project.root) })))
        .sort((x, y) => Number(y.chat.status === 'running') - Number(x.chat.status === 'running') || y.chat.updatedAt - x.chat.updatedAt),
    [groups, workspacesList, unseenIds]
  )
  // Load state of the chat lists, and the persisted "ready for review" filter.
  const [load, setLoad] = useState<{ state: 'loading' | 'ready' | 'error'; error?: string }>({ state: 'loading' })
  const [reviewOnly, setReviewOnlyState] = useState(() => loadReviewFilter())
  const setReviewOnly = (v: boolean) => {
    setReviewOnlyState(v)
    saveReviewFilter(v)
  }
  const rootsKey = groups.map((g) => g.project.root).join('\n')
  const [reloadN, setReloadN] = useState(0)
  useEffect(() => {
    let cancelled = false
    setLoad({ state: 'loading' })
    const roots = rootsKey ? rootsKey.split('\n') : []
    Promise.all(roots.map((r) => useApp.getState().loadChats(r))).then(
      () => !cancelled && setLoad({ state: 'ready' }),
      (e) => !cancelled && setLoad({ state: 'error', error: errMsg(e) })
    )
    return () => {
      cancelled = true
    }
  }, [rootsKey, reloadN])
  const totalChats = groups.reduce((n, g) => n + g.all.filter((c) => !c.archived).length, 0)
  // Refresh summaries as agents work (throttled) and tick elapsed timers.
  const [, tick] = useState(0)
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 1000)
    let pending: ReturnType<typeof setTimeout> | null = null
    const off = api.on.agent((e) => {
      if (e.type !== 'item' && e.type !== 'itemUpdate') return
      if (pending) return
      pending = setTimeout(() => {
        pending = null
        groups.forEach((g) => void useApp.getState().loadChats(g.project.root).catch(() => {}))
      }, 1000)
    })
    return () => {
      clearInterval(t)
      if (pending) clearTimeout(pending)
      off()
    }
  }, [groups])

  return (
    <div className="min-h-0 flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center gap-2 text-lg font-semibold">
        <LayoutDashboard className="h-5 w-5" /> Dashboard
        <span className="ml-2 text-[12px] font-normal text-muted-foreground">open and running chats in every project</span>
        {defaultRoot && (
          <Button variant="outline" size="sm" className="ml-auto" title="New chat" onClick={() => onNew(defaultRoot)}>
            <MessageSquarePlus className="h-4 w-4" /> New chat
          </Button>
        )}
        <Button variant="ghost" size="icon" className={defaultRoot ? '' : 'ml-auto'} title="Close dashboard" onClick={onClose}>
          <X />
        </Button>
      </div>
      <div className="mb-4 flex items-center gap-2 text-[12px]">
        <Button variant={reviewOnly ? 'default' : 'outline'} size="sm" aria-pressed={reviewOnly} onClick={() => setReviewOnly(!reviewOnly)}>
          Ready for review{unseen.length > 0 ? ` · ${unseen.length}` : ''}
        </Button>
      </div>
      {load.state === 'loading' && !totalChats ? (
        <div className="text-[13px] text-muted-foreground">Loading chats…</div>
      ) : load.state === 'error' ? (
        <div className="flex items-center gap-3 rounded-md border border-destructive/40 p-3 text-[13px] text-destructive">
          <span className="min-w-0 flex-1">Could not load chats: {load.error}</span>
          <Button variant="outline" size="sm" onClick={() => setReloadN((n) => n + 1)}>
            Retry
          </Button>
        </div>
      ) : !totalChats ? (
        <div className="text-[13px] text-muted-foreground">No chats yet. Start one with + in a project.
          {defaultRoot && (
            <Button variant="outline" size="sm" className="ml-3" onClick={() => onNew(defaultRoot)}>
              <MessageSquarePlus className="h-4 w-4" /> New chat
            </Button>
          )}
        </div>
      ) : null}
      {reviewOnly && load.state === 'ready' && totalChats > 0 && !unseen.length && <div className="text-[13px] text-muted-foreground">Nothing is ready for review.</div>}
      {unseen.length > 0 && (
        <section className="mb-5">
          <div className="mb-2 flex items-center gap-2 text-[12px] text-primary">
            <span className="h-2 w-2 rounded-full bg-primary" />
            Finished — not viewed
            <span className="font-normal normal-case text-muted-foreground">· {unseen.length}</span>
            <button className="ml-auto text-[11px] font-normal normal-case text-muted-foreground hover:text-foreground" onClick={() => unseen.forEach((u) => markSeen(u.chat.id))}>
              Mark all as viewed
            </button>
          </div>
          <div className="grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-3">
            {unseen.map(({ chat, project }) => (
              <div key={chat.id}>
                <div className="mb-1 flex items-center gap-1.5 text-[11px] text-muted-foreground">
                  <Badge name={project.name} size={14} />
                  <span className="truncate">{project.name}</span>
                </div>
                <ProgressRow chat={chat} unseen onClick={() => onSelect(project.root, chat.id)} />
              </div>
            ))}
          </div>
        </section>
      )}
      {reviewOnly || !totalChats ? null : grouping === 'chats' ? (
        // Chats only: every open chat as a card, labelled with its project (and workspace).
        <div className="grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-3">
          {flat.map(({ chat, project, workspace }) => (
            <div key={chat.id}>
              <div className="mb-1 flex items-center gap-1.5 text-[11px] text-muted-foreground">
                <Badge name={project.name} size={14} />
                <span className="truncate">{workspace ? `${workspace.name} · ${project.name}` : project.name}</span>
              </div>
              <ProgressRow chat={chat} onClick={() => onSelect(project.root, chat.id)} />
            </div>
          ))}
          {!flat.length && <div className="text-[13px] text-muted-foreground">No open chats</div>}
        </div>
      ) : (
        <div className="space-y-5">
          {wsGroups.map(({ workspace, items }) => (
            <section key={workspace?.id ?? '_rest'}>
              {workspace && (
                <div className="mb-2 flex items-center gap-2 text-[12px] text-muted-foreground">
                  <span className="h-2 w-2 rounded-full" style={{ background: workspace.color || 'hsl(var(--muted-foreground))' }} />
                  {workspace.name}
                  <span className="font-normal normal-case">· {items.length} {items.length === 1 ? 'project' : 'projects'}</span>
                </div>
              )}
              <div className="grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-3">
                {items.map(({ project, all, chats }) => {
          const running = all.filter((c) => c.status === 'running' && !c.archived)
              const shown = withoutIds(runningThenOpen(all, chats), unseenIds)
              return (
                <div key={project.root} className="flex flex-col rounded-lg border border-border bg-panel p-3">
                  <div className="mb-2 flex items-center gap-2">
                    <Badge name={project.name} />
                    <span className="min-w-0 flex-1 truncate font-medium" title={project.root}>
                      {project.name}
                    </span>
                    {running.length > 0 && <span className="text-[11px] text-success">● {running.length} running</span>}
                    <Button variant="outline" size="icon" title="New chat" aria-label="New chat" onClick={() => onNew(project.root)}>
                      <Plus strokeWidth={2.5} />
                    </Button>
                  </div>
                  <div className="flex-1 space-y-1.5 text-[13px]">
                    {shown.map((c) => (
                      <ProgressRow key={c.id} chat={c} onClick={() => onSelect(project.root, c.id)} />
                    ))}
                    {!shown.length && <div className="px-1.5 py-1 text-muted-foreground">No open chats</div>}
                  </div>
                </div>
              )
                })}
              </div>
            </section>
          ))}
        </div>
      )}
    </div>
  )
}

function ProgressRow({ chat, onClick, unseen: forced }: { chat: ChatSummary; onClick: () => void; unseen?: boolean }) {
  const running = chat.status === 'running'
  const unseen = useSeen((s) => forced || isUnseen(s, chat))
  const ctx = chat.context
  const pct = ctx?.contextWindow ? Math.min(100, Math.round((ctx.usedTokens / ctx.contextWindow) * 100)) : null
  const elapsed = running && chat.turnStartedAt ? fmtDuration(Date.now() - chat.turnStartedAt) : null
  return (
    <div
      className={cn('cursor-default rounded-md border px-2 py-1.5 hover:bg-accent', running ? 'border-success/40 bg-success/5' : chat.status === 'error' ? 'border-destructive/40' : 'border-border')}
      onClick={onClick}
    >
      <div className="flex items-center gap-2">
        <StatusDot status={chat.status} />
        <span className="min-w-0 flex-1 truncate font-medium">{chat.title || 'Untitled'}</span>
        {unseen && <span className="shrink-0 rounded bg-primary/20 px-1.5 text-[10px] text-primary" title="Not opened yet">new</span>}
        <span className="shrink-0 text-[11px] text-muted-foreground">{elapsed ?? relTime(chat.updatedAt)}</span>
      </div>
      <div className={cn('mt-0.5 truncate pl-4 text-[12px]', running ? 'text-foreground/80' : 'text-muted-foreground')} title={chat.activity}>
        {chat.activity || (running ? 'Starting…' : 'No activity yet')}
      </div>
      <div className="mt-1 flex items-center gap-2 pl-4 text-[11px] text-muted-foreground">
        <span>{chat.steps ?? 0} step{chat.steps === 1 ? '' : 's'}</span>
        {pct !== null && (
          <>
            <span className="h-1 flex-1 overflow-hidden rounded-full bg-border">
              <span className={cn('block h-full rounded-full', pct > 85 ? 'bg-destructive' : pct > 60 ? 'bg-yellow-500' : 'bg-success')} style={{ width: `${pct}%` }} />
            </span>
            <span>{pct}% context</span>
          </>
        )}
        {running && (
          <span className="relative ml-auto h-1 w-10 overflow-hidden rounded-full bg-border">
            <span className="absolute inset-y-0 w-1/3 animate-[hubprogress_1.2s_ease-in-out_infinite] rounded-full bg-success" />
          </span>
        )}
      </div>
    </div>
  )
}

function FileViewer({ file, line, onClose }: { file: string; line: number; onClose: () => void }) {
  const host = useRef<HTMLDivElement>(null)
  const ed = useRef<monaco.editor.IStandaloneCodeEditor | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!host.current) return
    ed.current = monaco.editor.create(host.current, {
      readOnly: true,
      theme: 'darcula',
      minimap: { enabled: false },
      fontSize: 12,
      scrollBeyondLastLine: false,
      automaticLayout: true,
      stickyScroll: { enabled: false }
    })
    return () => {
      ed.current?.getModel()?.dispose()
      ed.current?.dispose()
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    setError(null)
    api.fs.read(file).then(
      (text) => {
        const e = ed.current
        if (cancelled || !e) return
        const old = e.getModel()
        e.setModel(monaco.editor.createModel(text, languageFor(file)))
        old?.dispose()
        e.revealLineInCenter(line)
        e.setPosition({ lineNumber: line, column: 1 })
        e.setSelection(new monaco.Selection(line, 1, line, e.getModel()!.getLineMaxColumn(line)))
      },
      (err) => !cancelled && setError(errMsg(err))
    )
    return () => {
      cancelled = true
    }
  }, [file, line])

  const openInIde = () => {
    const st = useApp.getState()
    const sp =
      st.spaces.filter((s) => file.startsWith(s.root + '/')).sort((a, b) => b.root.length - a.root.length)[0] ??
      st.spaces.find((s) => s.root === st.hub.root)
    st.setView('ide')
    if (!sp) return
    st.setActiveSpace(sp.id)
    st.openFile(sp.id, file)
    setTimeout(() => bus.emit('reveal', { spaceId: sp.id, path: file, line }), 50)
  }

  return (
    <aside className="flex w-[45%] min-w-[320px] max-w-[900px] shrink-0 flex-col border-l border-border bg-panel">
      <div className="flex h-9 shrink-0 items-center gap-1 border-b border-border px-2">
        <span className="min-w-0 flex-1 truncate text-[12px]" title={file}>
          <span className="font-medium">{basename(file)}</span>
          <span className="ml-2 text-muted-foreground">{file.replace(/^\/Users\/[^/]+/, '~')}</span>
        </span>
        <Button variant="ghost" size="sm" onClick={openInIde}>
          <ExternalLink /> Open in IDE
        </Button>
        <Button variant="ghost" size="icon" title="Close" onClick={onClose}>
          <X />
        </Button>
      </div>
      {error && <div className="p-3 text-[12px] text-destructive">{error}</div>}
      <div ref={host} className={cn('min-h-0 flex-1', error && 'hidden')} />
    </aside>
  )
}
