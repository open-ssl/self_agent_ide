import { FileIcon } from '@/components/FileIcon'
import { useEffect, useMemo, useState } from 'react'
import { DiffEditor } from '@monaco-editor/react'
import { ArrowLeft, ChevronDown, ChevronRight, File, FileCode2, Folder } from 'lucide-react'
import type { OutgoingInfo } from '@shared/types'
import { api, basename, cn, errMsg } from '@/lib/utils'
import { languageFor } from '@/lib/languages'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'

const STATUS_CLASS: Record<string, string> = { M: 'text-[#6897BB]', R: 'text-[#6897BB]', A: 'text-[#629755]', D: 'text-[#8C8C8C] line-through' }

/** IDE-like "Push Commits" dialog (⌘⇧K): outgoing commits on the left, changed files on the right. */
export function PushDialog() {
  const overlay = useApp((s) => s.overlay)
  const setOverlay = useApp((s) => s.setOverlay)
  const space = useApp((s) => s.spaces.find((x) => x.id === s.activeSpaceId))
  const open = overlay?.kind === 'push' && !!space
  return (
    <Dialog open={open} onOpenChange={(o) => !o && setOverlay(null)}>
      {open && space && <PushBody root={space.root} spaceId={space.id} name={space.name} close={() => setOverlay(null)} />}
    </Dialog>
  )
}

interface FileDiff {
  path: string
  title: string
  original: string
  modified: string
}

