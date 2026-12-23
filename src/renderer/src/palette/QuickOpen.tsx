import { FileIcon, fileNameClass } from '@/components/FileIcon'
import type { RecentProject } from '@shared/types'
import { useEffect, useMemo, useRef, useState } from 'react'
import { File, FolderOpen, Zap } from 'lucide-react'
import { ACTIONS, prettyKey } from '@shared/keymap'
import { api, basename, cn, relPath } from '@/lib/utils'
import { runAction } from '@/lib/actions'
import { useApp } from '@/store/app'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

interface Item {
  key: string
  icon: JSX.Element
  title: string
  hint?: string
  run: () => void
}

/** Subsequence fuzzy match score (higher is better), -1 if no match. */
function fuzzy(q: string, s: string): number {
  if (!q) return 0
  const ql = q.toLowerCase()
  const sl = s.toLowerCase()
  const idx = sl.indexOf(ql)
  if (idx >= 0) return 1000 - idx - s.length * 0.1 + (sl.lastIndexOf('/') < idx ? 200 : 0)
  let i = 0
  let score = 0
  for (let j = 0; j < sl.length && i < ql.length; j++) if (sl[j] === ql[i]) (score += 10 - Math.min(9, j)), i++
  return i === ql.length ? score : -1
}

// Recent Files (⌘E) has its own IDE-like popup (RecentFiles.tsx).
const TITLES = { searchEverywhere: 'Search Everywhere', gotoFile: 'Go to File', recentProjects: 'Recent Projects' }

export function QuickOpen() {
  const { overlay, setOverlay, spaces, activeSpaceId, settings, openFile, openProject, keymap } = useApp()
  // Find in Files and Commit have their own dialogs.
  const kind = overlay && overlay.kind in TITLES ? (overlay.kind as keyof typeof TITLES) : null
  const space = spaces.find((s) => s.id === activeSpaceId)
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const [files, setFiles] = useState<string[]>([])
  // Own recents + every JetBrains IDE's recents (like a standard IDE), same source as the title-bar menu.
  const [recent, setRecent] = useState<RecentProject[]>([])
  const listRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setQ('')
    setSel(0)
    if (kind === 'recentProjects') void api.app.recentProjects().then(setRecent, () => setRecent([]))
    if ((kind === 'gotoFile' || kind === 'searchEverywhere') && space) void api.fs.allFiles(space.root).then(setFiles, () => setFiles([]))
  }, [kind, space?.root]) // eslint-disable-line react-hooks/exhaustive-deps

  const close = () => setOverlay(null)

  const items: Item[] = useMemo(() => {
    if (!kind) return []
    const fileItem = (rel: string): Item => ({
      key: rel,
      icon: <FileIcon name={basename(rel)} />,
      title: basename(rel),
      hint: rel,
      run: () => space && openFile(space.id, `${space.root}/${rel}`)
    })
    if (kind === 'recentProjects')
      return recent
        .filter((r) => r.exists)
        .map((r) => ({ r, s: Math.max(fuzzy(q, r.name), fuzzy(q, r.path)) }))
        .filter((x) => x.s >= 0)
        .sort((a, b) => (q ? b.s - a.s : 0))
        .map(({ r }) => ({
          key: r.path,
          icon: <FolderOpen className="h-4 w-4 text-muted-foreground" />,
          title: r.name || basename(r.path),
          hint: r.path.replace(/^\/Users\/[^/]+/, '~'),
          run: () => void openProject(r.path, true)
        }))
    const fileItems = files
      .map((f) => ({ f, s: fuzzy(q, f) }))
      .filter((x) => x.s >= 0)
      .sort((a, b) => b.s - a.s)
      .slice(0, 80)
      .map((x) => fileItem(x.f))
    if (kind === 'gotoFile') return fileItems
    const actions: Item[] = ACTIONS.filter((a) => !a.editor && fuzzy(q, a.label) >= 0).map((a) => ({
      key: 'a:' + a.id,
      icon: <Zap className="h-4 w-4 text-muted-foreground" />,
      title: a.label,
      hint: (keymap[a.id] ?? []).map(prettyKey).join(' '),
      run: () => setTimeout(() => void runAction(a.id), 0)
    }))
    return q ? [...fileItems.slice(0, 40), ...actions.slice(0, 15)] : actions
  }, [kind, q, files, recent, settings, space, keymap, openFile, openProject])

  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${sel}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [sel])

  const choose = (i: number) => {
    const it = items[i]
    if (!it) return
    close()
    it.run()
  }

  return (
    <Dialog open={!!kind} onOpenChange={(o) => !o && close()}>
      <DialogContent hideClose className="top-[18%] w-[640px] translate-y-0 overflow-hidden p-0">
        <DialogTitle className="border-b border-border px-3 pt-2 text-xs font-semibold text-muted-foreground">{kind && TITLES[kind]}</DialogTitle>
        <input
          autoFocus
          value={q}
          onChange={(e) => (setQ(e.target.value), setSel(0))}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') (e.preventDefault(), setSel((s) => Math.min(s + 1, items.length - 1)))
            else if (e.key === 'ArrowUp') (e.preventDefault(), setSel((s) => Math.max(s - 1, 0)))
            else if (e.key === 'Enter') (e.preventDefault(), choose(sel))
          }}
          placeholder="Enter a name…"
          className="w-full border-b border-border bg-transparent px-3 py-2.5 text-[14px] outline-none"
        />
        <div ref={listRef} className="max-h-[50vh] overflow-auto py-1">
          {items.map((it, i) => (
            <div
              key={it.key}
              data-idx={i}
              onMouseMove={() => setSel(i)}
              onClick={() => choose(i)}
              className={cn('flex cursor-default items-center gap-2 px-3 py-1', i === sel && 'bg-primary/25')}
            >
              {it.icon}
              <span className="truncate">{it.title}</span>
              {it.hint && <span className="ml-auto truncate pl-4 text-xs text-muted-foreground">{it.hint}</span>}
            </div>
          ))}
          {items.length === 0 && <div className="px-3 py-3 text-muted-foreground">{!space && kind !== 'recentProjects' ? 'Open a project first' : 'Nothing found'}</div>}
        </div>
      </DialogContent>
    </Dialog>
  )
}
