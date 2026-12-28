import type { Chat, ChatItem, ChatSummary, SendRequest, StageTransition } from '@shared/types'
import { sessionBudget } from '@shared/context'
import { ContextInspector, categoryLabel } from './ContextInspector'
import { PlanPanel, planProgress, PlanProposal } from './PlanPanel'
import { FixesPanel } from './FixesPanel'
import { PlansWindow } from './PlansWindow'
import { PlanCard } from './QuestionsCard'
import { planVersions } from '@/store/plans'
import { decidePlan, loadPlanAnswer, PlanActions } from './PlanActions'
import { askConfirm } from '@/components/PromptHost'
import type { Attachment } from '@shared/types'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ListChecks, Send, Check, Maximize2, MessageSquarePlus, Minimize2, Minus, Network, Pencil, Plus, Trash2, X, Loader2 } from 'lucide-react'
import { modelList } from '@/lib/models'
import type { ChatOverrides } from '@shared/types'
import { prettyKey } from '@shared/keymap'
import { api, cn, errMsg, fmtTokens, uid } from '@/lib/utils'
import { markSeen } from '@/lib/seen'
import { memoryText, resolveModeModels, scopeOf } from '@shared/defaults'
import { useApp, type Space } from '@/store/app'
import { editorContext } from '@/editor/EditorArea'
import { bus } from '@/lib/bus'
import { Button } from '@/components/ui/button'
import { Select } from '@/components/ui/select'
import { Tip } from '@/components/ui/tooltip'
import { ChatView } from './ChatView'
import { ChatHistory } from './ChatHistory'
import { askText, chooseOne } from '@/components/PromptHost'
import { modeIcon } from './ComposerToolbar'
import { Composer, type PendingAttachment } from './Composer'
import { AgentMap, anyRunning, buildAgentTree, countAgents } from './AgentMap'

const modelLabel = (id: string) => modelList().find((m) => m.id === id)?.label.replace(' (latest)', '') ?? id

/** Context use of the chat; click opens the breakdown by category, turn and sub-agent. */
export function ContextMeter({ chat }: { chat: Chat }) {
  const [inspect, setInspect] = useState(false)
  const ctx = chat.context
  const win = ctx?.contextWindow
  // The window size comes with the turn's result; until then the meter shows what is known and
  // still opens the inspector (its live section reads the CLI transcript while the agent works).
  if (!ctx || !win)
    return (
      <>
        <button
          className="rounded px-1 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
          title="See what fills the context"
          onClick={() => setInspect(true)}
        >
          {ctx ? `context: ${fmtTokens(ctx.usedTokens)}` : chat.status === 'running' ? 'context: live…' : 'context: no data'}
        </button>
        {inspect && <ContextInspector chat={chat} open={inspect} onOpenChange={setInspect} />}
      </>
    )
  const used = ctx.usedTokens
  const pct = Math.min(100, (used / win) * 100)
  const left = Math.max(0, win - used)
  const color = pct > 85 ? 'bg-destructive' : pct > 60 ? 'bg-warning' : 'bg-success'
  const top = Object.entries(ctx.breakdown?.categories ?? {})
    .filter(([, v]) => (v ?? 0) > 0)
    .sort((a, b) => (b[1] ?? 0) - (a[1] ?? 0))
    .slice(0, 4) as [string, number][]
  return (
    <>
      <Tip
        content={
          <div className="space-y-0.5">
            <div>Model: {ctx.model ?? '—'}</div>
            <div>Used: {used.toLocaleString()} tokens</div>
            <div>Window: {win.toLocaleString()}</div>
            <div>Left: {left.toLocaleString()} ({(100 - pct).toFixed(0)}%)</div>
            {top.length > 0 && (
              <div className="pt-1">
                {top.map(([k, v]) => (
                  <div key={k} className="flex justify-between gap-4">
                    <span>{categoryLabel(k)}</span>
                    <span className="tabular-nums">{fmtTokens(v)}</span>
                  </div>
                ))}
              </div>
            )}
            <div className="pt-1 text-muted-foreground">{ctx.breakdown ? 'Click for the breakdown by turn and sub-agent' : 'Breakdown appears after the next message'}</div>
          </div>
        }
      >
        <button className="flex items-center gap-1.5 rounded px-1 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setInspect(true)}>
          <div className="h-1.5 w-16 overflow-hidden rounded-full bg-muted">
            <div className={cn('h-full', color)} style={{ width: `${pct}%` }} />
          </div>
          {fmtTokens(left)} left
        </button>
      </Tip>
      {inspect && <ContextInspector chat={chat} open={inspect} onOpenChange={setInspect} />}
    </>
  )
}

/** Chats where the "start a new chat" hint was turned off. */
function noHint(chatId: string, set?: boolean): boolean {
  const key = 'self_ide.noNewChatHint'
  try {
    const ids: string[] = JSON.parse(localStorage.getItem(key) || '[]')
    if (set && !ids.includes(chatId)) localStorage.setItem(key, JSON.stringify([...ids, chatId].slice(-500)))
    return set || ids.includes(chatId)
  } catch {
    return !!set
  }
}

