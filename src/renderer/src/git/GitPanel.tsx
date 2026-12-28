import { askConfirm } from '@/components/PromptHost'
import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowDown, ArrowUp, GitBranch, History, RefreshCw, RotateCcw, Minus, Plus } from 'lucide-react'
import type { GitStatus } from '@shared/types'
import { api, basename, cn, errMsg } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp, type Space } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Switch } from '@/components/ui/switch'
import { Select } from '@/components/ui/select'
import { askText, chooseOne } from '@/components/PromptHost'
import { modKey } from '@/lib/platform'

const LABEL: Record<string, string> = { M: 'M', A: 'A', D: 'D', R: 'R', '?': 'U', C: 'C' }

export function GitPanel({ space }: { space: Space }) {
  const toast = useApp((s) => s.toast)
  const [status, setStatus] = useState<GitStatus | null>(null)
  const [branches, setBranches] = useState<string[]>([])
  const [message, setMessage] = useState('')
  const [amend, setAmend] = useState(false)
  const [busy, setBusy] = useState(false)
  const [log, setLog] = useState<{ hash: string; message: string; author: string; date: string }[] | null>(null)
  const msgRef = useRef<HTMLTextAreaElement>(null)

  const refresh = useCallback(async () => {
    try {
      const s = await api.git.status(space.root)
      setStatus(s)
      if (s.isRepo) setBranches((await api.git.branches(space.root)).all.filter((b) => !b.startsWith('remotes/')))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }, [space.root, toast])

  useEffect(() => {
    void refresh()
    msgRef.current?.focus()
  }, [refresh])

  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | null = null
    return api.on.fs((e) => {
      if (e.root !== space.root) return
      if (t) clearTimeout(t)
      t = setTimeout(() => void refresh(), 400)
    })
  }, [space.root, refresh])

  useEffect(() => bus.on('gitChanged', () => void refresh()), [refresh])

  useEffect(
    () =>
      bus.on('vcsHistory', async (p) => {
        if (p.spaceId !== space.id) return
        const l = await api.git.log(space.root, 30).catch(() => [])
        if (!l.length) return
        const i = await chooseOne('Previous Commit Messages', l.map((c) => c.message))
        if (i !== null) setMessage(l[i].message)
      }),
    [space.id, space.root]
  )

  const run = async (fn: () => Promise<unknown>, okMsg?: string) => {
    setBusy(true)
    try {
      const r = await fn()
      if (okMsg) toast(typeof r === 'string' && r ? `${okMsg}: ${r}` : okMsg)
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setBusy(false)
      void refresh()
    }
  }

  const openDiff = async (path: string, staged: boolean) => {
    try {
      const d = await api.git.diff(space.root, path, staged)
      bus.emit('openDiff', { spaceId: space.id, diff: { path, staged, ...d } })
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  if (!status) return <div className="h-full bg-panel" />
  if (!status.isRepo)
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 bg-panel p-4 text-center text-muted-foreground">
        Project is not a Git repository
        <Button variant="outline" onClick={() => run(() => api.git.init(space.root), 'Repository created')}>
          Create Git repository
        </Button>
      </div>
    )

  const staged = status.files.filter((f) => f.staged)
  const unstaged = status.files.filter((f) => f.workingDir !== ' ' && f.workingDir !== '')

  const commit = () => {
    if (!message.trim()) return toast('Enter a commit message', 'error')
    if (!staged.length && !amend) return toast('No staged files', 'error')
    void run(async () => {
      const h = await api.git.commit(space.root, message, amend)
      setMessage('')
      setAmend(false)
      return h
    }, 'Commit')
  }

  const Row = ({ path, code, isStaged }: { path: string; code: string; isStaged: boolean }) => (
    <div className="group flex h-[22px] cursor-default items-center gap-1.5 px-2 hover:bg-accent/60" onClick={() => openDiff(path, isStaged)}>
      <span className={cn('w-3 text-center font-mono text-[11px]', code === '?' ? 'text-[#D1675A]' : code === 'A' ? 'text-success' : 'text-[#6897BB]')}>{LABEL[code] ?? code}</span>
      <span className="truncate">{basename(path)}</span>
      <span className="truncate text-xs text-muted-foreground">{path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''}</span>
      <div className="ml-auto hidden gap-0.5 group-hover:flex">
        {!isStaged && (
          <button title="Rollback" className="rounded p-0.5 hover:bg-accent" onClick={async (e) => { e.stopPropagation(); if (await askConfirm('Rollback', `Rollback changes in ${path}?`, 'Rollback')) run(() => api.git.discard(space.root, [path])) }}>
            <RotateCcw className="h-3.5 w-3.5" />
          </button>
        )}
        <button
          title={isStaged ? 'Unstage' : 'Stage'}
          className="rounded p-0.5 hover:bg-accent"
          onClick={(e) => (e.stopPropagation(), run(() => (isStaged ? api.git.unstage(space.root, [path]) : api.git.stage(space.root, [path]))))}
        >
          {isStaged ? <Minus className="h-3.5 w-3.5" /> : <Plus className="h-3.5 w-3.5" />}
        </button>
      </div>
    </div>
  )

  return (
    <div className="flex h-full flex-col bg-panel text-[13px]">
      <div className="flex h-9 shrink-0 items-center gap-1 px-3">
        <span className="font-semibold">Commit</span>
        <div className="flex-1" />
        <Button variant="ghost" size="icon" title="Refresh" onClick={refresh} disabled={busy}>
          <RefreshCw />
        </Button>
        <Button variant="ghost" size="icon" title={`Pull${status.behind ? ` (${status.behind})` : ''}`} onClick={() => run(() => api.git.pull(space.root), 'Pull')} disabled={busy}>
          <ArrowDown />
        </Button>
        <Button variant="ghost" size="icon" title={`Push${status.ahead ? ` (${status.ahead})` : ''}`} onClick={() => run(() => api.git.push(space.root), 'Push')} disabled={busy}>
          <ArrowUp />
        </Button>
        <Button variant="ghost" size="icon" title="History" onClick={async () => setLog(log ? null : await api.git.log(space.root, 100))}>
          <History />
        </Button>
      </div>
      <div className="flex items-center gap-2 px-3 pb-2">
        <GitBranch className="h-4 w-4 shrink-0 text-muted-foreground" />
        <Select
          value={status.branch ?? ''}
          onChange={async (b) => {
            if (b !== '__new') return run(() => api.git.checkout(space.root, b, false), `Checkout ${b}`)
            const n = await askText('New branch name')
            if (n) void run(() => api.git.checkout(space.root, n, true), `Branch ${n}`)
          }}
          options={[...branches.map((b) => ({ value: b, label: b })), { value: '__new', label: '+ New Branch…' }]}
          className="h-7"
        />
      </div>

      {log ? (
        <div className="min-h-0 flex-1 overflow-auto">
          {log.map((c) => (
            <div key={c.hash} className="border-b border-border/50 px-3 py-1.5">
              <div className="truncate">{c.message}</div>
              <div className="text-xs text-muted-foreground">
                {c.hash.slice(0, 8)} · {c.author} · {new Date(c.date).toLocaleString()}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto">
          <div className="flex items-center justify-between px-3 py-1 text-xs font-semibold text-muted-foreground">
            Staged ({staged.length})
            {staged.length > 0 && <button className="hover:text-foreground" onClick={() => run(() => api.git.unstage(space.root, staged.map((f) => f.path)))}>Unstage all</button>}
          </div>
          {staged.map((f) => <Row key={'s' + f.path} path={f.path} code={f.index} isStaged />)}
          <div className="mt-2 flex items-center justify-between px-3 py-1 text-xs font-semibold text-muted-foreground">
            Changes ({unstaged.length})
            {unstaged.length > 0 && <button className="hover:text-foreground" onClick={() => run(() => api.git.stage(space.root, unstaged.map((f) => f.path)))}>Stage all</button>}
          </div>
          {unstaged.map((f) => <Row key={'u' + f.path} path={f.path} code={f.workingDir} isStaged={false} />)}
          {status.files.length === 0 && <div className="px-3 py-4 text-muted-foreground">No changes</div>}
        </div>
      )}

      <div className="shrink-0 space-y-2 border-t border-border p-3">
        <Textarea
          ref={msgRef}
          value={message}
          onChange={(e) => setMessage(e.target.value)}
          placeholder="Commit Message"
          className="min-h-[72px] resize-y"
          onKeyDown={(e) => e.key === 'Enter' && modKey(e) && (e.preventDefault(), commit())}
        />
        <div className="flex items-center gap-2">
          <Button onClick={commit} disabled={busy}>
            Commit
          </Button>
          <Button variant="outline" onClick={() => run(async () => { await api.git.commit(space.root, message, amend); setMessage(''); return api.git.push(space.root) }, 'Commit and Push')} disabled={busy || !message.trim()}>
            Commit and Push…
          </Button>
          <label className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
            <Switch checked={amend} onCheckedChange={setAmend} /> Amend
          </label>
        </div>
      </div>
    </div>
  )
}
