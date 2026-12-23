import { askConfirm } from '@/components/PromptHost'
import { MODE_ICONS } from '@/agent/ComposerToolbar'
import { Eye, EyeOff } from 'lucide-react'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { useEffect, useMemo, useState } from 'react'
import { Copy, Plus, RotateCcw, Trash2, ArrowUp, ArrowDown } from 'lucide-react'
import { DEFAULT_BASH_ALLOWLIST, resolveModeRoles } from '@shared/defaults'
import { isDeepSeek } from '@/lib/models'
import { customModelValue, modelList, useModelOptions } from '@/lib/models'
import { buildPrompt } from '@shared/prompt'
import { prettyKey, withOrderHotkeys } from '@shared/keymap'
import { AGENT_ROLES } from '@shared/types'
import type { AgentMode, AgentRole, ModelTier, PermissionMode, RoleBinding, RouterStatus, Workspace } from '@shared/types'
import { api, cn, uid } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { PipelineEditor } from './PipelineEditor'
import { Select } from '@/components/ui/select'
import { Badge } from '@/components/ui/badge'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

const PERMISSIONS: { value: PermissionMode; label: string }[] = [
  { value: 'auto', label: 'auto — everything allowed, risky actions are safety-checked (recommended)' },
  { value: 'acceptEdits', label: 'acceptEdits — file edits allowed, other tools only if listed' },
  { value: 'default', label: 'default — only the allowed tools below' },
  { value: 'plan', label: 'plan — read-only, plan before editing' },
  { value: 'bypassPermissions', label: 'bypassPermissions — everything, no checks (dangerous)' }
]

const list = (s: string) => s.split(/[,\n]/).map((x) => x.trim()).filter(Boolean)

/** Modes of a workspace: edited in place, saved by the workspace editor. */
export type ModesScope = { workspaceId: string; modes: AgentMode[] | undefined; onChange(m: AgentMode[] | undefined): void }

const MODE_TEMPLATE: Omit<AgentMode, 'id' | 'label'> = { heavyModel: '', lightModel: '', supervisor: false, primary: 'heavy', prefix: '', suffix: '', permissionMode: 'auto', allowedTools: [], disallowedTools: [], safeGuard: false, bashAllowlist: [], roles: {} }

/** Resolves an inherited mode against the global list or another workspace (mirrors internal/workspaces/modes.go). */
function resolveMode(m: AgentMode, global: AgentMode[], all: Workspace[], depth = 0): AgentMode {
  if (!m.extends) return m
  const { workspaceId, modeId } = m.extends
  const src = workspaceId === 'global' ? null : all.find((w) => w.id === workspaceId)
  const pool = !src || !src.modes || depth > 3 ? global : src.modes.map((x) => resolveMode(x, global, all, depth + 1))
  const base = pool.find((x) => x.id === modeId)
  if (!base) return { ...MODE_TEMPLATE, ...m.overrides, id: m.id, label: `Missing source: ${modeId}`, extends: m.extends, overrides: m.overrides }
  return { ...base, ...m.overrides, id: m.id, builtin: false, extends: m.extends, overrides: m.overrides }
}

/** What is stored for a mode: an inherited one keeps only its reference and overrides. */
const storedMode = (m: AgentMode): AgentMode => (m.extends ? ({ id: m.id, extends: m.extends, overrides: m.overrides ?? {} } as AgentMode) : m)

// Same derivation as Go claude.TierBounds: shown as the "Auto" choice.
const TIER_BOUND_OPTIONS = (kind: 'Min' | 'Max'): { value: string; label: string }[] => [
  { value: '', label: kind === 'Min' ? 'Min tier: auto (mid when planning, else light)' : 'Max tier: auto (heavy if heavy-led, else one above)' },
  { value: 'light', label: `${kind} tier: light` },
  { value: 'mid', label: `${kind} tier: mid` },
  { value: 'heavy', label: `${kind} tier: heavy` },
]

const ROUTING_BACKEND_OPTIONS = [
  { value: 'auto', label: 'Router: Ollama → Apple → heuristics (default, no cloud)' },
  { value: 'ollama', label: 'Router: Ollama only' },
  { value: 'apple', label: 'Router: Apple Intelligence only' },
  { value: 'claude', label: 'Router: cloud model only' }
]

