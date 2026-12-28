import { useEffect, useRef, useState } from 'react'
import { FileText, X } from 'lucide-react'
import type { AgentMode, Chat } from '@shared/types'
import { BRIEF_MIN_TOKENS, BRIEF_PROMPT, briefSavings, shouldOfferBrief } from '@shared/context'
import { Button } from '@/components/ui/button'
import { api, errMsg, fmtTokens } from '@/lib/utils'
import { useApp } from '@/store/app'

/** Resolves with the last assistant reply once the chat stops running after `since`. */
function waitForReply(chatId: string, since: number): Promise<string> {
  return new Promise((resolve, reject) => {
    let seenRunning = false
    const check = (c: Chat | undefined): boolean => {
      if (!c) return false
      if (c.status === 'running') seenRunning = true
      if (!seenRunning || c.status === 'running') return false
      const reply = [...(c.items ?? [])].reverse().find((i) => i.kind === 'assistant' && i.ts >= since)
      const text = reply && reply.kind === 'assistant' ? reply.text : ''
      if (text.trim()) resolve(text)
      else reject(new Error('The agent did not return a briefing'))
      return true
    }
    const unsub = useApp.subscribe((s) => {
      if (check(s.chats[chatId])) unsub()
    })
  })
}

/**
 * Exploration → coding switch (Safe / Q&A / Plan → Code / Bug) with a large context: offer to
 * compress the exploration into a technical briefing and restart the context from it.
 */
export function BriefBanner({ chat, mode, projectRoot, running }: { chat: Chat | undefined; mode: AgentMode | undefined; projectRoot: string | undefined; running: boolean }) {
  const policy = useApp((s) => s.settings?.briefOnPhaseSwitch ?? 'ask')
  const prevMode = useRef(mode?.id)
  const [offer, setOffer] = useState<{ chatId: string; fromMode: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const used = chat?.context?.usedTokens ?? 0
  const sys = chat?.context?.breakdown?.categories?.system ?? 0

  const run = async (chatId: string, fromMode: string) => {
    if (!projectRoot) return
    setBusy(true)
    try {
      const since = Date.now()
      const reply = waitForReply(chatId, since)
      // The briefing is written in the exploration mode, so it cannot edit files.
      await api.agent.send({ chatId, projectRoot, text: BRIEF_PROMPT, modeId: fromMode, vars: {} })
      const brief = await reply
      const updated = await api.agent.resetContext(chatId, brief)
      useApp.setState((s) => ({ chats: { ...s.chats, [chatId]: updated } }))
      setOffer(null)
    } catch (e) {
      useApp.getState().toast(errMsg(e), 'error')
    } finally {
      setBusy(false)
    }
  }

  useEffect(() => {
    const from = prevMode.current
    prevMode.current = mode?.id
    if (!chat || policy === 'off' || from === mode?.id || !from) return
    if (!shouldOfferBrief(from, mode?.id, used)) return
    if (policy === 'auto' && !running) void run(chat.id, from)
    else setOffer({ chatId: chat.id, fromMode: from })
  }, [mode?.id]) // eslint-disable-line react-hooks/exhaustive-deps

  if (!offer || offer.chatId !== chat?.id) return null
  // The offer was made at the mode switch; show it only while there is still something to summarize
  // (the context may have been reset or compacted since).
  const savings = briefSavings(used, sys)
  if (used <= BRIEF_MIN_TOKENS || savings < 5_000) return null
  return (
    <div className="mb-1.5 flex items-center gap-2 rounded-md border border-border bg-panel px-2.5 py-1.5 text-[12px]">
      <FileText className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1">
        Summarize before coding to free ~{fmtTokens(savings)} tokens
      </span>
      <Button size="sm" disabled={busy || running} onClick={() => void run(offer.chatId, offer.fromMode)}>
        {busy ? 'Summarizing…' : 'Summarize'}
      </Button>
      <Button variant="ghost" size="icon" title="Dismiss" disabled={busy} onClick={() => setOffer(null)}>
        <X />
      </Button>
    </div>
  )
}
