import { useEffect, useState } from 'react'
import { FileText, RotateCcw } from 'lucide-react'
import type { AgentConfig, AgentMode, AgentReasoningEffort, AgentRole, CustomCommand } from '@shared/types'
import { api, cn } from '@/lib/utils'
import { customModelValue, useModelOptions } from '@/lib/models'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

const ALL = '*'
const SUBAGENT_ROLES: AgentRole[] = ['scout', 'executor', 'reviewer', 'utility']
const TOOLS = ['Read', 'Grep', 'Glob', 'LS', 'Bash', 'Edit', 'MultiEdit', 'Write']
const EFFORTS = [
  { value: '', label: 'Inherit — the mode’s effort' },
  { value: 'none', label: 'none — lowest effort, thinking off' },
  { value: 'low', label: 'low' },
  { value: 'medium', label: 'medium' },
  { value: 'high', label: 'high' }
]

/** Pick ids from a list, or everything ('*'). */
function Scope({ label, hint, value, items, allowAll = true, onChange }: {
  label: string
  hint: string
  value: string[]
  items: { id: string; label: string }[]
  allowAll?: boolean
  onChange: (v: string[]) => void
}) {
  const all = allowAll && value.includes(ALL)
  const toggle = (id: string) => onChange(value.includes(id) ? value.filter((x) => x !== id) : [...value.filter((x) => x !== ALL), id])
  return (
    <Field label={label} hint={hint}>
      {allowAll && (
        <div className="flex items-center gap-2 text-[12px]">
          <Switch checked={all} onCheckedChange={(v) => onChange(v ? [ALL] : [])} />
          <span>All</span>
        </div>
      )}
      {!all && (
        <div className="flex flex-wrap gap-1.5 pt-1">
          {items.length === 0 && <span className="text-[12px] text-muted-foreground">None defined</span>}
          {items.map((i) => (
            <Button key={i.id} size="sm" variant={value.includes(i.id) ? 'secondary' : 'outline'} onClick={() => toggle(i.id)}>
              {i.label}
            </Button>
          ))}
        </div>
      )}
    </Field>
  )
}

/**
 * One config file per agent (~/.self_ide/agents/<id>.json). Leads run the modes they name (one lead
 * per mode, fixed model and effort, only the sub-agents they list); roles are the supervisor team.
 */
