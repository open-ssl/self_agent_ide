import { FileIcon } from '@/components/FileIcon'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, File, Filter, Folder, Pin, Search, X } from 'lucide-react'
import type { SearchHit, SearchOptions } from '@shared/types'
import { api, basename, cn, errMsg, relPath } from '@/lib/utils'
import { monaco } from '@/lib/monaco'
import { colorizeLine, languageFor, markRange } from '@/lib/languages'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { editorContext } from '@/editor/EditorArea'

/** Find in Files popup (⌘⇧F), modelled on the IDE's. */

const LS_OPTS = 'self_ide.findInFiles.opts.v1'
const LS_MASKS = 'self_ide.findInFiles.masks.v1'
const LS_HISTORY = 'self_ide.findInFiles.history.v1'
const SHOW_CAP = 1000
const DEFAULT_MASKS = ['*.ts', '*.tsx', '*.js', '*.py', '*.json', '*.md', '*.css', '*.html']

type ScopeTab = 'project' | 'directory' | 'scope'
interface Persisted {
  matchCase: boolean
  wholeWords: boolean
  regex: boolean
  multiline: boolean
  maskOn: boolean
  mask: string
  tab: ScopeTab
  scope: 'project' | 'open'
}
const DEFAULTS: Persisted = { matchCase: false, wholeWords: false, regex: false, multiline: false, maskOn: false, mask: '*.ts', tab: 'project', scope: 'project' }

function load<T>(key: string, def: T): T {
  try {
    const v = localStorage.getItem(key)
    return v ? { ...(def as object), ...JSON.parse(v) } : def
  } catch {
    return def
  }
}
function loadList(key: string, def: string[]): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(key) ?? 'null')
    return Array.isArray(v) ? v : def
  } catch {
    return def
  }
}
function save(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v))
  } catch {
    /* ignore */
  }
}
const pushRecent = (list: string[], v: string, max = 20) => [v, ...list.filter((x) => x !== v)].slice(0, max)

function regexError(q: string, o: Persisted): string | null {
  if (!o.regex || !q) return null
  try {
    new RegExp(q)
    return null
  } catch (e) {
    return e instanceof Error ? e.message : 'Invalid regular expression'
  }
}

function Toggle({ on, title, onClick, children }: { on: boolean; title: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      title={title}
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className={cn(
        'flex h-5 min-w-[22px] items-center justify-center rounded px-1 font-mono text-[11px] text-muted-foreground hover:bg-accent',
        on && 'bg-primary/30 text-foreground ring-1 ring-primary/60'
      )}
    >
      {children}
    </button>
  )
}

