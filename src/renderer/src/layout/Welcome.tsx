import { useEffect, useMemo, useState } from 'react'
import { FolderOpen, FolderPlus, GitBranch, MoreHorizontal, Search } from 'lucide-react'
import type { RecentProject } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { runAction } from '@/lib/actions'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { askText } from '@/components/PromptHost'
import { AppLogo } from './AppLogo'
import { projectColor, projectInitials } from './TitleBar'

/** Start screen shown when no project is open: actions on top, searchable recent projects below. */
export function Welcome() {
  const { openProject, toast } = useApp()
  const [list, setList] = useState<RecentProject[]>([])
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const [menu, setMenu] = useState<{ x: number; y: number; p: RecentProject } | null>(null)

  const load = () => void api.app.recentProjects().then(setList, () => setList([]))
  useEffect(load, [])

  const filtered = useMemo(() => {
    const s = q.toLowerCase()
    return list.filter((p) => !s || p.name.toLowerCase().includes(s) || p.path.toLowerCase().includes(s))
  }, [list, q])
  const short = (p: string) => p.replace(/^\/Users\/[^/]+/, '~')

  const open = async (p: RecentProject) => {
    if (!p.exists) return toast(`Folder not found: ${p.path}`, 'error')
    await openProject(p.path, true)
  }
  const run = async (fn: () => Promise<string | null>) => {
    try {
      const dir = await fn()
      if (dir) await openProject(dir, true)
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  return (
    <div className="flex min-h-0 flex-1 justify-center overflow-auto">
      <div className="flex w-full max-w-xl flex-col px-6 pb-10 pt-[10vh]">
        <div className="mb-8 flex items-center gap-4">
          <AppLogo className="h-14 w-14" />
          <div>
            <div className="text-2xl font-semibold">Self IDE</div>
            <div className="text-[13px] text-muted-foreground">Code and agents in one window</div>
          </div>
        </div>

        <div className="mb-8 grid grid-cols-3 gap-2">
          <Button variant="secondary" className="h-16 flex-col gap-1" onClick={() => void runAction('openFile')}>
            <FolderOpen className="!h-5 !w-5" /> Open
          </Button>
          <Button variant="secondary" className="h-16 flex-col gap-1" onClick={() => run(() => api.app.newProject())}>
            <FolderPlus className="!h-5 !w-5" /> New Project
          </Button>
          <Button
            variant="secondary"
            className="h-16 flex-col gap-1"
            onClick={() =>
              run(async () => {
                const url = await askText('Repository URL (https or ssh)')
                if (!url) return null
                toast('Cloning…')
                return api.app.cloneRepository(url)
              })
            }
          >
            <GitBranch className="!h-5 !w-5" /> Clone
          </Button>
        </div>

        <div className="mb-2 flex items-center justify-between">
          <span className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Recent projects</span>
        </div>
        <div className="mb-2 flex items-center gap-2 rounded-md border border-input bg-background px-2.5">
          <Search className="h-3.5 w-3.5 text-muted-foreground" />
          <input
            autoFocus
            value={q}
            onChange={(e) => (setQ(e.target.value), setSel(0))}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') (e.preventDefault(), setSel((s) => Math.min(s + 1, filtered.length - 1)))
              if (e.key === 'ArrowUp') (e.preventDefault(), setSel((s) => Math.max(s - 1, 0)))
              if (e.key === 'Enter' && filtered[sel]) void open(filtered[sel])
            }}
            placeholder="Search projects"
            className="h-8 min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-muted-foreground"
          />
        </div>

        <div className="flex flex-col">
          {filtered.map((p, i) => (
            <div
              key={p.path}
              onClick={() => void open(p)}
              onMouseMove={() => setSel(i)}
              onContextMenu={(e) => (e.preventDefault(), setMenu({ x: e.clientX, y: e.clientY, p }))}
              className={cn('group flex cursor-default items-center gap-3 rounded-md px-2.5 py-2', i === sel && 'bg-accent/60', !p.exists && 'opacity-50')}
            >
              <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md font-mono text-[11px] font-bold text-white" style={{ background: p.exists ? projectColor(p.name) : '#666' }}>
                {projectInitials(p.name)}
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px]">{p.name}</div>
                <div className="truncate text-[11px] text-muted-foreground">
                  {short(p.path)}
                  {!p.exists && ' · folder not found'}
                </div>
              </div>
              <button
                className="rounded p-1 text-muted-foreground opacity-0 hover:bg-accent group-hover:opacity-100"
                onClick={(e) => (e.stopPropagation(), setMenu({ x: e.clientX, y: e.clientY, p }))}
              >
                <MoreHorizontal className="h-4 w-4" />
              </button>
            </div>
          ))}
          {filtered.length === 0 && <div className="py-6 text-center text-[13px] text-muted-foreground">{q ? 'Nothing found' : 'No recent projects yet'}</div>}
        </div>
      </div>

      {menu && (
        <>
          <div className="fixed inset-0 z-40" onClick={() => setMenu(null)} onContextMenu={(e) => (e.preventDefault(), setMenu(null))} />
          <div className="fixed z-50 min-w-48 rounded-md border border-border bg-panel p-1 text-[13px] shadow-lg" style={{ left: Math.min(menu.x, window.innerWidth - 210), top: menu.y }}>
            {([
              ['Open', () => open(menu.p)],
              ['Reveal in Finder', () => api.app.revealInFinder(menu.p.path)],
              ['Copy Path', () => navigator.clipboard.writeText(menu.p.path)],
              ['Remove from List', async () => (await api.app.removeRecent(menu.p.path), load())]
            ] as [string, () => unknown][]).map(([label, fn]) => (
              <div key={label} className="cursor-default rounded px-2 py-1 hover:bg-accent" onClick={() => (setMenu(null), void fn())}>
                {label}
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  )
}
