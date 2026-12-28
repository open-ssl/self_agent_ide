import { useCallback, useEffect, useRef, useState } from 'react'
import { isMac } from '@/lib/platform'
import { AlertTriangle, Check, Mail, RefreshCw, User } from 'lucide-react'
import type { ProviderUsage, RateLimitWindow, UsageInfo } from '@shared/types'
import { api, cn } from '@/lib/utils'
import { useApp } from '@/store/app'

function resetIn(w: RateLimitWindow) {
  const s = Math.max(0, w.resetsAt - Date.now() / 1000)
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  return d > 0 ? `${d}d ${h}h` : h > 0 ? `${h}h ${m}m` : `${m}m`
}

const pctOf = (w?: RateLimitWindow) => (w ? Math.round(w.utilization * 100) : null)
const tone = (p: number) => (p > 85 ? 'text-destructive' : p > 60 ? 'text-warning' : 'text-success')

function Row({ label, w }: { label: string; w?: RateLimitWindow }) {
  const p = pctOf(w)
  const filled = p === null ? 0 : Math.min(10, Math.ceil(p / 10))
  return (
    <div className="flex items-center gap-2 font-mono text-[11px]">
      <span className="w-9 text-muted-foreground">{label}</span>
      <span className="flex gap-px">
        {Array.from({ length: 10 }, (_, i) => (
          <span key={i} className={cn('h-2.5 w-1.5 rounded-[1px]', i < filled ? (p! > 85 ? 'bg-destructive' : p! > 60 ? 'bg-warning' : 'bg-primary') : 'bg-muted-foreground/25')} />
        ))}
      </span>
      <span className="w-9 text-right">{p === null ? '—' : `${p}%`}</span>
      {p !== null && (p > 85 ? <AlertTriangle className="h-3 w-3 text-destructive" /> : <Check className={cn('h-3 w-3', tone(p))} />)}
      <span className="ml-auto text-muted-foreground">{w ? resetIn(w) : ''}</span>
    </div>
  )
}

type OcWindow = { percent: number; resetsAt: string }
/** OpenCode quota window → the same shape Claude's rows use. */
function ocWin(w?: OcWindow): RateLimitWindow | undefined {
  if (!w) return undefined
  const t = Date.parse(w.resetsAt)
  return { utilization: w.percent / 100, resetsAt: Number.isFinite(t) ? t / 1000 : Date.now() / 1000 }
}

/** OpenCode-only card, laid out like Claude's: quota windows, no prices or tokens. */
function OcCard({ u }: { u?: ProviderUsage }) {
  return (
    <>
      <div className="mb-2 text-[13px] font-semibold">OpenCode</div>
      {!u?.connected ? (
        <div className="text-muted-foreground">Not connected</div>
      ) : (
        <div className="flex items-center gap-2">
          <User className="h-3.5 w-3.5 text-muted-foreground" />
          <span>API key connected</span>
        </div>
      )}
      {u?.connected && (u.quota ? (
        <>
          <div className="mb-1 mt-3 flex text-[11px] text-muted-foreground">
            <span>Progress</span>
            <span className="ml-auto">Resets in</span>
          </div>
          <div className="space-y-1">
            <Row label="Today" w={ocWin(u.quota.rolling)} />
            <Row label="7d" w={ocWin(u.quota.weekly)} />
            <Row label="30d" w={ocWin(u.quota.monthly)} />
          </div>
        </>
      ) : (
        <div className="mt-3 text-muted-foreground">No subscription usage from OpenCode</div>
      ))}
    </>
  )
}

