import { useEffect, useState } from 'react'
import type { AgentConfig, AgentMode, ModePipeline, PipelineStage } from '@shared/types'
import { api } from '@/lib/utils'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Field } from './SettingsDialog'

type StageKey = 'pre_check' | 'post_check' | 'gui_check'

const ON_FAIL: Record<StageKey, { value: string; label: string }[]> = {
  pre_check: [
    { value: 'block', label: 'block — stop the request on a contradiction' },
    { value: 'warn', label: 'warn — go on with the findings' }
  ],
  post_check: [
    { value: 'report', label: 'report — show the failed checks' },
    { value: 'fix', label: 'fix — the lead fixes them, checks re-run (2 rounds at most)' }
  ],
  gui_check: [
    { value: 'report', label: 'report — show the checklist and the defects' },
    { value: 'fix', label: 'fix — the lead fixes the defects, the stand is tested again (2 rounds at most)' }
  ]
}

/**
 * The mode's conveyor: pre_check → execution → post_check. Each stage names an agent from
 * Settings → Agents, so a new mode is assembled here without code changes.
 */
export function PipelineEditor({ mode, update }: { mode: AgentMode; update: (p: Partial<AgentMode>) => void }) {
  const [agents, setAgents] = useState<AgentConfig[]>([])
  useEffect(() => void api.settings.getAgents().then(setAgents), [])
  const p: ModePipeline = mode.pipeline ?? {}
  const set = (patch: Partial<ModePipeline>) => update({ pipeline: { ...p, ...patch } })
  const checks = agents.filter((a) => a.kind === 'check').map((a) => ({ value: a.id, label: a.label }))
  const leads = [{ value: '', label: 'By agent files — the lead whose modes name this mode' }, ...agents.filter((a) => a.kind === 'lead').map((a) => ({ value: a.id, label: a.label }))]
  const ex = p.execution ?? {}

  const stage = (key: StageKey, title: string, hint: string) => {
    const s: PipelineStage = p[key] ?? (key === 'pre_check' ? { enabled: false, agent: 'analyst' } : key === 'gui_check' ? { enabled: false, agent: 'gui-tester' } : { enabled: false })
    const put = (q: Partial<PipelineStage>) => set({ [key]: { ...s, ...q } })
    return (
      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <div>
            <div className="text-[12px] font-medium">{title}</div>
            <div className="text-[11px] text-muted-foreground">{hint}</div>
          </div>
          <Switch checked={s.enabled} onCheckedChange={(v) => put({ enabled: v })} />
        </div>
        {s.enabled && (
          <div className="grid grid-cols-2 gap-3">
            {(key === 'pre_check' || key === 'gui_check') && (
              <Field label="Agent">
                <Select value={s.agent ?? ''} onChange={(v) => put({ agent: v })} options={checks} />
              </Field>
            )}
            <Field label="On fail">
              <Select value={s.on_fail ?? ON_FAIL[key][0].value} onChange={(v) => put({ on_fail: v as PipelineStage['on_fail'] })} options={ON_FAIL[key]} />
            </Field>
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-3 rounded-lg border border-border p-3">
      <div>
        <div className="text-[13px] font-medium">Pipeline</div>
        <div className="text-[11px] text-muted-foreground">Every request runs pre-check → execution → post-check → GUI check. Models, prompts and limits of each stage are set on its agent.</div>
      </div>
      {stage('pre_check', 'Pre-check', 'Before the work: the request against the code, contracts, tests and risks.')}
      <div className="space-y-2">
        <div className="text-[12px] font-medium">Execution</div>
        <div className="grid grid-cols-3 gap-3">
          <Field label="Lead agent">
            <Select value={ex.agent ?? ''} onChange={(v) => set({ execution: { ...ex, agent: v || undefined } })} options={leads} />
          </Field>
          <Field label="Parallel sub-tasks" hint="Independent tasks with disjoint files, one working tree.">
            <Switch checked={!!ex.parallel} onCheckedChange={(v) => set({ execution: { ...ex, parallel: v } })} />
          </Field>
          {ex.parallel && (
            <Field label="Max at once" hint="0 = harness default">
              <NumberInput min={0} max={8} value={ex.max_parallel ?? 0} onChange={(v) => set({ execution: { ...ex, max_parallel: v } })} />
            </Field>
          )}
        </div>
      </div>
      {stage('post_check', 'Post-check', 'After the work, no model: build / typecheck / syntax checks of the changed files (or .self_ide/checks.json).')}
      {stage('gui_check', 'GUI check', 'When the change touches the frontend and the project has a stand (.self_ide/stand.json): a checklist, login and every scenario and screen tested through the GUI. Also runs in the final plan review.')}
    </div>
  )
}