/** Shows which local routing backends can answer right now (read-only; Settings → General configures them). */
function RouterStatusLine() {
  const [st, setSt] = useState<RouterStatus | null>(null)
  useEffect(() => {
    let alive = true
    api.settings.routerStatus().then((s) => alive && setSt(s)).catch(() => alive && setSt(null))
    return () => {
      alive = false
    }
  }, [])
  if (!st) return <div className="mt-1.5 text-[11px] text-muted-foreground">Router status: unavailable</div>
  const ollama = !st.ollamaModel ? 'Ollama not configured' : st.ollamaReady ? `Ollama · ${st.ollamaModel} running` : `Ollama · ${st.ollamaModel} not running or not pulled`
  const apple = !st.appleOn ? 'Apple Intelligence off' : st.appleReady ? 'Apple Intelligence ready' : 'Apple Intelligence unavailable on this Mac'
  return <div className="mt-1.5 text-[11px] text-muted-foreground">Router now: {ollama} · {apple} · cloud · {st.cloudModel}</div>
}

const EFFORT_OPTIONS = [
  { value: '', label: 'Effort: default' },
  { value: 'low', label: 'Effort: low' },
  { value: 'medium', label: 'Effort: medium' },
  { value: 'high', label: 'Effort: high' },
  { value: 'xhigh', label: 'Effort: extra high' },
  { value: 'max', label: 'Effort: max' }
]

const DEEPSEEK_EFFORT_OPTIONS = EFFORT_OPTIONS.filter((o) => ['', 'low', 'medium', 'high'].includes(o.value)).map((o) => (o.value === '' ? { value: '', label: 'Effort: model default' } : o))

const sessionTier = (m: AgentMode): ModelTier => (m.supervisor || !m.primary ? 'heavy' : m.primary)

/** The tier's effort; the main agent's tier falls back to the legacy single `effort`. */
function tierEffort(m: AgentMode, tier: ModelTier): string {
  return m.efforts?.[tier] ?? (tier === sessionTier(m) ? (m.effort ?? '') : '')
}

function setTierEffort(m: AgentMode, tier: ModelTier, v: string): Partial<AgentMode> {
  const efforts = { ...(m.efforts ?? {}) }
  if (v) efforts[tier] = v as NonNullable<AgentMode['effort']>
  else delete efforts[tier]
  // The legacy single effort would leak into the main tier: it moves into `efforts`.
  return { efforts, effort: undefined }
}

/** Effort of one tier; for a DeepSeek model also its Thinking switch (off by default) and an effort that applies while it is on. */
function TierReasoning({ mode, tier, model, update }: { mode: AgentMode; tier: ModelTier; model: string; update: (patch: Partial<AgentMode>) => void }) {
  if (!isDeepSeek(model)) return <Select className="mt-1.5" value={tierEffort(mode, tier)} onChange={(v) => update(setTierEffort(mode, tier, v))} options={EFFORT_OPTIONS} />
  const on = !!mode.thinking?.[tier]
  return (
    <>
      <div className="mt-1.5 flex items-center justify-between rounded-md border border-border px-2.5 py-1.5 text-[12px]" title="DeepSeek reasons before most tool calls, which slows an agent turn down. Off by default.">
        <span>Thinking</span>
        <Switch checked={on} onCheckedChange={(v) => update({ thinking: { ...(mode.thinking ?? {}), [tier]: v } })} />
      </div>
      {on && <Select className="mt-1.5" value={tierEffort(mode, tier)} onChange={(v) => update(setTierEffort(mode, tier, v))} options={DEEPSEEK_EFFORT_OPTIONS} />}
    </>
  )
}

/** The model of one tier, for the single-model field of a mode without a supervisor. */
function setTierModel(tier: ModelTier, v: string): Partial<AgentMode> {
  return tier === 'mid' ? { midModel: v } : tier === 'light' ? { lightModel: v } : { heavyModel: v }
}

