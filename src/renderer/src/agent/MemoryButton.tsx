import { useEffect } from 'react'
import { Brain } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useApp } from '@/store/app'

const RECHECK_MS = 2 * 60_000

/**
 * Brain button: long-term memory on/off for the project. When on it always shows whether the
 * memory server really answers (re-checked every 2 minutes), not just that it is enabled.
 */
export function MemoryButton({ spaceId }: { spaceId: string }) {
  const space = useApp((s) => s.spaces.find((x) => x.id === spaceId))
  const health = useApp((s) => (space ? s.memoryHealth[space.root] : undefined))
  const on = !!space?.memoryOn
  const root = space?.root

  useEffect(() => {
    if (!on || !root) return
    const st = useApp.getState()
    const h = st.memoryHealth[root]
    if (!h || Date.now() - h.checkedAt > RECHECK_MS) void st.checkMemory(root)
    // Not working: re-check often, so it turns green soon after the app behind it starts.
    const every = health?.status === 'connected' ? RECHECK_MS : 30_000
    const t = setInterval(() => void useApp.getState().checkMemory(root), every)
    return () => clearInterval(t)
  }, [on, root, health?.status])

  const memoryEnabled = useApp((st) => !!st.settings?.memory?.enabled)
  if (!space) return null
  const status = on ? health?.status ?? 'checking' : 'off'
  const tip =
    !memoryEnabled
      ? 'Long-term memory is off'
      : status === 'off'
      ? 'Memory off'
      : status === 'connected'
        ? `Memory on · "${health?.server}" connected`
        : status === 'checking'
          ? `Memory on · checking "${health?.server ?? '…'}"`
          : status === 'unconfigured'
            ? 'Memory on but not set up'
            : `Memory on · "${health?.server}" NOT connected (${health?.error ?? 'failed'})`
  return (
    <button
      title={tip}
      onClick={() => void useApp.getState().toggleMemory(spaceId)}
      onContextMenu={(e) => (e.preventDefault(), useApp.getState().setOverlay({ kind: 'settings', section: 'memory' }))}
      className={cn(
        'relative flex h-8 shrink-0 items-center gap-1 rounded-md px-1.5 text-[12px]',
        on ? (status === 'connected' ? 'text-success hover:bg-success/10' : status === 'checking' ? 'text-yellow-400 hover:bg-accent' : 'text-destructive hover:bg-destructive/10') : 'text-muted-foreground hover:bg-accent hover:text-foreground'
      )}
    >
      <Brain className="h-4 w-4" />
      {on && (
        <span className="relative flex h-2 w-2">
          {status === 'connected' && <span className="absolute inset-0 animate-ping rounded-full bg-success opacity-50" />}
          <span className={cn('relative h-2 w-2 rounded-full', status === 'connected' ? 'bg-success' : status === 'checking' ? 'animate-pulse bg-yellow-400' : 'bg-destructive')} />
        </span>
      )}
    </button>
  )
}
