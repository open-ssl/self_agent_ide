import { useMemo, useState } from 'react'
import { Check, ChevronDown, ChevronUp, ClipboardList, X } from 'lucide-react'
import type { ChatItem } from '@shared/types'
import { cn } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { Markdown } from './Markdown'
import { PlanActions, openPlanFile, planFileOf } from './PlanActions'
import { CopyPlanButton } from './CopyPlanButton'
import { parsePlan, type PlanVersion } from '@/store/plans'

type ToolItem = Extract<ChatItem, { kind: 'tool' }>

interface Question {
  question: string
  header?: string
  multiSelect?: boolean
  options?: { label: string; description?: string }[]
}

const ANSWERS_KEY = (id: string) => `self_ide.answers.${id}`
const loadAnswered = (id: string): string | null => {
  try {
    return localStorage.getItem(ANSWERS_KEY(id))
  } catch {
    return null
  }
}

/** Send text to the agent of a space as the next message (same chat, resumed session). */
function sendToAgent(spaceId: string, text: string, modeId?: string) {
  bus.emit('sendToAgent', { spaceId, text, modeId })
}

/**
 * AskUserQuestion: tabs per question, radio (single) / checkbox (multi) options and "Other".
 * In `claude -p` the agent cannot wait inside a turn, so the answers go as the next message.
 */
export function QuestionsCard({ item, spaceId }: { item: ToolItem; spaceId: string }) {
  const questions = useMemo<Question[]>(() => {
    const q = (item.input as { questions?: Question[] } | undefined)?.questions
    return Array.isArray(q) ? q : []
  }, [item.input])
  const [tab, setTab] = useState(0)
  const [picked, setPicked] = useState<Record<number, string[]>>({})
  const [other, setOther] = useState<Record<number, string>>({})
  const [otherOn, setOtherOn] = useState<Record<number, boolean>>({})
  const [collapsed, setCollapsed] = useState(false)
  const [answered, setAnswered] = useState<string | null>(() => loadAnswered(item.id))
  const [dismissed, setDismissed] = useState(false)

  if (!questions.length) return null
  if (dismissed) return <div className="text-[12px] text-muted-foreground">Questions dismissed</div>

  const q = questions[tab]
  const choose = (qi: number, label: string, multi?: boolean) =>
    setPicked((p) => {
      const cur = p[qi] ?? []
      if (!multi) return { ...p, [qi]: [label] }
      return { ...p, [qi]: cur.includes(label) ? cur.filter((x) => x !== label) : [...cur, label] }
    })
  const answerOf = (qi: number) => {
    const list = [...(picked[qi] ?? [])]
    if (otherOn[qi] && other[qi]?.trim()) list.push(`Other: ${other[qi].trim()}`)
    return list
  }
  const done = questions.filter((_, i) => answerOf(i).length).length

  const submit = () => {
    const text =
      'My answers to your questions:\n' +
      questions.map((x, i) => `- ${x.header ? `${x.header} — ` : ''}${x.question}\n  → ${answerOf(i).join('; ') || '(no answer)'}`).join('\n') +
      '\n\nContinue with these answers.'
    try {
      localStorage.setItem(ANSWERS_KEY(item.id), text)
    } catch {
      /* ignore */
    }
    setAnswered(text)
    sendToAgent(spaceId, text)
  }

  if (answered) {
    return (
      <div className="rounded-lg border border-border bg-panel/60 px-3 py-2 text-[12px]">
        <div className="mb-1 flex items-center gap-1.5 font-medium text-success">
          <Check className="h-3.5 w-3.5" /> Answered
        </div>
        <pre className="whitespace-pre-wrap font-sans text-muted-foreground">{answered.replace(/^My answers to your questions:\n/, '').replace(/\n\nContinue with these answers\.$/, '')}</pre>
      </div>
    )
  }

  return (
    <div className="rounded-xl border border-border bg-panel shadow-sm">
      <div className="flex items-center gap-4 px-4 pt-3">
        <div className="flex min-w-0 flex-1 gap-4 overflow-x-auto">
          {questions.map((x, i) => (
            <button
              key={i}
              onClick={() => (setTab(i), setCollapsed(false))}
              className={cn('shrink-0 border-b-2 pb-1.5 text-[13px] font-medium', i === tab ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground')}
            >
              {answerOf(i).length > 0 && <Check className="mr-1 inline h-3 w-3 text-success" />}
              {x.header || `Question ${i + 1}`}
            </button>
          ))}
        </div>
        <button title={collapsed ? 'Expand' : 'Collapse'} className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setCollapsed(!collapsed)}>
          {collapsed ? <ChevronDown className="h-4 w-4" /> : <ChevronUp className="h-4 w-4" />}
        </button>
        <button title="Dismiss (answer in your own words instead)" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setDismissed(true)}>
          <X className="h-4 w-4" />
        </button>
      </div>
      {!collapsed && (
        <div className="px-4 pb-3 pt-2">
          <div className="mb-2 text-[14px] font-semibold">{q.question}</div>
          <div className="space-y-1">
            {(q.options ?? []).map((o) => {
              const on = (picked[tab] ?? []).includes(o.label)
              return (
                <button
                  key={o.label}
                  onClick={() => {
                    choose(tab, o.label, q.multiSelect)
                    // Single choice: move on to the next unanswered question.
                    if (!q.multiSelect && tab < questions.length - 1) setTimeout(() => setTab(tab + 1), 150)
                  }}
                  className={cn('flex w-full items-start gap-3 rounded-lg px-3 py-2 text-left', on ? 'bg-primary/15' : 'hover:bg-accent')}
                >
                  <Marker multi={q.multiSelect} on={on} />
                  <span className="min-w-0">
                    <span className="block text-[13px] font-medium">{o.label}</span>
                    {o.description && <span className="block text-[12px] text-muted-foreground">{o.description}</span>}
                  </span>
                </button>
              )
            })}
            <div className={cn('rounded-lg px-3 py-2', otherOn[tab] ? 'bg-primary/10' : 'hover:bg-accent')}>
              <button className="flex w-full items-center gap-3 text-left" onClick={() => setOtherOn((s) => ({ ...s, [tab]: !s[tab] }))}>
                <Marker multi={q.multiSelect} on={!!otherOn[tab]} />
                <span className="text-[13px] font-medium">Other</span>
              </button>
              {otherOn[tab] && (
                <input
                  autoFocus
                  value={other[tab] ?? ''}
                  onChange={(e) => setOther((s) => ({ ...s, [tab]: e.target.value }))}
                  onKeyDown={(e) => e.key === 'Enter' && done > 0 && submit()}
                  placeholder="Your answer…"
                  className="ml-8 mt-1.5 h-8 w-[calc(100%-2rem)] rounded-md border border-input bg-background px-2.5 text-[13px] outline-none focus:ring-1 focus:ring-ring"
                />
              )}
            </div>
          </div>
          <button
            disabled={done === 0}
            onClick={submit}
            className="mt-3 flex w-full items-center gap-2 rounded-lg border border-border px-3 py-2 text-left text-[13px] font-medium enabled:hover:border-primary enabled:hover:bg-primary/10 disabled:opacity-50"
          >
            <span className="text-muted-foreground">
              {done}/{questions.length}
            </span>
            Submit answers
          </button>
        </div>
      )}
    </div>
  )
}

