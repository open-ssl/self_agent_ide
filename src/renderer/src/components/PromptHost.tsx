import { useEffect, useRef, useState } from 'react'
import { Folder, HelpCircle } from 'lucide-react'
import { FileIcon } from '@/components/FileIcon'
import { api } from '@/lib/utils'
import { create } from 'zustand'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

type Req =
  | { kind: 'input'; title: string; value: string; resolve: (v: string | null) => void }
  | { kind: 'choose'; title: string; options: string[]; resolve: (v: number | null) => void }
  | { kind: 'newFile'; resolve: (v: NewFileResult | null) => void }
  | { kind: 'confirm'; title: string; message: string; ok: string; resolve: (v: boolean) => void; checkbox?: string; onCheck?: (v: boolean) => void }
  | { kind: 'copyMove'; mode: 'copy' | 'move'; src: string; name: string; dir: string; resolve: (v: CopyMoveResult | null) => void }

export type CopyMoveResult = { name: string; dir: string; open: boolean }

export type NewFileResult = { name: string; isDir: boolean; /** Python package: directory + __init__.py */ pkg?: boolean }

/** Types offered by the New… popup (⌘N in the Project tree). Empty ext = name used as typed. */
const FILE_TYPES: { label: string; ext: string; dir?: boolean; pkg?: boolean; sample: string }[] = [
  { label: 'File', ext: '', sample: 'file.txt' },
  { label: 'Directory', ext: '', dir: true, sample: '' },
  { label: 'Python File', ext: '.py', sample: 'a.py' },
  { label: 'Python Package', ext: '', dir: true, pkg: true, sample: '' },
  { label: 'TypeScript File', ext: '.ts', sample: 'a.ts' },
  { label: 'JavaScript File', ext: '.js', sample: 'a.js' },
  { label: 'Markdown File', ext: '.md', sample: 'a.md' },
  { label: 'JSON File', ext: '.json', sample: 'a.json' },
  { label: 'YAML File', ext: '.yaml', sample: 'a.yaml' },
  { label: 'HTML File', ext: '.html', sample: 'a.html' },
  { label: 'CSS File', ext: '.css', sample: 'a.css' },
  { label: 'SQL File', ext: '.sql', sample: 'a.sql' },
  { label: 'Shell Script', ext: '.sh', sample: 'a.sh' },
  { label: 'Go File', ext: '.go', sample: 'a.go' },
  { label: 'EditorConfig File', ext: '', sample: '.editorconfig' }
]

const usePrompt = create<{ req: Req | null }>(() => ({ req: null }))

/** Async replacement for window.prompt (not available in the app's web view). */
export function askText(title: string, value = ''): Promise<string | null> {
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'input', title, value, resolve } }))
}

/** IDE-style "New" popup: type a name, pick a type. A name with an extension is used as is. */
export function askNewFile(): Promise<NewFileResult | null> {
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'newFile', resolve } }))
}

/**
 * IDE-style confirmation (window.confirm does not work in the macOS WebView).
 * Enter = OK, Esc = Cancel. Resolves true when confirmed.
 */
export function askConfirm(title: string, message: string, ok = 'OK'): Promise<boolean> {
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'confirm', title, message, ok, resolve } }))
}

/** Confirmation with a checkbox (e.g. "Don't ask again"); onCheck gets its final state. */
export function askConfirmWithCheckbox(title: string, message: string, ok: string, checkbox: string, onCheck: (v: boolean) => void): Promise<boolean> {
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'confirm', title, message, ok, resolve, checkbox, onCheck } }))
}

/** the IDE "Copy" / "Move" dialog for the Project tree. */
export function askCopyMove(mode: 'copy' | 'move', src: string, dir: string): Promise<CopyMoveResult | null> {
  const name = src.slice(src.lastIndexOf('/') + 1)
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'copyMove', mode, src, name, dir, resolve } }))
}

export function chooseOne(title: string, options: string[]): Promise<number | null> {
  return new Promise((resolve) => usePrompt.setState({ req: { kind: 'choose', title, options, resolve } }))
}