/** Status bar triggers "◇ OpenCode" and "✻ Claude", each with its own usage card on hover/click. */
export function UsagePopover() {
  const { setOverlay } = useApp()
  const [info, setInfo] = useState<UsageInfo | null>(null)
  const [open, setOpen] = useState<'claude' | 'opencode' | 'codex' | null>(null)
  const [cx, setCx] = useState<{ installed?: boolean; loggedIn?: boolean } | null>(null)
  const [pinned, setPinned] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [stale, setStale] = useState(false)
  const hideT = useRef<ReturnType<typeof setTimeout> | null>(null)
  const account = useRef<string | null>(null)
  const userRefresh = useRef(false)

  const root = useApp((st) => st.spaces.find((x) => x.id === st.activeSpaceId)?.root)
  const [others, setOthers] = useState<ProviderUsage[]>([])
  // Every other connected provider's usage (Claude's quota comes from the backend's usage state).
  const loadOthers = useCallback(() => api.providers.usage(root).then((l) => setOthers((l ?? []).filter((u) => u.kind === 'spend')), () => {}), [root])
  const load = useCallback(
    () =>
      api.usage.get().then(
        (res) => {
          const next = res.account ?? ''
          if (account.current !== null && account.current !== next && !userRefresh.current) {
            setError(null)
            setStale(false)
          }
          account.current = next
          setInfo(res)
          // The backend answer is authoritative for the current account.
          useApp.setState({ rateLimits: res.limits })
        },
        () => {},
      ),
    [],
  )
  useEffect(() => {
    void load()
  }, [load])

  const limits = info?.limits ?? {}
  const p5 = pctOf(limits.fiveHour)
  const p7 = pctOf(limits.sevenDay)
  const worst = Math.max(p5 ?? 0, p7 ?? 0)

  const showClaude = useApp((st) => st.settings?.providers.showLimits?.claude) !== false
  const showOC = useApp((st) => st.settings?.providers.showLimits?.opencode) === true
  const showCodex = useApp((st) => st.settings?.providers.showLimits?.codex) !== false
  const ocQuota =others.find((u) => u.id === 'opencode')?.quota
  const ocPcts = [ocQuota?.rolling, ocQuota?.weekly, ocQuota?.monthly].map((w) => pctOf(ocWin(w)))
  const ocWorst = Math.max(0, ...ocPcts.map((x) => x ?? 0))
  // The OpenCode gauge is kept fresh in the background while it is switched on.
  useEffect(() => {
    if (!showOC) return
    void loadOthers()
    const t = setInterval(() => void loadOthers(), 5 * 60_000)
    return () => clearInterval(t)
  }, [showOC, loadOthers])
  const loadCodex = () => api.providers.list(root).then((l) => setCx(l.find((p) => p.id === 'codex') ?? null), () => {})
  const show = (which: 'claude' | 'opencode' | 'codex') => {
    if (hideT.current) clearTimeout(hideT.current)
    if (pinned && open !== which) return
    setOpen(which)
    if (which === 'codex') void loadCodex()
    else if (which === 'opencode') void loadOthers()
    // Opening the card re-reads the limits (free: no model call), at most once a minute.
    else if (!busy && Date.now() - lastRefresh.current > 60_000) void refresh()
  }
  const hide = () => {
    if (pinned) return
    hideT.current = setTimeout(() => setOpen(null), 200)
  }
  const toggle = (which: 'claude' | 'opencode' | 'codex') => {
    const pin = !(pinned && open === which)
    setPinned(pin)
    setOpen(pin ? which : null)
  }
  const close = () => (setPinned(false), setOpen(null))
  const lastRefresh = useRef(0)
  const refreshOc = async () => {
    setBusy(true)
    await loadOthers()
    setBusy(false)
  }
  const refresh = async () => {
    setBusy(true)
    userRefresh.current = true
    try {
      const res = await api.usage.refresh()
      lastRefresh.current = Date.now()
      account.current = res.account ?? ''
      setError(null)
      setStale(false)
      setInfo(res)
      // The fresh reading wins over limits remembered from earlier agent turns.
      useApp.setState({ rateLimits: res.limits })
    } catch (e) {
      setError(e instanceof Error && e.message ? e.message : 'Failed to refresh usage limits')
      setStale(true)
      // Reconcile with the backend's current-account state so stale agent-store values cannot win.
      await load()
    } finally {
      userRefresh.current = false
      setBusy(false)
    }
  }
  const updated = info?.updatedAt ? new Date(info.updatedAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : 'never'
  const link = 'cursor-pointer text-primary hover:underline'

  return (
    <div className="relative flex items-center gap-3" onMouseLeave={hide}>
      {showOC && (
        <button className={cn('flex items-center gap-1 hover:text-foreground', ocWorst > 85 ? 'text-destructive' : ocWorst > 60 ? 'text-warning' : '')} title="OpenCode: today · 7d · 30d" onMouseEnter={() => show('opencode')} onClick={() => toggle('opencode')}>
          <span>◇ OpenCode</span>
          {ocQuota ? ocPcts.map((x) => (x === null ? '—' : `${x}%`)).join(' · ') : 'Usage'}
        </button>
      )}
      {showCodex && <button className="flex items-center gap-1 hover:text-foreground" title="Codex status. Hide it in Settings → Providers → Show limits in the status bar" onMouseEnter={() => show('codex')} onClick={() => toggle('codex')}>
        <span>{isMac ? '⌘' : 'Ctrl'} Codex</span>
      </button>}
      {showClaude && <button
        className={cn('flex items-center gap-1 hover:text-foreground', worst > 85 ? 'text-destructive' : worst > 60 ? 'text-warning' : '')}
        title="Claude usage. Choose which limits to show in Settings → Providers → Show limits in the status bar"
        onMouseEnter={() => show('claude')}
        onClick={() => toggle('claude')}
      >
        <span>✻ Claude</span>
        {p5 === null && p7 === null ? 'Usage' : `${p5 ?? '—'}% · ${p7 ?? '—'}%`}
      </button>}
      {open && (
        <>
          {pinned && <div className="fixed inset-0 z-40" onClick={close} />}
          <div onMouseEnter={() => hideT.current && clearTimeout(hideT.current)} className="absolute bottom-6 right-0 z-50 w-[320px] max-w-[calc(100vw-16px)] rounded-lg border border-border bg-panel p-3 text-[12px] text-foreground shadow-2xl">
            {open === 'codex' ? (
              <>
                <div className="mb-2 text-[13px] font-semibold">Codex</div>
                <div className="text-muted-foreground">{!cx?.installed ? 'Not installed' : !cx.loggedIn ? 'Not signed in' : 'Signed in with ChatGPT'}</div>
              </>
            ) : open === 'opencode' ? (
              <OcCard u={others.find((u) => u.id === 'opencode')} />
            ) : (
            <>
            <div className="mb-2 text-[13px] font-semibold">{info?.provider ?? 'Claude'}</div>
            <div className="space-y-1">
              <div className="flex items-center gap-2">
                <User className="h-3.5 w-3.5 text-muted-foreground" />
                <span>{[info?.name, info?.plan && info.plan[0].toUpperCase() + info.plan.slice(1)].filter(Boolean).join(' · ') || 'Unknown account'}</span>
              </div>
              {info?.account && (
                <div className="flex items-center gap-2">
                  <Mail className="h-3.5 w-3.5 text-muted-foreground" />
                  <span className="truncate text-primary">{info.account}</span>
                </div>
              )}
            </div>
            <div className="mb-1 mt-3 flex text-[11px] text-muted-foreground">
              <span>Progress</span>
              <span className="ml-auto">Resets in</span>
            </div>
            <div className="space-y-1">
              <Row label="5h" w={limits.fiveHour} />
              <Row label="7d" w={limits.sevenDay} />
            </div>
            {error && (
              <div className="mt-2 flex items-start gap-1.5 rounded border border-destructive/40 bg-destructive/10 p-1.5 text-[11px] text-destructive">
                <AlertTriangle className="mt-px h-3 w-3 shrink-0" />
                <span>{error}</span>
              </div>
            )}
            {stale && !error && (
              <div className="mt-2 text-[11px] text-warning">Showing cached limits.</div>
            )}
            </>
            )}
            <div className="mt-3 flex items-center gap-1.5 border-t border-border pt-2 text-[11px]">
              <span className={link} onClick={() => void api.app.openExternal(open === 'opencode' ? 'https://opencode.ai/workspace' : 'https://claude.ai/settings/usage')}>Usage</span>
              <span className="text-muted-foreground">·</span>
              <span className={cn(link, 'flex items-center gap-1')} onClick={() => !busy && void (open === 'codex' ? loadCodex() : open === 'opencode' ? refreshOc() : refresh())}>
                {busy && <RefreshCw className="h-3 w-3 animate-spin" />}Refresh
              </span>
              <span className="text-muted-foreground">·</span>
              <span className={link} onClick={() => (close(), setOverlay({ kind: 'settings', section: 'providers' }))}>Settings</span>
              {open === 'claude' && <span className="ml-auto text-muted-foreground">Updated {updated}</span>}
            </div>
          </div>
        </>
      )}
    </div>
  )
}
