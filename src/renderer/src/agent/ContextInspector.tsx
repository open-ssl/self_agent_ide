import { useEffect, useState } from 'react'
import type { CacheStats, Chat, ContextCategory, ContextTurnStat, ImageStats, LiveContext } from '@shared/types'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { api, errMsg, fmtTokens } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Copy } from 'lucide-react'
import { buildContextReport } from './contextReport'
import { SESSION_CACHE_READ_WARN, effectiveCompactLimit, sessionBudget, softWarnTokens } from '@shared/context'

const CATEGORY_LABEL: Record<ContextCategory, string> = {
  system: 'System & tools',
  user: 'User messages',
  assistant: 'Assistant replies',
  thinking: 'Thinking',
  toolInputs: 'Tool calls',
  toolResults: 'Tool results',
  attachments: 'Attachments',
  handbacks: 'Sub-agent answers',
  summary: 'Compaction summary',
  untracked: 'Earlier (not tracked)'
}

const label = (c: string) => CATEGORY_LABEL[c as ContextCategory] ?? c
export const categoryLabel = label
const pct = (v: number, total: number) => (total > 0 ? Math.round((v / total) * 100) : 0)

function Bar({ value, total }: { value: number; total: number }) {
  return (
    <div className="h-1.5 w-full overflow-hidden rounded bg-muted">
      <div className="h-full rounded bg-primary" style={{ width: `${Math.min(100, pct(value, total))}%` }} />
    </div>
  )
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="space-y-1.5">
      <h3 className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">{title}</h3>
      {children}
    </section>
  )
}

function cacheLine(c: CacheStats) {
  return `uncached ${fmtTokens(c.input)} · cache read ${fmtTokens(c.cacheRead)} · cache write ${fmtTokens(c.cacheWrite)} · output ${fmtTokens(c.output)}`
}

