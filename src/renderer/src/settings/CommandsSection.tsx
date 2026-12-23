import { askConfirm } from '@/components/PromptHost'
import { useEffect, useMemo, useState } from 'react'
import { ArrowDown, ArrowUp, ListChecks, Plus, Trash2 } from 'lucide-react'
import { buildPrompt } from '@shared/prompt'
import type { CommandStep, CustomCommand, PermissionMode } from '@shared/types'
import { api, cn, uid } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Switch } from '@/components/ui/switch'
import { Select } from '@/components/ui/select'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

const SAMPLE_VARS = { file: 'src/app.ts', selection: 'const x = 1', branch: 'main' }

export function CommandsSection() {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const modes = useApp((s) => s.modes)
  const [cmds, setCmds] = useState<CustomCommand[] | null>(null)
  const [selId, setSelId] = useState<string>()
  const [sample, setSample] = useState('Check this code')

  useEffect(() => {
    void api.settings.getCommands().then((c) => {
      setCmds(c)
      setSelId(c[0]?.id)
    })
  }, [])

  useAutoSave(cmds, async (c) => {
    await api.settings.setCommands(c)
    await reloadConfig()
  })

  const cmd = cmds?.find((c) => c.id === selId)
  const update = (patch: Partial<CustomCommand>) => setCmds((cs) => cs!.map((c) => (c.id === selId ? { ...c, ...patch } : c)))
  const mode = modes.find((m) => m.id === cmd?.modeId)
  const preview = useMemo(() => (cmd ? buildPrompt(sample, mode ?? { prefix: '', suffix: '' }, cmd, SAMPLE_VARS) : ''), [cmd, mode, sample])

  if (!cmds) return null
  const dup = cmd && cmds.some((c) => c.id !== cmd.id && c.name === cmd.name)

  const add = (from?: Partial<CustomCommand>) => {
    const c: CustomCommand = { id: uid(), name: `cmd${cmds.length + 1}`, label: 'New Command', prefix: '', suffix: '', pinned: false, ...from }
    setCmds([...cmds, c])
    setSelId(c.id)
  }

  return (
    <div>
      <SectionTitle sub="Invoke as /name in the input field; wraps your text. Changes are saved automatically.">Commands</SectionTitle>
      <div className="flex gap-5">
        <div className="w-48 shrink-0 space-y-1">
          {cmds.map((c) => (
            <button key={c.id} onClick={() => setSelId(c.id)} className={cn('flex w-full flex-col rounded-md px-2 py-1.5 text-left text-[13px]', c.id === selId ? 'bg-accent' : 'hover:bg-accent/50')}>
              <span className="truncate">{c.label}</span>
              <span className="text-[11px] text-muted-foreground">/{c.name}{c.kind === 'checklist' ? ` · ${c.steps?.length ?? 0} steps` : ''}</span>
            </button>
          ))}
          <div className="flex gap-1 pt-2">
            <Button size="icon" variant="outline" title="Add" onClick={() => add()}><Plus /></Button>
            <Button size="icon" variant="outline" title="Add a checklist from the example (issue → PR)" onClick={() => add(exampleChecklist(cmds.length + 1))}><ListChecks /></Button>
            <Button size="icon" variant="outline" title="Delete" disabled={!cmd} onClick={async () => {
              if (!cmd || !(await askConfirm('Delete', `Delete command "${cmd.label}"?`, 'Delete'))) return
              const rest = cmds.filter((c) => c.id !== cmd.id)
              setCmds(rest)
              setSelId(rest[0]?.id)
            }}><Trash2 /></Button>
          </div>
        </div>

        {cmd && (
          <div className="min-w-0 flex-1 space-y-4">
            <div className="grid grid-cols-2 gap-3">
              <Field label="Label">
                <Input value={cmd.label} onChange={(e) => update({ label: e.target.value })} />
              </Field>
              <Field label="Name (/name)" hint={dup ? 'Name already exists' : 'Letters, digits, _ and -'}>
                <Input className={cn(dup && 'border-destructive')} value={cmd.name} onChange={(e) => update({ name: e.target.value.replace(/[^\w-]/g, '') })} />
              </Field>
              <Field label="Mode">
                <Select value={cmd.modeId ?? ''} onChange={(v) => update({ modeId: v || undefined })} options={[{ value: '', label: 'Current mode' }, ...modes.map((m) => ({ value: m.id, label: m.label }))]} />
              </Field>
              <div className="flex items-end justify-between rounded-lg border border-border px-3 py-2">
                <span className="text-[13px]">Show as button</span>
                <Switch checked={cmd.pinned} onCheckedChange={(v) => update({ pinned: v })} />
              </div>
            </div>

            <Field label="Type">
              <Select
                value={cmd.kind ?? 'prompt'}
                onChange={(v) => update(v === 'checklist' ? { kind: 'checklist', steps: cmd.steps?.length ? cmd.steps : [newStep(1)], preflight: cmd.preflight ?? { integrations: [], skills: [], clis: [] }, inputs: cmd.inputs ?? [] } : { kind: 'prompt' })}
                options={[
                  { value: 'prompt', label: 'Prompt — wraps your text with a prefix and suffix' },
                  { value: 'checklist', label: 'Checklist — runs steps one by one, each with only its own permissions' }
                ]}
              />
            </Field>

            {cmd.kind === 'checklist' ? <ChecklistEditor cmd={cmd} update={update} /> : (<>
            <div className="grid grid-cols-2 gap-3">
              <Field label="Prefix" hint="Optional. Variables: {{file}} {{selection}} {{branch}}">
                <Textarea autocomplete kind="prompt" className="min-h-[110px] font-mono text-[12px]" value={cmd.prefix} onChange={(e) => update({ prefix: e.target.value })} />
              </Field>
              <Field label="Suffix" hint="Optional">
                <Textarea autocomplete kind="prompt" className="min-h-[110px] font-mono text-[12px]" value={cmd.suffix} onChange={(e) => update({ suffix: e.target.value })} />
              </Field>
            </div>

            <div className="rounded-lg border border-dashed border-border p-3">
              <div className="mb-2 flex items-center gap-2">
                <span className="text-xs font-medium text-muted-foreground">Preview{mode ? ` (mode "${mode.label}")` : ''}</span>
                <Input className="h-7 flex-1" value={sample} onChange={(e) => setSample(e.target.value)} placeholder="Sample input" />
              </div>
              <pre className="selectable max-h-56 overflow-auto whitespace-pre-wrap rounded bg-background p-2 text-[12px]">{preview}</pre>
            </div>
            </>)}
          </div>
        )}
      </div>
    </div>
  )
}

