import { FileIcon } from '@/components/FileIcon'
import { askConfirm } from '@/components/PromptHost'
import { bus } from '@/lib/bus'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { DiffEditor } from '@monaco-editor/react'
import { ChevronDown, ChevronRight, ChevronUp, ChevronsDownUp, ChevronsUpDown, Clock, Eye, File, Folder, HelpCircle, Maximize2, Minimize2, RefreshCw, Undo2 } from 'lucide-react'
import '@/lib/monaco'
import { api, cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Tip } from '@/components/ui/tooltip'
import { GhostTextarea } from '@/components/GhostTextarea'
import { allFolderIds, buildTree, checkState, toChange, type ChangeFile, type CheckState, type TreeNode } from './commitTree'
import { lineDiff, rollbackHunk, type Hunk } from '@shared/changeMarkers'
import { monaco } from '@/lib/monaco'
import { flushWrites } from '@/editor/EditorArea'
import { modKey } from '@/lib/platform'

const KIND_CLASS: Record<ChangeFile['kind'], string> = {
  modified: 'text-[#6897BB]',
  renamed: 'text-[#6897BB]',
  added: 'text-[#629755]',
  unversioned: 'text-[#D1675A]',
  deleted: 'text-[#8C8C8C] line-through'
}

const draftKey = (root: string) => `commitDraft:${root}`
const typedKey = (root: string) => `commitTyped:${root}`
/** Messages the user typed (committed or not), newest first — merged with git history for ⌘E. */
const loadTyped = (root: string): string[] => {
  try {
    return JSON.parse(localStorage.getItem(typedKey(root)) || '[]')
  } catch {
    return []
  }
}
const rememberTyped = (root: string, msg: string) => {
  const m = msg.trim()
  if (!m) return
  try {
    localStorage.setItem(typedKey(root), JSON.stringify([m, ...loadTyped(root).filter((x) => x !== m)].slice(0, 50)))
  } catch {
    /* storage unavailable */
  }
}
const loadDraft = (root: string) => {
  try {
    return localStorage.getItem(draftKey(root)) ?? ''
  } catch {
    return ''
  }
}
const saveDraft = (root: string, v: string) => {
  try {
    if (v) localStorage.setItem(draftKey(root), v)
    else localStorage.removeItem(draftKey(root))
  } catch {
    /* storage unavailable */
  }
}

export function CommitDialog() {
  const overlay = useApp((s) => s.overlay)
  const setOverlay = useApp((s) => s.setOverlay)
  const root = useApp((s) => s.spaces.find((x) => x.id === s.activeSpaceId)?.root ?? null)
  const open = overlay?.kind === 'commit' && !!root
  return (
    <Dialog open={open} onOpenChange={(o) => !o && setOverlay(null)}>
      {open && root && <CommitBody root={root} close={() => setOverlay(null)} />}
    </Dialog>
  )
}

function Check({ state, onChange }: { state: CheckState; onChange: (v: boolean) => void }) {
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = state === 'mixed'
  }, [state])
  return (
    <input
      ref={ref}
      type="checkbox"
      className="h-3.5 w-3.5 shrink-0 accent-primary"
      checked={state === true}
      onClick={(e) => e.stopPropagation()}
      onChange={() => onChange(state !== true)}
    />
  )
}