export function AgentsSection() {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const models = useModelOptions(true)
  const [agents, setAgents] = useState<AgentConfig[]>([])
  const [id, setId] = useState<string>('code')
  const [cur, setCur] = useState<AgentConfig | null>(null)
  const [modes, setModes] = useState<AgentMode[]>([])
  const [cmds, setCmds] = useState<CustomCommand[]>([])

  useEffect(() => {
    void api.settings.getAgents().then(setAgents)
    void api.settings.getModes().then(setModes)
    void api.settings.getCommands().then(setCmds)
  }, [])
  useEffect(() => setCur(agents.find((a) => a.id === id) ?? null), [agents, id])

  useAutoSave(cur, async (v) => {
    const { defaultPrompt: _d, file: _f, error: _e, builtin: _b, ...data } = v
    await api.settings.setAgent(data)
    setAgents((list) => list.map((a) => (a.id === v.id ? { ...v, error: undefined } : a)))
    await reloadConfig()
  })

  const update = (p: Partial<AgentConfig>) => cur && setCur({ ...cur, ...p })
  const reset = async () => {
    if (!cur) return
    const fresh = await api.settings.resetAgent(cur.id)
    setAgents((list) => list.map((a) => (a.id === fresh.id ? { ...a, ...fresh, error: undefined } : a)))
  }
  const lead = cur?.kind === 'lead'
  const limited = cur?.kind === 'check' || (cur?.kind === 'role' && cur.id !== 'supervisor')
  const group = (kind: AgentConfig['kind'], title: string) => (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="w-14 text-[11px] text-muted-foreground">{title}</span>
      {agents.filter((a) => a.kind === kind).map((a) => (
        <Button key={a.id} size="sm" variant={a.id === id ? 'secondary' : 'ghost'} onClick={() => setId(a.id)}
          className={cn(!a.enabled && 'text-muted-foreground line-through')}>
          {a.label}
        </Button>
      ))}
    </div>
  )

  return (
    <div className="space-y-4">
      <SectionTitle sub="Each agent is one file in ~/.self_ide/agents. Edit it here, by hand, or let another agent write it; changes apply from the next message.">
        Agents
      </SectionTitle>
      <div className="space-y-1.5">
        {group('lead', 'Leads')}
        {group('role', 'Team')}
        {group('check', 'Checks')}
      </div>
      {cur && (
        <div className="space-y-4">
          <div className="text-[12px] text-muted-foreground">{cur.description}</div>
          {cur.error && <div className="text-[12px] text-destructive">The file is invalid, defaults are used: {cur.error}</div>}
          <div className="flex items-center gap-2 text-[13px]">
            <Switch checked={cur.enabled} onCheckedChange={(v) => update({ enabled: v })} />
            <span>Enabled</span>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Model" hint="Empty: the mode’s model from Agent Modes / General.">
              <Select value={cur.model} onChange={(v) => update({ model: v })} options={[{ value: '', label: 'Inherit' }, ...models]} custom={customModelValue} placeholder="Inherit" />
            </Field>
            <Field label="Reasoning effort">
              <Select value={cur.reasoning_effort} onChange={(v) => update({ reasoning_effort: v as AgentReasoningEffort | '' })} options={EFFORTS} />
            </Field>
          </div>
          <Field label="Prompt" hint={lead ? 'Instructions sent with every message of the modes this agent leads.' : cur.kind === 'check' ? 'Instructions of the pipeline stage; the report must end with a STATUS line.' : 'Appended to every task this agent gets (supervisor: its planning rules).'}>
            <Textarea rows={10} value={cur.prompt} onChange={(e) => update({ prompt: e.target.value })} className="font-mono text-[12px]" />
            {cur.defaultPrompt && (
              <div className="mt-1">
                <Button size="sm" variant="ghost" disabled={cur.prompt === cur.defaultPrompt} onClick={() => update({ prompt: cur.defaultPrompt ?? '' })}>
                  <RotateCcw /> Default prompt
                </Button>
              </div>
            )}
          </Field>
          {lead ? (
            <Scope label="Sub-agents" hint="The team roles this lead may hand work to. None: it works alone (no plan loop, no scouts)."
              value={cur.subagents ?? []} allowAll={false} items={SUBAGENT_ROLES.map((r) => ({ id: r, label: agents.find((a) => a.id === r)?.label ?? r }))}
              onChange={(v) => update({ subagents: v as AgentRole[] })} />
          ) : (
            limited && (
              <div className="space-y-3">
                <div className="grid grid-cols-2 gap-3">
                  <Field label="Timeout, s" hint="Hard limit of one run; 0 = harness default.">
                    <NumberInput min={0} max={1800} value={cur.timeout_sec ?? 0} onChange={(v) => update({ timeout_sec: v })} />
                  </Field>
                  <Field label="Max tool calls" hint="A looping run is stopped here; 0 = no cap.">
                    <NumberInput min={0} max={200} value={cur.max_tool_calls ?? 0} onChange={(v) => update({ max_tool_calls: v })} />
                  </Field>
                  {cur.kind === 'check' && (
                    <Field label="Max input, chars" hint="The stage input (request, diff) is cut to this.">
                      <NumberInput min={0} max={200000} value={cur.max_input_chars ?? 0} onChange={(v) => update({ max_input_chars: v })} />
                    </Field>
                  )}
                  <Field label="Max report, chars" hint="Longer reports are cut before the lead reads them; 0 = no cap.">
                    <NumberInput min={0} max={50000} value={cur.max_report_chars ?? 0} onChange={(v) => update({ max_report_chars: v })} />
                  </Field>
                </div>
                <Scope label="Tools" hint="Built-in tools of a Claude run; none selected = the harness default. Write tools are dropped in read-only work."
                  value={cur.tools ?? []} allowAll={false} items={TOOLS.map((t) => ({ id: t, label: t }))} onChange={(v) => update({ tools: v })} />
              </div>
            )
          )}
          <Scope label="Modes" allowAll={!lead}
            hint={lead ? 'Modes this agent leads. Each mode is run by exactly one lead.' : 'Modes where this role may run (and only if the mode’s lead lists it).'}
            value={cur.modes} items={modes.map((m) => ({ id: m.id, label: m.label }))} onChange={(v) => update({ modes: v })} />
          <Scope label="Commands" hint={lead ? 'Commands this agent may run; a command named here explicitly is always led by this agent.' : 'Custom commands whose turns may use this role.'}
            value={cur.commands} items={cmds.map((c) => ({ id: c.id, label: c.label || '/' + c.name }))} onChange={(v) => update({ commands: v })} />
          <div className="flex gap-2">
            {cur.file && (
              <Button size="sm" variant="outline" onClick={() => void api.app.openPath(cur.file!)}>
                <FileText /> Open file
              </Button>
            )}
            {cur.builtin && (
              <Button size="sm" variant="ghost" onClick={() => void reset()}>
                <RotateCcw /> Reset agent
              </Button>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
