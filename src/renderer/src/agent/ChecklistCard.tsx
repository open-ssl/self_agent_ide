import { useState } from 'react'
import { AlertCircle, Check, ChevronRight, Circle, Hand, Loader2, MinusCircle, ShieldCheck } from 'lucide-react'
import type { ChecklistState } from '@shared/types'
import { api, cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { ProgressBar } from './ProgressBar'

const STATUS_TEXT: Record<ChecklistState['status'], string> = {
  running: 'Running',
  waiting: 'Waiting for you',
  done: 'Done',
  failed: 'Failed',
  stopped: 'Stopped'
}

function StepIcon({ status }: { status: ChecklistState['steps'][number]['status'] }) {
  switch (status) {
    case 'done':
      return <Check className="h-3.5 w-3.5 text-success" />
    case 'running':
      return <Loader2 className="h-3.5 w-3.5 animate-spin text-primary" />
    case 'waiting':
      return <Hand className="h-3.5 w-3.5 text-warning" />
    case 'error':
      return <AlertCircle className="h-3.5 w-3.5 text-destructive" />
    case 'skipped':
      return <MinusCircle className="h-3.5 w-3.5 text-muted-foreground" />
    default:
      return <Circle className="h-3.5 w-3.5 text-muted-foreground/60" />
  }
}

const duration = (a?: number, b?: number) => (a && b ? `${Math.max(1, Math.round((b - a) / 1000))}s` : '')

/** Live progress of a checklist command: pre-flight, steps with their permissions and results. */
export function ChecklistCard({ chatId, state }: { chatId: string; state: ChecklistState }) {
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const done = state.steps.filter((s) => s.status === 'done' || s.status === 'skipped').length
  const failedChecks = state.preflight.filter((p) => !p.ok)
  const decide = (d: 'continue' | 'skip' | 'stop') => void api.agent.checklistDecision(chatId, d).catch(() => {})

  return (
    <div className="rounded-lg border border-border bg-panel">
      <div className="flex items-center gap-2 border-b border-border px-3 py-2">
        <span className="text-[13px] font-medium">{state.label}</span>
        {Object.entries(state.inputs).map(([k, v]) => (
          <span key={k} className="max-w-[260px] truncate rounded bg-background px-1.5 text-[11px] text-muted-foreground" title={`${k}: ${v}`}>
            {k}: {v}
          </span>
        ))}
        <div className="flex-1" />
        <span className={cn('text-[11px]', state.status === 'failed' ? 'text-destructive' : state.status === 'waiting' ? 'text-warning' : 'text-muted-foreground')}>
          {STATUS_TEXT[state.status]} · {done}/{state.steps.length}
        </span>
      </div>
      <ProgressBar className="rounded-none" done={done} total={state.steps.length} tone={state.status === 'failed' ? 'destructive' : 'primary'} />

      {state.preflight.length > 0 && (
        <div className="border-b border-border px-3 py-1.5 text-[11px]">
          {failedChecks.length === 0 ? (
            <span className="flex items-center gap-1 text-muted-foreground">
              <ShieldCheck className="h-3.5 w-3.5 text-success" /> Pre-flight: {state.preflight.map((p) => p.name).join(', ')}
            </span>
          ) : (
            failedChecks.map((p) => (
              <div key={p.kind + p.name} className="flex items-center gap-1 text-destructive">
                <AlertCircle className="h-3.5 w-3.5" /> {p.kind} <b>{p.name}</b>
                {p.detail ? ` — ${p.detail}` : ''}
              </div>
            ))
          )}
        </div>
      )}

      <ol className="py-1">
        {state.steps.map((s, i) => (
          <li key={s.id} className="px-3 py-1">
            <button className="flex w-full items-center gap-2 text-left text-[12px]" onClick={() => setOpen((o) => ({ ...o, [s.id]: !o[s.id] }))}>
              <StepIcon status={s.status} />
              <span className={cn('flex-1', s.status === 'pending' || s.status === 'skipped' ? 'text-muted-foreground' : '')}>
                {i + 1}. {s.title}
                {s.confirm === 'ask' && s.status === 'pending' && <span className="ml-1 text-[11px] text-muted-foreground">(asks first)</span>}
              </span>
              <span className="text-[11px] text-muted-foreground">{duration(s.startedAt, s.endedAt)}</span>
              <ChevronRight className={cn('h-3.5 w-3.5 text-muted-foreground transition-transform', open[s.id] && 'rotate-90')} />
            </button>
            {(open[s.id] || s.status === 'running' || s.status === 'waiting') && (
              <div className="ml-6 mt-1 space-y-1 text-[11px]">
                <div className="flex flex-wrap gap-1">
                  {s.grants.map((g) => (
                    <span key={g} className="rounded border border-border px-1.5 font-mono text-muted-foreground">{g}</span>
                  ))}
                </div>
                {s.result && open[s.id] && <div className="selectable max-h-48 overflow-auto whitespace-pre-wrap rounded bg-background p-2 text-[12px]">{s.result}</div>}
              </div>
            )}
            {s.status === 'waiting' && (
              <div className="ml-6 mt-1.5 flex gap-1.5">
                <Button size="sm" onClick={() => decide('continue')}>Run step</Button>
                <Button size="sm" variant="outline" onClick={() => decide('skip')}>Skip</Button>
                <Button size="sm" variant="ghost" onClick={() => decide('stop')}>Stop</Button>
              </div>
            )}
          </li>
        ))}
      </ol>
    </div>
  )
}
