import { useEffect, useState } from 'react'
import { DEFAULT_SETTINGS } from '@shared/defaults'
import { customModelValue, useModelOptions } from '@/lib/models'
import { BRIEF_MIN_TOKENS, COMPACT_RATIO, DEFAULT_MAX_COMPACT_TOKENS } from '@shared/context'
import { AGENT_ROLES } from '@shared/types'
import type { AgentRole, AppSettings, ModelEffort, RoleBinding, StageTransitionSettings } from '@shared/types'
import { api } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { NumberInput } from '@/components/ui/number-input'
import { Select } from '@/components/ui/select'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'
import { ConfigFiles } from './ConfigFiles'

/** One logical group of settings: a heading, a short line and its controls. */
function Block({ title, sub, children }: { title: string; sub?: string; children: React.ReactNode }) {
  return (
    <section className="space-y-3 rounded-lg border border-border p-4">
      <div>
        <div className="text-[14px] font-semibold">{title}</div>
        {sub && <div className="text-[11px] text-muted-foreground">{sub}</div>}
      </div>
      {children}
    </section>
  )
}

/** A labelled switch (or number) row inside a block. */
function Row({ title, hint, children }: { title: string; hint?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <div>
        <div className="text-[13px] font-medium">{title}</div>
        {hint && <div className="text-[11px] text-muted-foreground">{hint}</div>}
      </div>
      {children}
    </div>
  )
}

/** Labels of the five global agent roles. */
const ROLE_LABELS: Record<AgentRole, string> = {
  supervisor: 'Supervisor',
  scout: 'Scout',
  executor: 'Executor',
  reviewer: 'Reviewer',
  utility: 'Utility'
}

/** '' = inherit the default effort of the role. */
const EFFORT_OPTIONS = [
  { value: '', label: 'Inherit' },
  { value: 'low', label: 'Low' },
  { value: 'medium', label: 'Medium' },
  { value: 'high', label: 'High' },
  { value: 'xhigh', label: 'Extra high' },
  { value: 'max', label: 'Max' }
]

