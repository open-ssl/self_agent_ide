import { FileIcon, fileNameClass } from '@/components/FileIcon'
import { askConfirm } from '@/components/PromptHost'
import { useCallback, useEffect, useRef, useState } from 'react'
import Editor, { DiffEditor, type OnMount } from '@monaco-editor/react'
import { AlignLeft, ArrowDown, ArrowUp, Columns2, FileCode2, GitCompare, Image as ImageIcon, Undo2, X } from 'lucide-react'
import { hunkAtLine, hunkKind, hunksInRange, lineDiff, rollbackHunk, type Hunk } from '@shared/changeMarkers'
import { ACTIONS, prettyKey as prettyKeyLocal } from '@shared/keymap'
import { monaco, applyEditorKeymap, registerFormatter, registerInlineCompletions } from '@/lib/monaco'
import { languageFor } from '@/lib/languages'
import { MarkdownWysiwyg } from './MarkdownWysiwyg'
import { CommitDetailsDialog } from '@/git/CommitDetailsDialog'
import { BlameGutter } from './BlameGutter'
import { createPortal } from 'react-dom'
import type { BlameLine } from '@shared/types'
import { api, basename, cn, errMsg, relPath } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp, type Space } from '@/store/app'

/** Last known editor selection per space — used for {{selection}}/{{file}} in prompts. */
export const editorContext: Record<string, () => { file?: string; selection?: string }> = {}

const savedVersion = new Map<string, number>()
/** Markdown view per file (the IDE: editor / split / preview); split by default. */
type MdMode = 'editor' | 'split' | 'preview'
const mdModes = new Map<string, MdMode>()
const isMarkdown = (p: string | null) => !!p && /\.(md|markdown|mdx)$/i.test(p)

/** Text on disk per file: a tab is dirty only while its text really differs from it. */
const savedText = new Map<string, string>()
const markSaved = (path: string, model: monaco.editor.ITextModel) => {
  savedVersion.set(path, model.getAlternativeVersionId())
  savedText.set(path, model.getValue())
}
registerFormatter((p, t) => api.fs.format(p, t), (m) => useApp.getState().toast(m, 'error'))
registerInlineCompletions((r) => api.ai.complete(r), (id) => void api.ai.cancel(id).catch(() => {}), () => {
  const a = useApp.getState().settings?.autocomplete
  return !!a?.enabled && !!a.editor
})
const uriOf = (p: string) => monaco.Uri.file(p)

async function ensureModel(path: string): Promise<monaco.editor.ITextModel> {
  const uri = uriOf(path)
  const existing = monaco.editor.getModel(uri)
  if (existing) return existing
  const content = await api.fs.read(path)
  const again = monaco.editor.getModel(uri) // another space may have created it meanwhile
  if (again) return again
  const model = monaco.editor.createModel(content, languageFor(path), uri)
  markSaved(path, model)
  // No "unsaved" state: every edit goes to disk right away (debounced), so git always sees it.
  model.onDidChangeContent(() => scheduleWrite(path, model))
  return model
}

const writeTimers = new Map<string, ReturnType<typeof setTimeout>>()
const AUTOSAVE_MS = 300

function scheduleWrite(path: string, model: monaco.editor.ITextModel) {
  clearTimeout(writeTimers.get(path))
  writeTimers.set(path, setTimeout(() => void writeNow(path, model), AUTOSAVE_MS))
}

async function writeNow(path: string, model: monaco.editor.ITextModel) {
  clearTimeout(writeTimers.get(path))
  writeTimers.delete(path)
  if (model.isDisposed()) return
  const text = model.getValue()
  if (text === savedText.get(path)) return
  try {
    await api.fs.write(path, text)
    // The tab may have been closed (and the model disposed) while the write was in flight.
    if (!model.isDisposed()) markSaved(path, model)
  } catch (e) {
    useApp.getState().toast(`Could not write ${basename(path)}: ${errMsg(e)}`, 'error')
  }
}

/**
 * Free the Monaco model of a closed tab. A model holds the whole text, its tokens and the undo
 * stack, so one per file ever opened adds up over a long session. Kept while any space still has
 * the file open (two sides of a split share the same model).
 */
function releaseModel(path: string) {
  if (useApp.getState().spaces.some((s) => s.openFiles.includes(path))) return
  const model = monaco.editor.getModel(uriOf(path))
  if (model) {
    // A pending autosave reads its text synchronously, so it survives the dispose below.
    const pending = writeTimers.has(path)
    if (pending) void writeNow(path, model)
    else clearTimeout(writeTimers.get(path))
    writeTimers.delete(path)
    model.dispose()
  }
  savedText.delete(path)
  savedVersion.delete(path)
  mdModes.delete(path)
}

bus.on('fileClosed', (p) => releaseModel(p.path as string))


/** Write every pending edit now (before a commit, closing a tab, quitting). */
export async function flushWrites(prefix = '') {
  await Promise.all(
    [...writeTimers.keys()]
      .filter((p) => p.startsWith(prefix))
      .map((p) => {
        const m = monaco.editor.getModel(uriOf(p))
        return m ? writeNow(p, m) : Promise.resolve()
      })
  )
}
window.addEventListener('beforeunload', () => void flushWrites())

