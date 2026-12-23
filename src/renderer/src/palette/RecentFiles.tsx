import { FileIcon, fileNameClass } from '@/components/FileIcon'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Bot, File, Folder, GitCommitHorizontal, LayoutGrid, SquareTerminal } from 'lucide-react'
import { prettyKey } from '@shared/keymap'
import { api, basename, cn, relPath } from '@/lib/utils'
import { runAction } from '@/lib/actions'
import { useApp } from '@/store/app'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

const TOOLS = [
  { id: 'toggleProject', label: 'Project', icon: Folder },
  { id: 'toggleGit', label: 'Commit', icon: GitCommitHorizontal },
  { id: 'toggleTerminal', label: 'Terminal', icon: SquareTerminal },
  { id: 'toggleAgent', label: 'Agent', icon: Bot },
  { id: 'agentsHub', label: 'Agents', icon: LayoutGrid }
]

/**
 * the IDE "Recent Files" (⌘E): tool windows on the left, recently opened files on the right.
 * ⌘E again toggles "Show edited only"; typing filters; ←/→ switch columns; ⏎ opens.
 */
export function RecentFiles() {
  const overlay = useApp((s) => s.overlay)
  const setOverlay = useApp((s) => s.setOverlay)
  const keymap = useApp((s) => s.keymap)
  const dirty = useApp((s) => s.dirty)
  const space = useApp((s) => s.spaces.find((x) => x.id === s.activeSpaceId))
  const open = overlay?.kind === 'recentFiles'
  const [editedOnly, setEditedOnly] = useState(false)
  const [changed, setChanged] = useState<Set<string>>(new Set())
  const [q, setQ] = useState('')
  const [col, setCol] = useState<'files' | 'tools'>('files')
  const [sel, setSel] = useState(1)
  const [toolSel, setToolSel] = useState(0)
  const listRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    setEditedOnly(false)
    setQ('')
    setCol('files')
    setSel(1) // the previous file, like a standard IDE (the first one is the current file)
    if (space)
      void api.git.status(space.root).then(
        (st) => setChanged(new Set(st.files.map((f) => `${space.root}/${f.path}`))),
        () => setChanged(new Set())
      )
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const files = useMemo(() => {
    if (!space) return []
    let list = [...new Set([...(space.activeFile ? [space.activeFile] : []), ...[...space.history].reverse(), ...space.openFiles])]
    if (editedOnly) list = list.filter((f) => dirty[f] || changed.has(f))
    const n = q.toLowerCase()
    if (n) list = list.filter((f) => basename(f).toLowerCase().includes(n) || relPath(space.root, f).toLowerCase().includes(n))
    return list.slice(0, 50)
  }, [space, editedOnly, dirty, changed, q])

  useEffect(() => setSel((s) => Math.max(0, Math.min(s, files.length - 1))), [files.length])
  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${sel}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [sel])

  const close = () => setOverlay(null)
  const openAt = (i: number) => {
    const f = files[i]
    if (!f || !space) return
    close()
    useApp.getState().openFile(space.id, f)
  }
  const runTool = (i: number) => {
    close()
    void runAction(TOOLS[i].id)
  }
  const key = (id: string) => (keymap[id]?.[0] ? prettyKey(keymap[id][0]) : '')
  const recentKey = keymap.recentFiles ?? []

  const onKey = (e: React.KeyboardEvent) => {
    const k = [e.metaKey && 'meta', e.ctrlKey && 'ctrl', e.altKey && 'alt', e.shiftKey && 'shift', e.key.toLowerCase()].filter(Boolean).join('+')
    if (recentKey.includes(k)) {
      e.preventDefault()
      e.stopPropagation()
      return setEditedOnly((v) => !v)
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      const d = e.key === 'ArrowDown' ? 1 : -1
      if (col === 'files') setSel((s) => (files.length ? (s + d + files.length) % files.length : 0))
      else setToolSel((s) => (s + d + TOOLS.length) % TOOLS.length)
    } else if (e.key === 'ArrowLeft' && !q) {
      e.preventDefault()
      setCol('tools')
    } else if (e.key === 'ArrowRight' && !q) {
      e.preventDefault()
      setCol('files')
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (col === 'files') openAt(sel)
      else runTool(toolSel)
    } else if (e.key === 'Escape') {
      e.preventDefault()
      if (q) setQ('')
      else close()
    } else if (e.key === 'Backspace') {
      e.preventDefault()
      setQ((v) => v.slice(0, -1))
    } else if (e.key.length === 1 && !e.metaKey && !e.ctrlKey) {
      e.preventDefault()
      setQ((v) => v + e.key)
      setCol('files')
      setSel(0)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => !o && close()}>
      <DialogContent hideClose className="top-[16%] w-[720px] translate-y-0 overflow-hidden p-0 text-[13px] outline-none" onKeyDown={onKey}>
        <div className="flex items-center border-b border-border px-4 py-2.5">
          <DialogTitle className="flex-1 text-[13px] font-semibold text-muted-foreground">{editedOnly ? 'Recently Edited Files' : 'Recent Files'}</DialogTitle>
          {q && <span className="mr-3 rounded bg-primary/25 px-1.5 font-mono text-[12px]">{q}</span>}
          <label className="flex cursor-default items-center gap-2 text-muted-foreground">
            <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={editedOnly} onChange={(e) => setEditedOnly(e.target.checked)} />
            Show edited only <span className="opacity-70">{recentKey[0] ? prettyKey(recentKey[0]) : ''}</span>
          </label>
        </div>
        <div className="flex h-[340px]">
          <div className="w-[200px] shrink-0 border-r border-border py-1">
            {TOOLS.map((t, i) => (
              <div
                key={t.id}
                className={cn('mx-1 flex cursor-default items-center gap-2 rounded px-2 py-1', col === 'tools' && toolSel === i ? 'bg-primary text-primary-foreground' : 'hover:bg-accent')}
                onMouseMove={() => (setCol('tools'), setToolSel(i))}
                onClick={() => runTool(i)}
              >
                <t.icon className="h-4 w-4 shrink-0 opacity-80" />
                <span className="flex-1">{t.label}</span>
                <span className="text-[11px] opacity-70">{key(t.id)}</span>
              </div>
            ))}
          </div>
          <div ref={listRef} className="min-w-0 flex-1 overflow-auto py-1">
            {files.map((f, i) => (
              <div
                key={f}
                data-idx={i}
                className={cn('mx-1 flex cursor-default items-center gap-2 rounded px-2 py-1', col === 'files' && sel === i ? 'bg-primary text-primary-foreground' : 'hover:bg-accent')}
                onMouseMove={() => (setCol('files'), setSel(i))}
                onClick={() => openAt(i)}
              >
                <FileIcon name={basename(f)} />
                <span className={cn('shrink-0', (dirty[f] || changed.has(f)) && !(col === 'files' && sel === i) && 'text-[#6897BB]')}>{basename(f)}</span>
                <span className={cn('truncate text-[12px]', col === 'files' && sel === i ? 'opacity-80' : 'text-muted-foreground')}>
                  {space ? relPath(space.root, f).replace(/\/?[^/]*$/, '') || '' : ''}
                </span>
              </div>
            ))}
            {!files.length && <div className="px-4 py-3 text-muted-foreground">{editedOnly ? 'No edited files' : 'No recent files'}</div>}
          </div>
        </div>
        <div className="truncate border-t border-border px-4 py-1.5 text-[12px] text-muted-foreground">
          {space ? (col === 'files' && files[sel] ? files[sel] : space.root).replace(/^\/Users\/[^/]+/, '~') : ''}
        </div>
      </DialogContent>
    </Dialog>
  )
}