const list = (s: string) => s.split(/[,\n]/).map((x) => x.trim()).filter(Boolean)

/**
 * A comma-separated list field with its own draft text. Deriving the field's value from the parsed
 * names on every keystroke trims the space just typed, so a space could only be inserted by moving
 * the caret; the draft keeps the raw text and only an external change (another command, a template)
 * replaces it.
 */
function NamesInput({ value, onChange, placeholder, title }: { value: string[]; onChange(names: string[]): void; placeholder?: string; title?: string }) {
  const [draft, setDraft] = useState(value.join(', '))
  useEffect(() => {
    // Compare contents: the parent hands a fresh array on every save, and a match must not reset it.
    if (list(draft).join('\u0000') !== value.join('\u0000')) setDraft(value.join(', '))
  }, [value, draft])
  return (
    <Input
      value={draft}
      placeholder={placeholder}
      title={title}
      onChange={(e) => {
        setDraft(e.target.value)
        onChange(list(e.target.value))
      }}
    />
  )
}
const PERMISSIONS: { value: string; label: string }[] = [
  { value: '', label: 'default — only the allowed tools run' },
  { value: 'acceptEdits', label: 'acceptEdits — file edits too' },
  { value: 'plan', label: 'plan — read-only' },
  { value: 'auto', label: 'auto — everything, risky actions checked' }
]