/** Reload a model from disk when it changed externally (agent edits) and has no unsaved edits. */
async function reloadFromDisk(path: string) {
  const model = monaco.editor.getModel(uriOf(path))
  // An edit still waiting to be written wins over the disk version.
  if (!model || writeTimers.has(path)) return
  const content = await api.fs.read(path).catch(() => null)
  if (content === null || content === model.getValue()) return
  model.pushEditOperations([], [{ range: model.getFullModelRange(), text: content }], () => null)
  markSaved(path, model)
  useApp.getState().setDirty(path, false)
}

/** Replace the whole model through an undoable edit so ⌘Z restores the unformatted text. */
function applyFormatted(model: monaco.editor.ITextModel, text: string) {
  if (text === model.getValue()) return
  model.pushEditOperations([], [{ range: model.getFullModelRange(), text }], () => null)
}

export async function formatModel(path: string, opts: { silent?: boolean } = {}) {
  const model = monaco.editor.getModel(uriOf(path))
  if (!model) return
  const r = await api.fs.format(path, model.getValue())
  if (r.content !== null) applyFormatted(model, r.content)
  else if (!opts.silent) useApp.getState().toast(r.error ?? 'Nothing to format', 'error')
}

export async function saveFile(path: string) {
  const model = monaco.editor.getModel(uriOf(path))
  if (!model) return
  clearTimeout(writeTimers.get(path))
  writeTimers.delete(path)
  if (useApp.getState().settings?.formatOnSave) await formatModel(path, { silent: true })
  await api.fs.write(path, model.getValue())
  markSaved(path, model)
  useApp.getState().setDirty(path, false)
}

interface DiffTab {
  path: string
  original: string
  modified: string
  staged: boolean
  /** Tab title (e.g. "main.go @ 1a2b3c4d" for a file in a commit). */
  title?: string
}


/**
 * Lines without the empty "line" after a final newline: typing there is a new line (green),
 * not a change of an existing one.
 */
function bodyLines(lines: string[]): string[] {
  return lines.length > 1 && lines[lines.length - 1] === '' ? lines.slice(0, -1) : lines
}

/** Tab name colours by git status: modified, added, not in git, ignored (the IDE palette). */
const TAB_COLOR: Record<string, string> = { M: 'text-[#6897BB]', R: 'text-[#6897BB]', A: 'text-[#629755]', '?': 'text-[#D1675A]', '!': 'text-[#A0A033]', D: 'text-muted-foreground line-through' }

/** Editor splits (⌘= right, ⌘- down): a binary tree; the 'main' leaf is the tabbed editor, other leaves show a file. */
type SplitNode = { leaf: string; path?: string } | { dir: 'row' | 'col'; a: SplitNode; b: SplitNode }
let splitSeq = 0

function splitAt(n: SplitNode, leaf: string, dir: 'row' | 'col', path: string): SplitNode {
  if ('leaf' in n) return n.leaf === leaf ? { dir, a: n, b: { leaf: `s${++splitSeq}`, path } } : n
  return { ...n, a: splitAt(n.a, leaf, dir, path), b: splitAt(n.b, leaf, dir, path) }
}

function dropLeaf(n: SplitNode, leaf: string): SplitNode {
  if ('leaf' in n) return n
  if ('leaf' in n.a && n.a.leaf === leaf) return n.b
  if ('leaf' in n.b && n.b.leaf === leaf) return n.a
  return { ...n, a: dropLeaf(n.a, leaf), b: dropLeaf(n.b, leaf) }
}

/** A split pane: another Monaco view of the same model (edits, undo and autosave are shared). */
function SplitEditor({ path, options, onClose }: { path: string; options: monaco.editor.IStandaloneEditorConstructionOptions; onClose: () => void }) {
  // Load (or create) the shared model before mounting Monaco: the pane may be split before the
  // file was ever opened in this session, so a synchronous lookup alone leaves it empty forever.
  const [model, setModel] = useState<monaco.editor.ITextModel | null>(() => monaco.editor.getModel(uriOf(path)) ?? null)
  useEffect(() => {
    let cancelled = false
    setModel(monaco.editor.getModel(uriOf(path)) ?? null)
    ensureModel(path)
      .then((m) => {
        if (!cancelled) setModel(m)
      })
      .catch((e) => {
        if (!cancelled) useApp.getState().toast(`Could not open ${basename(path)}: ${errMsg(e)}`, 'error')
      })
    return () => {
      cancelled = true
    }
  }, [path])

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-6 shrink-0 items-center gap-1.5 border-b border-border bg-panel px-2 text-[12px]">
        <FileIcon name={basename(path)} />
        <span className="flex-1 truncate">{basename(path)}</span>
        <X className="h-3.5 w-3.5 rounded opacity-70 hover:bg-accent" onClick={onClose} />
      </div>
      <div className="min-h-0 flex-1">
        {model ? (
          <Editor
            key={path}
            theme="darcula"
            path={path}
            options={options}
            onMount={(ed) => {
              if (!model.isDisposed()) ed.setModel(model)
              ed.focus()
            }}
          />
        ) : (
          <div className="flex h-full items-center justify-center text-[12px] text-muted-foreground">{basename(path)}</div>
        )}
      </div>
    </div>
  )
}

interface MarkerPopup {
  hunk: Hunk
  top: number
  left: number
}