export function PromptHost() {
  const req = usePrompt((s) => s.req)
  const [value, setValue] = useState('')
  const [typeIdx, setTypeIdx] = useState(0)
  const [dir, setDir] = useState('')
  const [openAfter, setOpenAfter] = useState(true)
  const [checked, setChecked] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const dirRef = useRef<HTMLInputElement>(null)
  const okRef = useRef<HTMLButtonElement>(null)
  const [sel, setSel] = useState(0)

  useEffect(() => {
    if (req?.kind === 'input') {
      setValue(req.value)
      setTimeout(() => inputRef.current?.select(), 30)
    } else if (req?.kind === 'copyMove') {
      setValue(req.name)
      setDir(req.dir)
      setOpenAfter(req.mode === 'copy')
      setTimeout(() => {
        // Select the name without its extension, like a standard IDE.
        const el = req.mode === 'copy' ? inputRef.current : dirRef.current
        if (!el) return
        el.focus()
        const dot = req.mode === 'copy' ? req.name.lastIndexOf('.') : -1
        if (req.mode === 'copy') el.setSelectionRange(0, dot > 0 ? dot : req.name.length)
        else el.setSelectionRange(req.dir.lastIndexOf('/') + 1, req.dir.length)
      }, 30)
    } else if (req?.kind === 'confirm') {
      setChecked(false)
      // Something behind (e.g. a file opening in the editor) may grab focus: keep it on the main button.
      const keep = () => {
        const dlg = okRef.current?.closest('[role="dialog"]')
        if (okRef.current && dlg && !dlg.contains(document.activeElement)) okRef.current.focus()
      }
      setTimeout(keep, 30)
      setTimeout(keep, 200)
    } else if (req?.kind === 'newFile') {
      setValue('')
      setTypeIdx(0)
      setTimeout(() => inputRef.current?.focus(), 30)
    }
  }, [req])

  // Typing filters the types (like a standard IDE's "Search file type"); a name with "." keeps all types.
  const q = value.trim().toLowerCase()
  const shownTypes = req?.kind === 'newFile' && q && !q.includes('.') && !q.includes('/') ? FILE_TYPES.filter((t) => t.label.toLowerCase().includes(q)).concat(FILE_TYPES.filter((t) => !t.label.toLowerCase().includes(q))) : FILE_TYPES
  useEffect(() => {
    if (req?.kind !== 'choose') return
    setSel(0)
    const n = req.options.length
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') setSel((i) => (i + 1) % n)
      else if (e.key === 'ArrowUp') setSel((i) => (i - 1 + n) % n)
      else if (e.key === 'Enter') setSel((i) => { close(i); return i })
      else return
      e.preventDefault()
      e.stopPropagation()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [req]) // eslint-disable-line react-hooks/exhaustive-deps

  const close = (result: string | number | NewFileResult | CopyMoveResult | boolean | null) => {
    if (!req) return
    if (req.kind === 'confirm' && req.onCheck) req.onCheck(checked)
    if (req.kind === 'confirm' && result === null) result = false
    ;(req.resolve as (v: typeof result) => void)(result)
    usePrompt.setState({ req: null })
  }

  return (
    <Dialog open={!!req} onOpenChange={(o) => !o && close(null)}>
      <DialogContent className={req?.kind === 'copyMove' ? 'w-[640px] p-4' : req?.kind === 'confirm' ? 'w-[520px] p-5' : req?.kind === 'newFile' ? 'w-[360px] p-3' : 'w-[440px] p-4'} hideClose={req?.kind === 'newFile'}>
        {req?.kind === 'confirm' && (
          <div
            onKeyDown={(e) => {
              // A focused button handles Enter itself (Cancel or OK).
              if (e.key === 'Enter' && (document.activeElement as HTMLElement | null)?.tagName !== 'BUTTON') {
                e.preventDefault()
                close(true)
              }
            }}
          >
            <div className="flex gap-4">
              <HelpCircle className="mt-0.5 h-8 w-8 shrink-0 fill-primary text-panel" />
              <div className="min-w-0 flex-1">
                <DialogTitle className="mb-2 pr-8 text-[14px] font-semibold">{req.title}</DialogTitle>
                <div className="whitespace-pre-wrap break-words text-[13px] text-muted-foreground">{req.message}</div>
              </div>
            </div>
            <div className="mt-5 flex items-center justify-end gap-2">
              {req.checkbox && (
                <label className="mr-auto flex items-center gap-2 text-[13px]">
                  <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={checked} onChange={(e) => setChecked(e.target.checked)} />
                  {req.checkbox}
                </label>
              )}
              <Button variant="outline" onClick={() => close(false)}>
                Cancel
              </Button>
              <Button ref={okRef} autoFocus onClick={() => close(true)}>
                {req.ok}
              </Button>
            </div>
          </div>
        )}
        {req?.kind !== 'confirm' && req?.kind !== 'copyMove' && <DialogTitle className="mb-3 pr-8 text-sm font-semibold">{req?.kind === 'newFile' ? 'New' : req?.title}</DialogTitle>}
        {req?.kind === 'newFile' && (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const t = shownTypes[typeIdx] ?? FILE_TYPES[0]
              const name = value.trim().replace(/^\/+|\/+$/g, '') || (t.label === 'EditorConfig File' ? '.editorconfig' : '')
              if (!name) return
              const hasExt = /\.[^/.]+$/.test(name.split('/').pop() ?? '')
              close({ name: t.dir || hasExt || !t.ext ? name : name + t.ext, isDir: !!t.dir, pkg: t.pkg })
            }}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                e.preventDefault()
                const n = shownTypes.length || 1
                setTypeIdx((i) => (i + (e.key === 'ArrowDown' ? 1 : -1) + n) % n)
              }
            }}
          >
            <Input ref={inputRef} placeholder="Name, or type to find a file type" value={value} onChange={(e) => (setValue(e.target.value), setTypeIdx(0))} />
            <div className="mt-2 max-h-[50vh] space-y-0.5 overflow-auto text-[13px]">
              {shownTypes.map((t, i) => (
                <div
                  key={t.label}
                  className={'flex cursor-default items-center gap-2 rounded px-2 py-1 ' + (i === typeIdx ? 'bg-primary text-primary-foreground' : 'hover:bg-accent')}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => { setTypeIdx(i); inputRef.current?.focus() }}
                  onDoubleClick={() => { setTypeIdx(i); inputRef.current?.form?.requestSubmit() }}
                >
                  {t.dir ? <Folder className="h-4 w-4 shrink-0 text-[#AFB1B3]" /> : <FileIcon name={t.sample} />}
                  <span className="flex-1">{t.label}</span>
                  <span className="opacity-60">{t.ext}</span>
                </div>
              ))}
            </div>
            <div className="mt-2 text-[11px] text-muted-foreground">⏎ create · ↑↓ type · a name with an extension is used as is · folder/name creates folders</div>
          </form>
        )}
        {req?.kind === 'copyMove' && <DialogTitle className="mb-1 text-[13px] font-semibold text-muted-foreground">{req.mode === 'copy' ? 'Copy' : 'Move'}</DialogTitle>}
        {req?.kind === 'copyMove' && (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              const name = value.trim()
              const d = dir.trim().replace(/\/+$/, '')
              if (!name || !d.startsWith('/')) return
              close({ name, dir: d, open: openAfter })
            }}
            className="space-y-3"
          >
            <div className="truncate text-[13px] font-semibold" title={req.src}>
              {req.mode === 'copy' ? 'Copy' : 'Move'} {req.src}
            </div>
            {req.mode === 'copy' && (
              <label className="grid grid-cols-[96px_1fr] items-center gap-2 text-[13px]">
                New name:
                <Input ref={inputRef} value={value} onChange={(e) => setValue(e.target.value)} />
              </label>
            )}
            <label className="grid grid-cols-[96px_1fr_auto] items-center gap-2 text-[13px]">
              To directory:
              <Input ref={dirRef} value={dir} onChange={(e) => setDir(e.target.value)} className="font-mono text-[12px]" />
              <Button
                type="button"
                variant="outline"
                size="icon"
                title="Choose folder"
                onClick={async () => {
                  const d = await api.app.pickFolder()
                  if (d) setDir(d)
                }}
              >
                …
              </Button>
            </label>
            <div className="flex items-center gap-2">
              <label className="mr-auto flex items-center gap-2 text-[13px]">
                <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={openAfter} onChange={(e) => setOpenAfter(e.target.checked)} />
                Open in editor
              </label>
              <Button type="button" variant="outline" onClick={() => close(null)}>
                Cancel
              </Button>
              <Button type="submit">{req.mode === 'copy' ? 'OK' : 'Refactor'}</Button>
            </div>
          </form>
        )}
        {req?.kind === 'input' && (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              close(value.trim() || null)
            }}
            className="space-y-3"
          >
            <Input ref={inputRef} value={value} onChange={(e) => setValue(e.target.value)} />
            <div className="flex justify-end gap-2">
              <Button type="button" variant="ghost" onClick={() => close(null)}>
                Cancel
              </Button>
              <Button type="submit">OK</Button>
            </div>
          </form>
        )}
        {req?.kind === 'choose' && (
          <div className="max-h-80 overflow-auto">
            {req.options.map((o, i) => (
              <div key={i} className={`cursor-default truncate rounded px-2 py-1.5 hover:bg-accent ${i === sel ? 'bg-accent' : ''}`} onMouseEnter={() => setSel(i)} onClick={() => close(i)}>
                {o}
              </div>
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
