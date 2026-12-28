import { FileIcon, fileNameClass } from '@/components/FileIcon'
import { askConfirm } from '@/components/PromptHost'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown, ChevronRight, File, FilePlus, Folder, FolderOpen, RefreshCw, Search } from 'lucide-react'
import type { DirEntry, GitFileStatus } from '@shared/types'
import { api, basename, cn, errMsg, relPath } from '@/lib/utils'
import { useApp, type Space } from '@/store/app'
import { Button } from '@/components/ui/button'
import { askConfirmWithCheckbox, askCopyMove, askNewFile, askText } from '@/components/PromptHost'
import { bus } from '@/lib/bus'
import { modKey } from '@/lib/platform'

const STATUS_COLOR: Record<string, string> = { '!': 'text-[#A0A033]',  M: 'text-[#6897BB]', A: 'text-success', '?': 'text-[#D1675A]', D: 'text-muted-foreground line-through', R: 'text-[#6897BB]' }

function statusOf(files: GitFileStatus[], root: string, path: string) {
  const rel = relPath(root, path)
  const f = files.find((x) => x.path === rel)
  if (!f) return ''
  return f.workingDir === '?' ? '?' : f.workingDir.trim() || f.index.trim()
}

/** Project-tree clipboard (⌘C / ⌘X) shared by all projects. */
let treeClip: { paths: string[]; op: 'copy' | 'cut'; change: number } | null = null

/** Undoable tree operations (⌘Z in the tree), newest last, per project. */
type TreeOp =
  | { kind: 'copy' | 'create'; label: string; created: string }
  | { kind: 'move' | 'rename'; label: string; from: string; to: string }
  | { kind: 'delete'; label: string; from: string; trashed: string }
  | { kind: 'batch'; label: string; ops: TreeOp[] }
const undoStacks = new Map<string, TreeOp[]>()

const GIT_ADD_KEY = 'self_ide.gitAddNewFiles' // 'always' | 'never' | unset = ask

/** the IDE's "Add File to Git?" after a new file appears in a repository. */
async function offerGitAdd(root: string, path: string) {
  let pref: string | null = null
  try {
    pref = localStorage.getItem(GIT_ADD_KEY)
  } catch {
    /* ignore */
  }
  if (pref === 'never') return
  const st = await api.git.status(root).catch(() => null)
  const rel = relPath(root, path)
  if (!st?.isRepo || !st.files.some((f) => f.workingDir === '?' && (f.path === rel || rel.startsWith(f.path.replace(/\/$/, '') + '/') || f.path.startsWith(rel + '/')))) return
  let remember = false
  const add =
    pref === 'always' ||
    (await askConfirmWithCheckbox(
      'Add File to Git',
      `Do you want to add the following file to Git?\n${path.replace(/^\/Users\/[^/]+/, '~')}\n\nIf you choose Cancel, you can still add it later manually.`,
      'Add',
      "Don't ask again",
      (v) => (remember = v)
    ))
  if (remember) {
    try {
      localStorage.setItem(GIT_ADD_KEY, add ? 'always' : 'never')
    } catch {
      /* ignore */
    }
  }
  if (add) await api.git.stage(root, [rel]).then(() => bus.emit('gitChanged', { spaceId: '' }), () => {})
}

/** Selection and expanded folders survive hiding the Project tool window (⌘1). */
const memory = new Map<string, { selected: string | null; expanded: Set<string> }>()
const focusedDirOf = new Map<string, () => string | null>()

/** The folder selected in a project tree that has keyboard focus (⇧⌘F then searches inside it). */
export function focusedTreeDir(): string | null {
  for (const f of focusedDirOf.values()) {
    const d = f()
    if (d) return d
  }
  return null
}