export function EditorArea({ space }: { space: Space }) {
  const { dirty, settings, keymap, closeFile, openFile, toast } = useApp()
  const vsHead = useApp((s) => s.vsHead)

  // Every open file: compare its editor text with the last commit (tab and tree colours).
  const openKey = space.openFiles.join('\n')
  useEffect(() => {
    const paths = openKey ? openKey.split('\n') : []
    const subs: monaco.IDisposable[] = []
    const timers: ReturnType<typeof setTimeout>[] = []
    let cancelled = false
    const heads = new Map<string, string | null>()
    const compare = (p: string) => {
      const m = monaco.editor.getModel(uriOf(p))
      const head = heads.get(p)
      if (!m || head === undefined) return
      // null = not committed yet: the git status (new file) colours it.
      useApp.getState().setVsHead(p, head === null ? undefined : bodyLines(m.getLinesContent()).join('\n') !== bodyLines(head.split(/\r?\n/)).join('\n'))
    }
    const loadHeads = () =>
      Promise.all(
        paths
          .filter((p) => p.startsWith(space.root + '/'))
          .map((p) =>
            api.git.diff(space.root, relPath(space.root, p), true).then(
              (d) => {
                if (cancelled) return
                heads.set(p, d.original === '' ? null : d.original)
                compare(p)
              },
              () => {}
            )
          )
      )
    void loadHeads()
    for (const p of paths) {
      const attach = () => {
        const m = monaco.editor.getModel(uriOf(p))
        if (!m) return
        let t: ReturnType<typeof setTimeout> | null = null
        subs.push(m.onDidChangeContent(() => {
          if (t) clearTimeout(t)
          t = setTimeout(() => compare(p), 200)
          timers.push(t)
        }))
      }
      attach()
    }
    // Models of other tabs are created when a tab is first shown: hook them as they appear.
    subs.push(
      monaco.editor.onDidCreateModel((m) => {
        const p = paths.find((x) => uriOf(x).toString() === m.uri.toString())
        if (!p) return
        let t: ReturnType<typeof setTimeout> | null = null
        subs.push(m.onDidChangeContent(() => {
          if (t) clearTimeout(t)
          t = setTimeout(() => compare(p), 200)
          timers.push(t)
        }))
        compare(p)
      })
    )
    const off = bus.on('gitChanged', () => void loadHeads())
    return () => {
      cancelled = true
      subs.forEach((x) => x.dispose())
      timers.forEach(clearTimeout)
      off()
    }
  }, [openKey, space.root])
  const editorRef = useRef<monaco.editor.IStandaloneCodeEditor | null>(null)
  const [model, setModel] = useState<monaco.editor.ITextModel | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [diff, setDiff] = useState<DiffTab | null>(null)
  const diffRef = useRef(diff)
  diffRef.current = diff
  const pendingReveal = useRef<number | null>(null)
  const [mdTick, setMdTick] = useState(0)
  const mdMode: MdMode | null = isMarkdown(space.activeFile) && !diff ? (mdModes.get(space.activeFile!) ?? 'split') : null
  const setMdMode = (m: MdMode) => {
    if (!space.activeFile) return
    mdModes.set(space.activeFile, m)
    setMdTick(mdTick + 1)
  }
  // Relative links clicked in the preview open next to the current file.
  useEffect(
    () =>
      bus.on('markdownLink', (p) => {
        const cur = useApp.getState().spaces.find((s) => s.id === space.id)?.activeFile
        if (!cur || !isMarkdown(cur) || useApp.getState().activeSpaceId !== space.id) return
        const href = decodeURIComponent(String(p.href).split('#')[0])
        if (!href) return
        const parts = (href.startsWith('/') ? href : `${cur.slice(0, cur.lastIndexOf('/'))}/${href}`).split('/')
        const out: string[] = []
        for (const x of parts) x === '..' ? out.pop() : x !== '.' && out.push(x)
        openFile(space.id, out.join('/'))
      }),
    [space.id, openFile]
  )

  // Git status of open files colours the tab names (same colours as the Project tree).
  const [git, setGit] = useState<{ files: Record<string, string>; ignored: string[] }>({ files: {}, ignored: [] })
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | null = null
    const load = () =>
      void Promise.all([api.git.status(space.root), api.git.ignored(space.root)]).then(
        ([st, ig]) => {
          const files: Record<string, string> = {}
          for (const f of st.files) files[`${space.root}/${f.path}`] = f.workingDir === '?' ? '?' : f.workingDir.trim() || f.index.trim()
          setGit({ files, ignored: ig.map((p) => `${space.root}/${p}`) })
        },
        () => setGit({ files: {}, ignored: [] })
      )
    const soon = () => {
      if (t) clearTimeout(t)
      t = setTimeout(load, 400)
    }
    load()
    const offs = [bus.on('gitChanged', soon), api.on.fs((e) => e.root === space.root && soon())]
    return () => {
      if (t) clearTimeout(t)
      offs.forEach((o) => o())
    }
  }, [space.root])
  const tabStatus = (f: string) => git.files[f] ?? (git.ignored.some((p) => (p.endsWith('/') ? f.startsWith(p) : f === p)) ? '!' : '')

  // ---- Git change markers (gutter) ----
  const baseRef = useRef<{ path: string; lines: string[] } | null>(null)
  const hunksRef = useRef<Hunk[]>([])
  const decoRef = useRef<monaco.editor.IEditorDecorationsCollection | null>(null)
  const [popup, setPopup] = useState<MarkerPopup | null>(null)
  // Annotate with Git Blame (right click on the gutter): per-line author/date; a click opens the commit.
  const [blame, setBlame] = useState<{ path: string; lines: BlameLine[] } | null>(null)
  const [gutterMenu, setGutterMenu] = useState<{ x: number; y: number; line: number } | null>(null)
  const [commitHash, setCommitHash] = useState<string | null>(null)
  const [edInst, setEdInst] = useState<monaco.editor.IStandaloneCodeEditor | null>(null)
  const blameRef = useRef(blame)
  blameRef.current = blame
  const loadBlame = useCallback(async (path: string) => {
    if (!path.startsWith(space.root + '/')) return toast('The file is outside the project', 'error')
    try {
      const lines = await api.git.blame(space.root, relPath(space.root, path))
      setBlame({ path, lines })
    } catch (e) {
      toast(`Git Blame: ${errMsg(e)}`, 'error')
    }
  }, [space.root, toast])
  useEffect(() => setBlame((b) => (b && b.path !== space.activeFile ? null : b)), [space.activeFile])
  // Edits shift lines: re-annotate after autosave has written the file.
  useEffect(() => {
    if (!blame || !model) return
    let t: ReturnType<typeof setTimeout> | undefined
    const sub = model.onDidChangeContent(() => {
      clearTimeout(t)
      t = setTimeout(() => void loadBlame(blame.path), 1200)
    })
    const off = bus.on('gitChanged', () => void loadBlame(blame.path))
    return () => {
      clearTimeout(t)
      sub.dispose()
      off()
    }
  }, [blame?.path, model, loadBlame]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!gutterMenu) return
    const close = () => setGutterMenu(null)
    window.addEventListener('mousedown', close)
    window.addEventListener('blur', close)
    return () => {
      window.removeEventListener('mousedown', close)
      window.removeEventListener('blur', close)
    }
  }, [gutterMenu])
  const [baseTick, setBaseTick] = useState(0)

  // Base text for change markers: the file at HEAD; else its staged version. Unversioned files
  // (new, untracked, outside git) get no markers at all, like a standard IDE.
  useEffect(() => {
    const path = space.activeFile
    baseRef.current = null
    hunksRef.current = []
    decoRef.current?.clear()
    setPopup(null)
    if (!path) return
    let cancelled = false
    const apply = (text: string) => {
      if (cancelled) return
      baseRef.current = { path, lines: bodyLines(text.split(/\r?\n/)) }
      setBaseTick((t) => t + 1)
    }
    const load = async () => {
      try {
        if (path.startsWith(space.root + '/')) {
          const d = await api.git.diff(space.root, relPath(space.root, path), true)
          if (d.original) return apply(d.original)
          if (d.modified) return apply(d.modified) // staged, not committed yet
        }
      } catch {
        /* no base: no markers */
      }
      if (cancelled) return
      baseRef.current = null
      hunksRef.current = []
      decoRef.current?.clear()
    }
    void load()
    const off = bus.on('gitChanged', () => void load())
    return () => {
      cancelled = true
      off()
    }
  }, [space.activeFile, space.root])

  const refreshMarkers = useCallback(() => {
    const ed = editorRef.current
    const m = ed?.getModel()
    const base = baseRef.current
    if (!ed || !m || !base || m.uri.fsPath !== base.path) {
      hunksRef.current = []
      decoRef.current?.clear()
      return
    }
    const hunks = lineDiff(base.lines, bodyLines(m.getLinesContent()))
    hunksRef.current = hunks
    const decos: monaco.editor.IModelDeltaDecoration[] = hunks.map((h) => {
      const kind = hunkKind(h)
      const start = kind === 'deleted' ? Math.min(Math.max(h.mStart + 1, 1), m.getLineCount()) : h.mStart + 1
      const end = kind === 'deleted' ? start : h.mEnd
      return {
        range: new monaco.Range(start, 1, end, 1),
        options: { isWholeLine: true, linesDecorationsClassName: `cm-${kind}`, overviewRuler: { color: kind === 'added' ? '#3f6e3a' : kind === 'modified' ? '#375a8c' : '#8c8c8c', position: monaco.editor.OverviewRulerLane.Left } }
      }
    })
    if (!decoRef.current) decoRef.current = ed.createDecorationsCollection()
    decoRef.current.set(decos)
  }, [])

  useEffect(() => {
    refreshMarkers()
    if (!model) return
    let t: ReturnType<typeof setTimeout> | null = null
    const sub = model.onDidChangeContent(() => {
      if (t) clearTimeout(t)
      t = setTimeout(refreshMarkers, 150)
    })
    return () => {
      if (t) clearTimeout(t)
      sub.dispose()
    }
  }, [model, baseTick, refreshMarkers])

  /** Restore the given blocks from HEAD (one undoable edit). */
  const rollback = useCallback(
    (targets: Hunk[]) => {
      const ed = editorRef.current
      const m = ed?.getModel()
      const base = baseRef.current
      if (!ed || !m || !base || !targets.length) return
      const all = m.getLinesContent()
      let lines = bodyLines(all)
      // Bottom-up so earlier line numbers stay valid.
      for (const h of [...targets].sort((a, b) => b.mStart - a.mStart)) lines = rollbackHunk(base.lines, lines, h)
      if (all.length > lines.length && all[all.length - 1] === '') lines = [...lines, ''] // keep the final newline
      const pos = ed.getPosition()
      ed.pushUndoStop()
      ed.executeEdits('rollbackLines', [{ range: m.getFullModelRange(), text: lines.join(m.getEOL()) }])
      ed.pushUndoStop()
      if (pos) ed.setPosition({ lineNumber: Math.min(pos.lineNumber, m.getLineCount()), column: 1 })
      setPopup(null)
      refreshMarkers()
    },
    [refreshMarkers]
  )

  const openPopup = useCallback((h: Hunk) => {
    const ed = editorRef.current
    if (!ed) return
    const kind = hunkKind(h)
    const line = kind === 'deleted' ? Math.max(h.mStart, 1) : h.mEnd
    ed.revealLineInCenterIfOutsideViewport(line)
    const pos = ed.getScrolledVisiblePosition({ lineNumber: line, column: 1 })
    const layout = ed.getLayoutInfo()
    if (!pos) return
    setPopup({ hunk: h, top: pos.top + pos.height + 2, left: layout.glyphMarginLeft })
  }, [])

  const stepHunk = (dir: 1 | -1) => {
    const hs = hunksRef.current
    if (!popup || !hs.length) return
    const i = hs.findIndex((h) => h.mStart === popup.hunk.mStart && h.oStart === popup.hunk.oStart)
    const next = hs[(i + dir + hs.length) % hs.length]
    editorRef.current?.setPosition({ lineNumber: next.mStart + 1, column: 1 })
    openPopup(next)
  }

  const showHunkDiff = () => {
    const path = space.activeFile
    const m = editorRef.current?.getModel()
    if (!path || !m || !baseRef.current) return
    setPopup(null)
    setDiff({ path, original: baseRef.current.lines.join('\n'), modified: m.getValue(), staged: false })
  }

  // Load the model of the active file.
  useEffect(() => {
    setError(null)
    if (!space.activeFile) return setModel(null)
    let cancelled = false
    ensureModel(space.activeFile).then(
      (m) => !cancelled && setModel(m),
      (e) => {
        if (cancelled) return
        setModel(null)
        const msg = errMsg(e)
        // Not editable text (binary, too large): open it like Finder would and drop the tab.
        if (/Binary file|too large/i.test(msg) && space.activeFile) {
          const f = space.activeFile
          api.app.openPath(f).then(() => useApp.getState().closeFile(space.id, f), (err) => setError(errMsg(err)))
          return
        }
        setError(msg)
      }
    )
    return () => {
      cancelled = true
    }
  }, [space.activeFile])

  useEffect(() => {
    if (editorRef.current && model && !model.isDisposed() && editorRef.current.getModel() !== model) {
      editorRef.current.setModel(model)
    }
    if (model && pendingReveal.current) {
      editorRef.current?.revealLineInCenter(pendingReveal.current)
      editorRef.current?.setPosition({ lineNumber: pendingReveal.current, column: 1 })
      pendingReveal.current = null
    }
  }, [model])

  useEffect(() => {
    const globalKeys = Object.entries(keymap).filter(([id]) => !ACTIONS.find((a) => a.id === id)?.editor).flatMap(([, k]) => k)
    applyEditorKeymap(keymap, globalKeys)
  }, [keymap])

  useEffect(() => {
    editorContext[space.id] = () => {
      const ed = editorRef.current
      const sel = ed?.getSelection()
      const m = ed?.getModel()
      return {
        file: space.activeFile ? relPath(space.root, space.activeFile) : undefined,
        selection: sel && m && !sel.isEmpty() ? m.getValueInRange(sel) : undefined
      }
    }
  }, [space.id, space.activeFile, space.root])

  useEffect(() => api.on.fs((e) => e.root === space.root && e.kind === 'change' && void reloadFromDisk(e.path)), [space.root])

  const save = useCallback(async () => {
    // ⌘S: write right now (and format, if enabled) — edits are otherwise written as you type.
    const files = space.openFiles.filter((f) => !!monaco.editor.getModel(uriOf(f)))
    try {
      await Promise.all(files.map(saveFile))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }, [space.openFiles, toast])

  useEffect(() => {
    const offs = [
      bus.on('save', (p) => p.spaceId === space.id && void save()),
      bus.on('closeActiveTab', (p) => {
        if (p.spaceId !== space.id) return
        if (diffRef.current) return setDiff(null)
        const leaf = (document.activeElement as HTMLElement | null)?.closest<HTMLElement>('[data-split-leaf]')
        if (leaf && rootRef.current?.contains(leaf) && leaf.dataset.splitLeaf !== 'main') {
          const id = leaf.dataset.splitLeaf!
          return setSplits((t) => dropLeaf(t, id))
        }
        const f = activeFileRef.current
        if (f) void flushWrites(f).then(() => closeFile(space.id, f))
      }),
      bus.on('focusEditor', (p) => p.spaceId === space.id && editorRef.current?.focus()),
      // ⇧⌘Z (Rollback Lines) arrives from the global keymap so no native menu can swallow it.
      bus.on('editorAction', (p) => {
        if (p.id === 'selfide.splitRight' || p.id === 'selfide.splitDown') {
          // Split the focused pane (nested splits allowed); the new pane shows the same file.
          const el = (document.activeElement as HTMLElement | null)?.closest<HTMLElement>('[data-split-leaf]')
          if (!el || !rootRef.current?.contains(el)) return
          const path = el.dataset.splitPath || activeFileRef.current
          if (!path) return
          setSplits((t) => splitAt(t, el.dataset.splitLeaf!, p.id === 'selfide.splitRight' ? 'row' : 'col', path))
          return
        }
        const ed = editorRef.current
        if (!ed || !ed.hasTextFocus()) return
        void ed.getAction(p.id as string)?.run()
      }),
      bus.on('openDiff', (p) => {
        if (p.spaceId !== space.id) return
        setDiff(p.diff as DiffTab)
      }),
      bus.on('reveal', (p) => {
        if (p.spaceId !== space.id) return
        pendingReveal.current = p.line as number
        setDiff(null)
        openFile(space.id, p.path as string)
        if (model && space.activeFile === p.path) {
          editorRef.current?.revealLineInCenter(p.line as number)
          editorRef.current?.setPosition({ lineNumber: p.line as number, column: 1 })
          pendingReveal.current = null
        }
      })
    ]
    return () => offs.forEach((o) => o())
  }, [space.id, save, openFile, model, space.activeFile])

  const refreshRef = useRef(refreshMarkers)
  refreshRef.current = refreshMarkers
  // the IDE "Clone Caret Above/Below": tap ⌥ twice, keep holding it and press ↑/↓.
  useEffect(() => {
    let lastAltUp = 0
    let armed = false
    let clean = true // no other key pressed since ⌥ went down
    const inEditor = () => !!editorRef.current?.hasTextFocus()
    const down = (e: KeyboardEvent) => {
      if (e.key === 'Alt') {
        armed = Date.now() - lastAltUp < 400
        clean = true
        return
      }
      clean = false
      if (!armed || !e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || !inEditor()) return
      if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return
      e.preventDefault()
      e.stopPropagation()
      editorRef.current?.trigger('keyboard', e.key === 'ArrowUp' ? 'editor.action.insertCursorAbove' : 'editor.action.insertCursorBelow', null)
    }
    const up = (e: KeyboardEvent) => {
      if (e.key !== 'Alt') return
      lastAltUp = clean && !armed ? Date.now() : 0
      armed = false
    }
    window.addEventListener('keydown', down, true)
    window.addEventListener('keyup', up, true)
    return () => {
      window.removeEventListener('keydown', down, true)
      window.removeEventListener('keyup', up, true)
    }
  }, [])

  const [splits, setSplits] = useState<SplitNode>({ leaf: 'main' })
  const rootRef = useRef<HTMLDivElement>(null)
  const activeFileRef = useRef(space.activeFile)
  activeFileRef.current = space.activeFile
  const toastRef = useRef(toast)
  toastRef.current = toast
  const rollbackRef = useRef(rollback)
  rollbackRef.current = rollback
  const openPopupRef = useRef(openPopup)
  openPopupRef.current = openPopup

  const onMount: OnMount = (ed) => {
    editorRef.current = ed
    decoRef.current = ed.createDecorationsCollection()
    // Rollback Lines (the IDE Vcs.RollbackChangedLines): blocks under the cursor/selection.
    ed.addAction({
      id: 'selfide.rollbackLines',
      label: 'Rollback Lines',
      run: (e) => {
        const sel = e.getSelection()
        if (!sel) return
        const hs = hunksInRange(hunksRef.current, sel.startLineNumber, sel.endLineNumber)
        if (!hs.length) return
        e.revealLinesInCenterIfOutsideViewport(hs[0].mStart + 1, Math.max(hs[hs.length - 1].mEnd, hs[0].mStart + 1))
        rollbackRef.current(hs)
      }
    })
    // ⇧⌘C: absolute path of the open file to the clipboard.
    ed.addAction({
      id: 'selfide.copyPath',
      label: 'Copy Absolute Path',
      run: () => {
        const path = activeFileRef.current
        if (!path) return
        navigator.clipboard.writeText(path).then(
          () => toastRef.current('Path copied: ' + path, 'info'),
          (err) => toastRef.current(errMsg(err), 'error')
        )
      }
    })
    // One caret at the start of every selected line (each selection of a multi-selection).
    ed.addAction({
      id: 'selfide.caretsAtLineStarts',
      label: 'Add Carets to Starts of Selected Lines',
      run: (e) => {
        const lines = new Set<number>()
        for (const s of e.getSelections() ?? []) {
          // A selection ending at column 1 does not include that line.
          const end = s.endLineNumber > s.startLineNumber && s.endColumn === 1 ? s.endLineNumber - 1 : s.endLineNumber
          for (let l = s.startLineNumber; l <= end; l++) lines.add(l)
        }
        const sels = [...lines].sort((a, b) => a - b).map((l) => new monaco.Selection(l, 1, l, 1))
        if (sels.length) e.setSelections(sels)
      }
    })
    const atGutter = (e: monaco.editor.IEditorMouseEvent) =>
      e.target.type === monaco.editor.MouseTargetType.GUTTER_LINE_DECORATIONS && e.target.position ? hunkAtLine(hunksRef.current, e.target.position.lineNumber) : undefined
    ed.onMouseDown((e) => {
      const h = atGutter(e)
      if (h) {
        e.event.preventDefault()
        openPopupRef.current(h)
      } else setPopup(null)
    })
    ed.onContextMenu((e) => {
      const h = atGutter(e)
      if (h) {
        e.event.preventDefault()
        e.event.stopPropagation()
        openPopupRef.current(h)
        return
      }
      const T = monaco.editor.MouseTargetType
      if (e.target.type === T.GUTTER_LINE_NUMBERS || e.target.type === T.GUTTER_GLYPH_MARGIN || e.target.type === T.GUTTER_LINE_DECORATIONS) {
        e.event.preventDefault()
        e.event.stopPropagation()
        setGutterMenu({ x: e.event.posx, y: e.event.posy, line: e.target.position?.lineNumber ?? 0 })
      }
    })
    ed.onDidScrollChange(() => setPopup(null))
    // Markers for the model shown now (the base may have loaded before the editor existed).
    ed.onDidChangeModel(() => setTimeout(() => refreshRef.current(), 0))
    setTimeout(() => refreshRef.current(), 0)
    // The editor unmounts when no file is open or a diff is shown; never touch a disposed instance.
    ed.onDidDispose(() => {
      if (editorRef.current === ed) editorRef.current = null
    })
    if (model && !model.isDisposed()) ed.setModel(model)
  }

  const fontSize = settings?.editorFontSize ?? 15
  // Apply the editor font to every Monaco editor (diffs, previews, expanded composer) right away.
  useEffect(() => {
    monaco.editor.getEditors().forEach((e) => e.updateOptions({ fontSize }))
    monaco.editor.getDiffEditors().forEach((e) => e.updateOptions({ fontSize }))
  }, [fontSize])
  const renderSplit = (n: SplitNode, main: JSX.Element): JSX.Element => {
    if ('leaf' in n) {
      return (
        <div key={n.leaf} data-split-leaf={n.leaf} data-split-path={n.path ?? ''} className="h-full min-h-0 w-full min-w-0">
          {n.leaf === 'main' ? main : <SplitEditor path={n.path!} options={options} onClose={() => setSplits((t) => dropLeaf(t, n.leaf))} />}
        </div>
      )
    }
    return (
      <div className={cn('flex h-full w-full min-h-0 min-w-0', n.dir === 'col' && 'flex-col')}>
        <div className={cn('min-h-0 min-w-0 flex-1', n.dir === 'row' ? 'border-r' : 'border-b', 'border-border')}>{renderSplit(n.a, main)}</div>
        <div className="min-h-0 min-w-0 flex-1">{renderSplit(n.b, main)}</div>
      </div>
    )
  }

  const options: monaco.editor.IStandaloneEditorConstructionOptions = {
    fontSize,
    fontFamily: '"JetBrains Mono", Menlo, monospace',
    fontLigatures: true,
    minimap: { enabled: false },
    automaticLayout: true,
    scrollBeyondLastLine: false,
    renderWhitespace: 'selection',
    smoothScrolling: true,
    tabSize: 4,
    insertSpaces: true,
    detectIndentation: false,
    autoIndent: 'full',
    stickyScroll: { enabled: true },
    bracketPairColorization: { enabled: true },
    padding: { top: 6 },
    inlineSuggest: { enabled: true },
    // The find/replace widget floats over the text instead of pushing it down.
    find: { addExtraSpaceOnTop: false, seedSearchStringFromSelection: 'selection' }
  }

  const closeTab = async (path: string) => {
    await flushWrites(path)
    closeFile(space.id, path)
  }

  return (
    <div className="flex h-full flex-col bg-background" data-focus-zone="editor">
      {(space.openFiles.length > 0 || diff) && (
        <div className="flex h-9 shrink-0 items-end overflow-x-auto border-b border-border bg-panel">
          {space.openFiles.map((f) => (
            <div
              key={f}
              title={relPath(space.root, f)}
              onMouseDown={(e) => e.button === 1 && closeTab(f)}
              onClick={() => {
                setDiff(null)
                openFile(space.id, f, { noHistory: true })
              }}
              className={cn(
                'group flex h-full cursor-default items-center gap-1.5 border-b-2 px-3 text-[13px]',
                f === space.activeFile && !diff ? 'border-primary bg-background text-foreground' : 'border-transparent text-muted-foreground hover:bg-accent/40'
              )}
            >
              <FileIcon name={basename(f)} />
              <span className={fileNameClass(tabStatus(f), dirty[f], vsHead[f])}>{basename(f)}</span>
              <X className="h-3.5 w-3.5 rounded opacity-0 hover:bg-accent group-hover:opacity-70" onClick={(e) => (e.stopPropagation(), closeTab(f))} />
            </div>
          ))}
          {mdMode && (
            <div className="sticky right-0 ml-auto flex h-full shrink-0 items-center gap-0.5 bg-panel px-2">
              {([
                ['editor', AlignLeft, 'Editor only'],
                ['split', Columns2, 'Editor and Preview'],
                ['preview', ImageIcon, 'Preview only']
              ] as const).map(([m, Icon, label]) => (
                <button
                  key={m}
                  title={label}
                  onClick={() => setMdMode(m)}
                  className={cn('flex h-7 w-7 items-center justify-center rounded-md', mdMode === m ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground')}
                >
                  <Icon className="h-4 w-4" />
                </button>
              ))}
            </div>
          )}
          {diff && (
            <div className="flex h-full items-center gap-1.5 border-b-2 border-primary bg-background px-3 text-[13px]">
              <GitCompare className="h-3.5 w-3.5" />
              {diff.title ?? basename(diff.path)} {diff.staged ? '(staged)' : ''}
              <X className="h-3.5 w-3.5 rounded opacity-70 hover:bg-accent" onClick={() => setDiff(null)} />
            </div>
          )}
        </div>
      )}
      {gutterMenu && createPortal(
        <div
          className="fixed z-[91] min-w-56 rounded-md border border-border bg-panel p-1 text-[13px] shadow-lg"
          style={{ left: gutterMenu.x, top: gutterMenu.y }}
          onMouseDown={(e) => e.stopPropagation()}
        >
          <div
            className="cursor-default rounded px-2 py-1 hover:bg-primary hover:text-primary-foreground"
            onClick={() => {
              setGutterMenu(null)
              if (blame) setBlame(null)
              else if (space.activeFile) void loadBlame(space.activeFile)
            }}
          >
            {blame ? 'Close Annotations' : 'Annotate with Git Blame'}
          </div>
        </div>,
        document.body
      )}
      <CommitDetailsDialog root={space.root} spaceId={space.id} hash={commitHash} onClose={() => setCommitHash(null)} />
      <div ref={rootRef} className="relative min-h-0 flex-1">
        {diff ? (
          <DiffEditor
            theme="darcula"
            original={diff.original}
            modified={diff.modified}
            originalModelPath={`diff-orig://${diff.path}`}
            modifiedModelPath={`diff-mod://${diff.path}`}
            options={{ ...options, readOnly: true, renderSideBySide: true }}
          />
        ) : space.activeFile && !error ? (
          renderSplit(splits, (
          <div className="flex h-full">
            <div className={cn('relative h-full min-w-0 flex-1', mdMode === 'preview' && 'hidden', mdMode === 'split' && 'border-r border-border')}>
            {/* The blame column sits next to the editor; the wrapper is always there so the editor
                never remounts when annotations are turned on or off. */}
            <div className="flex h-full">
              {blame && blame.path === space.activeFile && (
                <BlameGutter editor={edInst} lines={blame.lines} onOpen={setCommitHash} />
              )}
              <div className="h-full min-w-0 flex-1">
                <Editor theme="darcula" onMount={(ed, m) => (setEdInst(ed), onMount(ed, m))} options={options} />
              </div>
            </div>
            {popup && baseRef.current && (
              <ChangePopup
                popup={popup}
                base={baseRef.current.lines}
                onPrev={() => stepHunk(-1)}
                onNext={() => stepHunk(1)}
                onRollback={() => rollback([popup.hunk])}
                onDiff={showHunkDiff}
                onClose={() => setPopup(null)}
                rollbackKey={keymap['editor.rollbackLines']?.[0]}
              />
            )}
            </div>
            {mdMode && mdMode !== 'editor' && model && (
              <div className="h-full min-w-0 flex-1 bg-background">
                <MarkdownWysiwyg key={model.uri.toString()} model={model} />
              </div>
            )}
          </div>
          ))
        ) : (
          <EmptyEditor error={error} />
        )}
      </div>
    </div>
  )
}

function EmptyEditor({ error }: { error: string | null }) {
  const keymap = useApp((s) => s.keymap)
  if (error) return <div className="flex h-full items-center justify-center text-muted-foreground">{error}</div>
  const rows: [string, string][] = [
    ['Search Everywhere', 'searchEverywhere'],
    ['Go to File', 'gotoFile'],
    ['Recent Files', 'recentFiles'],
    ['Find in Files', 'findInFiles'],
    ['Agent', 'focusAgent']
  ]
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-[15px] text-muted-foreground">
      {rows.map(([label, id]) => (
        <div key={id} className="flex gap-3">
          <span>{label}</span>
          <span className="text-primary">{(keymap[id] ?? []).map(prettyKeyLocal).join(' / ') || '—'}</span>
        </div>
      ))}
    </div>
  )
}


/** IDE-like popup for one changed block: navigate, rollback, diff, and the HEAD text. */
function ChangePopup({
  popup,
  base,
  onPrev,
  onNext,
  onRollback,
  onDiff,
  onClose,
  rollbackKey
}: {
  popup: MarkerPopup
  base: string[]
  onPrev(): void
  onNext(): void
  onRollback(): void
  onDiff(): void
  onClose(): void
  rollbackKey?: string
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const onDown = (e: MouseEvent) => ref.current && !ref.current.contains(e.target as Node) && onClose()
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    // Defer so the opening click does not close it.
    const t = setTimeout(() => document.addEventListener('mousedown', onDown, true), 0)
    window.addEventListener('keydown', onKey, true)
    return () => {
      clearTimeout(t)
      document.removeEventListener('mousedown', onDown, true)
      window.removeEventListener('keydown', onKey, true)
    }
  }, [onClose])
  const h = popup.hunk
  const old = base.slice(h.oStart, h.oEnd)
  const btn = 'flex h-7 w-7 items-center justify-center rounded text-muted-foreground hover:bg-accent hover:text-foreground'
  return (
    <div ref={ref} className="absolute z-30 min-w-[260px] max-w-[70%] rounded-md border border-border bg-panel shadow-2xl" style={{ top: popup.top, left: popup.left }}>
      <div className="flex items-center gap-0.5 p-1">
        <button className={btn} title="Previous Change" onClick={onPrev}>
          <ArrowUp className="h-4 w-4" />
        </button>
        <button className={btn} title="Next Change" onClick={onNext}>
          <ArrowDown className="h-4 w-4" />
        </button>
        <button className={btn} title={`Rollback Lines${rollbackKey ? ` (${prettyKeyLocal(rollbackKey)})` : ''}`} onClick={onRollback}>
          <Undo2 className="h-4 w-4" />
        </button>
        <button className={btn} title="Show Diff" onClick={onDiff}>
          <GitCompare className="h-4 w-4" />
        </button>
        <span className="ml-2 text-[11px] text-muted-foreground">
          {hunkKind(h) === 'added' ? `${h.mEnd - h.mStart} added` : hunkKind(h) === 'deleted' ? `${old.length} deleted` : `${h.mEnd - h.mStart} changed`}
        </span>
      </div>
      {old.length > 0 && (
        <pre className="selectable max-h-60 overflow-auto border-t border-border bg-[#4A2A2A40] px-3 py-1.5 font-mono text-[12px] text-muted-foreground">{old.join('\n')}</pre>
      )}
    </div>
  )
}
