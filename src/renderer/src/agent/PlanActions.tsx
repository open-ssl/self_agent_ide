import { useEffect, useRef, useState } from 'react'
import { ArrowUp, Check, Paperclip, Rocket } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { api, cn, errMsg } from '@/lib/utils'
import { AttachmentChips, releaseAttachments, toPendingAttachments, type PendingAttachment } from './attachments'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { usePlans } from '@/store/plans'
import { modeAfterPlanAccept } from '../../../shared/planMode'
import { GhostTextarea } from '@/components/GhostTextarea'

/** accept: the plan becomes the chat's primary plan (pinned on top), Code mode; auto: the same, then the rocket runs it. */
export type PlanChoice = 'accept' | 'auto' | 'keep'

const answerKey =(itemId: string) => `self_ide.answers.${itemId}`

export function loadPlanAnswer(itemId: string): string | null {
  try {
    return localStorage.getItem(answerKey(itemId))
  } catch {
    return null
  }
}

const fileKey = (itemId: string) => `self_ide.planFile.${itemId}`

/** The file of a plan version: the agent's plan file, else the copy made by "Open file". */
export function planFileOf(itemId: string, path?: string): string | undefined {
  if (path) return path
  try {
    return localStorage.getItem(fileKey(itemId)) ?? undefined
  } catch {
    return undefined
  }
}

/**
 * Opens the plan in the editor so the user can edit it or replace it with their own text; a plan
 * without a file (ExitPlanMode text) is first written to <project>/.self_ide/plans/. Leaves the
 * agent-only layout, where no editor is shown. Accepting the plan then takes the file.
 */
export async function openPlanFile(spaceId: string, itemId: string, text: string, path?: string) {
  const st = useApp.getState()
  const sp = st.spaces.find((x) => x.id === spaceId)
  let file = planFileOf(itemId, path)
  try {
    if (!file) {
      if (!sp?.root) throw new Error('The workspace has no project folder for the plan file')
      file = `${sp.root}/.self_ide/plans/plan-${itemId}.md`
      await api.fs.write(file, text)
      try {
        localStorage.setItem(fileKey(itemId), file)
      } catch {
        /* the copy still opens; accept falls back to the text */
      }
    }
  } catch (e) {
    st.toast(errMsg(e), 'error')
    return
  }
  st.updateSpace(spaceId, { showAgent: true })
  st.openFile(spaceId, file)
}

/** The plan as it is in its file now (unsaved editor changes are saved first); null = no file. */
async function planFromFile(file: string | undefined): Promise<string | null> {
  if (!file) return null
  if (useApp.getState().dirty[file]) {
    const { saveFile } = await import('@/editor/EditorArea')
    await saveFile(file)
  }
  try {
    const text = await api.fs.read(file)
    return text.trim() ? text : null
  } catch {
    return null
  }
}

/** The answers to a proposed plan. The same behaviour from the chat card, the plan document and a mode switch. */
export async function decidePlan(p: { spaceId: string; itemId: string; text: string; path?: string; choice: PlanChoice; feedback?: string; files?: PendingAttachment[]; quiet?: boolean }) {
  const st = useApp.getState()
  const sp = st.spaces.find((x) => x.id === p.spaceId)
  if (p.choice === 'keep') {
    const message = p.feedback?.trim() || (p.files?.length ? 'See the attached files.' : '')
    markPlanAnswered(p.spaceId, p.itemId, 'No, keep planning')
    if (message) bus.emit('sendToAgent', { spaceId: p.spaceId, text: message, files: p.files })
    else bus.emit('focusComposer', { spaceId: p.spaceId })
    return
  }
  const codeMode = st.modes.find((m) => m.id === 'code')
  const targetModeId = modeAfterPlanAccept(sp?.modeId, codeMode?.id)
  if (!targetModeId && !p.quiet) st.toast('Code mode not found: staying in the current mode', 'error')
  const chatId = sp?.activeChatId
  // The plan file wins over the text shown in the card: the user may have edited it or pasted
  // their own plan into it.
  const file = planFileOf(p.itemId, p.path)
  const fromFile = await planFromFile(file)
  const text = fromFile ?? p.text
  if (!chatId || !text.trim()) {
    st.toast('No plan to accept', 'error')
    return
  }
  // The accepted plan becomes the chat's primary plan: the IDE keeps a progress file the agent
  // ticks ([x]) after each item, the bar above the chat shows it and the rocket follows it.
  // The chat's plan file first (later edits to it in Plan mode then update the current plan);
  // a plan with no file (ExitPlanMode text) is taken as text.
  try {
    if (fromFile !== null && file) await api.agent.setPlan(chatId, sp?.root ?? '', file).catch(() => api.agent.setPlanText(chatId, text))
    else await api.agent.setPlan(chatId, sp?.root ?? '', '').catch(() => api.agent.setPlanText(chatId, text))
  } catch (e) {
    st.toast(errMsg(e), 'error')
    return
  }
  markPlanAnswered(p.spaceId, p.itemId, p.choice === 'auto' ? 'Accepted → Auto 🚀' : 'Accepted as the current plan')
  if (sp) {
    usePlans.getState().add({ id: p.itemId, root: sp.root, chatId, text })
    // A quiet accept (the user already picked a mode and is sending) keeps that mode.
    if (targetModeId && targetModeId !== sp.modeId && !p.quiet) st.updateSpace(p.spaceId, { modeId: targetModeId })
  }
  if (p.choice === 'auto') {
    // The backend sends the first item right away when the chat is idle.
    try {
      await api.agent.setPlanAuto(chatId, true)
    } catch (e) {
      st.toast(errMsg(e), 'error')
    }
  } else if (!p.quiet) {
    st.toast('Plan accepted: it is pinned above the chat. Start it with 🚀 or send a message.', 'info')
  }
}