export function GeneralSection() {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const [s, setS] = useState<AppSettings | null>(null)
  // Re-renders when the subscription's models arrive, so a saved model is never shown blank.
  const models = useModelOptions(false)
  const modelsWithOC = useModelOptions(true)

  useEffect(() => void api.settings.get().then(setS), [])
  useAutoSave(s, async (v) => {
    await api.settings.set(v)
    await reloadConfig()
  })

  if (!s) return null
  const pr = s.providers
  const img = s.images ?? DEFAULT_SETTINGS.images!
  const ac = s.autocomplete ?? { enabled: true, editor: true, agent: true, forms: true }
  const useOllama = pr.preferOllama ?? false
  // Role models: the global list plus an explicit "inherit" entry.
  const rolesModels = [{ value: '', label: 'Inherit' }, ...modelsWithOC]

  return (
    <div className="space-y-4">
      <SectionTitle sub="Changes are saved automatically.">General</SectionTitle>
      <ConfigFiles />

      <Block title="Appearance">
        <div className="grid grid-cols-2 gap-3">
          <Field label="UI size" hint="13 = 100%; scales the whole interface">
            <NumberInput min={8} max={26} value={s.uiFontSize} onChange={(v) => setS({ ...s, uiFontSize: v })} />
          </Field>
          <Field label="Editor font">
            <NumberInput min={8} max={32} value={s.editorFontSize} onChange={(v) => setS({ ...s, editorFontSize: v })} />
          </Field>
        </div>
      </Block>

      <Block title="Default models" sub="Used by every agent mode that keeps “Default”. Prices are API list prices per 1M tokens (models.dev); a subscription counts them against its limits.">
        <Field label="Heavy model" hint="Main model of the session: plans and decides">
          <Select value={pr.heavyModel || 'opus'} onChange={(v) => setS({ ...s, providers: { ...pr, heavyModel: v } })} options={modelsWithOC} custom={customModelValue} />
        </Field>
        <Field label="Mid model" hint="Executor: implementer/reviewer subagents and the router's mid tier">
          <Select value={pr.midModel || 'sonnet'} onChange={(v) => setS({ ...s, providers: { ...pr, midModel: v } })} options={modelsWithOC} custom={customModelValue} />
        </Field>
        <Field label="Light model" hint="Light tier of modes, chat titles and commit messages. OpenCode models are chosen per mode in Agent Modes.">
          <Select value={pr.smallModel} onChange={(v) => setS({ ...s, providers: { ...pr, smallModel: v } })} options={modelsWithOC} custom={customModelValue} />
        </Field>
      </Block>

      <Block title="Agent roles" sub="Global model and effort of each role; empty model inherits the default and modes may override these.">
        {AGENT_ROLES.map((role) => {
          const b: RoleBinding = s.roles?.[role] ?? DEFAULT_SETTINGS.roles?.[role] ?? { model: '' }
          const patch = (p: Partial<RoleBinding>) =>
            setS({ ...s, roles: { ...s.roles, [role]: { ...b, ...p } } })
          return (
            <div key={role} className="grid grid-cols-2 gap-3">
              <Field label={ROLE_LABELS[role]}>
                <Select value={b.model} onChange={(v) => patch({ model: v })} options={rolesModels} custom={customModelValue} placeholder="Inherit" />
              </Field>
              <Field label="Effort">
                <Select value={b.effort ?? ''} onChange={(v) => patch({ effort: v ? (v as ModelEffort) : undefined })} options={EFFORT_OPTIONS} />
              </Field>
            </div>
          )
        })}
      </Block>

      <Block title="Local model" sub="On-device answers for routing, titles and summaries; no cloud tokens.">
        <Row title="Apple Intelligence" hint="Foundation Models on this Mac, requires macOS 26+. Otherwise a light cloud model is used.">
          <Switch checked={pr.appleIntelligence.enabled} onCheckedChange={(v) => setS({ ...s, providers: { ...pr, appleIntelligence: { enabled: v } } })} />
        </Row>
        <Row title="Use Ollama" hint="Ollama answers first; when it is not running, Apple Intelligence is used.">
          <Switch checked={useOllama} onCheckedChange={(v) => setS({ ...s, providers: { ...pr, preferOllama: v } })} />
        </Row>
        {useOllama && (
          <div className="grid grid-cols-2 gap-3 border-t border-border pt-3">
            <Field label="Ollama URL">
              <Input value={pr.ollamaUrl ?? ''} placeholder="http://localhost:11434" onChange={(e) => setS({ ...s, providers: { ...pr, ollamaUrl: e.target.value } })} />
            </Field>
            <Field label="Ollama model" hint="Must be pulled, e.g. ollama pull qwen3:1.7b">
              <Input value={pr.ollamaModel ?? ''} placeholder="qwen3:1.7b" onChange={(e) => setS({ ...s, providers: { ...pr, ollamaModel: e.target.value } })} />
            </Field>
          </div>
        )}
      </Block>

      <Block title="Agent chat">
        <Field label="Agent language" hint="Language of plans, summaries and replies">
          <Select value={(s as { language?: string }).language || 'auto'} onChange={(v) => setS({ ...s, language: v } as typeof s)} options={[{ value: 'auto', label: 'Auto' }, { value: 'ru', label: 'Русский' }, { value: 'en', label: 'English' }]} />
        </Field>
        <Row title="Queue messages while the agent is working" hint="Messages typed during a turn wait above the input (each can be removed) and are sent together when the agent is free.">
          <Switch checked={s.queuePrompts !== false} onCheckedChange={(v) => setS({ ...s, queuePrompts: v })} />
        </Row>
        <Row title="Scroll to the new message after sending" hint="Jump to the bottom of the chat as soon as a message is sent.">
          <Switch checked={s.scrollOnSend !== false} onCheckedChange={(v) => setS({ ...s, scrollOnSend: v })} />
        </Row>
        <Row title="Confirm before deleting a chat" hint="Ask “Delete chat?” before removing a conversation.">
          <Switch checked={!!s.confirmDeleteChat} onCheckedChange={(v) => setS({ ...s, confirmDeleteChat: v })} />
        </Row>
      </Block>

      <Block title="Context and limits" sub={`Every agent step re-reads the whole chat, so a long chat spends your limits fast. Auto-compaction is counted at min(context window × ${COMPACT_RATIO}, cap). Thousands of tokens.`}>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Suggest a new chat above" hint="0 = never">
            <NumberInput min={0} max={1000} value={s.newChatAtK ?? 150} onChange={(v) => setS({ ...s, newChatAtK: v })} />
          </Field>
          <Field label="Suggest a handover after tool calls" hint="A new thread with a short summary; 0 = never">
            <NumberInput min={0} max={2000} value={s.handoverAtToolCalls ?? 120} onChange={(v) => setS({ ...s, handoverAtToolCalls: v })} />
          </Field>
          <Field label="Compaction cap" hint="0 = no cap (window only)">
            <NumberInput min={0} max={2000} value={Math.round((s.maxCompactTokens ?? DEFAULT_MAX_COMPACT_TOKENS) / 1000)} onChange={(v) => setS({ ...s, maxCompactTokens: v * 1000 })} />
          </Field>
          <Field label="Soft warning" hint="0 = auto: min(160k, 75% of the compaction point)">
            <NumberInput min={0} max={2000} value={Math.round((s.softWarnTokens ?? 0) / 1000)} onChange={(v) => setS({ ...s, softWarnTokens: v * 1000 })} />
          </Field>
        </div>
      </Block>

      <Block title="Verification loop limit" sub="Max attempts that failed with the same inputs (same failing check or error, no new information). Then the agent stops, returns control and says it does not know how to solve the problem.">
        <div className="grid grid-cols-2 gap-3">
          <Field label="Lead / supervisor" hint="Default 3">
            <NumberInput min={1} max={50} value={s.verificationLoopLimit?.lead ?? 3} onChange={(v) => setS({ ...s, verificationLoopLimit: { lead: Math.max(1, v), subagent: s.verificationLoopLimit?.subagent ?? 2 } })} />
          </Field>
          <Field label="Subagents" hint="Default 2">
            <NumberInput min={1} max={50} value={s.verificationLoopLimit?.subagent ?? 2} onChange={(v) => setS({ ...s, verificationLoopLimit: { lead: s.verificationLoopLimit?.lead ?? 3, subagent: Math.max(1, v) } })} />
          </Field>
        </div>
      </Block>

      <Block title="Stage transitions" sub="A message like “go ahead” / “приступай” in a mode that cannot edit (or “make a plan” outside Plan) moves to the mode that can. Detected locally; leaving Safe always asks.">
        <div className="grid grid-cols-2 gap-3">
          <Field label="Transition">
            <Select
              value={s.stageTransitions?.mode ?? 'ask'}
              onChange={(v) => setS({ ...s, stageTransitions: { ...s.stageTransitions, mode: v as StageTransitionSettings['mode'] } })}
              options={[
                { value: 'ask', label: 'Ask (one click, or stay)' },
                { value: 'auto', label: 'Switch automatically' },
                { value: 'off', label: 'Off' }
              ]}
            />
          </Field>
          <Field label="On a transition" hint={`"Large": over ${(s.stageTransitions?.handoffMinTokens ?? 800000) / 1000}k tokens or ${s.stageTransitions?.handoffMinCalls ?? 300} tool calls.`}>
            <Select
              value={s.stageTransitions?.handoff ?? 'auto'}
              onChange={(v) => setS({ ...s, stageTransitions: { ...s.stageTransitions, handoff: v as StageTransitionSettings['handoff'] } })}
              options={[
                { value: 'auto', label: 'New compact chat when this one is large' },
                { value: 'always', label: 'Always a new compact chat' },
                { value: 'never', label: 'Switch the mode in this chat' }
              ]}
            />
          </Field>
        </div>
        <Field label="Briefing on Safe / Q&A / Plan → Code / Bug" hint={`When the context exceeds ${BRIEF_MIN_TOKENS / 1000}k: compress the exploration into a briefing and restart from it.`}>
          <Select
            value={s.briefOnPhaseSwitch ?? 'ask'}
            onChange={(v) => setS({ ...s, briefOnPhaseSwitch: v as AppSettings['briefOnPhaseSwitch'] })}
            options={[
              { value: 'ask', label: 'Offer (banner above the input)' },
              { value: 'auto', label: 'Compress automatically' },
              { value: 'off', label: 'Never' }
            ]}
          />
        </Field>
      </Block>

      <Block title="Auto plan (rocket)" sub="With a primary plan in the chat, the rocket sends the next item after every turn until the plan is complete. Progress is read from the plan file, not from the reply.">
        <Field label="Prompt" hint="{item} number · {text} item text · {path} plan file · {title} plan title">
          <Input
            value={s.planAuto?.prompt ?? ''}
            placeholder="Continue with the plan from item {item}: {text}. Plan file with progress: {path}. Mark finished items [x] there."
            onChange={(e) => setS({ ...s, planAuto: { ...s.planAuto, prompt: e.target.value } })}
          />
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Stop at 5-hour limit, %" hint="The current turn finishes; no new prompt is sent">
            <NumberInput min={10} max={100} value={s.planAuto?.limitPct ?? 95} onChange={(v) => setS({ ...s, planAuto: { ...s.planAuto, limitPct: v } })} />
          </Field>
          <Field label="Stop after turns without progress" hint="No item ticked in the plan file">
            <NumberInput min={1} max={20} value={s.planAuto?.maxIdleTurns ?? 3} onChange={(v) => setS({ ...s, planAuto: { ...s.planAuto, maxIdleTurns: v } })} />
          </Field>
        </div>
      </Block>

      <Block title="Images in agent context">
        <Row title="Shrink images" hint="Downscale and recompress images locally before the agent reads them; block re-reading the same image in a session.">
          <Switch checked={img.enabled} onCheckedChange={(v) => setS({ ...s, images: { ...img, enabled: v } })} />
        </Row>
        {img.enabled && (
          <div className="grid grid-cols-3 gap-3 border-t border-border pt-3">
            <Field label="Max image side, px" hint="Larger images are downscaled">
              <NumberInput min={256} max={4096} value={img.maxSide} onChange={(v) => setS({ ...s, images: { ...img, maxSide: v } })} />
            </Field>
            <Field label="JPEG quality" hint="1–100">
              <NumberInput min={1} max={100} value={img.quality} onChange={(v) => setS({ ...s, images: { ...img, quality: v } })} />
            </Field>
            <Field label="Warn above, base64 chars" hint="Images still larger after shrinking">
              <NumberInput min={10000} max={5000000} value={img.maxBase64Chars} onChange={(v) => setS({ ...s, images: { ...img, maxBase64Chars: v } })} />
            </Field>
          </div>
        )}
      </Block>

      <Block title="Editor">
        <Row title="Format on save" hint="⌥⌘L formats any time. Prettier for JS/TS/JSON/CSS/HTML/Markdown/YAML; ruff or black for Python, gofmt, rustfmt, shfmt, terraform fmt when installed.">
          <Switch checked={!!s.formatOnSave} onCheckedChange={(v) => setS({ ...s, formatOnSave: v })} />
        </Row>
        <Row title="Inline autocomplete (Tab to accept)" hint="Grey suggestions after a short pause; ⌥→ accepts one word, Esc dismisses. Uses Apple Intelligence on-device; without it there are no suggestions.">
          <Switch checked={ac.enabled} onCheckedChange={(v) => setS({ ...s, autocomplete: { ...ac, enabled: v } })} />
        </Row>
        {ac.enabled && (
          <div className="space-y-2 border-t border-border pt-3">
            {([['editor', 'Code editor'], ['agent', 'Agent composer'], ['forms', 'Commit message and settings fields']] as const).map(([k, label]) => (
              <div key={k} className="flex items-center justify-between pl-2">
                <span className="text-[12px]">{label}</span>
                <Switch checked={ac[k]} onCheckedChange={(v) => setS({ ...s, autocomplete: { ...ac, [k]: v } })} />
              </div>
            ))}
          </div>
        )}
      </Block>

      <Block title="Recent projects">
        <div className="flex items-start justify-between gap-3">
          {s.recentProjects.length ? (
            <ul className="min-w-0 space-y-0.5 text-[12px] text-muted-foreground">{s.recentProjects.map((r) => <li key={r} className="truncate">{r}</li>)}</ul>
          ) : <div className="text-[12px] text-muted-foreground">Empty</div>}
          <Button size="sm" variant="outline" disabled={!s.recentProjects.length} onClick={() => setS({ ...s, recentProjects: [] })}>Clear</Button>
        </div>
      </Block>
    </div>
  )
}