/** Context usage of a chat: categories, top consumers, growth per turn and sub-agents. */
export function ContextInspector({ chat, open, onOpenChange }: { chat: Chat; open: boolean; onOpenChange(v: boolean): void }) {
  const settings = useApp((s) => s.settings)
  const [stepsOpen, setStepsOpen] = useState(false)
  const ctx = chat.context
  const b = ctx?.breakdown
  const used = ctx?.usedTokens ?? 0
  const window = ctx?.contextWindow ?? 0
  const threshold = effectiveCompactLimit(window, settings)
  const warnAt = softWarnTokens(threshold, settings)
  const cats = Object.entries(b?.categories ?? {})
    .filter(([, v]) => (v ?? 0) > 0)
    .sort((a, c) => (c[1] ?? 0) - (a[1] ?? 0)) as [string, number][]
  const tools = Object.entries(b?.tools ?? {})
    .filter(([, v]) => v > 0)
    .sort((a, c) => c[1] - a[1])
    .slice(0, 8)
  const turns = [...(b?.turns ?? [])].reverse()
  const subs = [...(b?.subagents ?? [])].reverse()
  const lastCallTotal = b ? b.lastCall.input + b.lastCall.cacheRead + b.lastCall.cacheWrite : 0
  const budget = sessionBudget(chat, settings)
  const hit = b && lastCallTotal > 0 ? pct(b.lastCall.cacheRead, lastCallTotal) : null

  // The top layer: what is in the context now (last call), grouped into four readable rows.
  const catOf = (k: string) => (k === 'system' ? 'System & tools' : k === 'toolResults' ? 'Tool results' : k === 'toolInputs' ? 'Tool calls' : k === 'assistant' || k === 'user' || k === 'thinking' ? 'Assistant / User' : 'Other')
  const groups = new Map<string, number>()
  for (const [k, v] of cats) groups.set(catOf(k), (groups.get(catOf(k)) ?? 0) + v)
  const order = ['System & tools', 'Tool results', 'Tool calls', 'Assistant / User', 'Other']
  const rows = order.filter((g) => (groups.get(g) ?? 0) > 0).map((g) => [g, groups.get(g)!] as const)
  const cacheRead = b?.totals.cacheRead ?? 0
  // Re-reading the cache is cheap (≈10% of input), so a long session alone is no reason to move on:
  // warn only when the context itself has grown large (each call re-reads all of it) or the
  // session's reads are extreme. A briefing cannot beat re-reading a small context.
  const readAlert = lastCallTotal >= warnAt || cacheRead > SESSION_CACHE_READ_WARN
  const cost = b?.costUSD ?? 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] w-[640px] max-w-[95vw] flex-col">
        <div className="border-b border-border px-4 py-3">
          <div className="flex items-center justify-between gap-2 pr-6">
            <DialogTitle className="text-sm font-semibold">Context usage</DialogTitle>
            <button
              className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
              title="Copy the full report: totals, cache, every turn"
              onClick={() => {
                // The text is a promise so the write keeps the user gesture (WebKit drops it after an await).
                const text = api.agent.liveContext(chat.id).catch(() => null).then((live) => new Blob([buildContextReport(chat, live)], { type: 'text/plain' }))
                navigator.clipboard.write([new ClipboardItem({ 'text/plain': text })]).then(
                  () => useApp.getState().toast('Context report copied', 'info'),
                  (e) => useApp.getState().toast(`Copy failed: ${errMsg(e)}`, 'error')
                )
              }}
            >
              <Copy className="h-3.5 w-3.5" /> Copy report
            </button>
          </div>
          <div className="mt-2 grid grid-cols-3 gap-2">
            <Stat label="Context" value={`${fmtTokens(used)} / ${window ? fmtTokens(window) : '?'}`} />
            <Stat label="Left to compact" value={window ? `~${fmtTokens(Math.max(0, threshold - used))}` : '—'} tone={used >= warnAt ? 'warn' : undefined} />
            <Stat label="Session cost" value={cost > 0 ? fmtUSD(cost) : '—'} />
          </div>
          {/* Model ids are long ("opencode-go/deepseek-v4.1-flash"): full width and wrapped, never cut. */}
          <div className="mt-2 rounded-md border border-border px-2 py-1.5">
            <div className="text-[10px] uppercase tracking-wide text-muted-foreground">Last model</div>
            <div className="break-all font-semibold tabular-nums text-[11px] leading-tight">{ctx?.model || '—'}</div>
          </div>
        </div>
        <div className="space-y-4 overflow-y-auto scroll-smooth px-4 py-3 text-[12px]">
          {!b ? (
            <div className="text-muted-foreground">No breakdown yet: it starts with the next message.</div>
          ) : (
            <>
              <Section title="In context now · last call">
                {rows.map(([k, v]) => (
                  <div key={k} className="grid grid-cols-[130px_1fr_80px] items-center gap-2">
                    <span>{k}</span>
                    <Bar value={v} total={used} />
                    <span className="text-right tabular-nums">
                      {fmtTokens(v)} <span className="text-muted-foreground">{pct(v, used)}%</span>
                    </span>
                  </div>
                ))}
                <div className="text-[11px] text-muted-foreground">Total measured by the API; the split is estimated.</div>
              </Section>

              <Section title="Thread budget">
                <div className="grid grid-cols-[130px_1fr_80px] items-center gap-2">
                  <span>Tool calls</span>
                  <Bar value={budget.toolCalls} total={budget.toolLimit || budget.toolCalls || 1} />
                  <span className="text-right tabular-nums">
                    {budget.toolCalls}
                    {budget.toolLimit ? <span className="text-muted-foreground"> / {budget.toolLimit}</span> : null}
                  </span>
                </div>
                <div className="grid grid-cols-[130px_1fr_80px] items-center gap-2">
                  <span>Context</span>
                  <Bar value={budget.usedK} total={budget.ctxLimitK || budget.usedK || 1} />
                  <span className="text-right tabular-nums">
                    {budget.usedK}k{budget.ctxLimitK ? <span className="text-muted-foreground"> / {budget.ctxLimitK}k</span> : null}
                  </span>
                </div>
                {budget.level !== 'ok' && (
                  <div className={budget.level === 'over' ? 'text-destructive' : 'text-warning'}>
                    {budget.level === 'over' ? 'New chat suggested' : 'Near the limit'}: {budget.reason}
                  </div>
                )}
                {readAlert && (
                  <div className="text-warning">
                    Context {fmtTokens(lastCallTotal)} per call; session cache read <span className="tabular-nums">{fmtTokens(cacheRead)}</span> (counts ≈{fmtTokens(Math.round(cacheRead / 10))} against limits). Every call re-reads the whole context: for a new task a briefing or new chat is cheaper.
                  </div>
                )}
              </Section>

              <Section title="Usage by model">
                {Object.keys(b.modelStats ?? {}).length === 0 && <div className="text-muted-foreground">No model calls recorded yet.</div>}
                {Object.entries(b.modelStats ?? {}).filter(([m]) => !m.startsWith("<")).map(([m, v]) => (
                  <div key={m} className="space-y-0.5">
                    <div className="break-all font-medium">{m}</div>
                    <div className="tabular-nums text-muted-foreground">
                      {v.requests} req · in {fmtTokens(v.input)} · out {fmtTokens(v.output)} · cache {fmtTokens(v.cacheRead)}/{fmtTokens(v.cacheWrite)}
                    </div>
                  </div>
                ))}
              </Section>

              <Section title="Tokens per step · last 3">
                {turns.length === 0 && <div className="text-muted-foreground">No steps yet.</div>}
                {turns.slice(0, 3).map((t) => (
                  <StepRow key={`${t.turn}-${t.ts}`} t={t} />
                ))}
                {turns.length > 3 && (
                  <button className="text-[11px] text-primary hover:underline" onClick={() => setStepsOpen(true)}>
                    All {turns.length} steps…
                  </button>
                )}
              </Section>
              <Dialog open={stepsOpen} onOpenChange={setStepsOpen}>
                <DialogContent className="flex max-h-[80vh] w-[560px] max-w-[95vw] flex-col">
                  <div className="border-b border-border px-4 py-3">
                    <DialogTitle className="text-sm font-semibold">Tokens per step</DialogTitle>
                  </div>
                  <div className="space-y-2 overflow-y-auto px-4 py-3 text-[12px]">
                    {turns.map((t) => (
                      <StepRow key={`${t.turn}-${t.ts}`} t={t} />
                    ))}
                  </div>
                </DialogContent>
              </Dialog>

              <Fold title="Live transcript · recent items">{() => <LiveSection chat={chat} />}</Fold>

              {(b.top?.length ?? 0) > 0 && (
                <Fold title="Largest items in context" hint={fmtTokens(b.top![0].tokens)}>
                  {() =>
                    b.top!.slice(0, 10).map((t, i) => (
                      <div key={i} className="flex justify-between gap-3">
                        <span className="truncate">
                          <span className="text-muted-foreground">#{t.turn} · {label(t.category)} · </span>
                          {t.label}
                        </span>
                        <span className="shrink-0 tabular-nums">{fmtTokens(t.tokens)}</span>
                      </div>
                    ))
                  }
                </Fold>
              )}

              {tools.length > 0 && (
                <Fold title="Tool results by tool" hint={tools.slice(0, 2).map(([k, v]) => `${k} ${fmtTokens(v)}`).join(' · ')}>
                  {() =>
                    tools.map(([k, v]) => (
                      <div key={k} className="grid grid-cols-[130px_1fr_80px] items-center gap-2">
                        <span>{k}</span>
                        <Bar value={v} total={used} />
                        <span className="text-right tabular-nums">{fmtTokens(v)}</span>
                      </div>
                    ))
                  }
                </Fold>
              )}

              {(Object.keys(chat.toolOutput ?? {}).length > 0 || chat.images || (chat.folded?.calls ?? 0) > 0) && (
                <Fold title="Tool output & image optimizations">{() => <Optimizations chat={chat} />}</Fold>
              )}

              <Fold title="Local models · cache · growth per turn" hint={hit !== null ? `${hit}% cache hit` : undefined}>
                {() => (
                  <>
                    <LocalModels chat={chat} />
                    <Section title="Cache · tokens">
                      <div>Last call: {cacheLine(b.lastCall)}</div>
                      <div className="text-muted-foreground">
                        Session, {b.calls} calls: {cacheLine(b.totals)}
                        {b.compactions ? ` · compacted ${b.compactions}×` : ''}
                        {b.trimmed ? ` · trimmed ≈${fmtTokens(b.trimmed)}` : ''}
                      </div>
                    </Section>
                    {Object.keys(b.modelCost ?? {}).length > 1 && (
                      <Section title="Cost by model">
                        {Object.entries(b.modelCost ?? {})
                          .sort((a, c) => c[1] - a[1])
                          .map(([m, v]) => (
                            <div key={m} className="grid grid-cols-[130px_1fr_80px] items-center gap-2">
                              <span className="truncate">{m}</span>
                              <Bar value={v} total={cost} />
                              <span className="text-right tabular-nums">{fmtUSD(v)}</span>
                            </div>
                          ))}
                      </Section>
                    )}
                    {turns.length > 0 && (
                      <Section title="Growth per turn">
                        {turns.slice(0, 30).map((t) => {
                          const growth = Object.entries(t.growth)
                            .filter(([, v]) => (v ?? 0) > 0)
                            .sort((a, c) => (c[1] ?? 0) - (a[1] ?? 0)) as [string, number][]
                          return (
                            <div key={t.turn} className="rounded border border-border px-2 py-1.5">
                              <div className="flex justify-between gap-3">
                                <span className="truncate">
                                  #{t.turn} {t.prompt || '—'}
                                </span>
                                <span className="shrink-0 tabular-nums">
                                  {fmtTokens(t.startCtx)} → {fmtTokens(t.endCtx)}
                                  {t.compacted ? ' · compacted' : ''}
                                </span>
                              </div>
                              <div className="text-[11px] text-muted-foreground">
                                {t.calls} calls · {t.toolCalls} tools
                                {t.subagents ? ` · ${t.subagents} sub-agents` : ''}
                                {t.costUSD ? ` · ${fmtUSD(t.costUSD)}` : ''}
                                {t.route ? ` · ${t.route.model}` : ''}
                                {growth.length > 0 && ' · +' + growth.slice(0, 3).map(([k, v]) => `${label(k)} ${fmtTokens(v)}`).join(', ')}
                              </div>
                            </div>
                          )
                        })}
                      </Section>
                    )}
                    {subs.length > 0 && (
                      <Section title="Sub-agents">
                        {subs.slice(0, 30).map((s) => (
                          <div key={s.itemId} className="rounded border border-border px-2 py-1.5">
                            <div className="flex justify-between gap-3">
                              <span className="truncate">
                                #{s.turn} {s.type}
                                {s.description ? ` · ${s.description}` : ''}
                              </span>
                              <span className="shrink-0 tabular-nums">→ main +{fmtTokens(s.handback)}</span>
                            </div>
                            <div className="text-[11px] text-muted-foreground">
                              {s.model || '?'} · {s.calls} calls · peak {fmtTokens(s.peakContext)} · {s.status}
                            </div>
                          </div>
                        ))}
                      </Section>
                    )}
                  </>
                )}
              </Fold>
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function StepRow({ t }: { t: ContextTurnStat }) {
  return (
    <div className="rounded border border-border px-2 py-1.5">
      <div className="flex justify-between gap-3">
        <span className="truncate">
          #{t.turn} {t.prompt || '—'}
        </span>
        <span className="shrink-0 tabular-nums">{fmtTokens(t.startCtx)} → {fmtTokens(t.endCtx)}</span>
      </div>
      <div className="text-[11px] tabular-nums text-muted-foreground">
        {t.calls} calls · {t.toolCalls} tools · in {fmtTokens(t.cache.input)} · out {fmtTokens(t.cache.output)} · cache {fmtTokens(t.cache.cacheRead)}/{fmtTokens(t.cache.cacheWrite)}
        {t.costUSD ? ` · ${fmtUSD(t.costUSD)}` : ''}
      </div>
    </div>
  )
}

function Stat({ label: l, value, tone }: { label: string; value: string; tone?: 'warn' }) {
  return (
    <div className="min-w-0 rounded-md border border-border px-2 py-1.5">
      <div className="text-[10px] uppercase tracking-wide text-muted-foreground">{l}</div>
      <div className={`truncate font-semibold tabular-nums text-sm ${tone === 'warn' ? 'text-warning' : ''}`} title={value}>
        {value}
      </div>
    </div>
  )
}

/** A collapsed sub-block; its content is built (and, for Live, polled) only while open. */
function Fold({ title, hint, children }: { title: string; hint?: string; children: () => React.ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <details className="group rounded-md border border-border" onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}>
      <summary className="flex cursor-pointer select-none items-center gap-2 px-2.5 py-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
        <span className="transition-transform group-open:rotate-90">›</span>
        <span className="flex-1">{title}</span>
        {hint && <span className="font-normal normal-case tracking-normal tabular-nums">{hint}</span>}
      </summary>
      {open && <div className="space-y-3 border-t border-border px-2.5 py-2">{children()}</div>}
    </details>
  )
}

function Optimizations({ chat }: { chat: Chat }) {
  const order = ['deterministic', 'ollama']
  const rank = (k: string) => (order.includes(k) ? order.indexOf(k) : 2)
  const rows = Object.entries(chat.toolOutput ?? {}).sort((a, c) => rank(a[0]) - rank(c[0]))
  const saved = rows.reduce((n, [, u]) => n + Math.max(0, u.rawChars - u.outChars), 0)
  const count = rows.reduce((n, [, u]) => n + u.results, 0)
  const img: [string, ImageStats][] = chat.images
    ? [
        ['Images, in turn', chat.images.hook],
        ['Images, after turn', chat.images.transcript]
      ]
    : []
  return (
    <>
      {rows.length > 0 && (
        <Section title={`Tool output · ${count} shrunk · −${fmtTokens(Math.ceil(saved / 3.5))}`}>
          {rows.map(([level, u]) => (
            <div key={level} className="grid grid-cols-[1fr_50px_120px] items-center gap-2 text-muted-foreground">
              <span className="truncate">{level}</span>
              <span className="text-right tabular-nums">{u.results}×</span>
              <span className="text-right tabular-nums">
                {fmtTokens(Math.ceil(u.rawChars / 3.5))} → {fmtTokens(Math.ceil(u.outChars / 3.5))}
              </span>
            </div>
          ))}
        </Section>
      )}
      {(chat.folded?.calls ?? 0) > 0 && (
        <div className="text-muted-foreground">
          Folded call arguments: {chat.folded!.calls} (−{fmtChars(chat.folded!.chars)})
        </div>
      )}
      {img.map(([k, s]) => (
        <div key={k} className="grid grid-cols-[1fr_auto] gap-2 text-muted-foreground">
          <span>{k}</span>
          <span className="tabular-nums">
            {s.shrunk} shrunk (−{fmtChars(s.savedChars)}) · {s.duplicates} dup (−{fmtChars(s.dupChars)})
            {s.warnings > 0 ? ` · ${s.warnings} too large` : ''}
          </span>
        </div>
      ))}
    </>
  )
}

function LocalModels({ chat }: { chat: Chat }) {
  const rows = Object.entries(chat.localModels ?? {}).sort((a, c) => c[1].saved - a[1].saved)
  if (!rows.length) return null
  const calls = rows.reduce((n, [, u]) => n + u.calls, 0)
  const saved = rows.reduce((n, [, u]) => n + u.saved, 0)
  return (
    <Section title={`Local models · $0 · ${calls} calls · −${fmtTokens(saved)}`}>
      {rows.map(([k, u]) => (
        <div key={k} className="grid grid-cols-[1fr_50px_80px] items-center gap-2 text-muted-foreground">
          <span className="truncate">{k}</span>
          <span className="text-right tabular-nums">{u.calls}×</span>
          <span className="text-right tabular-nums">−{fmtTokens(u.saved)}</span>
        </div>
      ))}
    </Section>
  )
}

/** Under a user message: what its turn(s) added to the context, by category; click for details. */
export function TurnUsage({ chat, itemId, text }: { chat: Chat; itemId: string; text: string }) {
  const [open, setOpen] = useState(false)
  // Turns recorded before itemId existed are matched by their (clipped) prompt.
  const head = (text ?? "").trim().slice(0, 40)
  const turns = (chat.context?.breakdown?.turns ?? []).filter((t) => t.itemId === itemId || (!t.itemId && head !== '' && t.prompt.startsWith(head)))
  if (!turns.length) return null
  const start = turns[0].startCtx
  const end = turns[turns.length - 1].endCtx
  const growth: Record<string, number> = {}
  let calls = 0
  for (const t of turns) {
    calls += t.calls
    for (const [k, v] of Object.entries(t.growth)) growth[k] = (growth[k] ?? 0) + (v ?? 0)
  }
  const top = Object.entries(growth)
    .filter(([, v]) => v > 0)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 3)
  const delta = end - start
  return (
    <>
      <button
        className="mt-1 flex w-full items-center gap-1.5 rounded px-1 text-left text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
        title="Context used by this turn · click for the full breakdown"
        onClick={() => setOpen(true)}
      >
        <span className="tabular-nums">
          {fmtTokens(start)} → {fmtTokens(end)} ({delta >= 0 ? '+' : ''}
          {fmtTokens(delta)})
        </span>
        <span>· {calls} calls</span>
        {top.length > 0 && <span className="truncate">· {top.map(([k, v]) => `${label(k)} ${fmtTokens(v)}`).join(', ')}</span>}
        {turns.some((t) => t.compacted) && <span>· compacted</span>}
        {turns.some((t) => t.trimmed) && <span>· trimmed ≈{fmtTokens(turns.reduce((a, t) => a + (t.trimmed ?? 0), 0))}</span>}
      </button>
      {open && <ContextInspector chat={chat} open={open} onOpenChange={setOpen} />}
    </>
  )
}