export function ModesSection({ initialId, projectRoot, scope }: { initialId?: string; projectRoot?: string; scope?: ModesScope }) {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const [local, setLocal] = useState<AgentMode[] | null>(null)
  const [globalModes, setGlobalModes] = useState<AgentMode[]>([])
  // Every tier lists Claude with provider, price and context; mid/light also OpenCode models.
  const claudeOpts = useModelOptions(false)
  const allOpts = useModelOptions(true)
  const ocModels = allOpts.length > claudeOpts.length
  // System block first: the three default models (heavy, mid, light) from General; then Claude and OpenCode.
  const tierOpts = (tier: 'heavy' | 'mid' | 'light', opts: typeof allOpts) => {
    const sys = [
      { tier: 'heavy', id: defaults.heavyModel ?? '', name: 'Heavy' },
      { tier: 'mid', id: defaults.midModel ?? '', name: 'Mid' },
      { tier: 'light', id: defaults.smallModel ?? '', name: 'Light' }
    ].map((x) => ({ group: 'System', value: x.tier === tier ? '' : x.id, label: `${x.name} (default) — ${modelName(x.id)}, set in General` }))
    const taken = new Set(sys.map((o) => o.value))
    return [...sys, ...opts.filter((o) => !taken.has(o.value))]
  }
  const [allWs, setAllWs] = useState<Workspace[]>([])
  const [selId, setSelId] = useState<string | undefined>(initialId)
  const [sample, setSample] = useState('Why is the build failing?')
  const [args, setArgs] = useState<string[]>([])

  useEffect(() => {
    void api.settings.getModes().then((raw) => {
      setGlobalModes(raw)
      if (scope) return
      const m = withOrderHotkeys(raw)
      setLocal(m)
      setSelId((id) => (id && m.some((x) => x.id === id) ? id : m[0]?.id))
    })
    if (scope) void api.workspaces.list().then(setAllWs, () => {})
  }, [scope?.workspaceId])

  useAutoSave(scope ? null : local, async (m) => {
    await api.settings.setModes(withOrderHotkeys(m))
    await reloadConfig()
  })

  // In a workspace the list lives in the workspace (resolved for display, stored as references).
  const modes: AgentMode[] | null = scope ? (scope.modes ?? []).map((m) => resolveMode(m, globalModes, allWs)) : local
  const setModes = (next: AgentMode[] | ((m: AgentMode[] | null) => AgentMode[])) => {
    const v = typeof next === 'function' ? next(modes) : next
    if (scope) scope.onChange(v.map(storedMode))
    else setLocal(v)
  }
  useEffect(() => {
    if (scope && modes && !modes.some((m) => m.id === selId)) setSelId(modes[0]?.id)
  }, [scope, modes, selId])
  // Modes another workspace (or the global list) offers for import / inheritance.
  const sources = [
    ...globalModes.map((m) => ({ value: `global|${m.id}`, label: `Global · ${m.label}` })),
    ...allWs.filter((w) => w.id !== scope?.workspaceId && w.modes).flatMap((w) => w.modes!.map((m) => resolveMode(m, globalModes, allWs)).map((m) => ({ value: `${w.id}|${m.id}`, label: `${w.name} · ${m.label}` })))
  ]

  const ordered = modes ? withOrderHotkeys(modes) : null
  const mode = ordered?.find((m) => m.id === selId)
  const defaults = useApp((s) => s.settings?.providers) ?? { heavyModel: '', midModel: '', smallModel: '' }
  const modelName = (id: string) => modelList().find((m) => m.id === id)?.label ?? id
  // An inherited mode records what was changed as overrides; the rest follows its source.
  const update = (patch: Partial<AgentMode>) =>
    setModes((ms) => ms!.map((m) => (m.id !== selId ? m : m.extends ? { ...m, ...patch, overrides: { ...m.overrides, ...patch } } : { ...m, ...patch })))

  // Role bindings: only the keys stored on the mode are written; the rest is inherited (never materialized).
  const globalRoles = useApp((s) => s.settings?.roles)
  const setRole = (role: AgentRole, next: RoleBinding | null | undefined) => {
    if (!mode) return
    const nextRoles: Partial<Record<AgentRole, RoleBinding | null>> = { ...(mode.roles ?? {}) }
    if (next === undefined) delete nextRoles[role]
    else nextRoles[role] = next
    update({ roles: nextRoles })
  }
  const effectiveRoles = mode?.roles ? resolveModeRoles(mode, globalRoles) : undefined

  // Real CLI flags come from main so the preview matches what runs.
  useEffect(() => {
    if (!mode || !projectRoot) return setArgs([])
    const t = setTimeout(() => void api.agent.previewArgs(mode.id, projectRoot).then(setArgs, () => setArgs([])), 500)
    return () => clearTimeout(t)
  }, [mode, projectRoot])

  const preview = useMemo(() => (mode ? buildPrompt(sample, mode, undefined, { file: 'src/app.ts', selection: '…', branch: 'main' }) : ''), [mode, sample])

  if (!modes) return null

  const add = (from?: AgentMode) => {
    const m: AgentMode = from
      ? { ...from, id: uid(), label: `${from.label} (copy)`, builtin: false, hotkey: undefined }
      : { id: uid(), label: 'New Mode', heavyModel: '', lightModel: '', supervisor: false, primary: 'heavy', prefix: '', suffix: '', permissionMode: 'auto', allowedTools: [], disallowedTools: [], safeGuard: false, bashAllowlist: [], roles: {} }
    setModes([...modes, m])
    setSelId(m.id)
  }
  const move = (d: number) => {
    const i = modes.findIndex((m) => m.id === selId)
    const j = i + d
    if (j < 0 || j >= modes.length) return
    const next = [...modes]
    ;[next[i], next[j]] = [next[j], next[i]]
    setModes(next)
  }

  return (
    <div>
      <SectionTitle sub="A mode wraps your text and sets models and permissions. Pick it with the button above the input. Changes are saved automatically.">Agent Modes</SectionTitle>
      <div className="flex gap-5">
        <div className="w-48 shrink-0 space-y-1">
          {ordered!.map((m) => (
            <button key={m.id} onClick={() => setSelId(m.id)} className={cn('flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px]', m.id === selId ? 'bg-accent' : 'hover:bg-accent/50')}>
              <span title={m.pinned ? 'Shown on the panel' : 'Hidden from the panel (menu only)'}>
                {m.pinned ? <Eye className="h-3.5 w-3.5 text-primary" /> : <EyeOff className="h-3.5 w-3.5 text-muted-foreground/60" />}
              </span>
              <span className={cn('min-w-0 flex-1 truncate', !m.pinned && 'text-muted-foreground')}>{m.label}</span>
              {m.hotkey && <span className={cn('text-[11px]', m.customHotkey ? 'text-foreground' : 'text-muted-foreground')}>{prettyKey(m.hotkey)}</span>}
            </button>
          ))}
          <div className="flex flex-wrap gap-1 pt-2">
            <Button size="icon" variant="outline" title="Add" onClick={() => add()}><Plus /></Button>
            <Button size="icon" variant="outline" title="Duplicate" disabled={!mode} onClick={() => mode && add(mode)}><Copy /></Button>
            <Button size="icon" variant="outline" title="Move Up" onClick={() => move(-1)}><ArrowUp /></Button>
            <Button size="icon" variant="outline" title="Move Down" onClick={() => move(1)}><ArrowDown /></Button>
            <Button size="icon" variant="outline" title="Delete" disabled={!mode || (!scope && modes.length < 2)} onClick={async () => {
              if (!mode || !(await askConfirm('Delete', `Delete mode "${mode.label}"?`, 'Delete'))) return
              const rest = modes.filter((m) => m.id !== mode.id)
              setModes(rest)
              setSelId(rest[0]?.id)
            }}><Trash2 /></Button>
          </div>
          {scope && sources.length > 0 && (
            <div className="space-y-1 pt-3">
              <Select value="" placeholder="Import a copy…" onChange={(v) => {
                const [w, id] = v.split('|')
                const src = (w === 'global' ? globalModes : allWs.find((x) => x.id === w)?.modes?.map((m) => resolveMode(m, globalModes, allWs)) ?? []).find((m) => m.id === id)
                if (!src) return
                const copy: AgentMode = { ...src, id: uid(), builtin: false, extends: undefined, overrides: undefined, hotkey: undefined }
                setModes([...(modes ?? []), copy])
                setSelId(copy.id)
              }} options={sources} />
              <Select value="" placeholder="Inherit (stays linked)…" onChange={(v) => {
                const [w, id] = v.split('|')
                const m = { id: uid(), extends: { workspaceId: w, modeId: id }, overrides: {} } as AgentMode
                setModes([...(modes ?? []), resolveMode(m, globalModes, allWs)])
                setSelId(m.id)
              }} options={sources} />
            </div>
          )}
        </div>

        {mode && (
          <div className="min-w-0 flex-1 space-y-4">
            {mode.extends && (
              <div className="flex items-center gap-2 rounded-lg border border-dashed border-border p-2 text-[12px]">
                <Badge variant="outline">inherited</Badge>
                <span className="min-w-0 flex-1 truncate text-muted-foreground">
                  From {sources.find((s) => s.value === `${mode.extends!.workspaceId}|${mode.extends!.modeId}`)?.label ?? `${mode.extends.workspaceId} · ${mode.extends.modeId}`}. Changed fields: {Object.keys(mode.overrides ?? {}).join(', ') || 'none'}.
                </span>
                {Object.keys(mode.overrides ?? {}).length > 0 && <Button size="sm" variant="ghost" onClick={() => setModes((ms) => ms!.map((m) => (m.id === mode.id ? resolveMode({ ...m, overrides: {} }, globalModes, allWs) : m)))}>Reset changes</Button>}
                <Button size="sm" variant="ghost" onClick={() => setModes((ms) => ms!.map((m) => (m.id === mode.id ? { ...m, extends: undefined, overrides: undefined } : m)))}>Detach</Button>
              </div>
            )}
            <div className="grid grid-cols-[auto_1fr_auto] items-start gap-3">
              <Field label="Icon">
                <IconButton value={mode.icon ?? 'sparkles'} onChange={(icon) => update({ icon })} />
              </Field>
              <Field label="Label">
                <Input value={mode.label} onChange={(e) => update({ label: e.target.value })} />
              </Field>
              <Field
                label="Hotkey"
                hint={mode.customHotkey ? 'Custom · clear for automatic' : mode.pinned ? 'Automatic: order among shown modes' : 'None: mode is not shown on the panel'}
              >
                <Input
                  className="w-[120px]"
                  value={mode.customHotkey ?? ''}
                  placeholder={(() => {
                    const auto = withOrderHotkeys(modes.map((m) => (m.id === mode.id ? { ...m, customHotkey: undefined } : m))).find((m) => m.id === mode.id)?.hotkey
                    return auto ? `auto: ${auto}` : 'e.g. ctrl+9'
                  })()}
                  onChange={(e) => update({ customHotkey: e.target.value.trim().toLowerCase() || undefined })}
                />
              </Field>
            </div>

            <Field label="Description" hint="Shown under the name in the mode menu">
              <Textarea rows={2} value={mode.description ?? ''} onChange={(e) => update({ description: e.target.value || undefined })} placeholder="What this mode does" className="min-h-0 resize-none" />
            </Field>

            <div className="flex items-center justify-between rounded-lg border border-border p-3">
              <div>
                <div className="text-[13px] font-medium">Show as button</div>
                <div className="text-[11px] text-muted-foreground">One-click button above the agent input; the selected mode is used when you press ⏎</div>
              </div>
              <Switch checked={!!mode.pinned} onCheckedChange={(v) => update({ pinned: v })} />
            </div>

            <PipelineEditor mode={mode} update={update} />

            <div className="rounded-lg border border-border p-3">
              <div className="mb-3 flex items-center justify-between">
                <div>
                  <div className="text-[13px] font-medium">Supervisor</div>
                  <div className="text-[11px] text-muted-foreground">The heavy model plans and decides; the light helper does lookups, the mid implementer and reviewer do concrete edits and review</div>
                </div>
                <Switch checked={mode.supervisor} onCheckedChange={(v) => update({ supervisor: v })} />
              </div>
              {mode.supervisor ? (
                <div className="grid grid-cols-3 gap-3">
                  <Field label="Heavy model">
                    <Select value={mode.heavyModel} onChange={(v) => update({ heavyModel: v })} options={tierOpts('heavy', allOpts)} custom={customModelValue} />
                    <TierReasoning mode={mode} tier="heavy" model={mode.heavyModel || defaults.heavyModel || ''} update={update} />
                  </Field>
                  <Field label="Mid model" hint={ocModels ? 'OpenCode models run through the implementer subagent (Supervisor on).' : undefined}>
                    <Select value={mode.midModel ?? ''} onChange={(v) => update({ midModel: v })} options={tierOpts('mid', allOpts)} custom={customModelValue} />
                    <TierReasoning mode={mode} tier="mid" model={mode.midModel || defaults.midModel || ''} update={update} />
                  </Field>
                  <Field label="Light model" hint={ocModels ? 'OpenCode models answer through the helper subagent (Supervisor on).' : undefined}>
                    <Select value={mode.lightModel} onChange={(v) => update({ lightModel: v })} options={tierOpts('light', allOpts)} custom={customModelValue} />
                    <TierReasoning mode={mode} tier="light" model={mode.lightModel || defaults.smallModel || ''} update={update} />
                  </Field>
                </div>
              ) : (
                <div className="grid grid-cols-2 gap-3">
                  <Field label="Model" hint="The single model this mode runs">
                    <Select
                      value={sessionTier(mode) === 'mid' ? mode.midModel ?? '' : sessionTier(mode) === 'light' ? mode.lightModel : mode.heavyModel}
                      onChange={(v) => update(setTierModel(sessionTier(mode), v))}
                      options={tierOpts(sessionTier(mode), allOpts)}
                      custom={customModelValue}
                    />
                    <TierReasoning
                      mode={mode}
                      tier={sessionTier(mode)}
                      model={(sessionTier(mode) === 'mid' ? mode.midModel || defaults.midModel : sessionTier(mode) === 'light' ? mode.lightModel || defaults.smallModel : mode.heavyModel || defaults.heavyModel) ?? ''}
                      update={update}
                    />
                  </Field>
                  <div />
                </div>
              )}
              {mode.roles ? (
                <div className="space-y-2">
                  {AGENT_ROLES.map((role) => {
                    const own = mode.roles?.[role]
                    const inherited = !(role in (mode.roles ?? {}))
                    const eff = effectiveRoles?.[role] ?? null
                    const state = own === null ? 'disabled' : inherited ? 'inherit' : 'override'
                    const effLabel = eff ? `${eff.model || 'default'}${eff.effort ? ` · ${eff.effort}` : ''}` : 'off'
                    return (
                      <div key={role} className="grid grid-cols-[1fr_auto] items-start gap-2 rounded-md border border-border p-2">
                        <div className="min-w-0">
                          <div className="text-[12px] font-medium capitalize">{role}</div>
                          <div className="text-[11px] text-muted-foreground">Effective: {effLabel}</div>
                        </div>
                        <div className="min-w-0 space-y-1.5">
                          <Select value={state} onChange={(v) => setRole(role, v === 'inherit' ? undefined : v === 'disabled' ? null : own ?? { model: '' })} options={[{ value: 'inherit', label: 'Inherit' }, { value: 'override', label: 'Override' }, { value: 'disabled', label: 'Disabled' }]} />
                          {state === 'override' && own && (
                            <>
                              <Select value={own.model} onChange={(v) => setRole(role, { ...own, model: v })} options={tierOpts(role === 'scout' || role === 'utility' ? 'light' : role === 'supervisor' ? 'heavy' : 'mid', allOpts)} custom={customModelValue} />
                              <Select value={own.effort ?? ''} onChange={(v) => setRole(role, { ...own, effort: v ? (v as RoleBinding['effort']) : undefined })} options={EFFORT_OPTIONS} />
                            </>
                          )}
                        </div>
                      </div>
                    )
                  })}
                </div>
              ) : (
                <div className="flex items-center justify-between rounded-md border border-dashed border-border p-2">
                  <div className="text-[11px] text-muted-foreground">This mode uses tier controls. Role bindings inherit the global roles per role.</div>
                  <Button size="sm" variant="outline" onClick={() => update({ roles: {} })}>Use role bindings</Button>
                </div>
              )}
              {(() => {
                const rank: Record<string, number> = { light: 0, mid: 1, heavy: 2 }
                const heavy = mode.heavyModel || defaults.heavyModel || 'opus'
                const mid = mode.midModel || defaults.midModel || 'sonnet'
                const warns: string[] = []
                if (mode.supervisor && mode.permissionMode !== 'plan' && mid === heavy) warns.push('Mid model equals heavy: implementer and reviewer will not be created.')
                if (mode.minTier && mode.maxTier && rank[mode.minTier] > rank[mode.maxTier]) warns.push('Min tier is above max tier.')
                return warns.map((w) => (
                  <div key={w} className="mt-2 text-[11px] text-amber-500">{w}</div>
                ))
              })()}
              <div className="mt-3 grid grid-cols-2 gap-3">
                {!mode.supervisor ? (
                  <Field label="Session led by">
                    <Select value={mode.primary} onChange={(v) => update({ primary: v as ModelTier })} options={[{ value: 'heavy', label: 'Heavy model' }, { value: 'mid', label: 'Mid model' }, { value: 'light', label: 'Light model' }]} />
                  </Field>
                ) : (
                  <div />
                )}
                <Field label="Routing" hint="Auto: a router picks the model tier and effort per message by its difficulty. Each tier runs at its own effort below; only the Auto mode lets you pick a model in the chat.">
                  <Select value={mode.routing ?? 'off'} onChange={(v) => update({ routing: v as 'off' | 'auto' })} options={[{ value: 'off', label: 'Off (fixed by the mode)' }, { value: 'auto', label: 'Auto (by difficulty)' }]} />
                  {mode.routing === 'auto' && (
                    <>
                      <Select className="mt-1.5" value={mode.routingBackend ?? 'auto'} onChange={(v) => update({ routingBackend: v as AgentMode['routingBackend'] })} options={ROUTING_BACKEND_OPTIONS} />
                      <RouterStatusLine />
                      <div className="mt-1.5 grid grid-cols-2 gap-1.5">
                        <Select value={mode.minTier ?? ''} onChange={(v) => update({ minTier: v as ModelTier | '' })} options={TIER_BOUND_OPTIONS('Min')} />
                        <Select value={mode.maxTier ?? ''} onChange={(v) => update({ maxTier: v as ModelTier | '' })} options={TIER_BOUND_OPTIONS('Max')} />
                      </div>
                    </>
                  )}
                </Field>
              </div>
            </div>

            <div className="grid grid-cols-2 gap-3">
              <Field label="Prefix" hint="Optional. Variables: {{file}} {{selection}} {{branch}}">
                <Textarea autocomplete kind="prompt" className="min-h-[110px] font-mono text-[12px]" value={mode.prefix} onChange={(e) => update({ prefix: e.target.value })} />
              </Field>
              <Field label="Suffix" hint="Optional">
                <Textarea autocomplete kind="prompt" className="min-h-[110px] font-mono text-[12px]" value={mode.suffix} onChange={(e) => update({ suffix: e.target.value })} />
              </Field>
            </div>

            <div className="rounded-lg border border-dashed border-border p-3">
              <div className="mb-2 flex items-center gap-2">
                <span className="text-xs font-medium text-muted-foreground">Request preview</span>
                <Input className="h-7 flex-1" value={sample} onChange={(e) => setSample(e.target.value)} placeholder="Sample input" />
              </div>
              <pre className="selectable max-h-56 overflow-auto whitespace-pre-wrap rounded bg-background p-2 text-[12px]">
                {mode.prefix.trim() && <span className="text-muted-foreground">{mode.prefix.trim()}{'\n\n'}</span>}
                <span className="rounded bg-primary/20 px-0.5">{sample}</span>
                {mode.suffix.trim() && <span className="text-muted-foreground">{'\n\n'}{mode.suffix.trim()}</span>}
              </pre>
              {preview && args.length > 0 && (
                <div className="mt-2">
                  <div className="mb-1 text-[11px] text-muted-foreground">Launch command:</div>
                  <code className="selectable block max-h-24 overflow-auto break-all rounded bg-background p-2 font-mono text-[11px] text-muted-foreground">claude {args.map((a) => (/[\s{"]/.test(a) ? `'${a.length > 80 ? a.slice(0, 80) + '…' : a}'` : a)).join(' ')}</code>
                </div>
              )}
            </div>

            <div className="grid grid-cols-2 gap-3">
              <Field label="Permission mode">
                <Select value={mode.permissionMode} onChange={(v) => update({ permissionMode: v as PermissionMode })} options={PERMISSIONS} />
              </Field>
              <div />
              <Field
                label="Allowed tools"
                hint={mode.permissionMode === 'auto' || mode.permissionMode === 'bypassPermissions' ? 'Optional. Empty = everything is allowed in this permission mode. Example: Bash(git *), Read' : 'Comma-separated: Bash, Read, Edit, WebFetch, Bash(git *)… Only these run without asking.'}
              >
                <Input value={mode.allowedTools.join(', ')} onChange={(e) => update({ allowedTools: list(e.target.value) })} />
              </Field>
              <Field label="Never offer to allow" hint="Rules answered “No, don't ask again” after a blocked call">
                <Input value={(mode.permissionIgnore ?? []).join(', ')} onChange={(e) => update({ permissionIgnore: list(e.target.value) })} />
              </Field>
              <div />
              <Field label="Disallowed tools" hint="Optional. Always blocked, whatever the permission mode. Example: WebFetch, Bash(rm *)">
                <Input value={mode.disallowedTools.join(', ')} onChange={(e) => update({ disallowedTools: list(e.target.value) })} />
              </Field>
            </div>

            <div className="space-y-3 rounded-lg border border-border p-3">
              <div className="text-[13px] font-medium">Context</div>
              <Field label="Tools" hint="Built-in tools the agent sees (--tools), e.g. Read, Grep, Glob. Empty = derived from Allowed tools, or all. Fewer tools = a smaller prompt.">
                <Input value={(mode.tools ?? []).join(', ')} onChange={(e) => update({ tools: list(e.target.value) })} />
              </Field>
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-[13px]">Skills</div>
                  <div className="text-[11px] text-muted-foreground">The workspace&apos;s skill folders (plus the agent CLI&apos;s built-in skills). Off = no skills at all.</div>
                </div>
                <Switch checked={!!mode.skills} onCheckedChange={(v) => update({ skills: v })} />
              </div>
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-[13px]">Code navigation</div>
                  <div className="text-[11px] text-muted-foreground">find_symbol and outline tools: declarations by name and file outlines without an LLM or reading whole files.</div>
                </div>
                <Switch checked={!!mode.codeIndex} onCheckedChange={(v) => update({ codeIndex: v })} />
              </div>
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-[13px]">smart_bash</div>
                  <div className="text-[11px] text-muted-foreground">Command tool with compact output: long or failed output is summarized by the local model (Ollama), else by rules. Off in Safe and read-only modes.</div>
                </div>
                <Switch checked={!!mode.smartBash} onCheckedChange={(v) => update({ smartBash: v })} />
              </div>
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-[13px]">GUI control</div>
                  <div className="text-[11px] text-muted-foreground">Drives the system like a user: the real screen through DeskDive, or a headless browser in the background; plus a sandboxed IDE launch.</div>
                </div>
                <Switch checked={!!mode.gui} onCheckedChange={(v) => update({ gui: v })} />
              </div>
              {mode.gui && (
                <div className="flex items-center justify-between">
                  <div>
                    <div className="text-[13px]">GUI view</div>
                    <div className="text-[11px] text-muted-foreground">Default view; the switch above the agent input overrides it per chat. Background: a headless browser, nothing on screen, web pages only. Live: the agent works on your real screen (DeskDive) and you watch.</div>
                  </div>
                  <Select value={mode.guiView ?? 'background'} onChange={(v) => update({ guiView: v as 'background' | 'live' })} options={[{ value: 'background', label: 'Background' }, { value: 'live', label: 'Live' }]} />
                </div>
              )}
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-[13px]">On-demand integrations</div>
                  <div className="text-[11px] text-muted-foreground">Connect a workspace integration for one turn when the message matches it or the agent asks for it.</div>
                </div>
                <Switch checked={mode.onDemand !== false} onCheckedChange={(v) => update({ onDemand: v })} />
              </div>
              <Field label="Always-connected integrations" hint="Integration ids of the workspace, comma-separated">
                <Input value={(mode.integrations ?? []).join(', ')} onChange={(e) => update({ integrations: list(e.target.value) })} />
              </Field>
            </div>

            <div className="rounded-lg border border-border p-3">
              <div className="flex items-center justify-between">
                <div>
                  <div className="flex items-center gap-2 text-[13px] font-medium">Safe guard <Badge variant="success">never deletes or modifies</Badge></div>
                  <div className="text-[11px] text-muted-foreground">A hook checks every call: file writes are blocked, Bash only from the allowlist, ssh and SQL must be read-only</div>
                </div>
                <Switch checked={mode.safeGuard} onCheckedChange={(v) => update({ safeGuard: v, bashAllowlist: v && !mode.bashAllowlist.length ? DEFAULT_BASH_ALLOWLIST : mode.bashAllowlist })} />
              </div>
              {mode.safeGuard && (
                <div className="mt-3">
                  <Field label="Bash allowlist" hint="One per line; matched by command prefix">
                    <Textarea className="min-h-[120px] font-mono text-[12px]" value={mode.bashAllowlist.join('\n')} onChange={(e) => update({ bashAllowlist: e.target.value.split('\n').map((x) => x.trim()).filter(Boolean) })} />
                  </Field>
                </div>
              )}
            </div>

            {mode.builtin && !scope && (
              <Button variant="outline" onClick={async () => {
                const def = await api.settings.resetMode(mode.id)
                if (def) setModes((ms) => ms!.map((m) => (m.id === def.id ? def : m)))
              }}>
                <RotateCcw /> Reset to Built-in
              </Button>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

/** Current icon; click opens the icon library. */
function IconButton({ value, onChange }: { value: string; onChange(icon: string): void }) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const Cur = MODE_ICONS[value] ?? MODE_ICONS.sparkles
  const list = Object.entries(MODE_ICONS).filter(([k]) => !q || k.includes(q.toLowerCase()))
  return (
    <>
      <button title="Choose icon" className="flex h-8 w-8 items-center justify-center rounded-md border border-border hover:border-primary hover:bg-accent" onClick={() => (setQ(''), setOpen(true))}>
        <Cur className="h-4 w-4" />
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="w-[440px] p-4">
          <DialogTitle className="mb-3 text-sm font-semibold">Choose icon</DialogTitle>
          <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search icons (bug, git, test…)" />
          <div className="mt-3 grid max-h-[50vh] grid-cols-8 gap-1.5 overflow-auto">
            {list.map(([k, Icon]) => (
              <button
                key={k}
                title={k}
                onClick={() => (onChange(k), setOpen(false))}
                className={cn('flex h-10 w-10 items-center justify-center rounded-md border', value === k ? 'border-primary bg-primary/15' : 'border-transparent hover:border-border hover:bg-accent')}
              >
                <Icon className="h-[18px] w-[18px]" />
              </button>
            ))}
            {!list.length && <div className="col-span-8 py-4 text-center text-[12px] text-muted-foreground">No icons match “{q}”</div>}
          </div>
        </DialogContent>
      </Dialog>
    </>
  )
}