function Marker({ multi, on }: { multi?: boolean; on: boolean }) {
  return (
    <span
      className={cn(
        'mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center border-2',
        multi ? 'rounded-[5px]' : 'rounded-full',
        on ? 'border-primary bg-primary text-primary-foreground' : 'border-muted-foreground/50'
      )}
    >
      {on && (multi ? <Check className="h-3 w-3" strokeWidth={3} /> : <span className="h-2 w-2 rounded-full bg-primary-foreground" />)}
    </span>
  )
}

/** A plan version (ExitPlanMode or a plan file): the text, "open document", and the question on the newest one. */
export function PlanCard({ version, spaceId, isLatest, fill }: { version: PlanVersion; spaceId: string; isLatest: boolean; fill?: boolean }) {
  const plan = version.text
  const unparsed = isLatest && parsePlan(plan).steps.length === 0
  return (
    <div className={cn('rounded-xl border bg-panel', isLatest ? 'border-primary/40' : 'border-border', fill && 'flex h-full min-h-0 flex-col')}>
      <div className="flex items-center gap-2 px-4 pt-3 text-[13px] font-semibold">
        <ClipboardList className={cn('h-4 w-4', isLatest ? 'text-primary' : 'text-muted-foreground')} /> {isLatest ? 'Plan ready' : 'Earlier plan'}
        {version.stale && <span className="text-[11px] font-normal text-muted-foreground">(may be out of date)</span>}
        <div className="flex-1" />
        <CopyPlanButton text={plan} />
        <button
          title={planFileOf(version.id, version.path) ?? 'Open the plan as a file to edit it or paste your own; Accept takes the file'}
          className="rounded-md px-2 py-1 text-[12px] font-normal text-muted-foreground hover:bg-accent hover:text-foreground"
          onClick={() => void openPlanFile(spaceId, version.id, plan, version.path)}
        >
          Open file
        </button>
        <button className="rounded-md px-2 py-1 text-[12px] font-normal text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => useApp.getState().setOverlay({ kind: 'plan', spaceId, itemId: version.id, text: plan, path: version.path })}>
          Open document
        </button>
      </div>
      <div className={cn('overflow-auto px-4 py-2 text-[13px]', fill ? 'min-h-0 flex-1' : isLatest ? '' : 'max-h-40 opacity-70')}>
        <Markdown text={plan || '(empty plan)'} />
      </div>
      {unparsed && (
        <div className="mx-4 mb-2 flex items-center gap-2 rounded-md border border-warning/50 bg-warning/10 px-2 py-1 text-[12px]">
          <span className="flex-1">The plan is not split into steps</span>
          <button
            className="rounded px-2 py-0.5 hover:bg-accent"
            onClick={() => bus.emit('sendToAgent', { spaceId, text: 'Rewrite the plan as a numbered list of steps (1., 2., ...), one verifiable action per step. Keep Context, Risks and Verification as separate sections.' })}
          >
            Ask the agent to reformat
          </button>
        </div>
      )}
      {isLatest && (
        <div className={cn('px-4 pb-3', fill && 'shrink-0 border-t border-border pt-2')}>
          <PlanActions spaceId={spaceId} itemId={version.id} text={plan} path={version.path} />
        </div>
      )}
    </div>
  )
}
