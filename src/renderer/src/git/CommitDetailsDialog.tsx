import { useEffect, useMemo, useRef, useState } from 'react'
import { DiffEditor } from '@monaco-editor/react'
import { ArrowLeft, ChevronDown, ChevronRight, Folder, Tag } from 'lucide-react'
import { FileIcon } from '@/components/FileIcon'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import type { CommitDetails } from '@shared/types'
import { api, basename, cn, errMsg } from '@/lib/utils'
import { languageFor } from '@/lib/languages'
import { useApp } from '@/store/app'

const STATUS: Record<string, string> = { A: 'text-success', M: 'text-[#6897BB]', D: 'text-muted-foreground line-through', R: 'text-[#6897BB]' }

type LogRow = { hash: string; message: string; author: string; date: string }

function when(iso: string): string {
  const d = new Date(iso)
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  if (d.toDateString() === new Date().toDateString()) return `Today ${time}`
  return `${d.getDate()}/${d.getMonth() + 1}/${String(d.getFullYear()).slice(2)}, ${time}`
}

/**
 * Git log opened from a blame annotation (the IDE layout): commits on the left with the clicked one
 * selected, the selected commit's changed files (by folder) and details on the right; a double click
 * on a file shows its side-by-side diff in that commit.
 */
export function CommitDetailsDialog({ root, hash, onClose }: { root: string; spaceId?: string; hash: string | null; onClose(): void }) {
  const toast = useApp((s) => s.toast)
  const [log, setLog] = useState<LogRow[]>([])
  const [sel, setSel] = useState<string | null>(null)
  const [info, setInfo] = useState<CommitDetails | null>(null)
  const [picked, setPicked] = useState<string | null>(null)
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())
  const [diff, setDiff] = useState<{ path: string; original: string; modified: string; left: string; right: string } | null>(null)
  const listRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setSel(hash)
    setDiff(null)
    if (!hash) return
    api.git.log(root, 300).then(setLog, () => setLog([]))
  }, [root, hash])

  useEffect(() => {
    setInfo(null)
    setPicked(null)
    if (!sel) return
    api.git.commitDetails(root, sel).then(setInfo, (e) => toast(errMsg(e), 'error'))
  }, [root, sel, toast])

  useEffect(() => {
    listRef.current?.querySelector(`[data-hash="${sel}"]`)?.scrollIntoView({ block: 'center' })
  }, [log, sel])

  const byDir = useMemo(() => {
    const dirs = new Map<string, CommitDetails['files']>()
    for (const f of [...(info?.files ?? [])].sort((a, b) => a.path.localeCompare(b.path))) {
      const i = f.path.lastIndexOf('/')
      const dir = i < 0 ? '' : f.path.slice(0, i)
      if (!dirs.has(dir)) dirs.set(dir, [])
      dirs.get(dir)!.push(f)
    }
    return [...dirs]
  }, [info])

  const openDiff = async (f: CommitDetails['files'][number]) => {
    if (!info) return
    try {
      const [original, modified] = await Promise.all([
        f.status === 'A' || !info.parent ? '' : api.git.fileAt(root, info.parent, f.from ?? f.path),
        f.status === 'D' ? '' : api.git.fileAt(root, info.hash, f.path)
      ])
      setDiff({ path: f.path, original, modified, left: info.parent.slice(0, 8), right: info.hash.slice(0, 8) })
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const subject = info?.message.split('\n')[0] ?? ''
  return (
    <Dialog open={!!hash} onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        className="flex h-[85vh] w-[92vw] max-w-[1400px] flex-col gap-0 overflow-hidden p-0 text-[13px]"
        onEscapeKeyDown={(e) => {
          if (diff) {
            e.preventDefault()
            setDiff(null)
          }
        }}
      >
        <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border px-3">
          {diff && (
            <Button variant="ghost" size="sm" onClick={() => setDiff(null)} title="Back to the log (Esc)">
              <ArrowLeft /> Log
            </Button>
          )}
          <DialogTitle className="truncate text-[13px] font-semibold">{diff ? `Repository Diff: ${basename(diff.path)}` : 'Git Log'}</DialogTitle>
        </div>

        {diff ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <div className="grid shrink-0 grid-cols-2 border-b border-border text-[12px] text-muted-foreground">
              <div className="truncate px-3 py-1 font-mono">{diff.left || '(none)'} <span className="font-sans">{diff.path}</span></div>
              <div className="truncate px-3 py-1 font-mono">{diff.right}</div>
            </div>
            <div className="min-h-0 flex-1">
              <DiffEditor
                theme="darcula"
                original={diff.original}
                modified={diff.modified}
                language={languageFor(diff.path)}
                originalModelPath={`log-orig://${diff.left}/${diff.path}`}
                modifiedModelPath={`log-mod://${diff.right}/${diff.path}`}
                options={{ readOnly: true, renderSideBySide: true, minimap: { enabled: false }, automaticLayout: true, fontSize: 13 }}
              />
            </div>
          </div>
        ) : (
          <div className="flex min-h-0 flex-1">
            <div ref={listRef} className="min-w-0 flex-1 overflow-auto border-r border-border py-1">
              {log.map((c) => (
                <div
                  key={c.hash}
                  data-hash={c.hash}
                  onClick={() => setSel(c.hash)}
                  className={cn('grid h-7 cursor-default grid-cols-[1fr_180px_140px] items-center gap-3 px-3', sel === c.hash ? 'bg-primary text-primary-foreground' : 'hover:bg-accent/60')}
                >
                  <span className="truncate">{c.message}</span>
                  <span className="truncate">{c.author}</span>
                  <span className="truncate tabular-nums">{when(c.date)}</span>
                </div>
              ))}
              {!log.length && <div className="p-3 text-muted-foreground">Loading…</div>}
            </div>
            <div className="flex w-[420px] shrink-0 flex-col">
              <div className="min-h-0 flex-1 overflow-auto py-1">
                {byDir.map(([dir, files]) => (
                  <div key={dir}>
                    {dir && (
                      <div
                        className="flex h-[22px] cursor-default items-center gap-1.5 px-2 hover:bg-accent/60"
                        onClick={() => setCollapsed((s) => { const n = new Set(s); if (n.has(dir)) n.delete(dir); else n.add(dir); return n })}
                      >
                        {collapsed.has(dir) ? <ChevronRight className="h-3.5 w-3.5 shrink-0" /> : <ChevronDown className="h-3.5 w-3.5 shrink-0" />}
                        <Folder className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <span className="truncate">{dir}</span>
                        <span className="shrink-0 text-[11px] text-muted-foreground">{files.length} file{files.length === 1 ? '' : 's'}</span>
                      </div>
                    )}
                    {!collapsed.has(dir) &&
                      files.map((f) => (
                        <div
                          key={f.path}
                          title={`${f.path} — double-click to show the changes`}
                          className={cn('flex h-[22px] cursor-default items-center gap-1.5 pr-2', dir ? 'pl-9' : 'pl-3', picked === f.path ? 'bg-primary/25' : 'hover:bg-accent/60')}
                          onClick={() => setPicked(f.path)}
                          onDoubleClick={() => void openDiff(f)}
                          onKeyDown={(e) => e.key === 'Enter' && void openDiff(f)}
                          tabIndex={0}
                        >
                          <FileIcon name={basename(f.path)} />
                          <span className={cn('truncate', STATUS[f.status])}>{basename(f.path)}</span>
                        </div>
                      ))}
                  </div>
                ))}
              </div>
              {info && (
                <div className="selectable max-h-[45%] shrink-0 overflow-auto border-t border-border p-3">
                  <div className="mb-2 font-mono text-[13px] font-semibold">{subject}</div>
                  {info.message.includes('\n') && <pre className="mb-2 whitespace-pre-wrap font-sans text-[12px]">{info.message.split('\n').slice(1).join('\n').trim()}</pre>}
                  <div className="text-[12px] text-muted-foreground">
                    <span className="font-mono">{info.hash.slice(0, 8)}</span> {info.author}
                    {info.email && <span className="text-primary"> &lt;{info.email}&gt;</span>}
                    <div>on {when(info.date)}</div>
                  </div>
                  {info.refs.length > 0 && (
                    <div className="mt-1 flex flex-wrap items-center gap-2 text-[12px]">
                      {info.refs.map((r) => (
                        <span key={r} className="flex items-center gap-1"><Tag className="h-3 w-3 text-warning" />{r}</span>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
