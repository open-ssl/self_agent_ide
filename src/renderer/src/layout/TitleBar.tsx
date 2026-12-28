import { askConfirm } from '@/components/PromptHost'
import { askText } from '@/components/PromptHost'
import { bus } from '@/lib/bus'
import { useEffect, useState } from 'react'
import { Bot, Check, ChevronDown, Columns2, FolderOpen, GitBranch, LayoutDashboard, MessageSquarePlus, Plus, Settings, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { RecentProject } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { runAction } from '@/lib/actions'
import { useApp } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'
import { groupByWorkspace, useWorkspaceRepos, useWorkspaces } from '@/lib/workspaces'

const COLORS = ['#5C9E6E', '#5A6FD6', '#4C8FD1', '#3E9FAE', '#5B8F4E', '#B04FB3', '#C9862B', '#8A9A3B', '#D0584B']
export function projectColor(name: string) {
  let h = 0
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return COLORS[h % COLORS.length]
}
export function projectInitials(name: string) {
  const parts = name.split(/[_\-\s.]+/).filter(Boolean)
  return (parts.length > 1 ? parts[0][0] + parts[1][0] : name.slice(0, 2)).toUpperCase()
}

export function Badge({ name, size = 20 }: { name: string; size?: number }) {
  return (
    <span className="flex shrink-0 items-center justify-center rounded font-mono text-[10px] font-bold text-white" style={{ width: size, height: size, background: projectColor(name) }}>
      {projectInitials(name)}
    </span>
  )
}

/** Branch widget: switch branches, create one, open Commit — works in the IDE and Agents views. */
function BranchMenu({ root, branch, onChanged }: { root: string; branch: string; onChanged(b: string): void }) {
  const [open, setOpen] = useState(false)
  const [list, setList] = useState<string[]>([])
  const [q, setQ] = useState('')
  const toast = useApp((s) => s.toast)
  useEffect(() => {
    if (!open) return
    setQ('')
    void api.git.branches(root).then((b) => setList(b.all.filter((x) => !x.startsWith('remotes/'))), () => setList([]))
  }, [open, root])
  const checkout = async (b: string, create = false) => {
    setOpen(false)
    try {
      await api.git.checkout(root, b, create)
      onChanged(b)
      bus.emit('gitChanged', { spaceId: '' })
      toast(`${create ? 'Created and switched to' : 'Switched to'} ${b}`)
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }
  const shown = list.filter((b) => !q || b.toLowerCase().includes(q.toLowerCase()))
  return (
    <div className="no-drag relative">
      <button className={cn('flex h-7 items-center gap-1.5 rounded-md px-2 text-[13px] text-muted-foreground hover:bg-accent hover:text-foreground', open && 'bg-accent text-foreground')} onClick={() => setOpen(!open)}>
        <GitBranch className="h-3.5 w-3.5" />
        {branch}
        <ChevronDown className="h-3.5 w-3.5 opacity-60" />
      </button>
      {open && (
        <>
          <div className="fixed inset-0 z-40" onMouseDown={() => setOpen(false)} />
          <div className="absolute left-0 top-8 z-50 w-[300px] overflow-hidden rounded-lg border border-border bg-panel text-[13px] shadow-2xl">
            <input
              autoFocus
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') setOpen(false)
                if (e.key === 'Enter' && shown[0]) void checkout(shown[0])
              }}
              placeholder="Search branches"
              className="h-9 w-full border-b border-border bg-transparent px-3 outline-none placeholder:text-muted-foreground"
            />
            <div className="max-h-72 overflow-auto p-1">
              <div className="px-2 py-1 text-[11px] font-semibold text-muted-foreground">Local branches</div>
              {shown.map((b) => (
                <div key={b} className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent" onClick={() => b !== branch && void checkout(b)}>
                  <GitBranch className="h-3.5 w-3.5 text-muted-foreground" />
                  <span className="min-w-0 flex-1 truncate">{b}</span>
                  {b === branch && <Check className="h-3.5 w-3.5 text-primary" />}
                </div>
              ))}
              {!shown.length && <div className="px-2 py-2 text-[12px] text-muted-foreground">No branches</div>}
            </div>
            <div className="border-t border-border p-1">
              <div
                className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent"
                onClick={async () => {
                  setOpen(false)
                  const n = await askText('New branch name', q)
                  if (n) await checkout(n, true)
                }}
              >
                <Plus className="h-3.5 w-3.5" /> New branch…
              </div>
              <div className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent" onClick={() => (setOpen(false), void runAction('commit'))}>
                <GitBranch className="h-3.5 w-3.5" /> Commit… <span className="ml-auto text-[11px] text-muted-foreground">⌘K</span>
              </div>
            </div>
          </div>
        </>
      )}
    </div>
  )
}