export function FileTree({ space }: { space: Space }) {
  const [children, setChildren] = useState<Record<string, DirEntry[]>>({})
  const [expanded, setExpanded] = useState<Set<string>>(() => memory.get(space.id)?.expanded ?? new Set([space.root]))
  const [gitFiles, setGitFiles] = useState<GitFileStatus[]>([])
  const [ignored, setIgnored] = useState<string[]>([])
  const [selected, setSelected] = useState<string | null>(() => memory.get(space.id)?.selected ?? null)
  const [ctx, setCtx] = useState<{ x: number; y: number; path: string } | null>(null)
  /** Shift+arrow range: extra rows selected together with `selected` (empty = single selection). */
  const [range, setRange] = useState<string[]>([])
  const anchorRef = useRef<string | null>(null)
  const select = (p: string | null) => {
    setSelected(p)
    setRange([])
    anchorRef.current = p
  }
  const selection = (): string[] => (range.length ? range : selected ? [selected] : [])
  const { openFile, toast } = useApp()
  const dirtyMap = useApp((s) => s.dirty)
  const vsHeadMap = useApp((s) => s.vsHead)
  const boxRef = useRef<HTMLDivElement>(null)
  useEffect(() => void memory.set(space.id, { selected, expanded }), [space.id, selected, expanded])
  const focusedDir = useRef<() => string | null>(() => null)
  focusedDir.current = () => (selected && boxRef.current?.contains(document.activeElement) && isDirPath(selected) ? selected : null)
  useEffect(() => {
    focusedDirOf.set(space.id, () => focusedDir.current())
    return () => void focusedDirOf.delete(space.id)
  }, [space.id])
  // ⌘1: keyboard focus on the tree, on the previously selected row (or the project root).
  useEffect(
    () =>
      bus.on('focusProjectTree', (p) => {
        if (p.spaceId !== space.id) return
        setSelected((cur) => cur ?? space.root)
        boxRef.current?.focus()
      }),
    [space.id, space.root]
  )
  const menuRef = useRef<HTMLDivElement>(null)

  // Close the menu on any outside press. No click-catching overlay: it used to swallow the next
  // right-click, so the menu did not open on another row.
  useEffect(() => {
    if (!ctx) return
    const off = (e: Event) => { if (!menuRef.current?.contains(e.target as Node)) setCtx(null) }
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setCtx(null)
    window.addEventListener('mousedown', off, true)
    window.addEventListener('keydown', esc, true)
    window.addEventListener('blur', off)
    return () => {
      window.removeEventListener('mousedown', off, true)
      window.removeEventListener('keydown', esc, true)
      window.removeEventListener('blur', off)
    }
  }, [ctx])

  const load = useCallback(async (dir: string) => {
    try {
      const list = await api.fs.list(dir)
      setChildren((c) => ({ ...c, [dir]: list }))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }, [toast])

  const refreshGit = useCallback(() => {
    api.git.status(space.root).then((s) => setGitFiles(s.files), () => {})
    api.git.ignored(space.root).then(setIgnored, () => {})
  }, [space.root])
  const isIgnored = (path: string) => {
    const rel = relPath(space.root, path)
    return ignored.some((i) => (i.endsWith('/') ? rel === i.slice(0, -1) || rel.startsWith(i) : rel === i))
  }

  useEffect(() => {
    void load(space.root)
    void refreshGit()
  }, [space.root, load, refreshGit])

  // Live updates from the file watcher: reload only the affected directory.
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | null = null
    const pending = new Set<string>()
    return api.on.fs((e) => {
      if (e.root !== space.root) return
      const dir = e.path.slice(0, e.path.lastIndexOf('/'))
      pending.add(dir)
      if (t) clearTimeout(t)
      t = setTimeout(() => {
        pending.forEach((d) => (d === space.root || expanded.has(d)) && void load(d))
        pending.clear()
        void refreshGit()
      }, 200)
    })
  }, [space.root, expanded, load, refreshGit])

  const toggle = (dir: string) => {
    const next = new Set(expanded)
    if (next.has(dir)) next.delete(dir)
    else {
      next.add(dir)
      if (!children[dir]) void load(dir)
    }
    setExpanded(next)
  }

  const isDirPath = (p: string) => p === space.root || !!children[p] || Object.values(children).some((l) => l.some((e) => e.path === p && e.isDir))
  const parentOf = (p: string) => p.slice(0, p.lastIndexOf('/'))

  /** New File popup: the type list includes Directory, so one entry point creates both. */
  const create = async (at: string | null = selected) => {
    const base = !at ? space.root : isDirPath(at) ? at : parentOf(at)
    const res = await askNewFile()
    if (!res) return
    try {
      const p = `${base}/${res.name}`
      const dir = parentOf(p)
      if (dir !== base) await api.fs.create(dir, true).catch(() => {})
      await api.fs.create(p, res.isDir)
      if (res.pkg) await api.fs.create(`${p}/__init__.py`, false)
      pushUndo({ kind: 'create', label: `Create ${basename(p)}`, created: p })
      await load(base)
      setExpanded((x) => new Set(x).add(base))
      setSelected(p)
      if (!res.isDir) {
        openFile(space.id, p)
        void offerGitAdd(space.root, p)
      }
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const pushUndo = (op: TreeOp) => {
    const st = undoStacks.get(space.id) ?? []
    undoStacks.set(space.id, [...st.slice(-49), op])
  }

  /** Folder a paste/new file goes to: the selected folder, or the folder holding the selected file.
   *  A folder pasted while it is itself selected goes next to it (its parent), not inside itself. */
  const targetDir = (clip: string[] = []) => {
    if (!selected) return space.root
    if (clip.includes(selected) && selected !== space.root) return parentOf(selected)
    return isDirPath(selected) ? selected : parentOf(selected)
  }

  /** ⌘V. The system clipboard wins: files copied in Finder or another app are pasted (after a
   *  confirmation); the tree's own ⌘C/⌘X is used only while nothing else wrote the clipboard since. */
  const paste = async () => {
    const sys = await api.fs.clipboardFiles().catch(() => null)
    const external = sys && (!treeClip || sys.change !== treeClip.change)
    if (external) {
      treeClip = null
      const paths = (sys.paths ?? []).filter(Boolean)
      if (!paths.length) return toast('The clipboard holds no files to paste')
      const target = targetDir()
      const names = paths.map(basename)
      const ok = await askConfirm('Paste', `Paste ${paths.length === 1 ? `"${names[0]}"` : `${paths.length} items`} into\n${target.replace(/^\/Users\/[^/]+/, '~')}?`, 'Paste')
      boxRef.current?.focus()
      if (!ok) return
      const done: TreeOp[] = []
      for (const src of paths) {
        let dst = `${target}/${basename(src)}`
        for (let n = 1; await api.fs.exists(dst).catch(() => false); n++) {
          const b = basename(src)
          const dot = b.lastIndexOf('.')
          dst = `${target}/${dot > 0 ? `${b.slice(0, dot)} copy${n > 1 ? ` ${n}` : ''}${b.slice(dot)}` : `${b} copy${n > 1 ? ` ${n}` : ''}`}`
        }
        try {
          await api.fs.copy(src, dst)
          done.push({ kind: 'copy', label: 'Paste', created: dst })
        } catch (e) {
          toast(errMsg(e), 'error')
        }
      }
      if (done.length) pushUndo(done.length === 1 ? done[0] : { kind: 'batch', label: `Paste ${done.length} items`, ops: done })
      await load(target).catch(() => {})
      setExpanded((x) => new Set(x).add(target))
      if (done[0]?.kind === 'copy') select(done[0].created)
      return
    }
    if (!treeClip) return
    const clip = treeClip
    const target = targetDir(clip.paths)
    const done: TreeOp[] = []
    for (const src of clip.paths) {
      const res = await askCopyMove(clip.op === 'copy' ? 'copy' : 'move', src, target)
      boxRef.current?.focus()
      if (!res) break
      const dst = `${res.dir}/${clip.op === 'copy' ? res.name : basename(src)}`
      if (dst === src) continue
      try {
        if (clip.op === 'copy') {
          await api.fs.copy(src, dst)
          done.push({ kind: 'copy', label: 'Copy Files/Directories', created: dst })
        } else {
          await api.fs.rename(src, dst)
          done.push({ kind: 'move', label: 'Move Files/Directories', from: src, to: dst })
          useApp.getState().closeFile(space.id, src)
        }
        if (res.dir.startsWith(space.root)) {
          await load(res.dir).catch(() => {})
          setExpanded((x) => new Set(x).add(res.dir))
          select(dst)
        }
        if (res.open && !isDirPath(src)) openFile(space.id, dst)
        if (clip.op === 'copy' && res.dir.startsWith(space.root)) void offerGitAdd(space.root, dst)
      } catch (e) {
        toast(errMsg(e), 'error')
      }
    }
    if (done.length) pushUndo(done.length === 1 ? done[0] : { kind: 'batch', label: done[0].label, ops: done })
    if (clip.op === 'cut') treeClip = null // a cut is pasted once
  }

  /** ⌘C / ⌘X: remember the selection and put the names on the system clipboard as text. */
  const copySelection = async (op: 'copy' | 'cut') => {
    const paths = selection().filter((p) => p !== space.root)
    if (!paths.length) return
    await navigator.clipboard.writeText(paths.map(basename).join('\n')).catch(() => undefined)
    const sys = await api.fs.clipboardFiles().catch(() => null)
    treeClip = { paths, op, change: sys?.change ?? -1 }
    toast(`${op === 'copy' ? 'Copied' : 'Cut'} ${paths.length === 1 ? basename(paths[0]) : `${paths.length} items`} — paste with ⌘V`)
  }

  const revert = async (op: TreeOp): Promise<void> => {
    if (op.kind === 'batch') {
      for (const o of [...op.ops].reverse()) await revert(o)
    } else if (op.kind === 'copy' || op.kind === 'create') {
      await api.fs.remove(op.created) // to Trash
      useApp.getState().closeFile(space.id, op.created)
    } else if (op.kind === 'delete') {
      if (!op.trashed) throw new Error(`${basename(op.from)} cannot be restored from Trash`)
      await api.fs.rename(op.trashed, op.from)
      select(op.from)
    } else if (op.kind === 'move' || op.kind === 'rename') {
      await api.fs.rename(op.to, op.from)
      useApp.getState().closeFile(space.id, op.to)
      select(op.from)
    }
  }

  /** ⌘Z in the tree: undo file operations one by one, newest first (up to 50 steps, like a standard IDE). */
  const undoLast = async () => {
    const st = undoStacks.get(space.id) ?? []
    const op = st[st.length - 1]
    if (!op) return toast('Nothing to undo in the Project tree')
    const ok = await askConfirm('Undo', `Undo ${op.label}?`, 'OK')
    boxRef.current?.focus()
    if (!ok) return
    // Pop first so a failed step does not block the older ones.
    undoStacks.set(space.id, (undoStacks.get(space.id) ?? []).filter((x) => x !== op))
    try {
      await revert(op)
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const rename = async (path: string) => {
    const name = await askText('New name', basename(path))
    if (!name || name === basename(path)) return
    try {
      const to = `${path.slice(0, path.lastIndexOf('/'))}/${name}`
      await api.fs.rename(path, to)
      pushUndo({ kind: 'rename', label: `Rename ${basename(path)}`, from: path, to })
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const remove = async (paths: string[]) => {
    paths = paths.filter((p) => p !== space.root)
    if (!paths.length) return
    const name = basename(paths[0])
    const isDir = isDirPath(paths[0])
    const ok = await askConfirm(
      'Delete',
      paths.length > 1
        ? `Delete ${paths.length} items?\nThey will be moved to Trash.`
        : isDir
          ? `Delete directory "${name}"?\nAll files and subdirectories in "${name}" will be moved to Trash.`
          : `Delete file "${name}"?\nIt will be moved to Trash.`,
      'Delete'
    )
    boxRef.current?.focus()
    if (!ok) return
    const done: TreeOp[] = []
    for (const path of paths) {
      try {
        const trashed = await api.fs.remove(path)
        done.push({ kind: 'delete', label: `Delete ${basename(path)}`, from: path, trashed: trashed ?? '' })
        useApp.getState().closeFile(space.id, path)
      } catch (e) {
        toast(errMsg(e), 'error')
      }
    }
    if (done.length) pushUndo(done.length === 1 ? done[0] : { kind: 'batch', label: `Delete ${done.length} items`, ops: done })
    setRange([])
  }

  /** Flat list of visible rows, in display order, for keyboard navigation. */
  const visible = useMemo(() => {
    // The project root is the first row: reachable with arrows, collapsible with Enter/←.
    const out: DirEntry[] = [{ name: space.name, path: space.root, isDir: true }]
    if (!expanded.has(space.root)) return out
    const walk = (dir: string) => (children[dir] ?? []).forEach((e) => {
      out.push(e)
      if (e.isDir && expanded.has(e.path)) walk(e.path)
    })
    walk(space.root)
    return out
  }, [children, expanded, space.root, space.name])

  // Keep the selected row in view.
  useEffect(() => {
    if (!selected) return
    boxRef.current?.querySelector(`[data-path="${CSS.escape(selected)}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [selected, visible])

  // Select in Project View (⌘§): expand ancestors of the active file and select it.
  useEffect(() => bus.on('selectInProject', async (p) => {
    if (p.spaceId !== space.id) return
    const target = String(p.path || '')
    if (!target.startsWith(space.root + '/')) return
    const dirs: string[] = []
    for (let d = parentOf(target); d.length > space.root.length; d = parentOf(d)) dirs.unshift(d)
    for (const d of dirs) if (!children[d]) await load(d)
    setExpanded((x) => new Set([...x, ...dirs]))
    setSelected(target)
    boxRef.current?.focus()
  }), [space.id, space.root, children, load])

  // ---- Speed search (the IDE): type while the tree is focused to find visible rows ----
  const [speed, setSpeed] = useState<{ typed: string; latin: string }>({ typed: '', latin: '' })
  useEffect(() => setSpeed({ typed: '', latin: '' }), [space.id])
  const matchAt = (name: string): [number, number] | null => {
    if (!speed.typed) return null
    const n = name.toLowerCase()
    for (const q of [speed.typed.toLowerCase(), speed.latin]) {
      const i = q ? n.indexOf(q) : -1
      if (i >= 0) return [i, q.length]
    }
    return null
  }
  const matches = useMemo(() => (speed.typed ? visible.filter((e) => matchAt(e.name)) : []), [visible, speed]) // eslint-disable-line react-hooks/exhaustive-deps
  /** Key → typed char and its latin equivalent by physical key (so "пше" finds "git"). */
  const keyChars = (ev: React.KeyboardEvent): [string, string] | null => {
    if (ev.key.length !== 1 || ev.key === ' ' && !speed.typed) return null
    const m = /^Key([A-Z])$/.exec(ev.code)
    return [ev.key, m ? m[1].toLowerCase() : ev.key.toLowerCase()]
  }
  const updateSpeed = (next: { typed: string; latin: string }) => {
    setSpeed(next)
    if (!next.typed) return
    const n = next.typed.toLowerCase()
    const hit = (e: DirEntry) => e.name.toLowerCase().includes(n) || e.name.toLowerCase().includes(next.latin)
    const i = visible.findIndex((e) => e.path === selected)
    // Stay on the current row if it still matches, else the first match from the top.
    const cur = visible[i]
    if (cur && hit(cur)) return
    const first = visible.find(hit)
    if (first) setSelected(first.path)
  }

  const onKey = (ev: React.KeyboardEvent) => {
    // ⌘C / ⌘X / ⌘V / ⌘Z: file clipboard and undo, like a standard IDE's Project view.
    if (modKey(ev) && !ev.altKey && !speed.typed) {
      const k = ev.code
      if (!ev.shiftKey && (k === 'KeyC' || k === 'KeyX') && selected && selected !== space.root) {
        ev.preventDefault()
        void copySelection(k === 'KeyC' ? 'copy' : 'cut')
        return
      }
      if (ev.shiftKey && k === 'KeyC' && selected) {
        // ⌘⇧C: absolute path of the file (the IDE "Copy Path").
        ev.preventDefault()
        void navigator.clipboard.writeText(selected).then(() => toast(`Copied path ${selected}`), (e) => toast(`Copy failed: ${String(e)}`, 'error'))
        return
      }
      if (!ev.shiftKey && k === 'KeyV') {
        ev.preventDefault()
        void paste()
        return
      }
      if (!ev.shiftKey && k === 'KeyZ') {
        ev.preventDefault()
        void undoLast()
        return
      }
    }
    // ⌘N: New… popup (file of any type, directory, package) in the selected folder.
    if (modKey(ev) && !ev.shiftKey && !ev.altKey && ev.code === 'KeyN') {
      ev.preventDefault()
      ev.stopPropagation()
      void create()
      return
    }
    // Rename: ⇧F6 (the IDE) and ⌘⇧F6.
    if (ev.key === 'F6' && ev.shiftKey && !ev.altKey && !ev.ctrlKey) {
      ev.preventDefault()
      ev.stopPropagation()
      if (selected && selected !== space.root) void rename(selected)
      return
    }
    if (ctx || ev.metaKey || ev.ctrlKey || ev.altKey) return
    // ⇧↑ / ⇧↓: extend the selection from the anchor row.
    if (ev.shiftKey && (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') && !speed.typed) {
      ev.preventDefault()
      const i = visible.findIndex((e) => e.path === selected)
      const j = i < 0 ? 0 : Math.max(0, Math.min(visible.length - 1, i + (ev.key === 'ArrowDown' ? 1 : -1)))
      const a = visible.findIndex((e) => e.path === (anchorRef.current ?? selected))
      const from = a < 0 ? (i < 0 ? j : i) : a
      if (a < 0) anchorRef.current = visible[from].path
      setSelected(visible[j].path)
      setRange(visible.slice(Math.min(from, j), Math.max(from, j) + 1).map((e) => e.path))
      return
    }
    if (speed.typed) {
      if (ev.key === 'Escape') {
        ev.preventDefault()
        ev.stopPropagation()
        return setSpeed({ typed: '', latin: '' })
      }
      if (ev.key === 'Backspace') {
        ev.preventDefault()
        return updateSpeed({ typed: speed.typed.slice(0, -1), latin: speed.latin.slice(0, -1) })
      }
      if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
        ev.preventDefault()
        if (!matches.length) return
        const j = matches.findIndex((e) => e.path === selected)
        const d = ev.key === 'ArrowDown' ? 1 : -1
        return select(matches[(j + d + matches.length) % matches.length].path)
      }
    }
    const ch = keyChars(ev)
    if (ch) {
      ev.preventDefault()
      return updateSpeed({ typed: speed.typed + ch[0], latin: speed.latin + ch[1] })
    }
    if (speed.typed && ev.key === 'Enter') setSpeed({ typed: '', latin: '' })
    const i = visible.findIndex((e) => e.path === selected)
    const cur = i >= 0 ? visible[i] : null
    const go = (j: number) => visible[j] && select(visible[j].path)
    switch (ev.key) {
      case 'ArrowDown': go(i < 0 ? 0 : Math.min(i + 1, visible.length - 1)); break
      case 'ArrowUp': go(i < 0 ? 0 : Math.max(i - 1, 0)); break
      case 'Home': go(0); break
      case 'End': go(visible.length - 1); break
      case 'ArrowRight':
        if (!cur?.isDir) return
        if (!expanded.has(cur.path)) toggle(cur.path)
        else go(i + 1)
        break
      case 'ArrowLeft':
        if (!cur) return
        if (cur.isDir && expanded.has(cur.path)) toggle(cur.path)
        else if (cur.path !== space.root) select(parentOf(cur.path))
        break
      case 'Enter':
        if (!cur) return
        if (cur.isDir) toggle(cur.path)
        else openFile(space.id, cur.path)
        break
      case 'F2':
        if (cur) void rename(cur.path)
        break
      case 'Backspace':
      case 'Delete':
        if (cur) void remove(range.length ? range : [cur.path])
        break
      default:
        return
    }
    ev.preventDefault()
  }

  const render = (dir: string, depth: number): JSX.Element[] =>
    (children[dir] ?? []).flatMap((e) => {
      const open = expanded.has(e.path)
      const st = isIgnored(e.path) ? '!' : e.isDir ? '' : statusOf(gitFiles, space.root, e.path)
      const row = (
        <div
          key={e.path}
          data-path={e.path}
          onContextMenu={(ev) => {
            ev.preventDefault()
            ev.stopPropagation()
            if (!range.includes(e.path)) select(e.path)
            setCtx({ x: ev.clientX, y: ev.clientY, path: e.path })
          }}
          className={cn(
            'flex h-[22px] cursor-default items-center gap-1 whitespace-nowrap pr-2 hover:bg-accent/60',
            (selected === e.path || range.includes(e.path)) && 'bg-primary/25 hover:bg-primary/30',
            space.activeFile === e.path && selected !== e.path && 'bg-accent/40'
          )}
          style={{ paddingLeft: depth * 14 + 6 }}
          onClick={(ev) => {
            // First click only focuses the row; a click on the already focused folder expands it.
            // Files open with a double click (or Enter).
            boxRef.current?.focus()
            if (ev.detail > 1) return
            if (selected !== e.path || range.length) return select(e.path)
            if (e.isDir) toggle(e.path)
          }}
          onDoubleClick={() => {
            if (e.isDir) toggle(e.path)
            else openFile(space.id, e.path)
          }}
        >
          {e.isDir ? (
            <span className="shrink-0" onClick={(ev) => { ev.stopPropagation(); boxRef.current?.focus(); select(e.path); toggle(e.path) }} onDoubleClick={(ev) => ev.stopPropagation()}>
              {open ? <ChevronDown className="h-3.5 w-3.5 opacity-60" /> : <ChevronRight className="h-3.5 w-3.5 opacity-60" />}
            </span>
          ) : <span className="w-3.5" />}
          {e.isDir ? open ? <FolderOpen className="h-4 w-4 shrink-0 text-[#AFB1B3]" /> : <Folder className="h-4 w-4 shrink-0 text-[#AFB1B3]" /> : <FileIcon name={e.name} />}
          <span className={cn('truncate', e.isDir ? STATUS_COLOR[st] : fileNameClass(st, dirtyMap[e.path], vsHeadMap[e.path]))}>{highlight(e.name, matchAt(e.name))}</span>
        </div>
      )
      return e.isDir && open ? [row, ...render(e.path, depth + 1)] : [row]
    })

  return (
    <div className="flex h-full flex-col bg-panel">
      <div className="flex h-9 shrink-0 items-center justify-between px-3">
        <span className="font-semibold">Project</span>
        <div className="flex gap-0.5">
          <Button variant="ghost" size="icon" title="New File" onClick={() => create()}>
            <FilePlus />
          </Button>
          <Button variant="ghost" size="icon" title="Refresh" onClick={() => { setChildren({}); [...expanded].forEach((d) => void load(d)); void refreshGit() }}>
            <RefreshCw />
          </Button>
        </div>
      </div>
      {speed.typed && (
        <div className={cn('mx-2 mb-1 flex h-6 items-center gap-1.5 rounded border px-2 text-[12px]', matches.length ? 'border-primary/60' : 'border-destructive/70')}>
          <Search className="h-3 w-3 text-muted-foreground" />
          <span className="flex-1 truncate">{speed.typed}</span>
          <span className="text-[11px] text-muted-foreground">{matches.length ? `${matches.length} found` : 'no matches'}</span>
        </div>
      )}
      <div
        ref={boxRef}
        tabIndex={0}
        data-project-tree=""
        onBlur={() => setSpeed({ typed: '', latin: '' })}
        onKeyDown={onKey}
        onContextMenu={(ev) => { ev.preventDefault(); setCtx({ x: ev.clientX, y: ev.clientY, path: space.root }) }}
        className="min-h-0 flex-1 overflow-auto pb-4 text-[13px] outline-none"
      >
        <div
          className={cn('flex h-[22px] items-center gap-1 px-1.5 font-semibold', selected === space.root && 'bg-primary/25')}
          data-path={space.root}
          onClick={() => select(space.root)}
          onDoubleClick={() => toggle(space.root)}
          onContextMenu={(ev) => { ev.preventDefault(); ev.stopPropagation(); select(space.root); setCtx({ x: ev.clientX, y: ev.clientY, path: space.root }) }}
        >
          <span onClick={(ev) => (ev.stopPropagation(), toggle(space.root))}>
            {expanded.has(space.root) ? <ChevronDown className="h-3.5 w-3.5 opacity-60" /> : <ChevronRight className="h-3.5 w-3.5 opacity-60" />}
          </span>
          <Folder className="h-4 w-4 shrink-0 text-[#AFB1B3]" />
          <span className="shrink-0 whitespace-nowrap" title={space.root}>{space.name}</span>
          <span className="ml-1 min-w-0 truncate whitespace-nowrap font-normal text-muted-foreground">{space.root.replace(/^\/Users\/[^/]+/, '~')}</span>
        </div>
        {expanded.has(space.root) && render(space.root, 1)}
      </div>
      {ctx && createPortal(
        <div
          ref={menuRef}
          className="fixed z-[91] min-w-56 rounded-md border border-border bg-panel p-1 text-[13px] shadow-lg"
          style={{ left: Math.min(ctx.x, window.innerWidth - 240), top: Math.min(ctx.y, window.innerHeight - 300) }}
          onContextMenu={(e) => e.preventDefault()}
        >
          {([
            ['New…', '', () => create(ctx.path)],
            null,
            ['Copy Path', '', () => navigator.clipboard.writeText(ctx.path)],
            ['Copy Relative Path', '', () => navigator.clipboard.writeText(relPath(space.root, ctx.path))],
            ...(ctx.path !== space.root ? [
              null,
              ['Rename…', '⇧F6', () => rename(ctx.path)],
              ['Delete…', '⌫', () => remove(range.includes(ctx.path) ? range : [ctx.path])]
            ] : []),
            null,
            ['Reveal in Finder', '', () => api.app.revealInFinder(ctx.path)],
            ['Reload from Disk', '', () => { setChildren({}); [...expanded].forEach((d) => void load(d)); void refreshGit() }]
          ] as ([string, string, () => unknown] | null)[]).map((item, i) => item ? (
            <div key={item[0]} className="flex cursor-default items-center justify-between gap-6 rounded px-2 py-1 hover:bg-primary hover:text-primary-foreground" onClick={() => { setCtx(null); boxRef.current?.focus(); void item[2]() }}>
              <span>{item[0]}</span>
              <span className="opacity-60">{item[1]}</span>
            </div>
          ) : <div key={i} className="my-1 h-px bg-border" />)}
        </div>,
        document.body
      )}
    </div>
  )
}

/** Name with the speed-search match marked (IDE-style yellow background). */
function highlight(name: string, m: [number, number] | null) {
  if (!m) return name
  return (
    <>
      {name.slice(0, m[0])}
      <span className="rounded-sm bg-[#8f7b2a] text-white">{name.slice(m[0], m[0] + m[1])}</span>
      {name.slice(m[0] + m[1])}
    </>
  )
}