function newStep(n: number): CommandStep {
  return { id: `step${n}`, title: `Step ${n}`, prompt: '', tools: ['Read', 'Grep', 'Glob'], allow: [], integrations: [], confirm: 'auto' }
}

/** A generic example to start from: issue → branch → fix → commit → PR, permissions granted step by step. */
function exampleChecklist(n: number): Partial<CustomCommand> {
  return {
    name: `fix${n}`,
    label: 'Fix an issue and open a PR',
    kind: 'checklist',
    inputs: [{ name: 'issue', label: 'Issue link', required: true }, { name: 'base', label: 'Base branch' }],
    preflight: { integrations: [], skills: [], clis: ['git', 'gh auth status'] },
    steps: [
      { id: 'issue', title: 'Read the issue', prompt: 'Read the issue {{input.issue}} and summarise: symptoms, steps to reproduce, expected behaviour.', tools: ['WebFetch'], allow: ['WebFetch'], integrations: [], integrationTools: [], confirm: 'auto' },
      { id: 'branch', title: 'Create a branch', prompt: 'Fetch and check out a fresh branch from {{input.base}} (main if empty), named fix/<short-slug-of-the-issue>.', tools: ['Bash'], allow: ['Bash(git fetch:*)', 'Bash(git checkout:*)', 'Bash(git switch:*)', 'Bash(git pull:*)', 'Bash(git status:*)'], integrations: [], confirm: 'auto' },
      { id: 'fix', title: 'Find and fix', prompt: 'Find the cause of the issue below in the code and fix it with a minimal change.\n\n{{steps.issue.result}}', tools: ['Read', 'Grep', 'Glob', 'Edit'], allow: ['Read', 'Grep', 'Glob', 'Edit'], permissionMode: 'acceptEdits', integrations: [], confirm: 'auto' },
      { id: 'commit', title: 'Commit', prompt: 'Commit the change. Message: "fix: <what was fixed>" and a line with {{input.issue}}.', tools: ['Bash'], allow: ['Bash(git add:*)', 'Bash(git commit:*)', 'Bash(git diff:*)', 'Bash(git status:*)'], integrations: [], confirm: 'ask' },
      { id: 'pr', title: 'Push and open a PR', prompt: 'Push the branch and open a PR with gh against {{input.base}} (main if empty). Reply with the PR link and a summary of what was done.', tools: ['Bash'], allow: ['Bash(git push:*)', 'Bash(gh pr create:*)'], integrations: [], confirm: 'ask' }
    ]
  }
}