function PushBody({ root, spaceId, name, close }: { root: string; spaceId: string; name: string; close: () => void }) {
  const toast = useApp((s) => s.toast)
  const openInEditor = useApp((s) => s.openFile)
  const [picked, setPicked] = useState<string | null>(null) // file row
  const [diff, setDiff] = useState<FileDiff | null>(null)
  const [info, setInfo] = useState<OutgoingInfo | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [selected, setSelected] = useState<string | null>(null) // commit hash; null = whole branch
  const [tags, setTags] = useState(false)
  const [hooks, setHooks] = useState(true)
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())

  useEffect(() => {
    api.git.outgoing(root).then(setInfo, (e) => setError(errMsg(e)))
  }, [root])

  // Files of the selected commit, or of all outgoing commits when the branch row is selected.
  const byDir = useMemo(() => {
    const commits = info?.commits.filter((c) => !selected || c.hash === selected) ?? []
    const files = new Map<string, string>()
    for (const c of [...commits].reverse()) for (const f of c.files) files.set(f.path, f.status)
    const dirs = new Map<string, { name: string; status: string; path: string }[]>()
    for (const [path, status] of [...files].sort(([a], [b]) => a.localeCompare(b))) {
      const i = path.lastIndexOf('/')
      const dir = i < 0 ? '' : path.slice(0, i)
      if (!dirs.has(dir)) dirs.set(dir, [])
      dirs.get(dir)!.push({ name: path.slice(i + 1), status, path })
    }
    return [...dirs]
  }, [info, selected])

  /** Diff of a file in the selected commit (parent → commit) or across all outgoing commits. */
  const showDiff = async (path: string, status: string) => {
    if (!info?.commits.length) return
    const c = selected ? info.commits.find((x) => x.hash === selected) : null
    const newRev = c ? c.hash : info.commits[0].hash
    const oldRev = (c ? c.hash : info.commits[info.commits.length - 1].hash) + '^'
    try {
      const [original, modified] = await Promise.all([
        status === 'A' ? '' : api.git.fileAt(root, oldRev, path),
        status === 'D' ? '' : api.git.fileAt(root, newRev, path)
      ])
      setDiff({ path, original, modified, title: `${path}  ·  ${c ? c.subject : `${info.commits.length} commit${info.commits.length === 1 ? '' : 's'}`}` })
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const canPush = !!info && (info.commits.length > 0 || info.newBranch)
  const push = async () => {
    if (!canPush) return
    close()
    try {
      const res = await api.git.pushWith(root, { tags, noVerify: !hooks })
      bus.emit('gitChanged', { spaceId: '' })
      toast(`Pushed ${res}`)
    } catch (e) {
      toast(`Push failed: ${errMsg(e)}`, 'error')
    }
  }

  const toggleDir = (d: string) =>
    setCollapsed((prev) => {
      const s = new Set(prev)
      if (s.has(d)) s.delete(d)
      else s.add(d)
      return s
    })

  return (
    <DialogContent
      className="flex h-[70vh] w-[880px] max-w-[90vw] flex-col overflow-hidden p-0 text-[13px]"
      onEscapeKeyDown={(e) => {
        if (diff) {
          e.preventDefault() // Esc leaves the diff first, like a standard IDE's diff window
          setDiff(null)
        }
      }}
      onKeyDown={(e) => {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          void push()
        } else if (e.key === 'Enter' && !diff && picked) {
          e.preventDefault()
          const st = byDir.flatMap(([, f]) => f).find((f) => f.path === picked)?.status ?? 'M'
          void showDiff(picked, st)
        }
      }}
    >
      <div className="flex h-10 shrink-0 items-center justify-center border-b border-border px-4">
        <DialogTitle className="text-[13px] font-semibold">Push Commits to {name}</DialogTitle>
      </div>

      {diff && (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex h-8 shrink-0 items-center gap-2 border-b border-border px-2">
            <Button variant="ghost" size="sm" onClick={() => setDiff(null)} title="Back to commits (Esc)">
              <ArrowLeft /> Back
            </Button>
            <span className="min-w-0 flex-1 truncate text-muted-foreground">{diff.title}</span>
            <Button
              variant="ghost"
              size="sm"
              title="Open the file in the editor"
              onClick={() => {
                close()
                openInEditor(spaceId, `${root}/${diff.path}`)
              }}
            >
              <FileCode2 /> Open {basename(diff.path)}
            </Button>
          </div>
          <div className="min-h-0 flex-1">
            <DiffEditor
              theme="darcula"
              original={diff.original}
              modified={diff.modified}
              language={languageFor(diff.path)}
              originalModelPath={`push-orig://${diff.path}`}
              modifiedModelPath={`push-mod://${diff.path}`}
              options={{ readOnly: true, renderSideBySide: true, minimap: { enabled: false }, automaticLayout: true, fontSize: 13 }}
            />
          </div>
        </div>
      )}
      <div className={cn('flex min-h-0 flex-1', diff && 'hidden')}>
        <div className="min-w-0 flex-1 overflow-auto border-r border-border py-1">
          {error && <div className="p-4 text-destructive">{error}</div>}
          {!info && !error && <div className="p-4 text-muted-foreground">Loading…</div>}
          {info && (
            <>
              <div className={cn('flex h-7 cursor-default items-center gap-1 px-3', selected === null ? 'bg-primary text-primary-foreground' : 'hover:bg-accent/60')} onClick={() => setSelected(null)}>
                <span>{info.branch}</span>
                <span>→</span>
                <span className="underline">{info.remote}</span>
                <span>:</span>
                <span className="underline">{info.remoteBranch}</span>
                {info.newBranch && <span className="ml-1 text-xs opacity-80">(new)</span>}
              </div>
              {info.commits.map((c) => (
                <div
                  key={c.hash}
                  title={c.hash}
                  className={cn('flex h-7 cursor-default items-center truncate pl-8 pr-3', selected === c.hash ? 'bg-primary text-primary-foreground' : 'hover:bg-accent/60')}
                  onClick={() => setSelected(c.hash)}
                >
                  <span className="truncate">{c.subject}</span>
                </div>
              ))}
              {!info.commits.length && <div className="px-8 py-1 text-muted-foreground">No commits to push</div>}
            </>
          )}
        </div>

        <div className="w-[360px] shrink-0 overflow-auto py-1">
          {byDir.map(([dir, files]) => (
            <div key={dir}>
              {dir && (
                <div className="flex h-[22px] cursor-default items-center gap-1.5 px-2 hover:bg-accent/60" onClick={() => toggleDir(dir)}>
                  {collapsed.has(dir) ? <ChevronRight className="h-3.5 w-3.5 shrink-0" /> : <ChevronDown className="h-3.5 w-3.5 shrink-0" />}
                  <Folder className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="truncate">{dir}</span>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {files.length} file{files.length === 1 ? '' : 's'}
                  </span>
                </div>
              )}
              {!collapsed.has(dir) &&
                files.map((f) => (
                  <div
                    key={f.path}
                    title={`${f.path} — double-click to show the changes`}
                    className={cn('flex h-[22px] cursor-default items-center gap-1.5 pr-2', dir ? 'pl-9' : 'pl-3', picked === f.path ? 'bg-primary/25' : 'hover:bg-accent/60')}
                    onClick={() => setPicked(f.path)}
                    onDoubleClick={() => void showDiff(f.path, f.status)}
                  >
                    <FileIcon name={f.name} />
                    <span className={cn('truncate', STATUS_CLASS[f.status] ?? 'text-foreground')}>{f.name}</span>
                  </div>
                ))}
            </div>
          ))}
        </div>
      </div>

      <div className="flex h-12 shrink-0 items-center gap-4 border-t border-border px-4">
        <label className="flex items-center gap-2">
          <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={tags} onChange={(e) => setTags(e.target.checked)} />
          Push tags
        </label>
        <label className="flex items-center gap-2">
          <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={hooks} onChange={(e) => setHooks(e.target.checked)} />
          Run Git hooks
        </label>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" onClick={close}>
            Cancel
          </Button>
          <Button autoFocus disabled={!canPush} onClick={() => void push()}>
            Push
          </Button>
        </div>
      </div>
    </DialogContent>
  )
}