function markPlanAnswered(spaceId: string, itemId: string, label: string) {
  try {
    localStorage.setItem(answerKey(itemId), label)
  } catch {
    /* ignore */
  }
  bus.emit('planAnswered', { spaceId, itemId, label })
}

/**
 * "Accept plan", "Accept & run auto", or "Tell Claude what to do instead" with optional images/files
 * (paste, drop or 📎). Enter sends, Shift+Enter is a newline. `onAnswered` runs after an answer
 * (the plan document closes itself with it). Shows the chosen answer once decided.
 */
export function PlanActions({ spaceId, itemId, text, path, onAnswered }: { spaceId: string; itemId: string; text: string; path?: string; onAnswered?: () => void }) {
  const [answer, setAnswer] = useState<string | null>(() => loadPlanAnswer(itemId))
  const [feedback, setFeedback] = useState('')
  const [atts, setAtts] = useState<PendingAttachment[]>([])
  const [drag, setDrag] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  useEffect(() => bus.on('planAnswered', (p) => p.itemId === itemId && setAnswer(String(p.label))), [itemId])

  if (answer) {
    return (
      <div className="flex items-center gap-1.5 text-[12px] text-success">
        <Check className="h-3.5 w-3.5" /> {answer}
      </div>
    )
  }
  const addFiles = async (files: FileList | File[] | null) => {
    const added = await toPendingAttachments(files)
    if (added.length) setAtts((cur) => [...cur, ...added])
  }
  const decide = (choice: PlanChoice) => {
    // Files are handed over to the send (uploaded there), so no revoke here.
    void decidePlan({ spaceId, itemId, text, path, choice, feedback: choice === 'keep' ? feedback : undefined, files: choice === 'keep' ? atts : undefined })
    onAnswered?.()
  }
  const canSend = !!feedback.trim() || atts.length > 0
  return (
    <div className="space-y-2">
      <div className="text-[13px] font-semibold">Accept this plan?</div>
      <div className="flex gap-2">
        <Button className="flex-1" variant="outline" onClick={() => decide('accept')} title="Make it the current plan (pinned above the chat) and switch to Code mode">
          Accept plan
        </Button>
        <Button className="flex-1" onClick={() => decide('auto')} title="Accept and let the agent work through it automatically">
          <Rocket className="h-4 w-4" /> Accept &amp; run auto
        </Button>
      </div>
      <div
        className={cn('rounded-md border bg-background/60 focus-within:border-primary', drag ? 'border-primary' : 'border-border')}
        onDragOver={(e) => {
          if (!e.dataTransfer.types.includes('Files')) return
          e.preventDefault()
          setDrag(true)
        }}
        onDragLeave={() => setDrag(false)}
        onDrop={(e) => {
          if (!e.dataTransfer.files.length) return
          e.preventDefault()
          setDrag(false)
          void addFiles(e.dataTransfer.files)
        }}
      >
        <AttachmentChips
          atts={atts}
          spaceId={spaceId}
          className="flex flex-wrap gap-1.5 border-b border-border px-2 py-1.5"
          onRemove={(id) =>
            setAtts((cur) => {
              releaseAttachments(cur.filter((a) => a.id === id))
              return cur.filter((a) => a.id !== id)
            })
          }
        />
        <div className="flex items-end gap-1 px-1">
          <GhostTextarea
            kind="prompt"
            scope="forms"
            wrapperClassName="min-w-0 flex-1"
            value={feedback}
            rows={1}
            onChange={(e) => {
              setFeedback(e.target.value)
              e.target.style.height = 'auto'
              e.target.style.height = `${Math.min(e.target.scrollHeight, 160)}px`
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                if (canSend) decide('keep')
              }
            }}
            onPaste={(e) => {
              const files = Array.from(e.clipboardData.files)
              if (!files.length) return
              e.preventDefault()
              void addFiles(files)
            }}
            placeholder="What to do instead (images can be pasted)"
            className="min-h-[36px] w-full resize-none bg-transparent px-2 py-2 text-[13px] outline-none placeholder:text-muted-foreground"
          />
          <button title="Attach images or files" className="mb-1.5 rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => fileInput.current?.click()}>
            <Paperclip className="h-4 w-4" />
          </button>
          <button
            title="Send (Enter)"
            disabled={!canSend}
            className="mb-1.5 rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-40"
            onClick={() => canSend && decide('keep')}
          >
            <ArrowUp className="h-4 w-4" />
          </button>
        </div>
        <input
          ref={fileInput}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            void addFiles(e.target.files)
            e.target.value = ''
          }}
        />
      </div>
    </div>
  )
}