function ChecklistEditor({ cmd, update }: { cmd: CustomCommand; update(p: Partial<CustomCommand>): void }) {
  const modes = useApp((s) => s.modes)
  const steps = cmd.steps ?? []
  const pf = cmd.preflight ?? { integrations: [], skills: [], clis: [] }
  const setStep = (i: number, p: Partial<CommandStep>) => update({ steps: steps.map((s, j) => (j === i ? { ...s, ...p } : s)) })
  const move = (i: number, d: number) => {
    const j = i + d
    if (j < 0 || j >= steps.length) return
    const next = [...steps]
    ;[next[i], next[j]] = [next[j], next[i]]
    update({ steps: next })
  }
  return (
    <div className="space-y-4">
      <Field label="Inputs" hint="Comma-separated names; a trailing * makes one required. Use: /name <text> key=value. Free text fills the first empty input.">
        <NamesInput
          value={(cmd.inputs ?? []).map((x) => x.name + (x.required ? '*' : ''))}
          onChange={(names) => update({ inputs: names.map((n) => ({ name: n.replace(/\*$/, ''), required: n.endsWith('*') })) })}
        />
      </Field>
      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">Pre-flight</div>
        <div className="mb-2 text-[11px] text-muted-foreground">Checked in the current workspace before step 1. Integrations used by steps are checked automatically.</div>
        <div className="grid grid-cols-3 gap-2">
          <Field label="Integrations"><NamesInput value={pf.integrations} onChange={(v) => update({ preflight: { ...pf, integrations: v } })} /></Field>
          <Field label="Skills"><NamesInput value={pf.skills} onChange={(v) => update({ preflight: { ...pf, skills: v } })} /></Field>
          <Field label="CLIs" hint="gh, or a command that must succeed: gh auth status"><NamesInput value={pf.clis} onChange={(v) => update({ preflight: { ...pf, clis: v } })} /></Field>
        </div>
      </div>

      {steps.map((s, i) => (
        <div key={i} className="space-y-2 rounded-lg border border-border p-3">
          <div className="flex items-center gap-2">
            <span className="text-[12px] font-medium text-muted-foreground">{i + 1}.</span>
            <Input className="flex-1" value={s.title} onChange={(e) => setStep(i, { title: e.target.value })} />
            <Input className="w-28 font-mono" title="Step id for {{steps.<id>.result}}" value={s.id} onChange={(e) => setStep(i, { id: e.target.value.replace(/[^\w-]/g, '') })} />
            <Button size="icon" variant="ghost" title="Move up" onClick={() => move(i, -1)}><ArrowUp /></Button>
            <Button size="icon" variant="ghost" title="Move down" onClick={() => move(i, 1)}><ArrowDown /></Button>
            <Button size="icon" variant="ghost" title="Delete step" disabled={steps.length < 2} onClick={() => update({ steps: steps.filter((_, j) => j !== i) })}><Trash2 /></Button>
          </div>
          <Textarea className="min-h-[70px] font-mono text-[12px]" value={s.prompt} placeholder="What to do. {{input.x}} {{steps.<id>.result}} {{branch}}" onChange={(e) => setStep(i, { prompt: e.target.value })} />
          <div className="grid grid-cols-2 gap-2">
            <Field label="Tools" hint="Built-in tools it sees (--tools); empty = the CLI's default set, still limited by permissions"><NamesInput value={s.tools} onChange={(v) => setStep(i, { tools: v })} /></Field>
            <Field label="Allowed without asking" hint="e.g. Edit, Bash(git commit:*)"><NamesInput value={s.allow} onChange={(v) => setStep(i, { allow: v })} /></Field>
            <Field label="Integrations (this step only)"><NamesInput value={s.integrations} onChange={(v) => setStep(i, { integrations: v })} /></Field>
            <Field label="Integration tools" hint="e.g. read-only ones: get_issue, search; empty = all"><NamesInput value={s.integrationTools ?? []} onChange={(v) => setStep(i, { integrationTools: v })} /></Field>
            <Field label="Permissions"><Select value={s.permissionMode ?? ''} onChange={(v) => setStep(i, { permissionMode: (v || undefined) as PermissionMode | undefined })} options={PERMISSIONS} /></Field>
            <Field label="Models from mode"><Select value={s.modeId ?? ''} onChange={(v) => setStep(i, { modeId: v || undefined })} options={[{ value: '', label: "The command's mode" }, ...modes.map((m) => ({ value: m.id, label: m.label }))]} /></Field>
          </div>
          <div className="flex items-center gap-4 text-[12px]">
            <label className="flex items-center gap-2"><Switch checked={s.confirm === 'ask'} onCheckedChange={(v) => setStep(i, { confirm: v ? 'ask' : 'auto' })} /> Ask before this step</label>
            <label className="flex items-center gap-2"><Switch checked={!!s.skills} onCheckedChange={(v) => setStep(i, { skills: v })} /> Workspace skills</label>
          </div>
        </div>
      ))}
      <Button variant="outline" size="sm" onClick={() => update({ steps: [...steps, newStep(steps.length + 1)] })}><Plus /> Add step</Button>
    </div>
  )
}
