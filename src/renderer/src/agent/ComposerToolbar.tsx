import { useEffect, useRef, useState } from 'react'
import * as DM from '@radix-ui/react-dropdown-menu'
import { Activity, AtSign, BarChart3, Bell, BookOpen, Bot, Box, Brain, Bug, Calendar, Check, ChevronDown, Clock, Cloud, Code2, Coffee, Compass, Cpu, Database, Dumbbell, Eye, FileCode, FileSearch, FileText, Flag, FlaskConical, Folder, Gauge, GitBranch, GitMerge, GitPullRequest, Globe, Hammer, Hand, Heart, KeyRound, Layers, LayoutGrid, Lightbulb, ListChecks, Lock, Mail, Map, MessageCircleQuestion, MessageSquare, Package, Paintbrush, Palette, Paperclip, Pencil, PenLine, Pin, Plus, Rocket, Scissors, ScrollText, Search, Server, Settings2, ShieldAlert, ShieldCheck, Slash, Smartphone, Sparkles, SquareTerminal, Star, Target, TestTube2, TextSelect, Wand2, Wrench, Zap } from 'lucide-react'
import { codexModels, isDeepSeek, modelList, useCodexModels, useModels } from '@/lib/models'
import type { AgentMode, Chat, ChatOverrides, ModelTier, RouteInfo } from '@shared/types'
import { api, cn, fmtTokens } from '@/lib/utils'
import { useApp } from '@/store/app'
import { effectiveCompactLimit, softWarnTokens } from '@shared/context'
import { Tip } from '@/components/ui/tooltip'
import { Switch } from '@/components/ui/switch'
import { ContextInspector } from './ContextInspector'

