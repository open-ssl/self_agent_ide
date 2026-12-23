import { useState } from 'react'
import { ShieldQuestion } from 'lucide-react'
import type { PermissionAsk } from '@shared/types'
import { api, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'

const DONE: Record<Exclude<PermissionAsk['status'], 'pending'>, string> = {
  always: 'Allowed in this mode from now on — nothing was run; the agent can use it with your next message',
  global: 'Allowed in all modes from now on — nothing was run; the agent can use it with your next message',
  once: 'Allowed this time — the IDE ran it, the agent sees the output with your next message',
  no: 'Not allowed',
  never: 'Not allowed; will not ask again',
  expired: 'The turn was stopped before an answer'
}

const DONE_LIVE: Partial<typeof DONE> = {
  always: 'Allowed in this mode from now on — the agent continues with it',
  global: 'Allowed in all modes from now on — the agent continues with it',
  once: 'Allowed this time — the agent continues with it',
  no: 'Declined — the agent was told and continues without it',
  never: 'Declined; will not ask again — the agent continues without it'
}

/** After a turn with blocked calls: allow them in the mode (always / once) or not. */
export function PermissionCard({ chatId, itemId, ask }: { chatId: string; itemId: string; ask: PermissionAsk }) {
  const [rules, setRules] = useState(() => ask.rules.map((r) => r.rule))
  const [busy, setBusy] = useState(false)
  const toast = useApp((s) => s.toast)
  const pending = ask.status === 'pending'
  const answer = async (choice: PermissionAsk['status']) => {
    setBusy(true)
    try {
      await api.agent.resolvePermission(chatId, itemId, choice, rules)
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="rounded-lg border border-warning/50 bg-warning/5 p-3 text-[12px]">
      <div className="mb-2 flex items-center gap-2 text-[13px] font-medium">
        <ShieldQuestion className="h-4 w-4 text-warning" />
        Allow in the “{ask.modeLabel || ask.modeId}” mode?
        {ask.live && pending && <span className="ml-2 text-[11px] font-normal text-warning">The agent is paused until you answer</span>}
      </div>
      <div className="space-y-2">
        {ask.rules.map((r, i) => (
          <div key={i} className="rounded border border-border bg-background/60 p-2">
            {r.command && <div className="selectable mb-1 truncate font-mono text-[11px] text-muted-foreground" title={r.command}>{r.command}</div>}
            {r.reason && <div className="mb-1 text-[11px] text-muted-foreground">{r.reason}</div>}
            <div className="flex items-center gap-2">
              <span className="shrink-0 text-[11px] text-muted-foreground">{r.kind === 'bash' ? 'Safe allowlist' : 'Allowed tools'}</span>
              <input
                disabled={!pending}
                value={rules[i]}
                onChange={(e) => setRules((x) => x.map((v, j) => (j === i ? e.target.value : v)))}
                className="h-7 min-w-0 flex-1 rounded border border-input bg-background px-2 font-mono text-[12px] outline-none focus:border-primary disabled:opacity-70"
              />
            </div>
          </div>
        ))}
      </div>
      {pending ? (
        <div className="mt-2 flex flex-wrap gap-1.5">
          <Button size="sm" disabled={busy} onClick={() => void answer('always')}>Yes, always</Button>
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => void answer('global')}>Yes, in all modes</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void answer('once')}>Yes, only this time</Button>
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => void answer('no')}>No</Button>
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => void answer('never')}>No, don&apos;t ask again</Button>
        </div>
      ) : (
        <div className="mt-2 text-[11px] text-muted-foreground">{(ask.live ? DONE_LIVE[ask.status as keyof typeof DONE] : undefined) ?? DONE[ask.status as keyof typeof DONE]}</div>
      )}
    </div>
  )
}