/** Result line coloured with the file's syntax, match marked on top (like a standard IDE). */
function Highlighted({ text, col, len, path }: { text: string; col: number; len: number; path: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const lead = text.length - text.trimStart().length
  const start = Math.max(lead, Math.max(0, col - 60))
  const shown = text.slice(start)
  const prefix = start > lead ? '…' : ''
  useEffect(() => {
    let alive = true
    void colorizeLine(shown, path).then((html) => {
      const el = ref.current
      if (!alive || !el) return
      el.innerHTML = html
      markRange(el, col - start, len, 'rounded-sm bg-yellow-500/40 text-foreground')
    })
    return () => {
      alive = false
    }
  }, [shown, path, col, start, len])
  return (
    <span className="truncate whitespace-pre">
      {prefix}
      <span ref={ref}>{shown}</span>
    </span>
  )
}

function Preview({ hit, root }: { hit: SearchHit | null; root: string }) {
  const host = useRef<HTMLDivElement>(null)
  const ed = useRef<monaco.editor.IStandaloneCodeEditor | null>(null)
  const deco = useRef<monaco.editor.IEditorDecorationsCollection | null>(null)
  const owned = useRef(new Map<string, monaco.editor.ITextModel>())

  useEffect(() => {
    if (!host.current) return
    ed.current = monaco.editor.create(host.current, {
      // Editable: open-file models already save on edit; preview models save below.
      readOnly: false,
      theme: 'darcula',
      stickyScroll: { enabled: false },
      minimap: { enabled: false },
      fontSize: 12,
      lineNumbers: 'on',
      scrollBeyondLastLine: false,
      automaticLayout: true,
      renderLineHighlight: 'line',
      folding: false,
      contextmenu: false
    })
    deco.current = ed.current.createDecorationsCollection()
    const models = owned.current
    return () => {
      ed.current?.dispose()
      models.forEach((m) => m.dispose())
      models.clear()
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    const e = ed.current
    if (!e) return
    if (!hit) {
      e.setModel(null)
      return
    }
    void (async () => {
      // Prefer the live editor model (shows unsaved changes); else a private preview model.
      let model = monaco.editor.getModel(monaco.Uri.file(hit.path)) ?? owned.current.get(hit.path) ?? null
      if (!model) {
        const content = await api.fs.read(hit.path).catch(() => '')
        if (cancelled) return
        model = monaco.editor.getModel(monaco.Uri.file(hit.path)) ?? monaco.editor.createModel(content, languageFor(hit.path), monaco.Uri.from({ scheme: 'find-preview', path: hit.path }))
        if (model.uri.scheme === 'find-preview') {
          owned.current.set(hit.path, model)
          // Edits in the preview go to disk (debounced), like the main editor.
          const path = hit.path
          const m = model
          let timer: ReturnType<typeof setTimeout> | null = null
          m.onDidChangeContent(() => {
            if (timer) clearTimeout(timer)
            timer = setTimeout(() => void api.fs.write(path, m.getValue()).catch((err) => useApp.getState().toast(`Save failed: ${errMsg(err)}`, 'error')), 400)
          })
        }
      }
      if (cancelled) return
      if (e.getModel() !== model) e.setModel(model)
      const range = new monaco.Range(hit.line, hit.column + 1, hit.line, hit.column + 1 + hit.length)
      deco.current?.set([
        { range, options: { inlineClassName: 'find-in-files-match', className: undefined } },
        { range: new monaco.Range(hit.line, 1, hit.line, 1), options: { isWholeLine: true, className: 'find-in-files-line' } }
      ])
      e.revealLineInCenter(hit.line)
    })()
    return () => {
      cancelled = true
    }
  }, [hit])

  return (
    <div className="relative min-h-0 flex-1 border-t border-border">
      <style>{`.find-in-files-match{background:rgba(234,179,8,.45);border-radius:2px}.find-in-files-line{background:rgba(255,255,255,.05)}`}</style>
      {hit && <div className="truncate border-b border-border bg-muted/40 px-3 py-0.5 text-[11px] text-muted-foreground">{relPath(root, hit.path)}</div>}
      <div ref={host} className="absolute inset-x-0 bottom-0" style={{ top: hit ? 20 : 0 }} />
    </div>
  )
}

export function FindInFiles() {
  const { overlay, setOverlay, spaces, activeSpaceId } = useApp()
  const open = overlay?.kind === 'findInFiles'
  const space = spaces.find((s) => s.id === activeSpaceId)
  const root = space?.root ?? ''

  const [o, setO] = useState<Persisted>(() => load(LS_OPTS, DEFAULTS))
  const [masks, setMasks] = useState<string[]>(() => loadList(LS_MASKS, DEFAULT_MASKS))
  const [history, setHistory] = useState<string[]>(() => loadList(LS_HISTORY, []))
  const [q, setQ] = useState('')
  const [dir, setDir] = useState('')
  const [hits, setHits] = useState<SearchHit[]>([])
  const [busy, setBusy] = useState(false)
  const [sel, setSel] = useState(0)
  const [pinned, setPinned] = useState(false)
  const [menu, setMenu] = useState<null | 'history' | 'mask' | 'filter'>(null)
  const [pos, setPos] = useState<{ x: number; y: number } | null>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const boxRef = useRef<HTMLDivElement>(null)
  const reqId = useRef(0)

  const upd = (p: Partial<Persisted>) => setO((cur) => ({ ...cur, ...p }))
  useEffect(() => save(LS_OPTS, o), [o])
  useEffect(() => save(LS_MASKS, masks), [masks])
  useEffect(() => save(LS_HISTORY, history), [history])

  // On open: pre-fill from editor selection, reset transient state.
  useEffect(() => {
    if (!open) return
    const selText = space ? editorContext[space.id]?.()?.selection : undefined
    if (selText && selText.length < 500) {
      setQ(selText)
      if (selText.includes('\n')) upd({ multiline: true })
    }
    const treeDir = overlay?.kind === 'findInFiles' ? overlay.dir : undefined
    if (treeDir) {
      // Opened on a folder focused in the project tree: search inside it.
      setDir(treeDir)
      upd({ tab: 'directory' })
    } else setDir((d) => (d && root && d.startsWith(root) ? d : root))
    setSel(0)
    setMenu(null)
    setTimeout(() => (inputRef.current?.focus(), inputRef.current?.select()), 0)
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const err = regexError(q, o)

  // Debounced search.
  useEffect(() => {
    if (!open || !space || !q || err) {
      setHits([])
      setBusy(false)
      return
    }
    const id = ++reqId.current
    setBusy(true)
    const opts: Partial<SearchOptions> = {
      matchCase: o.matchCase,
      wholeWords: o.wholeWords,
      regex: o.regex,
      fileMask: o.maskOn ? o.mask : '',
      directory: o.tab === 'directory' ? dir : ''
    }
    const t = setTimeout(() => {
      api.fs.search(space.root, q, opts).then(
        (r) => {
          if (id !== reqId.current) return
          if (o.tab === 'scope' && o.scope === 'open') {
            const openSet = new Set(space.openFiles)
            r = r.filter((h) => openSet.has(h.path))
          }
          setHits(r)
          setSel(0)
          setBusy(false)
        },
        () => id === reqId.current && (setHits([]), setBusy(false))
      )
    }, 200)
    return () => clearTimeout(t)
  }, [open, q, o.matchCase, o.wholeWords, o.regex, o.maskOn, o.mask, o.tab, o.scope, dir, space?.root, err]) // eslint-disable-line react-hooks/exhaustive-deps

  const shown = useMemo(() => hits.slice(0, SHOW_CAP), [hits])
  const fileCount = useMemo(() => new Set(hits.map((h) => h.path)).size, [hits])
  const current = shown[sel] ?? null

  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${sel}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [sel])

  const close = useCallback(() => {
    setOverlay(null)
    setPinned(false)
  }, [setOverlay])

  const remember = () => {
    if (q.trim()) setHistory((h) => pushRecent(h, q))
    if (o.maskOn && o.mask.trim()) setMasks((m) => pushRecent(m, o.mask.trim()))
  }

  const openHit = (h: SearchHit | null, keepOpen = false) => {
    if (!h || !space) return
    remember()
    bus.emit('reveal', { spaceId: space.id, path: h.path, line: h.line })
    if (!keepOpen && !pinned) close()
  }

  // Close on outside click unless pinned.
  useEffect(() => {
    if (!open || pinned) return
    const onDown = (e: MouseEvent) => {
      if (boxRef.current && !boxRef.current.contains(e.target as Node)) close()
    }
    window.addEventListener('mousedown', onDown)
    return () => window.removeEventListener('mousedown', onDown)
  }, [open, pinned, close])

  const startDrag = (e: React.MouseEvent) => {
    if ((e.target as HTMLElement).closest('button,input,select')) return
    const rect = boxRef.current!.getBoundingClientRect()
    const dx = e.clientX - rect.left
    const dy = e.clientY - rect.top
    const move = (ev: MouseEvent) =>
      setPos({ x: Math.max(0, Math.min(window.innerWidth - 120, ev.clientX - dx)), y: Math.max(0, Math.min(window.innerHeight - 40, ev.clientY - dy)) })
    const up = () => (window.removeEventListener('mousemove', move), window.removeEventListener('mouseup', up))
    window.addEventListener('mousemove', move)
    window.addEventListener('mouseup', up)
  }

  const onKey = (e: React.KeyboardEvent) => {
    if (e.altKey && !e.metaKey && !e.ctrlKey) {
      const map: Record<string, keyof Persisted> = { KeyC: 'matchCase', KeyW: 'wholeWords', KeyX: 'regex', KeyM: 'multiline' }
      const k = map[e.code]
      if (k) {
        e.preventDefault()
        upd({ [k]: !o[k] } as Partial<Persisted>)
        return
      }
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      if (menu) setMenu(null)
      else close()
    } else if (e.key === 'ArrowDown') {
      e.preventDefault()
      setSel((s) => Math.min(s + 1, shown.length - 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setSel((s) => Math.max(s - 1, 0))
    } else if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault()
      setPinned(true)
      openHit(current, true)
    } else if (e.key === 'Enter' && !(o.multiline && e.shiftKey)) {
      e.preventDefault()
      openHit(current)
    }
  }

  const pickFolder = async () => {
    const p = await api.app.pickFolder()
    if (p) setDir(p)
  }

  if (!open) return null
  if (!space)
    return (
      <div ref={boxRef} className="fixed left-1/2 top-[15%] z-[60] -translate-x-1/2 rounded-md border border-border bg-popover px-4 py-3 text-sm text-muted-foreground shadow-2xl" onKeyDown={onKey}>
        Open a project first
      </div>
    )

  const style: React.CSSProperties = pos ? { left: pos.x, top: pos.y } : { left: '50%', top: '10%', transform: 'translateX(-50%)' }
  const lines = o.multiline ? Math.min(5, Math.max(2, q.split('\n').length)) : 1

  return (
    <div
      ref={boxRef}
      role="dialog"
      aria-label="Find in Files"
      style={style}
      onKeyDown={onKey}
      className="fixed z-[60] flex h-[min(720px,82vh)] w-[min(860px,94vw)] flex-col overflow-hidden rounded-md border border-border bg-popover text-[13px] shadow-2xl"
    >
      {/* Title bar */}
      <div onMouseDown={startDrag} className="flex cursor-move select-none items-center gap-2 px-3 py-1.5">
        <span className="font-semibold">Find in Files</span>
        {busy && <span className="text-[11px] text-muted-foreground">Searching…</span>}
        <div className="ml-auto flex items-center gap-1.5">
          <label className="flex items-center gap-1 text-xs text-muted-foreground">
            <input type="checkbox" checked={o.maskOn} onChange={(e) => upd({ maskOn: e.target.checked })} className="h-3 w-3 accent-primary" />
            File mask:
          </label>
          <div className="relative flex items-center">
            <input
              value={o.mask}
              disabled={!o.maskOn}
              onChange={(e) => upd({ mask: e.target.value })}
              className="h-6 w-28 rounded-l border border-border bg-background px-1.5 text-xs outline-none focus:border-primary disabled:opacity-50"
            />
            <button
              type="button"
              disabled={!o.maskOn}
              onClick={() => setMenu(menu === 'mask' ? null : 'mask')}
              className="flex h-6 w-5 items-center justify-center rounded-r border border-l-0 border-border bg-background disabled:opacity-50"
            >
              <ChevronDown className="h-3 w-3" />
            </button>
            {menu === 'mask' && (
              <div className="absolute right-0 top-7 z-10 max-h-60 w-40 overflow-auto rounded border border-border bg-popover py-1 shadow-lg">
                {masks.map((m) => (
                  <div key={m} onClick={() => (upd({ mask: m }), setMenu(null))} className="cursor-default px-2 py-0.5 text-xs hover:bg-primary/25">
                    {m}
                  </div>
                ))}
              </div>
            )}
          </div>
          <div className="relative">
            <button type="button" title="Filter search results" onClick={() => setMenu(menu === 'filter' ? null : 'filter')} className="rounded p-1 text-muted-foreground hover:bg-accent">
              <Filter className="h-3.5 w-3.5" />
            </button>
            {menu === 'filter' && (
              <div className="absolute right-0 top-7 z-10 w-44 rounded border border-border bg-popover py-1 text-xs shadow-lg">
                <div className="px-2 py-0.5 text-muted-foreground">Search in: Anywhere</div>
                <div onClick={() => (upd({ maskOn: false }), setMenu(null))} className="cursor-default px-2 py-0.5 hover:bg-primary/25">
                  Clear file mask
                </div>
              </div>
            )}
          </div>
          <button
            type="button"
            title={pinned ? 'Unpin window' : 'Pin window'}
            onClick={() => setPinned((p) => !p)}
            className={cn('rounded p-1 text-muted-foreground hover:bg-accent', pinned && 'bg-primary/30 text-foreground')}
          >
            <Pin className="h-3.5 w-3.5" />
          </button>
          {pinned && (
            <button type="button" title="Close" onClick={close} className="rounded p-1 text-muted-foreground hover:bg-accent">
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Search field */}
      <div className={cn('mx-3 flex items-start gap-1 rounded border bg-background px-1.5 py-1', err ? 'border-red-500' : 'border-border focus-within:border-primary')}>
        <div className="relative">
          <button type="button" title="Recent searches" onClick={() => setMenu(menu === 'history' ? null : 'history')} className="flex items-center pt-0.5 text-muted-foreground hover:text-foreground">
            <Search className="h-3.5 w-3.5" />
            <ChevronDown className="h-2.5 w-2.5" />
          </button>
          {menu === 'history' && (
            <div className="absolute left-0 top-6 z-10 max-h-64 w-80 overflow-auto rounded border border-border bg-popover py-1 shadow-lg">
              {history.length === 0 && <div className="px-2 py-0.5 text-xs text-muted-foreground">No recent searches</div>}
              {history.map((h) => (
                <div key={h} onClick={() => (setQ(h), setMenu(null), inputRef.current?.focus())} className="cursor-default truncate px-2 py-0.5 font-mono text-xs hover:bg-primary/25">
                  {h}
                </div>
              ))}
            </div>
          )}
        </div>
        <textarea
          ref={inputRef}
          rows={lines}
          value={q}
          spellCheck={false}
          onChange={(e) => setQ(o.multiline ? e.target.value : e.target.value.replace(/\n/g, ''))}
          className="min-w-0 flex-1 resize-none bg-transparent font-mono text-[13px] leading-5 outline-none"
        />
        <div className="flex items-center gap-0.5 pt-0.5">
          <Toggle on={o.multiline} title="New Line / Multiline (Alt+M)" onClick={() => upd({ multiline: !o.multiline })}>⏎</Toggle>
          <Toggle on={o.matchCase} title="Match Case (Alt+C)" onClick={() => upd({ matchCase: !o.matchCase })}>Cc</Toggle>
          <Toggle on={o.wholeWords} title="Words (Alt+W)" onClick={() => upd({ wholeWords: !o.wholeWords })}>W</Toggle>
          <Toggle on={o.regex} title="Regex (Alt+X)" onClick={() => upd({ regex: !o.regex })}>.*</Toggle>
        </div>
      </div>
      {err && <div className="mx-3 mt-0.5 truncate text-[11px] text-red-400">{err}</div>}

      {/* Scope tabs */}
      <div className="flex items-center gap-1 px-3 py-1.5 text-xs">
        {(
          [
            ['project', 'In Project'],
            ['directory', 'Directory'],
            ['scope', 'Scope']
          ] as const
        ).map(([k, label]) => (
          <button
            key={k}
            type="button"
            onClick={() => upd({ tab: k })}
            className={cn('rounded px-2 py-0.5 hover:bg-accent', o.tab === k ? 'bg-primary/30 text-foreground' : 'text-muted-foreground')}
          >
            {label}
          </button>
        ))}
        {o.tab === 'directory' && (
          <div className="ml-2 flex min-w-0 flex-1 items-center gap-1">
            <input value={dir} onChange={(e) => setDir(e.target.value)} className="h-6 min-w-0 flex-1 rounded border border-border bg-background px-1.5 font-mono text-[11px] outline-none focus:border-primary" />
            <button type="button" title="Choose directory" onClick={() => void pickFolder()} className="rounded p-1 text-muted-foreground hover:bg-accent">
              <Folder className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
        {o.tab === 'scope' && (
          <select
            value={o.scope}
            onChange={(e) => upd({ scope: e.target.value as Persisted['scope'] })}
            className="ml-2 h-6 rounded border border-border bg-background px-1 text-xs outline-none"
          >
            <option value="project">Project Files</option>
            <option value="open">Open Files</option>
          </select>
        )}
        {q && !err && (
          <span className="ml-auto whitespace-nowrap pl-2 text-muted-foreground">
            {hits.length > SHOW_CAP ? `${SHOW_CAP}+ matches in ${fileCount}+ files` : `${hits.length} match${hits.length === 1 ? '' : 'es'} in ${fileCount} file${fileCount === 1 ? '' : 's'}`}
          </span>
        )}
      </div>

      {/* Results */}
      <div ref={listRef} className="h-[38%] shrink-0 overflow-auto border-t border-border py-0.5">
        {!q && <div className="flex h-full items-center justify-center text-muted-foreground">Type search query to find in files</div>}
        {q && !err && !busy && hits.length === 0 && <div className="flex h-full items-center justify-center text-muted-foreground">Nothing found</div>}
        {shown.map((h, i) => (
          <div
            key={`${h.path}:${h.line}:${i}`}
            data-idx={i}
            onMouseDown={() => setSel(i)}
            onDoubleClick={() => openHit(h)}
            className={cn('flex cursor-default items-center gap-2 px-3 py-[1px] font-mono text-[12px]', i === sel ? 'bg-primary/30' : 'hover:bg-accent/50')}
          >
            <FileIcon name={basename(h.path)} />
            <span className="shrink-0 font-sans text-[12px]">{basename(h.path)}</span>
            <Highlighted text={h.text} col={h.column} len={h.length} path={h.path} />
            <span className="ml-auto shrink-0 pl-4 font-sans text-[11px] text-muted-foreground">
              {relPath(root, h.path)}:{h.line}
            </span>
          </div>
        ))}
        {hits.length > SHOW_CAP && <div className="px-3 py-1 text-xs text-muted-foreground">… more results not shown, refine your query</div>}
      </div>

      <Preview hit={current} root={root} />

      <div className="flex items-center gap-3 border-t border-border px-3 py-1 text-[11px] text-muted-foreground">
        <span>⏎ Open</span>
        <span>⌘⏎ Open in Find Window</span>
        <span>Alt+C / Alt+W / Alt+X toggle options</span>
      </div>
    </div>
  )
}