function toBase64(f: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader()
    r.onload = () => resolve(String(r.result).split(',')[1] ?? '')
    r.onerror = () => reject(r.error)
    r.readAsDataURL(f)
  })
}

/** Aliases ("opus") and full ids ("claude-opus-5-5-20260101") of one model compare equal. */
function sameModel(a: string, b: string): boolean {
  const norm = (x: string) => x.toLowerCase().replace(/^opencode:/, '') /* 'codex:' ids stay intact */.replace(/^anthropic\//, '').replace(/-\d{8}$/, '').replace(/\[1m\]$/, '')
  const x = norm(a)
  const y = norm(b)
  if (x === y) return true
  const fam = (v: string) => /opus|sonnet|haiku/.exec(v)?.[0]
  const alias = (v: string) => !/[-/]/.test(v)
  return (alias(x) || alias(y)) && !!fam(x) && fam(x) === fam(y)
}

export function AgentPanel({ space, embedded, onCloseChat }: { space: Space; embedded?: boolean; onCloseChat?: () => void }) {
  const { chats, chatLists, modes, commands, updateSpace, loadChat, loadChats, toast, setOverlay } = useApp()
  const list = useMemo(() => chatLists[space.root] ?? [], [chatLists, space.root])
  const chat = space.activeChatId ? chats[space.activeChatId] : undefined
  // The chat on screen counts as viewed, also when its agent finishes while you watch.
  useEffect(() => {
    if (chat && chat.status !== 'running') markSeen(chat.id)
  }, [chat?.id, chat?.status, chat?.updatedAt]) // eslint-disable-line react-hooks/exhaustive-deps
  const mode = modes.find((m) => m.id === space.modeId) ?? modes[0]
  // Default: the plan is shown in full at the end of the chat feed; Both / Plan pin it on demand.
  const [planView, setPlanView] = useState<'split' | 'plan' | 'chat'>('chat')
  // A wide panel shows the chat's plan as its own column on the right (chat on the left);
  // a narrow one keeps it as a strip above the chat.
  const chatBoxRef = useRef<HTMLDivElement>(null)
  const [wide, setWide] = useState(false)
  useEffect(() => {
    const el = chatBoxRef.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setWide(e.contentRect.width >= 760))
    ro.observe(el)
    return () => ro.disconnect()
  })
  const planStatus = chat?.plan?.status
  const prevPlan = useRef<{ id?: string; status?: string }>({})
  useEffect(() => {
    // Toast once when the chat's plan turns done (not when opening a chat whose plan is already done).
    if (prevPlan.current.id === chat?.id && prevPlan.current.status === 'active' && planStatus === 'done') toast(`Plan complete: ${chat?.plan?.title ?? ''}`, 'info')
    prevPlan.current = { id: chat?.id, status: planStatus }
  }, [chat?.id, chat?.plan?.title, planStatus, toast])
  const pinnedPlan = useMemo(() => {
    if (!chat || mode?.permissionMode !== 'plan') return undefined
    const v = planVersions(chat.items, chat.status !== 'running')
    return v[v.length - 1]
  }, [chat, mode?.permissionMode])
  const pinned = commands.filter((c) => c.pinned)

  // Pick or create a chat for this space.
  useEffect(() => {
    const activeId = space.activeChatId
    if (activeId && (chats[activeId] || list.some((c) => c.id === activeId))) {
      if (!chats[activeId]) void loadChat(activeId)
      return
    }
    // A fresh draft stays empty: do not pull the project's old history into it.
    if (space.draftChat) return
    if (list.length) updateSpace(space.id, { activeChatId: list[0].id })
  }, [space.activeChatId, space.draftChat, list, chats, loadChat, updateSpace, space.id])

  // Each chat remembers the input mode it last had: switching chats restores it, a mode change is saved to the chat.
  const modeChatRef = useRef<string | null>(null)
  useEffect(() => {
    const id = space.activeChatId
    const key = (c: string) => `self_ide.chatMode.${c}`
    if (modeChatRef.current !== id) {
      modeChatRef.current = id
      if (!id) return
      let saved: string | null = null
      try { saved = localStorage.getItem(key(id)) } catch { /* storage unavailable */ }
      if (saved && saved !== space.modeId && modes.some((m) => m.id === saved)) updateSpace(space.id, { modeId: saved })
      else if (!saved) { try { localStorage.setItem(key(id), space.modeId) } catch { /* ignore */ } }
      return
    }
    if (id) { try { localStorage.setItem(key(id), space.modeId) } catch { /* ignore */ } }
  }, [space.activeChatId, space.modeId, space.id, modes, updateSpace])

  const newChat = async () => {
    const c = await api.agent.newChat(space.root)
    useApp.setState((s) => ({
      chats: { ...s.chats, [c.id]: c },
      chatLists: {
        ...s.chatLists,
        [space.root]: [c, ...(s.chatLists[space.root] ?? []).filter((item) => item.id !== c.id)]
      }
    }))
    updateSpace(space.id, { activeChatId: c.id, draftChat: false })
    await loadChats(space.root)
  }

  const getVars = useCallback(() => {
    const ctx = editorContext[space.id]?.() ?? {}
    return { file: ctx.file, selection: ctx.selection }
  }, [space.id])

  /**
   * Runs the stage detector for a message and applies its decision (auto, or one click with
   * "stay" always offered). Returns the chat, text and mode to send with; null = cancelled.
   */
  const applyTransition = async (chatId: string, text: string): Promise<{ id: string; text: string; modeId: string; commandId?: string } | null> => {
    const stay: { id: string; text: string; modeId: string; commandId?: string } = { id: chatId, text, modeId: space.modeId }
    const policy = useApp.getState().settings?.stageTransitions?.mode ?? 'ask'
    if (policy === 'off') return stay
    let tr: StageTransition
    try {
      tr = await api.agent.detectTransition({ chatId, projectRoot: space.root, modeId: space.modeId, text })
    } catch {
      return stay // the detector never blocks sending
    }
    // A configured command matches the request: one click runs it, its own steps unchanged.
    const pr = tr.profile
    if (tr.action === 'stay' && pr?.kind === 'command' && pr.command) {
      const pick = await chooseOne(`This looks like the “${pr.commandLabel ?? pr.command}” command.`, [`Run “${pr.commandLabel ?? pr.command}”`, 'Send as a message'])
      if (pick === null) return null
      return pick === 0 ? { ...stay, commandId: pr.command } : stay
    }
    if (tr.action === 'stay' || !tr.to) return stay
    const target = tr.to
    let action = tr.action
    if (policy !== 'auto' || tr.confirm) {
      const handoff = `Continue in a new ${tr.toLabel} chat (compact briefing)`
      const sw = `Switch to ${tr.toLabel} in this chat`
      // Same mode: the only choice is a fresh chat or staying in this one.
      const first = target === tr.from ? [handoff] : action === 'handoff_new_chat' ? [handoff, sw] : [sw, handoff]
      const pick = await chooseOne(target === tr.from ? `This thread is large (${tr.reason}). Continue with a compact briefing?` : `This message moves to ${tr.toLabel} (${tr.reason}).${tr.confirm ? ` ${tr.fromLabel} mode's safety guard will not apply there.` : ''}`, [...first, `Stay in ${tr.fromLabel}`])
      if (pick === null) return null
      if (pick === first.length) return stay
      action = first[pick] === handoff ? 'handoff_new_chat' : 'switch_mode'
    }
    if (action === 'switch_mode') {
      updateSpace(space.id, { modeId: target })
      return { id: chatId, text, modeId: target }
    }
    // Move the user into a placeholder chat at once; it is replaced by the real one when the briefing is ready.
    const phId = `handoff:${uid()}`
    const prev = useApp.getState().chats[chatId]
    if (prev) {
      const note: ChatItem = { kind: 'system', id: `${phId}:n`, level: 'info', text: `Preparing context from “${prev.title || 'previous chat'}”: writing a ${tr.toLabel} briefing…`, ts: Date.now() }
      useApp.setState((s) => ({ chats: { ...s.chats, [phId]: { ...prev, id: phId, items: [note], status: 'running', context: null, fixes: [] } } }))
      updateSpace(space.id, { activeChatId: phId })
    }
    const dropPlaceholder = () => useApp.setState((s) => {
      const { [phId]: _gone, ...rest } = s.chats
      return { chats: rest }
    })
    let r: Awaited<ReturnType<typeof api.agent.handoffTo>>
    try {
      r = await api.agent.handoffTo(chatId, space.root, target, text)
    } catch (e) {
      dropPlaceholder()
      updateSpace(space.id, { activeChatId: chatId })
      throw e
    }
    useApp.setState((s) => ({ chats: { ...s.chats, [r.chat.id]: r.chat } }))
    dropPlaceholder()
    updateSpace(space.id, { activeChatId: r.chat.id, modeId: target })
    try { await api.agent.archiveChat(chatId, true) } catch { /* the old chat just stays listed */ }
    await loadChats(space.root)
    return { id: r.chat.id, text: r.prompt, modeId: target }
  }

  const send = async (text: string, commandId?: string, overrides?: ChatOverrides, files?: PendingAttachment[], integrations?: string[]) => {
    text = text ?? ''
    // Optimistic user message: shown at once, replaced by the backend's item, removed on cancel/error.
    const pendingId = `pending:${uid()}`
    const shownText = text
    let shown: {
      chatId: string
      root: string
      status: Chat['status']
      summaryPrev?: { existed: true; status: ChatSummary['status'] } | { existed: false }
    } | null = null
    const dropPending = () => {
      if (!shown) return
      const { chatId: cid, status, root, summaryPrev } = shown
      shown = null
      useApp.setState((s) => {
        const c = s.chats[cid]
        if (!c || !c.items.some((i) => i.id === pendingId)) return {}
        const chats = { ...s.chats, [cid]: { ...c, status: c.status === 'running' ? status : c.status, items: c.items.filter((i) => i.id !== pendingId) } }
        if (!summaryPrev) return { chats }
        const cur = s.chatLists[root] ?? []
        const list = summaryPrev.existed
          ? cur.map((x) => (x.id === cid ? { ...x, status: summaryPrev.status } : x))
          : cur.filter((x) => x.id !== cid)
        return { chats, chatLists: { ...s.chatLists, [root]: list } }
      })
    }
    // `running` is set only after the pre-send checks, which look at the chat's real status.
    const showPending = (cid: string, running = false) => {
      if (shown?.chatId !== cid) {
        dropPending()
        const c = useApp.getState().chats[cid]
        if (!c || c.status === 'running') return
        shown = { chatId: cid, root: c.projectRoot, status: c.status }
        const item: ChatItem = { kind: 'user', id: pendingId, text: shownText, modeId: space.modeId, sentPrompt: shownText, ts: Date.now() }
        useApp.setState((s) => ({ chats: { ...s.chats, [cid]: { ...c, items: [...c.items, item] } } }))
      }
      if (running && shown) {
        if (!shown.summaryPrev) {
          const st = useApp.getState()
          const c = st.chats[cid]
          if (!c) return
          const existing = (st.chatLists[c.projectRoot] ?? []).find((x) => x.id === cid)
          shown.summaryPrev = existing ? { existed: true, status: existing.status } : { existed: false }
          const summary: ChatSummary = existing
            ? { ...existing, status: 'running' }
            : { id: c.id, title: c.title, projectRoot: c.projectRoot, sessionId: c.sessionId, updatedAt: c.updatedAt, status: 'running', fixAuto: c.fixAuto }
          useApp.setState((s) => {
            const chat = s.chats[cid]
            if (!chat) return {}
            const cur = s.chatLists[c.projectRoot] ?? []
            const list: ChatSummary[] = cur.some((x) => x.id === cid)
              ? cur.map((x): ChatSummary => (x.id === cid ? { ...x, status: 'running' } : x))
              : [summary, ...cur]
            return {
              chats: { ...s.chats, [cid]: { ...chat, status: 'running' } },
              chatLists: { ...s.chatLists, [c.projectRoot]: list }
            }
          })
        } else {
          useApp.setState((s) => {
            const c = s.chats[cid]
            return c ? { chats: { ...s.chats, [cid]: { ...c, status: 'running' } } } : {}
          })
        }
      }
    }
    const ok = await sendInner(text, showPending, dropPending, commandId, overrides, files, integrations)
    if (!ok) dropPending()
    return ok
  }

  const sendInner = async (text: string = '', showPending: (chatId: string, running?: boolean) => void, dropPending: () => void, commandId?: string, overrides?: ChatOverrides, files?: PendingAttachment[], integrations?: string[]) => {
    try {
      let id = space.activeChatId
      if (!id || !chats[id]) {
        const c = await api.agent.newChat(space.root)
        useApp.setState((s) => ({ chats: { ...s.chats, [c.id]: c } }))
        await loadChats(space.root)
        // Keep the draft flag until the message is actually sent or queued.
        updateSpace(space.id, { activeChatId: c.id })
        id = c.id
      }
      showPending(id)
      // A long chat makes every step re-read all of it: offer a fresh chat before anything is sent.
      const cur = useApp.getState().chats[id]
      const budget = sessionBudget(cur, useApp.getState().settings)
      // /compact and /clear are the cure themselves: no question before them.
      const selfCure = /^\/(compact|clear)\b/.test(text.trim())
      if (cur && !selfCure && budget.level === 'over' && cur.status !== 'running' && !noHint(cur.id)) {
        const pick = await chooseOne(`This chat is long (${budget.reason}): every step of the agent re-reads all of it. Send this message in a new chat?`, [
          'Yes, start a new chat (with a short handover)',
          'No, send here',
          "No, and don't ask again for this chat"
        ])
        if (pick === null) return false
        if (pick === 2) noHint(cur.id, true)
        if (pick === 1) {
          // Old bulky tool results leave the CLI session, so the next turns re-read much less.
          // Providers without a Claude CLI transcript (OpenCode, Codex) skip trimming; sending still goes on.
          try {
            const st = await api.agent.trimHistory(cur.id)
            if (st.skipped) toast("History trimming isn't available for this provider; the message will still be sent.", 'info')
            else if (st.results) toast(`Trimmed ${st.results} older tool outputs (≈${fmtTokens(st.tokens)} tokens)`, 'info')
          } catch (e) {
            toast(errMsg(e), 'error')
          }
        }
        if (pick === 0) {
          // A short structured briefing replaces the history in the new chat.
          toast('Writing a handover for the new chat…', 'info')
          const c = await api.agent.handover(cur.id)
          useApp.setState((s) => ({ chats: { ...s.chats, [c.id]: c } }))
          // The chat must be in the list first, or the panel falls back to the first listed chat.
          await loadChats(space.root)
          updateSpace(space.id, { activeChatId: c.id })
          id = c.id
        }
      }
      let modeId = space.modeId
      // Stage transition (discussion → coding, → planning): switch the mode here or continue in a
      // new compact chat. Not for commands, slash commands or queued messages.
      const busyNow = useApp.getState().chats[id]?.status === 'running'
      if (!commandId && !text.trim().startsWith('/') && !busyNow) {
        const r = await applyTransition(id, text)
        if (r === null) return false
        ;({ id, text, modeId } = r)
        if (r.commandId) commandId = r.commandId
      }
      // Past the cancellable preflight branches: the draft becomes a real chat once this sends or queues.
      if (space.draftChat) updateSpace(space.id, { draftChat: false })
      const queueing = useApp.getState().chats[id]?.status === 'running' || (useApp.getState().queued[id]?.length ?? 0) > 0
      if (queueing) dropPending()
      else showPending(id, true)
      const branch = await api.git.status(space.root).then((s) => s.branch ?? undefined, () => undefined)
      const chatId = id
      if (useApp.getState().settings?.scrollOnSend !== false) bus.emit('chatSent', { spaceId: space.id, chatId })
      const attachments: Attachment[] = await Promise.all(
        (files ?? []).map(async (f) => ({
          path: await api.agent.saveAttachment(chatId, f.name, await toBase64(f.file)),
          name: f.name,
          kind: f.kind,
          size: f.size,
          width: f.width,
          height: f.height
        }))
      )
      // Memory on (Settings → Memory master switch AND the project's brain button): it must be
      // reachable, otherwise there is nowhere to write the results. Off = no memory request at all.
      let memory: SendRequest['memory']
      if (space.memoryOn && useApp.getState().settings?.memory?.enabled) {
        const app = useApp.getState()
        let h = app.memoryHealth[space.root]
        if (!h || h.status !== 'connected' || Date.now() - h.checkedAt > 5 * 60_000) h = await app.checkMemory(space.root)
        if (h.status !== 'connected') {
          toast(h.status === 'unconfigured' ? 'Memory is on but not set up: configure it in Settings → Memory (or turn the brain off)' : `Memory "${h.server}" is not connected (${h.error ?? 'failed'}). Fix it or turn memory off.`, 'error')
          if (h.status === 'unconfigured') setOverlay({ kind: 'settings', section: 'memory' })
          return false
        }
        const mem = app.settings?.memory
        const store = mem?.stores.find((s) => s.id === mem.primaryId) ?? mem?.stores[0]
        if (store) memory = { path: store.kind === 'vault' ? store.path : undefined, server: store.server, folder: store.folder, instructions: memoryText(store, space.name, scopeOf(mem?.scopes, space.root)) }
      }
      // Leaving Plan mode with a plan that was never answered: the plan becomes the chat's
      // primary plan first, so the next agent (maybe on another backend) works from it.
      await acceptPendingPlan(space.id, id, modeId)
      const guiView = useApp.getState().modes.find((m) => m.id === modeId)?.gui ? (space.guiView ?? undefined) : undefined
      const req = { chatId: id, projectRoot: space.root, text, modeId, commandId, overrides, guiView, attachments, vars: { ...getVars(), branch }, memory, integrations }
      const st = useApp.getState()
      const busy = queueing || (st.queued[id]?.length ?? 0) > 0
      if (busy && st.settings?.queuePrompts !== false) {
        // Queued prompts are shown by the queue, not as a chat message.
        dropPending()
        st.enqueuePrompt(id, { ...req, id: uid() })
        // The turn may have ended while attachments were saving.
        if (useApp.getState().chats[id]?.status !== 'running') void useApp.getState().flushQueue(id)
        return true
      }
      useApp.getState().setSending(id, true)
      try {
        await api.agent.send(req)
      } catch (e) {
        // The backend still holds the turn: never refuse the message, queue it.
        if (!/still working/i.test(errMsg(e)) || st.settings?.queuePrompts === false) throw e
        dropPending()
        useApp.getState().enqueuePrompt(id, { ...req, id: uid() })
        return true
      } finally {
        useApp.getState().setSending(id, false)
      }
      void loadChats(space.root)
      return true
    } catch (e) {
      toast(errMsg(e), 'error')
      return false
    }
  }

  // Just-created chat (empty, < 3s old) gets a brief highlight so its appearance is noticeable.
  const freshChat = !!chat && chat.items.length === 0 && Date.now() - chat.updatedAt < 3000
  const [mapOpen, setMapOpen] = useState(false)
  const agentTree = useMemo(() => (chat ? buildAgentTree(chat.items) : []), [chat])
  const subCount = countAgents(agentTree)
  const subRunning = anyRunning(agentTree)
  // A live sub-agent/task keeps the Stop button available even when the chat status is between steps.
  const running = chat?.status === 'running' || subRunning
  const runningAgents = useMemo(() => chat?.items.filter((i) => i.kind === 'tool' && i.agent?.status === 'running').length ?? 0, [chat])

  const [focusId, setFocusId] = useState<string | null>(null)
  const openMap = (id: string | null) => { setFocusId(id); setMapOpen(true) }
  useEffect(() => bus.on('openAgentMap', (p) => { if (p.spaceId === space.id) openMap(typeof p.itemId === 'string' ? p.itemId : null) }), [space.id])
  const runningList = useMemo(() => chat?.items.filter((i): i is Extract<typeof i, { kind: 'tool' }> => i.kind === 'tool' && i.agent?.status === 'running') ?? [], [chat])
  // Answers from question / plan cards go to the agent as the next message of this chat.
  const sendRef = useRef(send)
  sendRef.current = send
  useEffect(
    () =>
      bus.on('sendToAgent', (p) => {
        // The same space can have several panels mounted (IDE layout, Agents hub): send once.
        if (p.spaceId !== space.id || p.handled) return
        p.handled = true
        if (p.modeId) updateSpace(space.id, { modeId: p.modeId as string })
        // Let the mode switch land before sending.
        setTimeout(() => void sendRef.current(p.text as string, undefined, undefined, p.files as PendingAttachment[] | undefined), 0)
      }),
    [space.id, updateSpace]
  )

  return (
    <div className="flex h-full flex-col bg-panel" data-focus-zone="agent">
      <div className="flex h-9 shrink-0 items-center gap-1 border-b border-border px-2">
        <span
          key={space.activeChatId ?? ''}
          title={chat?.title}
          className={cn('min-w-0 flex-1 truncate rounded-md px-2 py-0.5 text-[13px]', chat ? 'text-foreground' : 'text-muted-foreground', freshChat && 'animate-title-flash')}
        >
          {chat ? chat.title || 'New chat' : space.draftChat ? 'New chat' : list.length ? 'Select a chat' : 'No chats'}
          {chat?.plan && (chat.plan.status === 'active' || chat.plan.reviewing) && (() => {
            const { done, total } = planProgress(chat.plan)
            const review = chat.plan.reviewing ? ' · reviewing' : ''
            return total ? <span className="ml-1.5 text-[11px] text-muted-foreground">{done}/{total}{review}</span> : null
          })()}
        </span>
        {chat && (
          <Button variant="ghost" size="icon" title="Agent map" className="relative" onClick={() => setMapOpen(true)}>
            <Network />
            {subCount > 0 && (
              <span className="absolute -right-0.5 -top-0.5 flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-muted px-0.5 text-[9px] font-semibold leading-none text-foreground">
                {subCount}
              </span>
            )}
            {subRunning && <span className="absolute -bottom-0.5 -right-0.5 h-1.5 w-1.5 animate-pulse rounded-full bg-success" />}
          </Button>
        )}
        {!embedded && (<Button
          variant="ghost"
          size="icon"
          title={space.agentFocus ? 'Show full layout (⌃⌘A)' : 'Focus on chat (⌃⌘A)'}
          onClick={() => updateSpace(space.id, (s) => ({ agentFocus: !s.agentFocus, showAgent: true }))}
        >
          {space.agentFocus ? <Minimize2 /> : <Maximize2 />}
        </Button>)}
        <Button variant="ghost" size="icon" title="Plans" className={space.showPlans ? 'text-primary' : undefined} onClick={() => updateSpace(space.id, (s) => ({ showPlans: !s.showPlans }))}>
          <ListChecks />
        </Button>
        <ChatHistory
          chats={list}
          activeId={space.activeChatId}
          onSelect={(id) => updateSpace(space.id, { activeChatId: id, draftChat: false })}
          current={chat}
          onDelete={async (c) => {
            if (useApp.getState().settings?.confirmDeleteChat && !(await askConfirm('Delete', `Delete chat "${c.title}"?`, 'Delete'))) return
            await useApp.getState().deleteChat(c.id, space.root).catch((e) => toast(errMsg(e), 'error'))
          }}
          onRename={async (c) => {
            const t = await askText('Rename chat', c.title)
            if (t) await useApp.getState().renameChat(c.id, space.root, t)
          }}
          onJump={(itemId) => bus.emit('scrollToItem', { spaceId: space.id, itemId })}
        />
        <Button variant="ghost" size="icon" title="New chat" onClick={newChat}>
          <MessageSquarePlus />
        </Button>
        {!embedded && (
          <Button variant="ghost" size="icon" title="Hide" onClick={() => updateSpace(space.id, { showAgent: false })}>
            <Minus />
          </Button>
        )}
        {embedded && onCloseChat && (
          <Button variant="ghost" size="icon" title="Close chat (stays in history)" onClick={onCloseChat}>
            <X />
          </Button>
        )}
      </div>

      {/* Always openable: with no chat yet it shows just the main agent and an empty state. */}
      <AgentMap
        chat={chat ?? { id: '', title: 'New chat', projectRoot: space.root, sessionId: null, updatedAt: Date.now(), status: 'idle', items: [], context: null }}
        open={mapOpen}
        onOpenChange={(v) => { setMapOpen(v); if (!v) setFocusId(null) }}
        focusId={focusId}
      />
      {chat ? (
        // Keyed by chat id: switching or creating a chat plays a short slide-in.
        <div ref={chatBoxRef} key={chat.id} className="flex min-h-0 flex-1 animate-chat-in">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          <FixesPanel chat={chat} />
          {pinnedPlan ? (
            <>
              <div className="flex shrink-0 justify-end gap-1 px-2 pt-1 text-[11px]">
                {(['split', 'plan', 'chat'] as const).map((v) => (
                  <button key={v} className={cn('rounded px-1.5 py-0.5', planView === v ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent')} onClick={() => setPlanView(v)}>
                    {v === 'split' ? 'Both' : v === 'plan' ? 'Plan' : 'Chat'}
                  </button>
                ))}
              </div>
              {planView !== 'chat' && (
                <div className={cn('min-h-0 p-2', planView === 'plan' ? 'flex-1' : 'flex-[3]')}>
                  <PlanCard version={pinnedPlan} spaceId={space.id} isLatest fill />
                </div>
              )}
              {planView !== 'plan' && (
                <div className={cn('flex min-h-0 flex-col border-t border-border', planView === 'chat' ? 'flex-1' : 'flex-[2]')}>
                  <ChatView chat={chat} spaceId={space.id} roomy={embedded || !!space.agentFocus} planPinned={planView === 'split'} />
                </div>
              )}
            </>
          ) : (
            <ChatView chat={chat} spaceId={space.id} roomy={embedded || !!space.agentFocus} />
          )}
          {/* Plan and its accept / auto controls sit at the bottom, right above the composer. */}
          {pinnedPlan && (
            <div className="mx-2 mb-1 max-h-[40vh] shrink-0 overflow-auto rounded-md border border-border bg-panel/80 p-2">
              <PlanActions spaceId={space.id} itemId={pinnedPlan.id} text={pinnedPlan.text} path={pinnedPlan.path} />
            </div>
          )}
          <PlanProposal chat={chat} />
          {!(wide && chat.plan) && <PlanPanel chat={chat} spaceId={space.id} />}
          </div>
          {wide && chat.plan && (
            <div className="w-[38%] min-w-[300px] max-w-[520px] shrink-0 border-l border-border">
              <PlanPanel chat={chat} spaceId={space.id} side />
            </div>
          )}
        </div>
      ) : (
        <div className="flex flex-1 items-center justify-center text-muted-foreground">
          {space.draftChat ? (
            <span className="text-[13px]">New chat — type a message to start</span>
          ) : (
            <Button variant="outline" onClick={newChat}>
              <Plus /> New Chat
            </Button>
          )}
        </div>
      )}

      <div className="shrink-0 space-y-2 border-t border-border p-2.5">
        {modes.some((m) => m.pinned) && (
          <div className="flex flex-wrap gap-1">
            {modes
              .filter((m) => m.pinned)
              .map((m) => (
                <Tip key={m.id} content={`Mode “${m.label}” — used when you press ⏎${m.hotkey ? ` · ${prettyKey(m.hotkey)}` : ''}`}>
                  <button
                    onClick={() => updateSpace(space.id, { modeId: m.id })}
                    className={cn(
                      'flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[12px] transition-colors',
                      m.id === mode?.id ? 'border-primary bg-primary/15 text-foreground' : 'border-border text-muted-foreground hover:bg-accent hover:text-foreground'
                    )}
                  >
                    {(() => {
                      const Icon = modeIcon(m)
                      return <Icon className="h-3.5 w-3.5" />
                    })()}
                    {m.label}
                  </button>
                </Tip>
              ))}
          </div>
        )}
        {pinned.length > 0 && (
          <div className="flex flex-wrap gap-1">
            {pinned.map((c) => (
              <Tip key={c.id} content={`/${c.name} — sends the input text with this wrapper`}>
                <Button variant="secondary" size="sm" disabled={running} onClick={() => bus.emit('runCommand', { spaceId: space.id, commandId: c.id })}>
                  {c.label}
                </Button>
              </Tip>
            ))}
            <button className="rounded px-1 text-[11px] text-muted-foreground hover:text-foreground" onClick={() => setOverlay({ kind: 'settings', section: 'commands' })}>
              + command
            </button>
          </div>
        )}

        {chat && <QueuedPrompts chatId={chat.id} running={running} />}
        {/* Agent-only view: the plans sit at the end of the chat, right above the input. */}
        {space.agentFocus && space.showPlans && !embedded && <PlansWindow space={space} docked />}
        {runningList.length > 0 && (
          <div className="flex flex-wrap items-center gap-2 border-t border-border px-3 py-1 text-[11px] text-muted-foreground">
            {runningList.map((i) => (
              <button key={i.id} className="flex items-center gap-1 rounded px-1.5 py-0.5 hover:bg-accent hover:text-foreground" onClick={() => openMap(i.id)}>
                <Loader2 className="h-3 w-3 animate-spin" />
                <span className="max-w-[16rem] truncate">{i.agent?.description || i.agent?.type}</span>
                <span>· {i.agent?.type}</span>
              </button>
            ))}
          </div>
        )}
        <Composer
          spaceId={space.id}
          chatId={space.activeChatId}
          running={running}
          mode={mode}
          commands={commands}
          getVars={getVars}
          onSend={send}
          onStop={() => chat && void api.agent.interrupt(chat.id)}
          chat={chat}
          runningAgents={runningAgents}
          onOpenAgentMap={() => setMapOpen(true)}
        />
      </div>
    </div>
  )
}

/** Messages typed while the agent works: sent together as one message when it is free. */
function QueuedPrompts({ chatId, running }: { chatId: string; running: boolean }) {
  const items = useApp((s) => s.queued[chatId]) ?? []
  const remove = useApp((s) => s.removeQueued)
  const edit = useApp((s) => s.editQueued)
  const sendNow = useApp((s) => s.sendQueuedNow)
  const sendAll = useApp((s) => s.sendAllQueuedNow)
  const [editing, setEditing] = useState<{ id: string; text: string } | null>(null)
  // While a queued message is being edited (a row is open in edit mode), nothing is sent: the
  // queue waits until the edit is saved or cancelled.
  useEffect(() => {
    useApp.getState().setQueueEditing(chatId, editing?.id ?? null)
  }, [chatId, editing])
  useEffect(() => () => useApp.getState().setQueueEditing(chatId, null), [chatId])
  if (!items.length) return null
  return (
    <div className="mx-2 mb-1.5 rounded-lg border border-primary/40 bg-primary/5 text-[12px]">
      <div className="flex items-center gap-2 px-2.5 pt-1.5 text-[11px] text-muted-foreground">
        <span className={cn('h-1.5 w-1.5 rounded-full bg-primary', running && 'animate-pulse')} />
        <span className="flex-1">
          {items.length === 1 ? 'Queued' : `${items.length} queued — sent as one message`} {running ? 'when the agent is free' : '…'}
        </span>
        {items.length > 1 && (
          <button className="flex items-center gap-1 hover:text-foreground disabled:opacity-40" disabled={!!editing} title="Send all as one message" onClick={() => void sendAll(chatId)}>
            <Send className="h-3 w-3" /> Send all
          </button>
        )}
        <button className="hover:text-foreground" onClick={() => items.forEach((q) => remove(chatId, q.id))}>
          Clear
        </button>
      </div>
      <div className="max-h-48 space-y-1 overflow-auto p-1.5">
        {items.map((q, i) => (
          <div key={q.id} data-queued-id={q.id} className="group flex items-start gap-2 rounded-md border border-border bg-panel px-2 py-1">
            <span className="mt-px shrink-0 font-mono text-[10px] text-muted-foreground">{i + 1}</span>
            {editing?.id === q.id ? (
              <textarea
                autoFocus
                className="min-h-[3rem] min-w-0 flex-1 resize-y rounded border border-border bg-background px-1 text-[12px] outline-none"
                value={editing.text}
                onChange={(e) => setEditing({ id: q.id, text: e.target.value })}
                // The editor's key handler sits on the panel: keys typed in this textarea are only for the edit.
                onKeyDown={(e) => {
                  e.stopPropagation()
                  if (e.key === 'Escape') setEditing(null)
                  if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault()
                    edit(chatId, q.id, editing.text)
                    setEditing(null)
                  }
                }}
              />
            ) : (
              <span className="line-clamp-3 min-w-0 flex-1 whitespace-pre-wrap break-words">{q.text || (q.attachments.length ? `${q.attachments.length} attachment(s)` : '(command)')}</span>
            )}
            {q.attachments.length > 0 && q.text && <span className="shrink-0 text-[10px] text-muted-foreground">+{q.attachments.length} file{q.attachments.length > 1 ? 's' : ''}</span>}
            {editing?.id === q.id ? (
              <button title="Save" className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => { edit(chatId, q.id, editing.text); setEditing(null) }}>
                <Check className="h-3.5 w-3.5" />
              </button>
            ) : (
              <button title="Edit" className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setEditing({ id: q.id, text: q.text })}>
                <Pencil className="h-3.5 w-3.5" />
              </button>
            )}
            <button
              title={editing?.id === q.id ? 'Save the edit first' : 'Send now'}
              className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-40"
              disabled={editing?.id === q.id}
              onClick={() => void sendNow(chatId, q.id)}
            >
              <Send className="h-3.5 w-3.5" />
            </button>
            <button
              title="Remove from queue"
              className="shrink-0 rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground"
              onClick={() => {
                if (editing?.id === q.id) setEditing(null)
                remove(chatId, q.id)
              }}
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        ))}
      </div>
    </div>
  )
}

/** Accepts the chat's latest unanswered plan when a message goes out in a mode other than Plan. */
async function acceptPendingPlan(spaceId: string, chatId: string, modeId: string | undefined) {
  const st = useApp.getState()
  const mode = st.modes.find((m) => m.id === modeId)
  const chat = st.chats[chatId]
  if (!chat || !mode || mode.permissionMode === 'plan') return
  if (chat.plan && chat.plan.status === 'active') return
  const versions = planVersions(chat.items)
  const latest = versions[versions.length - 1]
  if (!latest || !latest.text.trim() || loadPlanAnswer(latest.id)) return
  await decidePlan({ spaceId, itemId: latest.id, text: latest.text, path: latest.path, choice: 'accept', quiet: true })
}
