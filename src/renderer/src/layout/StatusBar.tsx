import { useEffect, useState } from 'react'
import { GitBranch } from 'lucide-react'
import { api, relPath } from '@/lib/utils'
import { useApp } from '@/store/app'
import { UsagePopover } from './UsagePopover'
import { ContextMeter } from '@/agent/AgentPanel'

export function StatusBar() {
  const { spaces, activeSpaceId, chats, setOverlay } = useApp()
  const space = spaces.find((s) => s.id === activeSpaceId)
  const chat = space?.activeChatId ? chats[space.activeChatId] : undefined
  const [branch, setBranch] = useState<string | null>(null)
  const [claude, setClaude] = useState<{ ok: boolean; text: string } | null>(null)

  useEffect(() => {
    if (!space) return setBranch(null)
    const load = () => api.git.status(space.root).then((s) => setBranch(s.branch), () => setBranch(null))
    void load()
    let t: ReturnType<typeof setTimeout> | null = null
    return api.on.fs((e) => {
      if (e.root !== space.root || !e.path.includes('.git')) return
      if (t) clearTimeout(t)
      t = setTimeout(load, 300)
    })
  }, [space?.root]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    api.providers.list().then(
      (l) => {
        const c = l.find((p) => p.id === 'claude')
        setClaude(c ? { ok: c.installed && c.loggedIn, text: c.installed ? (c.loggedIn ? `Claude ${c.version ?? ''} · ${c.plan ?? ''}` : 'Claude: not logged in') : 'Claude not found' } : null)
      },
      () => setClaude({ ok: false, text: 'Claude: error' })
    )
  }, [])

  return (
    <div className="flex h-6 shrink-0 items-center gap-3 border-t border-border bg-panel px-3 text-[11px] text-muted-foreground">
      {space && <span>{space.name}{space.activeFile && ` › ${relPath(space.root, space.activeFile)}`}</span>}
      <div className="flex-1" />
      {branch && (
        <span className="flex items-center gap-1">
          <GitBranch className="h-3 w-3" />
          {branch}
        </span>
      )}
      {chat?.context && <ContextMeter chat={chat} />}
      <UsagePopover />
      {claude && (
        <button className="flex items-center gap-1 hover:text-foreground" onClick={() => setOverlay({ kind: 'settings', section: 'providers' })}>
          <span className={`h-1.5 w-1.5 rounded-full ${claude.ok ? 'bg-success' : 'bg-destructive'}`} />
          {claude.text}
        </button>
      )}
    </div>
  )
}