export type Effort = NonNullable<ChatOverrides['effort']>
export const EFFORTS: Effort[] = ['low', 'medium', 'high', 'xhigh', 'max']
const EFFORT_LABEL: Record<Effort, string> = { low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high', max: 'Max' }

const OVERRIDES_KEY = (chatId: string) => `self_ide.overrides.${chatId}`

export function loadOverrides(chatId: string | null): ChatOverrides {
  if (!chatId) return {}
  try {
    return JSON.parse(localStorage.getItem(OVERRIDES_KEY(chatId)) || '{}')
  } catch {
    return {}
  }
}

export function saveOverrides(chatId: string | null, o: ChatOverrides) {
  if (!chatId) return
  try {
    if (o.model || o.effort || o.thinking !== undefined) localStorage.setItem(OVERRIDES_KEY(chatId), JSON.stringify(o))
    else localStorage.removeItem(OVERRIDES_KEY(chatId))
  } catch {
    /* ignore */
  }
  // The backend follows the picker for the turns it sends by itself (auto plan, continuations).
  void api.agent.setOverrides(chatId, o.model || o.effort || o.thinking !== undefined ? o : null).catch(() => {})
}

const rawLabel = (id: string) =>
  id.startsWith('codex:') ? `Codex · ${codexModels().find((m) => m.id === id)?.name ?? id.slice(6)}` : id.startsWith('opencode:') ? id.slice(9).replace(/^ollama\//, 'Ollama · ').replace(/^opencode\//, 'OpenCode Zen · ') : (modelList().find((m) => m.id === id)?.label.replace(' (latest)', '') ?? id)
/** The model a tier falls back to when the mode leaves it empty: the global setting from General. */
const tierDefault = (tier: ModelTier) => {
  const p = useApp.getState().settings?.providers
  const v = tier === 'heavy' ? p?.heavyModel : tier === 'mid' ? p?.midModel : p?.smallModel
  return v ?? ''
}
/** Never blank: an empty or "default" id shows the global model of that tier with "(default)". */
export const modelLabel = (id: string, tier: ModelTier = 'heavy') =>
  id && id !== 'default' ? rawLabel(id) : `${rawLabel(tierDefault(tier))} (default)`
export const modeTier = (m: AgentMode): ModelTier => (m.supervisor || !m.primary ? 'heavy' : m.primary)
export const modeModel = (m: AgentMode) => {
  const t = modeTier(m)
  return t === 'heavy' ? m.heavyModel : t === 'mid' ? m.midModel || '' : m.lightModel
}
/** Label of the model the mode's session runs on. */
export const modeModelLabel = (m: AgentMode) => modelLabel(modeModel(m), modeTier(m))

const chip =
  'flex h-6 shrink-0 whitespace-nowrap items-center gap-1 rounded-md px-1.5 text-[11px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring data-[state=open]:bg-accent data-[state=open]:text-foreground'
const menuCls = 'z-[150] min-w-[200px] rounded-md border border-border bg-panel p-1 text-[12px] shadow-lg'
const itemCls =
  'flex cursor-default select-none items-center gap-2 rounded px-2 py-1.5 outline-none data-[highlighted]:bg-accent data-[disabled]:opacity-50 [&_svg]:h-3.5 [&_svg]:w-3.5 [&_svg]:shrink-0'

/** "+" menu: upload files, mention a project file, add editor context. */
export function PlusMenu(p: { onUpload(): void; onMention(): void; onAddFile(): void; onAddSelection(): void; hasFile: boolean; hasSelection: boolean }) {
  return (
    <DM.Root modal={false}>
      <Tip content="Add files and context">
        <DM.Trigger className={chip} aria-label="Add files and context">
          <Plus className="h-3.5 w-3.5" />
        </DM.Trigger>
      </Tip>
      <DM.Portal>
        <DM.Content collisionPadding={8} side="top" align="start" sideOffset={6} className={menuCls}>
          <DM.Item className={itemCls} onSelect={p.onUpload}>
            <Paperclip /> Upload from computer
          </DM.Item>
          <DM.Item className={itemCls} onSelect={p.onMention}>
            <AtSign /> Mention file…
          </DM.Item>
          <DM.Separator className="my-1 h-px bg-border" />
          <DM.Item className={itemCls} disabled={!p.hasFile} onSelect={p.onAddFile}>
            <FileCode /> Add context: current file
          </DM.Item>
          <DM.Item className={itemCls} disabled={!p.hasSelection} onSelect={p.onAddSelection}>
            <TextSelect /> Add context: selection
          </DM.Item>
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

export function SlashButton({ onClick }: { onClick(): void }) {
  return (
    <Tip content="Commands, skills and modes">
      <button className={chip} onClick={onClick} aria-label="Open commands">
        <Slash className="h-3.5 w-3.5" />
      </button>
    </Tip>
  )
}

/** Pin/unpin a mode as a one-click button above the input (saved to the global modes). */
export async function togglePinMode(id: string) {
  const all = await api.settings.getModes()
  await api.settings.setModes(all.map((m) => (m.id === id ? { ...m, pinned: !m.pinned } : m)))
  await useApp.getState().reloadConfig()
}

/** Icons available for modes (also offered in Settings → Agent Modes). */
export const MODE_ICONS: Record<string, typeof Zap> = {
  zap: Zap, scroll: ScrollText, search: Search, help: MessageCircleQuestion, code: Code2, shield: ShieldCheck,
  hand: Hand, bug: Bug, sparkles: Sparkles, wrench: Wrench, book: BookOpen, rocket: Rocket,
  brain: Brain, lightbulb: Lightbulb, target: Target, flask: FlaskConical, test: TestTube2, terminal: SquareTerminal,
  database: Database, server: Server, cloud: Cloud, globe: Globe, lock: Lock, key: KeyRound, eye: Eye, filesearch: FileSearch,
  file: FileText, folder: Folder, git: GitBranch, merge: GitMerge, pr: GitPullRequest, package: Package, box: Box,
  layers: Layers, layout: LayoutGrid, palette: Palette, pen: PenLine, edit: Pencil, scissors: Scissors, broom: Paintbrush,
  hammer: Hammer, cog: Settings2, gauge: Gauge, chart: BarChart3, activity: Activity, clock: Clock, calendar: Calendar,
  list: ListChecks, compass: Compass, map: Map, flag: Flag, star: Star, heart: Heart, coffee: Coffee, bot: Bot,
  message: MessageSquare, mail: Mail, bell: Bell, shieldalert: ShieldAlert, wand: Wand2, cpu: Cpu, smartphone: Smartphone
}
export const modeIcon = (m: AgentMode | undefined) => MODE_ICONS[m?.icon ?? ''] ?? Sparkles

export function ModeChip({
  modes,
  current,
  onSelect,
  effort,
  modeEffort,
  onEffort
}: {
  modes: AgentMode[]
  current: AgentMode | undefined
  onSelect(id: string): void
  effort?: Effort
  modeEffort?: Effort
  onEffort?(e: Effort | undefined): void
}) {
  // Set when the pin was pressed, so the row's own "select mode + close" is skipped.
  const pinPressed = useRef(false)
  const CurIcon = modeIcon(current)
  return (
    <DM.Root>
      <DM.Trigger className={chip} title="Agent mode (⇧⇥ to switch)">
        <CurIcon className="h-3.5 w-3.5" />
        <span className="max-w-[90px] truncate">{current?.label ?? 'Mode'}</span>
        <ChevronDown className="h-3 w-3" />
      </DM.Trigger>
      <DM.Portal>
        <DM.Content collisionPadding={8} side="top" align="start" sideOffset={6} className="z-[150] w-[380px] rounded-xl border border-border bg-panel p-1.5 text-[13px] shadow-2xl">
          <div className="flex items-center justify-between px-2.5 pb-1.5 pt-1">
            <span className="text-[12px] font-medium text-muted-foreground">Modes</span>
            <span className="flex items-center gap-1 text-[11px] text-muted-foreground">
              <kbd className="rounded border border-border px-1 font-sans">⇧</kbd>+<kbd className="rounded border border-border px-1 font-sans">tab</kbd> to switch
            </span>
          </div>
          {modes.map((m) => {
            const Icon = modeIcon(m)
            // A routed mode has no fixed model: the router picks it for every message.
            const model = m.supervisor ? `${modelLabel(m.heavyModel)} → ${modelLabel(m.lightModel, 'light')}` : m.routing === 'auto' ? 'router picks per message' : modeModelLabel(m)
            return (
              <DM.Item
                key={m.id}
                className="group flex cursor-default select-none items-start gap-3 rounded-lg px-2.5 py-2 outline-none data-[highlighted]:bg-accent"
                onSelect={(e) => {
                  if (pinPressed.current) {
                    pinPressed.current = false
                    e.preventDefault() // keep the menu open, don't change the mode
                    return
                  }
                  onSelect(m.id)
                }}
              >
                <Icon className="mt-0.5 h-[18px] w-[18px] shrink-0 text-muted-foreground" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="font-medium">{m.label}</span>
                    <span className="truncate text-[11px] text-muted-foreground">{model}</span>
                  </div>
                  <div className="text-[12px] leading-snug text-muted-foreground">{m.description || (m.prefix ? m.prefix.slice(0, 110) : 'Your text is sent as is')}</div>
                </div>
                <Tip content={m.pinned ? 'Remove the button above the input' : 'Show as a button above the input'}>
                  <button
                    className={cn('mt-0.5 rounded p-0.5 hover:bg-background', m.pinned ? 'text-primary opacity-60 group-hover:opacity-100' : 'text-muted-foreground opacity-0 group-hover:opacity-100')}
                    onPointerDown={(e) => {
                      // Radix selects the row on pointer-up, before a click would fire — act on press.
                      e.preventDefault()
                      e.stopPropagation()
                      pinPressed.current = true
                      void togglePinMode(m.id)
                    }}
                    onClick={(e) => (e.preventDefault(), e.stopPropagation())}
                  >
                    <Pin className="h-3.5 w-3.5" />
                  </button>
                </Tip>
                <Check className={cn('mt-0.5 h-4 w-4 shrink-0', m.id !== current?.id && 'invisible')} />
              </DM.Item>
            )
          })}
          {onEffort && (
            <>
              <div className="my-1.5 border-t border-border" />
              <div className="flex items-center gap-3 px-1">
                <Dumbbell className="h-[18px] w-[18px] shrink-0 text-muted-foreground" />
                <div className="min-w-0 flex-1">
                  <EffortSlider value={effort} modeDefault={modeEffort} onChange={onEffort} />
                </div>
              </div>
            </>
          )}
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

/** Read-only: a mode other than Auto runs on its own models and efforts (Settings → Agent Modes). */
export function ModeModelsChip({ mode }: { mode: AgentMode | undefined }) {
  if (!mode) return null
  const eff = (tier: 'heavy' | 'mid' | 'light') => {
    const main = mode.supervisor || !mode.primary ? 'heavy' : mode.primary
    const e = mode.efforts?.[tier] ?? (tier === main ? mode.effort : undefined)
    return e ? ` · ${EFFORT_LABEL[e]}` : ''
  }
  const think = (tier: 'heavy' | 'mid' | 'light', model: string) => (isDeepSeek(model) ? ` · Thinking ${mode.thinking?.[tier] ? 'on' : 'off'}` : '')
  // Orchestration names no models here (they never fit); the tooltip lists every tier.
  const label = mode.supervisor ? 'Orchestration' : modeModelLabel(mode)
  const tiers = [
    `Heavy: ${modelLabel(mode.heavyModel)}${eff('heavy')}${think('heavy', mode.heavyModel)}`,
    `Mid: ${modelLabel(mode.midModel || '', 'mid')}${eff('mid')}${think('mid', mode.midModel || '')}`,
    `Light: ${modelLabel(mode.lightModel, 'light')}${eff('light')}${think('light', mode.lightModel)}`
  ]
  return (
    <span className={cn(chip, 'cursor-default')} title={`${mode.label} runs its own orchestration${mode.routing === 'auto' ? ' (router picks the tier)' : ''}:\n${tiers.join('\n')}\nChange it in Settings → Agents. Only Fast lets you pick a model here.`}>
      <span className="max-w-[160px] truncate">{label}</span>
    </span>
  )
}

export function ModelChip({ mode, overrides, onChange, route }: { mode: AgentMode | undefined; overrides: ChatOverrides; onChange(o: ChatOverrides): void; route?: RouteInfo }) {
  useModels((s) => s.list) // re-render when the subscription's list arrives
  const codex = useCodexModels()
  // Auto picks model and effort per message: the chat's route is the last turn, not the next one,
  // so only a chat override names a model here. Everything else is "Auto" (Settings → Agent Modes).
  const routed = mode?.routing === 'auto' && !overrides.model
  const effective = overrides.model ?? ''
  // Chat override wins; otherwise the mode's own effort (the slider's default), never a stale route.
  const effEffort = overrides.effort ?? mode?.effort
  const label = `${routed ? 'Auto' : effective ? modelLabel(effective) : mode ? modeModelLabel(mode) : '—'}${effEffort ? ` · ${EFFORT_LABEL[effEffort]}` : ''}`
  const lastTurn = route ? `\nLast turn: ${modelLabel(route.model)}${route.effort ? ` · ${route.effort}` : ''} — ${route.reason} (${route.source})` : ''
  const title = overrides.model ? 'Model override for this chat' : routed ? `The router picks model and effort per message${lastTurn}` : 'Model from the mode'
  return (
    <DM.Root>
      <DM.Trigger className={cn(chip, (overrides.model || overrides.effort) && 'text-foreground')} title={title}>
        <span className="max-w-[140px] truncate">{label}</span>
        <ChevronDown className="h-3 w-3" />
      </DM.Trigger>
      <DM.Portal>
        <DM.Content collisionPadding={8} side="top" align="end" sideOffset={6} className={cn(menuCls, 'w-[300px]')}>
          <DM.Item className={itemCls} onSelect={() => onChange({ ...overrides, model: undefined })}>
            <div className="min-w-0 flex-1">
              <div>Use mode default</div>
              <div className="truncate text-[11px] text-muted-foreground">{mode ? `${mode.label}: ${mode.routing === 'auto' ? 'the router picks the model per message' : modeModelLabel(mode)}` : '—'}</div>
            </div>
            <Check className={cn(overrides.model && 'invisible')} />
          </DM.Item>
          <DM.Separator className="my-1 h-px bg-border" />
          {modelList().map((m) => (
            <DM.Item key={m.id} className={itemCls} onSelect={() => onChange({ ...overrides, model: m.id })}>
              <div className="min-w-0 flex-1">
                <div>{m.label}</div>
                {m.description && <div className="truncate text-[11px] text-muted-foreground">{m.description}</div>}
              </div>
              <Check className={cn(overrides.model !== m.id && 'invisible')} />
            </DM.Item>
          ))}
          {codex.map((m) => (
            <DM.Item key={m.id} className={itemCls} onSelect={() => onChange({ ...overrides, model: m.id })}>
              <div className="min-w-0 flex-1">Codex · {m.name ?? m.label}</div>
              <Check className={cn(overrides.model !== m.id && 'invisible')} />
            </DM.Item>
          ))}
          <DM.Separator className="my-1 h-px bg-border" />
          <EffortSlider value={overrides.effort} modeDefault={mode?.effort} onChange={(effort) => onChange({ ...overrides, effort })} />
          {isDeepSeek(overrides.model) && (
            <div className="mt-1.5 flex items-center justify-between gap-3 px-3 py-1.5 text-[13px]" title="DeepSeek reasons before most tool calls, which slows a turn down. Off by default.">
              <span>Thinking</span>
              <Switch checked={!!overrides.thinking} onCheckedChange={(thinking) => onChange({ ...overrides, thinking })} />
            </div>
          )}
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

function EffortSlider({ value, modeDefault, onChange }: { value: Effort | undefined; modeDefault?: Effort; onChange(e: Effort | undefined): void }) {
  const shown = value ?? modeDefault
  const idx = shown ? EFFORTS.indexOf(shown) : -1
  const track = useRef<HTMLDivElement>(null)
  // Act on pointer-down: inside a Radix menu a plain click can be swallowed before it fires.
  const press = (fn: () => void) => (e: React.PointerEvent) => {
    e.preventDefault()
    e.stopPropagation()
    fn()
  }
  // Drag: fraction 0..1 of the track while the pointer is down; null when idle.
  const [drag, setDrag] = useState<number | null>(null)
  const fracAt = (clientX: number) => {
    const r = track.current?.getBoundingClientRect()
    if (!r) return 0
    const pad = 10 // track inset (0.625rem)
    return Math.min(1, Math.max(0, (clientX - r.left - pad) / Math.max(1, r.width - pad * 2)))
  }
  const pickAt = (clientX: number) => onChange(EFFORTS[Math.round(fracAt(clientX) * (EFFORTS.length - 1))])
  const pos = drag ?? (idx >= 0 ? idx / (EFFORTS.length - 1) : 0)
  const dragLabel = drag !== null ? EFFORT_LABEL[EFFORTS[Math.round(drag * (EFFORTS.length - 1))]] : null
  return (
    <div className="px-2 py-1.5" onKeyDown={(e) => {
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
        e.preventDefault()
        e.stopPropagation()
        const next = Math.min(EFFORTS.length - 1, Math.max(0, (idx < 0 ? 1 : idx) + (e.key === 'ArrowRight' ? 1 : -1)))
        onChange(EFFORTS[next])
      }
    }}>
      <div className="mb-2 flex items-center text-[12px]">
        <span>Effort</span>
        <span className="ml-1 text-muted-foreground">({dragLabel ?? (value ? EFFORT_LABEL[value] : modeDefault ? `${EFFORT_LABEL[modeDefault]} · from mode` : 'Default')})</span>
        <div className="flex-1" />
        {value && (
          <button className="rounded px-1 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground" onPointerDown={press(() => onChange(undefined))}>
            Reset
          </button>
        )}
      </div>
      <div
        ref={track}
        className="relative h-5 cursor-pointer touch-none select-none"
        role="slider"
        aria-label="Effort"
        aria-valuetext={shown ? EFFORT_LABEL[shown] : 'Default'}
        tabIndex={0}
        onPointerDown={(e) => {
          e.preventDefault()
          e.stopPropagation()
          e.currentTarget.setPointerCapture(e.pointerId)
          setDrag(fracAt(e.clientX))
        }}
        onPointerMove={(e) => drag !== null && setDrag(fracAt(e.clientX))}
        onPointerUp={(e) => {
          if (drag === null) return
          setDrag(null)
          pickAt(e.clientX)
        }}
        onPointerCancel={() => setDrag(null)}
      >
        {/* Track, filled part and ticks; the thumb follows the pointer and snaps on release. */}
        <div className="absolute left-2.5 right-2.5 top-1/2 h-1 -translate-y-1/2 rounded bg-muted" />
        <div
          className={cn('absolute left-2.5 top-1/2 h-1 -translate-y-1/2 rounded bg-primary', drag === null && 'transition-[width] duration-200 ease-out')}
          style={{ width: `calc((100% - 1.25rem) * ${pos})` }}
        />
        {EFFORTS.map((e, i) => (
          <span
            key={e}
            className={cn('absolute top-1/2 h-1.5 w-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full', i / (EFFORTS.length - 1) <= pos ? 'bg-primary' : 'bg-muted-foreground/50')}
            style={{ left: `calc(0.625rem + (100% - 1.25rem) * ${i / (EFFORTS.length - 1)})` }}
          />
        ))}
        {(shown || drag !== null) && (
          <span
            className={cn(
              'absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-panel bg-primary shadow',
              drag === null ? 'transition-[left] duration-200 ease-out' : 'scale-110'
            )}
            style={{ left: `calc(0.625rem + (100% - 1.25rem) * ${pos})` }}
          />
        )}
      </div>
      <div className="mt-1 flex justify-between text-[10px] text-muted-foreground">
        <span>Low</span>
        <span>Max</span>
      </div>
    </div>
  )
}

/** Re-render every `ms` so time-based chips stay current. */
function useNow(ms: number) {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), ms)
    return () => clearInterval(t)
  }, [ms])
  return now
}

/** Prompt cache clock: 1-hour cache counted from the last assistant message. */
export function CacheChip({ chat }: { chat: Chat | undefined }) {
  const now = useNow(30_000)
  const last = useRef(0)
  last.current = 0
  for (let i = (chat?.items.length ?? 0) - 1; i >= 0; i--) {
    const it = chat!.items[i]
    if (it.kind === 'assistant') {
      last.current = it.ts
      break
    }
  }
  if (!last.current) return null
  const left = 60 - Math.floor((now - last.current) / 60_000)
  if (left <= 0) return null
  return (
    <Tip content={`Prompt cache warm, about ${left} min left`} side="top">
      <span className={cn(chip, 'cursor-default hover:bg-transparent')}>
        <Clock className="h-3.5 w-3.5" />
        {left}m
      </span>
    </Tip>
  )
}

export function CompactChip({ chat, compact }: { chat: Chat | undefined; compact?: boolean }) {
  const [inspect, setInspect] = useState(false)
  const settings = useApp((s) => s.settings)
  const c = chat?.context
  if (!chat || !c?.contextWindow) return null
  const threshold = effectiveCompactLimit(c.contextWindow, settings)
  const warnAt = softWarnTokens(threshold, settings)
  const left = Math.max(0, threshold - c.usedTokens)
  const pct = Math.round((left / threshold) * 100)
  const warn = c.usedTokens >= warnAt
  return (
    <>
    <Tip
      side="top"
      content={
        <div className="min-w-[14rem] space-y-1 py-0.5 leading-snug">
          <div>
            <span className="font-semibold tabular-nums">~{left >= 1000 && left < 1_000_000 ? `${(left / 1000).toFixed(1)}k` : fmtTokens(left)}</span> tokens left
            <span className="text-muted-foreground"> · compact at </span>
            <span className="tabular-nums">~{fmtTokens(threshold)}</span>
          </div>
          <div className="text-muted-foreground">
            {c.model ? <>Model: <span className="text-foreground">{c.model}</span> · </> : null}
            <span className="tabular-nums text-foreground">{fmtTokens(c.usedTokens)}</span> / <span className="tabular-nums">{fmtTokens(c.contextWindow)}</span>
          </div>
          {warn && <div className="text-warning">Over the soft limit ({fmtTokens(warnAt)}): consider a new chat</div>}
          <div className="mt-1 border-t border-border pt-1 text-[11px] text-muted-foreground">Click for breakdown</div>
        </div>
      }
    >
      <button className={cn(chip, pct < 10 ? 'text-destructive' : (pct < 30 || warn) && 'text-warning')} onClick={() => setInspect(true)}>
        <Gauge className="h-3.5 w-3.5" />≈{pct}%{compact ? '' : ' to compact'}
        <span className="sr-only">{fmtTokens(left)} tokens</span>
      </button>
    </Tip>
    {inspect && <ContextInspector chat={chat} open={inspect} onOpenChange={setInspect} />}
    </>
  )
}

export function AgentsChip({ count, onClick, compact }: { count: number; onClick(): void; compact?: boolean }) {
  return (
    <Tip content="Running sub-agents · open the Agent map" side="top">
      <button className={chip} onClick={onClick}>
        <span className={cn('h-1.5 w-1.5 rounded-full', count ? 'animate-pulse bg-success' : 'bg-muted-foreground/60')} />
        {count}{compact ? '' : ` ${count === 1 ? 'agent' : 'agents'}`}
      </button>
    </Tip>
  )
}