function CommitBody({ root, close }: { root: string; close: () => void }) {
  const toast = useApp((s) => s.toast)
  const [files, setFiles] = useState<ChangeFile[]>([])
  const [checked, setChecked] = useState<Set<string>>(new Set())
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())
  const [selected, setSelected] = useState<string | null>(null)
  const [message, setMessageRaw] = useState(() => loadDraft(root))
  const [author, setAuthor] = useState('')
  const [amend, setAmend] = useState(false)
  const [signOff, setSignOff] = useState(false)
  const [history, setHistory] = useState<string[]>([])
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyIdx, setHistoryIdx] = useState(0)
  const historyBox = useRef<HTMLDivElement>(null)
  // Click anywhere outside the history popup (and its button) closes it.
  useEffect(() => {
    if (!historyOpen) return
    const onDown = (e: PointerEvent) => {
      if (!historyBox.current?.contains(e.target as Node)) setHistoryOpen(false)
    }
    document.addEventListener('pointerdown', onDown, true)
    return () => document.removeEventListener('pointerdown', onDown, true)
  }, [historyOpen])
  // Remember whatever was typed when the dialog closes without committing.
  const typedRef = useRef('')
  typedRef.current = message
  useEffect(() => () => rememberTyped(root, typedRef.current), [root])
  const [showDiff, setShowDiff] = useState(true)
  /** the IDE's diff window: double-click a file to see its diff over the whole dialog (Esc returns). */
  const [bigDiff, setBigDiff] = useState(false)
  const [diff, setDiff] = useState<{ path: string; original: string; modified: string } | null>(null)
  const [pushMenu, setPushMenu] = useState(false)
  // Resizable panes (remembered): commit message height, diff height, Git options width.
  const [lay, setLayRaw] = useState<{ msgH: number; diffFrac: number; sideW: number }>(() => {
    try {
      return { msgH: 170, diffFrac: 0.35, sideW: 300, ...JSON.parse(localStorage.getItem('self_ide.commit.layout.v3') || '{}') }
    } catch {
      return { msgH: 170, diffFrac: 0.35, sideW: 300 }
    }
  })
  const setLay = (patch: Partial<typeof lay>) =>
    setLayRaw((cur) => {
      const next = { ...cur, ...patch }
      try {
        localStorage.setItem('self_ide.commit.layout.v3', JSON.stringify(next))
      } catch {
        /* ignore */
      }
      return next
    })
  // The top part always keeps room for the toolbar, some of the file list and the message.
  const bodyRef = useRef<HTMLDivElement>(null)
  const [bodyH, setBodyH] = useState(800)
  useEffect(() => {
    const el = bodyRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setBodyH(el.clientHeight))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  // Diff height is a share of the dialog (proportions survive resizing); the top part always
  // keeps the toolbar, at least ~4 rows of files, the message header and the message box.
  const MSG_MIN = 60
  const TREE_MIN = 90
  const topFixed = 32 + TREE_MIN + 28
  const msgH = Math.max(MSG_MIN, Math.min(lay.msgH, bodyH - topFixed - 140))
  const maxDiffH = Math.max(140, bodyH - topFixed - msgH)
  const diffH = Math.round(Math.min(maxDiffH, Math.max(140, lay.diffFrac * bodyH)))
  const topH = bodyH - (showDiff ? diffH : 28)
  /** Hunks left out of the commit per file (the IDE's per-change checkboxes in the diff). */
  const [excluded, setExcluded] = useState<Record<string, string[]>>({})
  const diffRef = useRef<monaco.editor.IStandaloneDiffEditor | null>(null)
  const pushRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!pushMenu) return
    const onDown = (e: MouseEvent) => !pushRef.current?.contains(e.target as Node) && setPushMenu(false)
    document.addEventListener('mousedown', onDown, true)
    return () => document.removeEventListener('mousedown', onDown, true)
  }, [pushMenu])
  const [busy, setBusy] = useState(false)
  const known = useRef<Set<string>>(new Set())

  const setMessage = (v: string) => {
    setMessageRaw(v)
    saveDraft(root, v)
  }

  const refresh = useCallback(async () => {
    try {
      const st = await api.git.status(root)
      const next = st.files.map(toChange)
      setFiles(next)
      setChecked((prev) => {
        const s = new Set<string>()
        for (const f of next) {
          if (known.current.has(f.path) ? prev.has(f.path) : !f.untracked) s.add(f.path)
        }
        known.current = new Set(next.map((f) => f.path))
        return s
      })
      setSelected((cur) => (cur && next.some((f) => f.path === cur) ? cur : next[0]?.path ?? null))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }, [root, toast])

  useEffect(() => {
    // Edits are written as you type; flush the last ones so git sees everything.
    void flushWrites(root + '/').then(() => refresh())
    const merge = (git: string[]) => setHistory([...new Set([...loadTyped(root), ...git.map((m) => m.trim())])].filter(Boolean))
    void api.git.messageHistory(root).then(merge, () => merge([]))
  }, [root, refresh])

  const tracked = useMemo(() => files.filter((f) => !f.untracked), [files])
  const untracked = useMemo(() => files.filter((f) => f.untracked), [files])
  const groups = useMemo(
    () =>
      [
        { id: 'changes', name: 'Changes', files: tracked },
        { id: 'unversioned', name: 'Unversioned Files', files: untracked }
      ]
        .filter((g) => g.files.length)
        .map((g) => ({ ...g, tree: buildTree(g.id, g.files), paths: g.files.map((f) => f.path) })),
    [tracked, untracked]
  )
  // Order used by prev/next navigation (tree order).
  const ordered = useMemo(() => {
    const out: string[] = []
    const walk = (ns: TreeNode[]) => ns.forEach((n) => (n.file ? out.push(n.file.path) : walk(n.children)))
    groups.forEach((g) => walk(g.tree))
    return out
  }, [groups])

  const [diffTick, setDiffTick] = useState(0)
  const [diffReady, setDiffReady] = useState(0)
  useEffect(() => {
    if (!showDiff || !selected) return setDiff(null)
    const f = files.find((x) => x.path === selected)
    if (!f) return
    let alive = true
    Promise.all([api.git.diff(root, f.path, true), api.git.diff(root, f.path, false)])
      .then(([head, work]) => ({ original: head.original, modified: work.modified }))
      .then((d) => alive && setDiff({ path: f.path, original: f.untracked ? '' : d.original, modified: f.kind === 'deleted' ? '' : d.modified }))
      .catch((e) => alive && toast(errMsg(e), 'error'))
    return () => {
      alive = false
    }
  }, [root, selected, showDiff, files, toast, diffTick])

  const toggle = (paths: string[], v: boolean) =>
    setChecked((prev) => {
      const s = new Set(prev)
      paths.forEach((p) => (v ? s.add(p) : s.delete(p)))
      return s
    })
  const toggleCollapse = (id: string) =>
    setCollapsed((prev) => {
      const s = new Set(prev)
      if (s.has(id)) s.delete(id)
      else s.add(id)
      return s
    })

  const selectedPaths = files.filter((f) => checked.has(f.path)).map((f) => f.path)
  const canCommit = !busy && !!message.trim() && (selectedPaths.length > 0 || amend)

  const setAmendOn = (v: boolean) => {
    setAmend(v)
    if (v && !message.trim() && history[0]) setMessage(history[0])
  }

  const rollback = async () => {
    const paths = selected && !selectedPaths.length ? [selected] : selectedPaths
    if (!paths.length) return
    if (!(await askConfirm('Rollback', `Rollback changes in ${paths.length} file${paths.length === 1 ? '' : 's'}?\nUnversioned files will be moved to Trash.`, 'Rollback'))) return
    try {
      await api.git.discard(root, paths)
      await refresh()
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  // ---- Per-change checkboxes (include in commit) and »» (revert the change in the file) ----
  const hunkKey = (h: Hunk) => `${h.oStart}:${h.oEnd}:${h.mStart}:${h.mEnd}`
  const hunks = useMemo(() => (diff ? lineDiff(diff.original.split('\n'), diff.modified.split('\n')) : []), [diff])
  const hunksRef = useRef<Hunk[]>([])
  hunksRef.current = hunks
  const diffPathRef = useRef<string | null>(null)
  diffPathRef.current = diff?.path ?? null
  const modLine = (h: Hunk) => Math.max(h.mStart === h.mEnd ? h.mStart : h.mStart + 1, 1)
  const origLine = (h: Hunk) => Math.max(h.oStart === h.oEnd ? h.oStart : h.oStart + 1, 1)
  const decos = useRef<{ mod?: monaco.editor.IEditorDecorationsCollection; orig?: monaco.editor.IEditorDecorationsCollection }>({})
  useEffect(() => {
    const de = diffRef.current
    if (!de || !diff) return
    const ex = new Set(excluded[diff.path] ?? [])
    decos.current.mod ??= de.getModifiedEditor().createDecorationsCollection()
    decos.current.orig ??= de.getOriginalEditor().createDecorationsCollection()
    decos.current.mod.set(
      hunks.map((h) => ({ range: new monaco.Range(modLine(h), 1, modLine(h), 1), options: { glyphMarginClassName: ex.has(hunkKey(h)) ? 'cm-include-off' : 'cm-include-on', glyphMarginHoverMessage: { value: ex.has(hunkKey(h)) ? 'Not included in the commit — click to include' : 'Included in the commit — click to leave out' } } }))
    )
    decos.current.orig.set(hunks.map((h) => ({ range: new monaco.Range(origLine(h), 1, origLine(h), 1), options: { glyphMarginClassName: 'cm-revert', glyphMarginHoverMessage: { value: 'Revert this change in the file (»)' } } })))
  }, [diff, hunks, excluded, diffReady]) // eslint-disable-line react-hooks/exhaustive-deps

  const toggleHunk = (h: Hunk) => {
    const path = diffPathRef.current
    if (!path) return
    setExcluded((cur) => {
      const set = new Set(cur[path] ?? [])
      const k = hunkKey(h)
      if (set.has(k)) set.delete(k)
      else set.add(k)
      return { ...cur, [path]: [...set] }
    })
    setChecked((prev) => new Set(prev).add(path))
  }
  const revertHunk = async (h: Hunk) => {
    const d = diffRefData.current
    if (!d) return
    const next = rollbackHunk(d.original.split('\n'), d.modified.split('\n'), h).join('\n')
    try {
      await api.fs.write(`${root}/${d.path}`, next)
      setExcluded((cur) => ({ ...cur, [d.path]: [] }))
      setDiffTick((t) => t + 1)
      void refresh()
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }
  const diffRefData = useRef(diff)
  diffRefData.current = diff
  const onDiffMount = (de: monaco.editor.IStandaloneDiffEditor) => {
    diffRef.current = de
    decos.current = {}
    const hit = (line: number, which: 'm' | 'o') => hunksRef.current.find((h) => (which === 'm' ? modLine(h) : origLine(h)) === line)
    de.getModifiedEditor().onMouseDown((e) => {
      if (e.target.type !== monaco.editor.MouseTargetType.GUTTER_GLYPH_MARGIN || !e.target.position) return
      const h = hit(e.target.position.lineNumber, 'm')
      if (h) toggleHunkRef.current(h)
    })
    de.getOriginalEditor().onMouseDown((e) => {
      if (e.target.type !== monaco.editor.MouseTargetType.GUTTER_GLYPH_MARGIN || !e.target.position) return
      const h = hit(e.target.position.lineNumber, 'o')
      if (h) void revertHunkRef.current(h)
    })
    setDiffReady((n) => n + 1) // draw the checkboxes now that the diff editor exists
  }
  const toggleHunkRef = useRef(toggleHunk)
  toggleHunkRef.current = toggleHunk
  const revertHunkRef = useRef(revertHunk)
  revertHunkRef.current = revertHunk
  const partialPaths = new Set(Object.entries(excluded).filter(([, v]) => v.length).map(([k]) => k))

  /** Content to commit for files with left-out changes: working text minus those hunks. */
  const partialContents = async (paths: string[]): Promise<Record<string, string> | undefined> => {
    const out: Record<string, string> = {}
    for (const p of paths) {
      const ex = new Set(excluded[p] ?? [])
      if (!ex.size) continue
      const [head, work] = await Promise.all([api.git.diff(root, p, true), api.git.diff(root, p, false)])
      const base = head.original.split('\n')
      let lines = work.modified.split('\n')
      const hs = lineDiff(base, lines).filter((h) => ex.has(hunkKey(h)))
      for (const h of hs.sort((a, b) => b.mStart - a.mStart)) lines = rollbackHunk(base, lines, h)
      out[p] = lines.join('\n')
    }
    return Object.keys(out).length ? out : undefined
  }

  const doCommit = async (push: boolean) => {
    if (!canCommit) return
    setBusy(true)
    setPushMenu(false)
    rememberTyped(root, message)
    const msg = message
    const paths = selectedPaths
    const partial = await partialContents(paths).catch(() => undefined)
    // Close right away; git (and its hooks) run in the background. The draft stays until success.
    close()
    try {
      const res = await api.git.commitWith(root, msg, { amend, signOff, author: author.trim() || undefined, paths, push: false, partial })
      bus.emit('gitChanged', { spaceId: '' }) // commits don't touch working files, so the FS watcher won't fire
      saveDraft(root, '')
      toast(`Committed ${res.split('\n')[0].slice(0, 7)} · ${paths.length} file${paths.length === 1 ? '' : 's'}`)
      if (push) useApp.getState().setOverlay({ kind: 'push' })
    } catch (e) {
      toast(`Commit failed: ${errMsg(e)}`, 'error')
    }
  }

  const step = (d: 1 | -1) => {
    if (!ordered.length) return
    const i = selected ? ordered.indexOf(selected) : -1
    setSelected(ordered[(i + d + ordered.length) % ordered.length])
  }

  const renderNode = (n: TreeNode, depth: number) => {
    const pad = { paddingLeft: 8 + depth * 16 }
    if (n.file) {
      const f = n.file
      const dir = f.path.includes('/') ? f.path.slice(0, f.path.lastIndexOf('/')) : ''
      return (
        <div
          key={n.id}
          style={pad}
          className={cn('flex h-[22px] cursor-default items-center gap-1.5 pr-2', selected === f.path ? 'bg-primary/30' : 'hover:bg-accent/60')}
          onClick={() => setSelected(f.path)}
          onDoubleClick={() => (setSelected(f.path), setShowDiff(true), setBigDiff(true))}
        >
          <span className="w-3.5" />
          <Check state={checked.has(f.path) && partialPaths.has(f.path) ? 'mixed' : checked.has(f.path)} onChange={(v) => (toggle([f.path], v), setExcluded((c) => ({ ...c, [f.path]: [] })))} />
          <FileIcon name={n.name} />
          <span className={cn('truncate', KIND_CLASS[f.kind])}>{n.name}</span>
          {depth === 1 && dir && <span className="truncate text-xs text-muted-foreground">{dir}</span>}
        </div>
      )
    }
    const isOpen = !collapsed.has(n.id)
    return (
      <div key={n.id}>
        <div style={pad} className="flex h-[22px] cursor-default items-center gap-1.5 pr-2 hover:bg-accent/60" onClick={() => toggleCollapse(n.id)}>
          {isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0" />}
          <Check state={checkState(n.paths, checked)} onChange={(v) => toggle(n.paths, v)} />
          <Folder className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate">{n.name}</span>
          <span className="text-xs text-muted-foreground">{n.paths.length} file{n.paths.length === 1 ? '' : 's'}</span>
        </div>
        {isOpen && n.children.map((c) => renderNode(c, depth + 1))}
      </div>
    )
  }

  const iconBtn = (title: string, Icon: typeof Eye, onClick: () => void, active?: boolean) => (
    <Tip content={title}>
      <button className={cn('rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground', active && 'bg-accent text-foreground')} onClick={onClick}>
        <Icon className="h-4 w-4" />
      </button>
    </Tip>
  )

  return (
    <DialogContent
      className="flex h-[92vh] w-[94vw] max-w-none flex-col overflow-hidden p-0 text-[13px]"
      onEscapeKeyDown={(e) => {
        if (bigDiff) {
          e.preventDefault()
          setBigDiff(false)
        }
      }}
      onKeyDown={(e) => {
        // ⌘E — Commit Message History (IDE keymap), keyboard-navigable.
        if (modKey(e) && !e.shiftKey && e.code === 'KeyE') {
          e.preventDefault()
          setHistoryIdx(0)
          setHistoryOpen((v) => !v && history.length > 0)
          return
        }
        if (historyOpen && ['ArrowDown', 'ArrowUp', 'Enter', 'Escape'].includes(e.key) && !e.metaKey) {
          e.preventDefault()
          e.stopPropagation()
          if (e.key === 'ArrowDown') setHistoryIdx((i) => Math.min(i + 1, history.length - 1))
          else if (e.key === 'ArrowUp') setHistoryIdx((i) => Math.max(i - 1, 0))
          else if (e.key === 'Escape') setHistoryOpen(false)
          else if (history[historyIdx]) {
            setMessage(history[historyIdx])
            setHistoryOpen(false)
          }
          return
        }
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          void doCommit(false)
        }
      }}
    >
      <div className="flex h-10 shrink-0 items-center border-b border-border px-4">
        <DialogTitle className="text-[13px] font-semibold">Commit Changes</DialogTitle>
      </div>

      <div ref={bodyRef} className="flex min-h-0 flex-1 flex-col">
        {/* overflow-hidden: the message box must never spill over the diff. */}
        <div className="flex min-h-0 flex-1 overflow-hidden">
          {/* Left: changes tree + message */}
          <div className="flex min-w-0 flex-1 flex-col border-r border-border">
            <div className="flex h-8 shrink-0 items-center gap-0.5 border-b border-border px-2">
              {iconBtn('Show Diff', Eye, () => setShowDiff((v) => !v), showDiff)}
              {iconBtn('Rollback…', Undo2, () => void rollback())}
              {iconBtn('Refresh', RefreshCw, () => void refresh())}
              <span className="mx-1 h-4 w-px bg-border" />
              {iconBtn('Expand All', ChevronsUpDown, () => setCollapsed(new Set()))}
              {iconBtn('Collapse All', ChevronsDownUp, () => setCollapsed(new Set(['changes', 'unversioned', ...groups.flatMap((g) => allFolderIds(g.tree))])))}
              <span className="ml-3 text-xs text-muted-foreground">
                Changelist: <span className="text-foreground">Changes</span>
              </span>
            </div>
            <div className="min-h-0 flex-1 overflow-auto py-1" style={{ minHeight: TREE_MIN }}>
              {!groups.length && <div className="p-4 text-muted-foreground">No changes</div>}
              {groups.map((g) => {
                const isOpen = !collapsed.has(g.id)
                return (
                  <div key={g.id}>
                    <div className="flex h-[22px] cursor-default items-center gap-1.5 px-2 hover:bg-accent/60" onClick={() => toggleCollapse(g.id)}>
                      {isOpen ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                      <Check state={checkState(g.paths, checked)} onChange={(v) => toggle(g.paths, v)} />
                      <span className="font-medium">{g.name}</span>
                      <span className="text-xs text-muted-foreground">
                        {g.files.length} file{g.files.length === 1 ? '' : 's'}
                      </span>
                    </div>
                    {isOpen && g.tree.map((n) => renderNode(n, 1))}
                  </div>
                )
              })}
            </div>
            <Splitter axis="y" start={() => msgH} onDrag={(h0, d) => setLay({ msgH: Math.max(MSG_MIN, Math.min(topH - topFixed, h0 - d)) })} />
            <div className="flex shrink-0 flex-col">
              <div ref={historyBox} className="relative flex h-7 items-center justify-between px-2">
                <span className="text-xs text-muted-foreground">Commit Message</span>
                <Tip content="Commit Message History (⌘E)">
                  <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-40" disabled={!history.length} onClick={() => setHistoryOpen((v) => !v)}>
                    <Clock className="h-3.5 w-3.5" />
                  </button>
                </Tip>
                {historyOpen && (
                  // Right above the message field, from its left edge (the IDE).
                  <div className="absolute bottom-0 left-1 z-20 max-h-72 w-max min-w-[320px] max-w-[calc(100%-8px)] overflow-auto rounded-lg border border-border bg-panel p-1 shadow-2xl">
                    {history.map((m, i) => (
                      <div
                        key={i}
                        ref={(el) => i === historyIdx && el?.scrollIntoView({ block: 'nearest' })}
                        onMouseMove={() => setHistoryIdx(i)}
                        className={cn('cursor-default truncate rounded px-3 py-1 font-mono text-[13px]', i === historyIdx ? 'bg-primary text-primary-foreground' : 'hover:bg-accent')}
                        title={m}
                        onClick={() => {
                          setMessage(m)
                          setHistoryOpen(false)
                        }}
                      >
                        {m.split('\n')[0]}
                      </div>
                    ))}
                  </div>
                )}
              </div>
              <GhostTextarea
                autoFocus
                kind="commit"
                scope="forms"
                wrapperClassName="flex flex-col"
                ghostContext={checked.size ? `Changed files: ${[...checked].slice(0, 30).join(', ')}\nCommit message:` : undefined}
                value={message}
                onChange={(e) => setMessage(e.target.value)}
                placeholder="Commit Message"
                spellCheck={false}
                style={{ height: msgH }}
                className="resize-none border-0 bg-background px-3 py-2 font-mono text-[13px] outline-none placeholder:text-muted-foreground"
              />
            </div>
          </div>

          <Splitter axis="x" start={() => lay.sideW} onDrag={(w0, d) => setLay({ sideW: Math.min(600, Math.max(200, w0 - d)) })} />
          {/* Right: Git options */}
          <div className="flex shrink-0 flex-col gap-3 p-3" style={{ width: lay.sideW }}>
            <div className="text-xs font-semibold text-muted-foreground">Git</div>
            <label className="flex flex-col gap-1">
              <span className="text-xs">Author:</span>
              <Input value={author} onChange={(e) => setAuthor(e.target.value)} placeholder="Default" />
            </label>
            <label className="flex items-center gap-2">
              <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={amend} onChange={(e) => setAmendOn(e.target.checked)} />
              Amend commit
            </label>
            <label className="flex items-center gap-2">
              <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={signOff} onChange={(e) => setSignOff(e.target.checked)} />
              Sign-off commit
            </label>
          </div>
        </div>

        {/* Diff */}
        {showDiff && <Splitter axis="y" start={() => diffH} onDrag={(h0, d) => setLay({ diffFrac: Math.min(maxDiffH, Math.max(140, h0 - d)) / Math.max(1, bodyH) })} />}
        <div className={cn('flex shrink-0 flex-col border-t border-border', bigDiff && showDiff && 'fixed inset-0 z-20 rounded-lg border bg-panel')} style={showDiff && !bigDiff ? { height: diffH } : undefined}>
          <div className="flex h-7 shrink-0 items-center gap-1 px-2">
            <button className="flex items-center gap-1 text-xs font-medium" onClick={() => setShowDiff((v) => !v)}>
              {showDiff ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
              Diff
            </button>
            {showDiff && (
              <>
                {iconBtn('Previous File', ChevronUp, () => step(-1))}
                {iconBtn('Next File', ChevronDown, () => step(1))}
                <span className="truncate text-xs text-muted-foreground">{selected}</span>
                {hunks.length > 0 && (
                  <span className="ml-auto shrink-0 text-xs text-muted-foreground">
                    {hunks.length} difference{hunks.length === 1 ? '' : 's'}
                    {diff && (excluded[diff.path]?.length ?? 0) > 0 && ` · ${excluded[diff.path].length} left out`} · ☑ include · » revert
                  </span>
                )}
                <span className={cn('shrink-0', hunks.length === 0 && 'ml-auto')}>{iconBtn(bigDiff ? 'Back to the commit (Esc)' : 'Open in a large window (double-click a file)', bigDiff ? Minimize2 : Maximize2, () => setBigDiff((v) => !v), bigDiff)}</span>
              </>
            )}
          </div>
          {showDiff && (
            <div className="min-h-0 flex-1">
              {diff ? (
                <DiffEditor
                  theme="darcula"
                  original={diff.original}
                  modified={diff.modified}
                  originalModelPath={`commit-orig://${diff.path}`}
                  modifiedModelPath={`commit-mod://${diff.path}`}
                  onMount={onDiffMount}
                  options={{ readOnly: true, renderSideBySide: true, glyphMargin: true, minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false, automaticLayout: true }}
                />
              ) : (
                <div className="p-4 text-muted-foreground">Select a file to see its changes</div>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Footer */}
      <div className="flex h-12 shrink-0 items-center gap-2 border-t border-border px-4">
        <Tip
          side="top"
          content={
            <div className="space-y-0.5 text-xs">
              <div>⌘⏎ — Commit</div>
              <div>Esc — Cancel</div>
              <div>Click a file to show its diff; checkboxes choose what is committed</div>
            </div>
          }
        >
          <HelpCircle className="h-4 w-4 text-muted-foreground" />
        </Tip>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" onClick={close}>
            Cancel
          </Button>
          <div ref={pushRef} className="relative flex">
            <Button className="rounded-r-none" disabled={!canCommit} onClick={() => void doCommit(false)}>
              Commit
            </Button>
            <Button className="rounded-l-none border-l border-black/20 px-1.5" disabled={!canCommit} onClick={() => setPushMenu((v) => !v)} aria-label="More commit actions">
              <ChevronDown className="h-4 w-4" />
            </Button>
            {pushMenu && (
              <div className="absolute bottom-10 right-0 z-[60] w-48 rounded-md border border-border bg-panel py-1 shadow-xl">
                <div className="cursor-default px-3 py-1 hover:bg-accent" onClick={() => void doCommit(true)}>
                  Commit and Push…
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </DialogContent>
  )
}

/**
 * Drag handle between panes. start() is read when the drag begins; onDrag(startValue, delta)
 * gets the total pointer movement since then (so fast drags never drift or stall).
 */
function Splitter({ axis, start, onDrag }: { axis: 'x' | 'y'; start(): number; onDrag(startValue: number, delta: number): void }) {
  return (
    <div
      className={cn('relative z-10 shrink-0 bg-border hover:bg-primary', axis === 'x' ? 'w-px cursor-col-resize before:absolute before:inset-y-0 before:-left-1.5 before:w-3' : 'h-px cursor-row-resize before:absolute before:inset-x-0 before:-top-1.5 before:h-3')}
      onPointerDown={(e) => {
        e.preventDefault()
        const origin = axis === 'x' ? e.clientX : e.clientY
        const v0 = start()
        document.body.style.cursor = axis === 'x' ? 'col-resize' : 'row-resize'
        const move = (ev: PointerEvent) => onDrag(v0, (axis === 'x' ? ev.clientX : ev.clientY) - origin)
        const up = () => {
          document.body.style.cursor = ''
          window.removeEventListener('pointermove', move)
          window.removeEventListener('pointerup', up)
        }
        window.addEventListener('pointermove', move)
        window.addEventListener('pointerup', up)
      }}
    />
  )
}