const fmtUSD = (v: number) => (v < 0.01 ? `$${v.toFixed(4)}` : `$${v.toFixed(2)}`)

function fmtChars(n: number): string {
  return n >= 1000 ? `${(n / 1000).toFixed(n >= 100_000 ? 0 : 1)}k chars` : `${n} chars`
}

/** Read from the CLI session transcript; refreshed every 3 s while the agent works. */
function LiveSection({ chat }: { chat: Chat }) {
  const [lc, setLc] = useState<LiveContext | null>(null)
  const [err, setErr] = useState('')
  const running = chat.status === 'running'
  useEffect(() => {
    let alive = true
    const load = () =>
      api.agent.liveContext(chat.id).then(
        (v) => alive && (setLc(v), setErr('')),
        (e) => alive && setErr(errMsg(e))
      )
    void load()
    const t = running ? window.setInterval(load, 3000) : undefined
    return () => {
      alive = false
      if (t) window.clearInterval(t)
    }
  }, [chat.id, running])
  if (err && !lc) return <div className="text-muted-foreground">{err}</div>
  if (!lc) return null
  const cats = Object.entries(lc.categories).filter(([, v]) => v > 0).sort((a, c) => c[1] - a[1])
  const total = lc.lastContext || cats.reduce((n, [, v]) => n + v, 0)
  const tools = Object.entries(lc.toolsOut).filter(([, v]) => v > 0).sort((a, c) => c[1] - a[1]).slice(0, 6)
  return (
    <Section title={`From the CLI transcript${running ? ' · updating' : ''}`}>
      <div>
        Last call {fmtTokens(lc.lastContext)}{lc.lastModel ? ` (${lc.lastModel})` : ''} · {lc.calls} calls · {lc.toolCalls} tools · session cache read {fmtTokens(lc.cacheRead)}
        {lc.subCalls > 0 ? ` · sub-agents ${lc.subCalls} calls, read ${fmtTokens(lc.subCacheRead)}` : ''}
      </div>
      {cats.map(([k, v]) => (
        <div key={k} className="grid grid-cols-[150px_1fr_70px] items-center gap-2">
          <span>{label(k)}</span>
          <Bar value={v} total={total} />
          <span className="text-right tabular-nums">{fmtTokens(v)}</span>
        </div>
      ))}
      {tools.length > 0 && (
        <div className="text-muted-foreground">Tool results: {tools.map(([t, v]) => `${t} ${fmtTokens(v)}`).join(' · ')}</div>
      )}
      {lc.top.slice(0, 8).map((it, i) => (
        <div key={i} className="grid grid-cols-[60px_110px_1fr] items-center gap-2 text-muted-foreground">
          <span className="text-right tabular-nums">{fmtTokens(it.tokens)}</span>
          <span className="truncate">{it.tool ? `${it.tool} ${it.kind === 'tool_input' ? 'input' : 'result'}` : it.kind}</span>
          <span className="selectable truncate font-mono text-[11px]" title={it.target}>{it.target}</span>
        </div>
      ))}
      <div className="truncate text-[11px] text-muted-foreground" title={lc.path}>
        “System & tools” here = last call minus the transcript (prompt, tool schemas, CLAUDE.md, memory). {lc.path}
      </div>
    </Section>
  )
}