/**
 * IDE-style title bar: a project widget (switch between open projects, open recent ones)
 * and a branch widget instead of tabs. Projects keep running in the background when switched.
 */
export function TitleBar() {
  const { view, setView, spaces, activeSpaceId, zones, chatLists, setActiveSpace, closeSpace, toggleSplit, toggleZone, setOverlay, openProject, updateSpace } = useApp()
  const active = spaces.find((s) => s.id === activeSpaceId)
  const [open, setOpen] = useState(false)
  const [recent, setRecent] = useState<RecentProject[]>([])
  const [branch, setBranch] = useState<string | null>(null)
  const running = (root: string) => (chatLists[root] ?? []).some((c) => c.status === 'running')
  const anyOtherRunning = spaces.some((s) => s.id !== activeSpaceId && running(s.root))

  useEffect(() => {
    if (open) void api.app.recentProjects().then(setRecent, () => setRecent([]))
  }, [open])

  useEffect(() => {
    if (!active) return setBranch(null)
    const load = () => api.git.status(active.root).then((s) => setBranch(s.branch), () => setBranch(null))
    void load()
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [active?.root]) // eslint-disable-line react-hooks/exhaustive-deps

  const [fullscreen, setFullscreen] = useState(false)
  useEffect(() => {
    const sync = () => setFullscreen(!!document.documentElement.dataset.fullscreen)
    window.addEventListener('fullscreenchange-native', sync)
    return () => window.removeEventListener('fullscreenchange-native', sync)
  }, [])

  const openRoots = new Set(spaces.map((s) => s.root))
  const [pq, setPq] = useState('')
  useEffect(() => {
    if (!open) setPq('')
  }, [open])
  const pn = pq.trim().toLowerCase()
  const hit = (name: string, path: string) => !pn || name.toLowerCase().includes(pn) || path.toLowerCase().includes(pn)
  const openShown = spaces.filter((s) => hit(s.name, s.root))
  const recentShown = recent.filter((r) => !openRoots.has(r.path) && r.exists && hit(r.name, r.path)).slice(0, pn ? 30 : 12)
  const runningCount = new Set(Object.values(chatLists).flat().filter((c) => c.status === 'running').map((c) => c.id)).size

  // Open projects grouped by workspace; repositories of workspace folders that are not open yet.
  const workspacesList = useWorkspaces()
  const openGroups = groupByWorkspace(workspacesList, openShown, (x) => x.root)
  const wsRepos = useWorkspaceRepos(spaces.map((x) => x.root))
  const reposShown = wsRepos.filter((r) => !recentShown.some((x) => x.path === r.root) && hit(r.name, r.root)).slice(0, pn ? 40 : 12)
  const openRow = (s: (typeof spaces)[number]) => (
              <div
                key={s.id}
                className="group flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent"
                onClick={() => (setActiveSpace(s.id), setOpen(false))}
              >
                <Badge name={s.name} />
                <div className="min-w-0 flex-1">
                  <div className="truncate">{s.name}</div>
                  <div className="truncate text-[11px] text-muted-foreground">{s.root.replace(/^\/Users\/[^/]+/, '~')}</div>
                </div>
                {running(s.root) && <span className="h-1.5 w-1.5 rounded-full bg-success" title="Agent running" />}
                <Tip content={zones.includes(s.id) ? 'Remove split' : 'Open in split'}>
                  <button
                    className={cn('rounded p-0.5 hover:bg-background', zones.includes(s.id) ? 'text-primary' : 'text-muted-foreground opacity-0 group-hover:opacity-100')}
                    onClick={(e) => (e.stopPropagation(), toggleZone(s.id))}
                  >
                    <Columns2 className="h-3.5 w-3.5" />
                  </button>
                </Tip>
                <Tip content="Close project">
                  <button
                    className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-background hover:text-foreground group-hover:opacity-100"
                    onClick={async (e) => {
                      e.stopPropagation()
                      if (running(s.root) && !(await askConfirm('Close Project', 'An agent is running in this project. Close it?', 'Close'))) return
                      closeSpace(s.id)
                    }}
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                </Tip>
              </div>
  )

  return (
    <div className={cn('drag relative flex h-10 shrink-0 items-center gap-1 border-b border-border bg-[#191a1c] pr-2', fullscreen ? 'pl-2' : 'pl-20')}>
      <button
        className="no-drag flex h-7 items-center gap-2 rounded-md px-2 text-[13px] font-medium hover:bg-accent"
        onClick={() => setOpen(!open)}
      >
        {active ? <Badge name={active.name} /> : <FolderOpen className="h-4 w-4" />}
        <span className="max-w-[260px] truncate">{active?.name ?? 'Open Project'}</span>
        {anyOtherRunning && <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-success" title="Agent running elsewhere" />}
        <ChevronDown className="h-3.5 w-3.5 opacity-60" />
      </button>

      {active && branch && (
        <BranchMenu root={active.root} branch={branch} onChanged={(b) => setBranch(b)} />
      )}

      <div className="flex-1" />
      <Tip content={view === 'agents' ? 'Back to IDE (⌘4)' : 'All agents (⌘4)'}>
        <button
          className={cn(
            'no-drag mr-1 flex h-7 items-center gap-1.5 rounded-md border px-2.5 text-[13px] font-medium transition-colors',
            view === 'agents' ? 'border-primary bg-primary/20 text-foreground' : 'border-border text-muted-foreground hover:bg-accent hover:text-foreground'
          )}
          onClick={() => setView(view === 'agents' ? 'ide' : 'agents')}
        >
          <Bot className="h-4 w-4" />
          Agents
          {runningCount > 0 && (
            <span className="relative flex h-4 min-w-4 items-center justify-center rounded-full bg-success px-1 text-[10px] font-bold leading-none text-black">
              <span className="absolute inset-0 animate-ping rounded-full bg-success opacity-40" />
              <span className="relative">{runningCount}</span>
            </span>
          )}
        </button>
      </Tip>
      {active && (
        <Tip content="New chat">
          <Button
            variant="ghost"
            size="icon"
            className="no-drag"
            aria-label="New chat"
            onClick={async () => {
              const st = useApp.getState()
              try {
                const c = await api.agent.newChat(active.root)
                useApp.setState((x) => ({ chats: { ...x.chats, [c.id]: c } }))
                await st.loadChats(active.root)
                st.updateSpace(active.id, { activeChatId: c.id, draftChat: false, showAgent: true })
                if (st.view === 'agents') st.setHub({ chatId: c.id })
                st.setHubDashboard(false)
              } catch (e) {
                st.toast(errMsg(e), 'error')
              }
            }}
          >
            <MessageSquarePlus />
          </Button>
        </Tip>
      )}
      <Tip content="Dashboard (⌘5)">
        <Button variant="ghost" size="icon" className="no-drag" aria-label="Dashboard" onClick={() => void runAction('agentsDashboard')}>
          <LayoutDashboard />
        </Button>
      </Tip>
      <Tip content="Settings (⌘,)">
        <button className="no-drag rounded-md p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setOverlay({ kind: 'settings' })}>
          <Settings className="h-4 w-4" />
        </button>
      </Tip>

      {open && (
        <>
          <div className="no-drag fixed inset-0 z-40" onClick={() => setOpen(false)} />
          <div className="no-drag absolute left-20 top-9 z-50 max-h-[70vh] w-[380px] overflow-auto rounded-lg border border-border bg-panel p-1 text-[13px] shadow-2xl">
            <input
              autoFocus
              value={pq}
              onChange={(e) => setPq(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') setOpen(false)
                if (e.key !== 'Enter') return
                const sp = openShown[0]
                const r = recentShown[0]
                setOpen(false)
                if (sp) setActiveSpace(sp.id)
                else if (r) void openProject(r.path, true)
              }}
              placeholder="Find a project by name"
              className="mx-1 mb-1 mt-1 h-8 w-[calc(100%-8px)] rounded-md border border-border bg-background px-2 text-[13px] outline-none placeholder:text-muted-foreground focus:border-primary"
            />
            {openShown.length > 0 && <div className="px-2 pb-1 pt-1.5 text-[11px] font-semibold text-muted-foreground">Open projects</div>}
            {openGroups.map(({ workspace, items }) => (
              <div key={workspace?.id ?? '_rest'}>
                {workspace && (
                  <div className="flex items-center gap-1.5 px-2 pb-0.5 pt-1.5 text-[11px] font-semibold text-muted-foreground">
                    <span className="h-2 w-2 rounded-full" style={{ background: workspace.color || 'hsl(var(--muted-foreground))' }} />
                    {workspace.name}
                  </div>
                )}
                <div className={cn(workspace && 'ml-2 border-l border-border/60 pl-1')}>{items.map((s) => openRow(s))}</div>
              </div>
            ))}
            {reposShown.length > 0 && (
              <>
                <div className="my-1 border-t border-border" />
                <div className="px-2 pb-1 pt-1 text-[11px] font-semibold text-muted-foreground">In workspace folders</div>
                {reposShown.map((r) => (
                  <div key={r.root} className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent" onClick={() => (setOpen(false), void openProject(r.root, true))}>
                    <Badge name={r.name} />
                    <div className="min-w-0 flex-1">
                      <div className="truncate">{r.name}</div>
                      <div className="truncate text-[11px] text-muted-foreground">{r.workspace.name} · {r.root.replace(/^\/Users\/[^/]+/, '~')}</div>
                    </div>
                  </div>
                ))}
              </>
            )}
            {!openShown.length && !recentShown.length && <div className="px-2 py-1.5 text-muted-foreground">No projects match “{pq}”</div>}
            {recentShown.length > 0 && (
              <>
                <div className="my-1 border-t border-border" />
                <div className="px-2 pb-1 pt-1 text-[11px] font-semibold text-muted-foreground">Recent projects</div>
                {recentShown.map((r) => (
                    <div key={r.path} className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent" onClick={() => (setOpen(false), void openProject(r.path, true))}>
                      <Badge name={r.name} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate">{r.name}</div>
                        <div className="truncate text-[11px] text-muted-foreground">{r.path.replace(/^\/Users\/[^/]+/, '~')}</div>
                      </div>
                    </div>
                  ))}
              </>
            )}
            <div className="my-1 border-t border-border" />
            {([
              ['Open…', 'openFile'],
              ['New Project…', 'newProject'],
              ['Recent Projects…', 'recentProjects']
            ] as const).map(([label, action]) => (
              <div
                key={action}
                className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent"
                onClick={async () => {
                  setOpen(false)
                  if (action === 'newProject') {
                    const dir = await api.app.newProject().catch(() => null)
                    if (dir) await openProject(dir, true)
                  } else void runAction(action)
                }}
              >
                <Plus className="h-3.5 w-3.5 opacity-60" />
                {label}
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  )
}
