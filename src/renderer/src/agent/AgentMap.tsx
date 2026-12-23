import { useEffect, useMemo, useState } from 'react'
import { ArrowLeft, Bot, ChevronRight } from 'lucide-react'
import type { Chat, ChatItem, SubAgentInfo } from '@shared/types'
import { cn, fmtTokens } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

export type ToolItem = Extract<ChatItem, { kind: 'tool' }>
export type AgentItem = ToolItem & { agent: SubAgentInfo }

export interface AgentNode {
  item: AgentItem
  children: AgentNode[]
  /** Tool calls made directly by this agent (not by its sub-agents). */
  tools: ToolItem[]
}

/** Children of each tool item id (by parentId), in chat order. */
export function childrenIndex(items: ChatItem[]): Map<string, ToolItem[]> {
  const m = new Map<string, ToolItem[]>()
  for (const i of items) {
    if (i.kind !== 'tool' || !i.parentId) continue
    const arr = m.get(i.parentId) ?? []
    arr.push(i)
    m.set(i.parentId, arr)
  }
  return m
}

/** Thinking blocks of each sub-agent (by parentId), in chat order. */
export function thinkingIndex(items: ChatItem[]): Map<string, Extract<ChatItem, { kind: 'thinking' }>[]> {
  const m = new Map<string, Extract<ChatItem, { kind: 'thinking' }>[]>()
  for (const i of items) {
    if (i.kind !== 'thinking' || !i.parentId) continue
    const arr = m.get(i.parentId) ?? []
    arr.push(i)
    m.set(i.parentId, arr)
  }
  return m
}

/** Sub-agent tree: roots are agent items spawned by the main agent. */
export function buildAgentTree(items: ChatItem[]): AgentNode[] {
  const kids = childrenIndex(items)
  const ids = new Set(items.map((i) => i.id))
  const node = (item: AgentItem): AgentNode => {
    const ch = kids.get(item.id) ?? []
    return { item, tools: ch.filter((c) => !c.agent), children: ch.filter((c): c is AgentItem => !!c.agent).map(node) }
  }
  return items.filter((i): i is AgentItem => i.kind === 'tool' && !!i.agent && (!i.parentId || !ids.has(i.parentId))).map(node)
}

export const countAgents = (nodes: AgentNode[]): number => nodes.reduce((n, x) => n + 1 + countAgents(x.children), 0)
export const anyRunning = (nodes: AgentNode[]): boolean => nodes.some((x) => x.item.agent.status === 'running' || anyRunning(x.children))

export function fmtDuration(ms: number) {
  const s = Math.max(0, Math.floor(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${s % 60}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

/** Current time, ticking every second while `active`. */
export function useNow(active: boolean) {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    if (!active) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [active])
  return now
}

export function StatusDot({ status, className }: { status: SubAgentInfo['status']; className?: string }) {
  return (
    <span
      className={cn('inline-block h-2 w-2 shrink-0 rounded-full', status === 'running' ? 'animate-pulse bg-success' : status === 'error' ? 'bg-destructive' : 'bg-muted-foreground/60', className)}
      title={status}
    />
  )
}

export function agentStats(a: SubAgentInfo, now: number) {
  const parts = [fmtDuration((a.endedAt ?? now) - a.startedAt)]
  if (a.tokens) parts.push(`${fmtTokens(a.tokens)} tokens`)
  return parts.join(' · ')
}

const excerpt = (s: unknown, n: number) => {
  const t = typeof s === 'string' ? s : ''
  return t.length > n ? `${t.slice(0, n)}…` : t
}

function toolLabel(t: ToolItem) {
  const i = (t.input ?? {}) as Record<string, unknown>
  return String(i.command ?? i.file_path ?? i.path ?? i.pattern ?? i.description ?? i.url ?? '')
}

const BOX = 'w-56 rounded-md border bg-background px-2.5 py-1.5 text-left text-[12px] transition-colors'

/** One level: a box on the left, its children stacked on the right joined by connector lines. */
function Branch({ node, now, selected, onSelect }: { node: AgentNode; now: number; selected: string | null; onSelect: (id: string) => void }) {
  const a = node.item.agent
  return (
    <div className="flex items-center">
      <button
        className={cn(BOX, selected === node.item.id ? 'border-primary bg-primary/10' : 'border-border hover:bg-accent', a.status === 'error' && 'border-destructive/50')}
        onClick={() => onSelect(node.item.id)}
      >
        <div className="flex items-center gap-1.5">
          <StatusDot status={a.status} />
          <span className="truncate font-medium">{a.description || a.type}</span>
        </div>
        <div className="mt-0.5 truncate text-[11px] text-muted-foreground">
          {a.type} · {agentStats(a, now)}
        </div>
        {a.worktree && (
          <div className="mt-0.5 truncate text-[10px] text-muted-foreground" title={a.worktree}>
            worktree: {a.worktree}
          </div>
        )}
      </button>
      {node.children.length > 0 && <Children nodes={node.children} now={now} selected={selected} onSelect={onSelect} />}
    </div>
  )
}

/** Connector: horizontal stub from the parent, then a vertical rail with a stub into each child. */
function Children({ nodes, now, selected, onSelect }: { nodes: AgentNode[]; now: number; selected: string | null; onSelect: (id: string) => void }) {
  return (
    <div className="flex items-center">
      <div className="w-5 border-t border-muted-foreground/40" />
      <div className="flex flex-col">
        {nodes.map((n, idx) => (
          <div key={n.item.id} className="relative flex items-center py-1.5 pl-5">
            {/* vertical rail segments: top half (not for first), bottom half (not for last) */}
            {nodes.length > 1 && (
              <div
                className={cn('absolute left-0 border-l border-muted-foreground/40', idx === 0 ? 'top-1/2 bottom-0' : idx === nodes.length - 1 ? 'top-0 bottom-1/2' : 'top-0 bottom-0')}
              />
            )}
            <div className="absolute left-0 top-1/2 w-5 border-t border-muted-foreground/40" />
            <Branch node={n} now={now} selected={selected} onSelect={onSelect} />
          </div>
        ))}
      </div>
    </div>
  )
}

function findNode(nodes: AgentNode[], id: string | null): AgentNode | undefined {
  if (!id) return undefined
  for (const n of nodes) {
    if (n.item.id === id) return n
    const f = findNode(n.children, id)
    if (f) return f
  }
  return undefined
}

const SECTION = 'mb-1 text-[11px] uppercase tracking-wide text-muted-foreground'

function Collapsible({ title, children, defaultOpen }: { title: React.ReactNode; children: React.ReactNode; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(!!defaultOpen)
  return (
    <div>
      <button className={cn(SECTION, 'flex items-center gap-1 hover:text-foreground')} onClick={() => setOpen(!open)}>
        <ChevronRight className={cn('h-3 w-3 transition-transform', open && 'rotate-90')} />
        {title}
      </button>
      {open && children}
    </div>
  )
}

const pretty = (v: unknown) => (typeof v === 'string' ? v : JSON.stringify(v ?? {}, null, 2))

function ToolCall({ t }: { t: ToolItem }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="rounded border border-border/60">
      <button className="flex w-full items-center gap-1.5 px-2 py-1 text-left font-mono text-[11px]" onClick={() => setOpen(!open)}>
        <ChevronRight className={cn('h-3 w-3 shrink-0 transition-transform', open && 'rotate-90')} />
        <span className={cn('font-medium', t.isError && 'text-destructive')}>{t.name}</span>
        <span className="truncate text-muted-foreground">{toolLabel(t)}</span>
        {t.result === undefined && <span className="ml-auto text-muted-foreground">…</span>}
      </button>
      {open && (
        <div className="space-y-1 border-t border-border/60 p-1.5">
          <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-1.5 font-mono text-[11px]">{excerpt(pretty(t.input), 3000)}</pre>
          {t.result !== undefined && (
            <pre className={cn('max-h-48 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-1.5 font-mono text-[11px]', t.isError && 'text-destructive')}>{excerpt(t.result, 4000) || '(empty)'}</pre>
          )}
        </div>
      )}
    </div>
  )
}

function Details({ node, now, parentName, onBack }: { node: AgentNode; now: number; parentName: string; onBack: () => void }) {
  const a = node.item.agent
  const input = (node.item.input ?? {}) as Record<string, unknown>
  const bg = input.run_in_background === true
  const status = a.status === 'running' ? 'Running' : a.status === 'error' ? 'Failed' : 'Finished'
  return (
    <div className="selectable flex min-h-0 flex-col gap-3 text-[12px]">
      <div className="flex items-start gap-2">
        <button className="mt-0.5 rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" title="Back to the map" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" />
        </button>
        <div className="min-w-0">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <StatusDot status={a.status} />
            <span className="truncate">{a.description || a.type}</span>
          </div>
          <div className="text-muted-foreground">
            {[status, a.type, a.model, bg ? 'background' : 'foreground'].filter(Boolean).join(' · ')}
          </div>
          <div className="text-muted-foreground">Spawned by {parentName}</div>
          <div className="text-muted-foreground">{agentStats(a, now)}</div>
        </div>
      </div>
      <div className="min-h-0 flex-1 space-y-3 overflow-auto">
        <Collapsible title="Prompt">
          <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-1.5 font-mono text-[11px]">{excerpt(input.prompt, 6000) || '—'}</pre>
        </Collapsible>
        <div>
          <div className={SECTION}>Tool calls ({node.tools.length})</div>
          {node.tools.length === 0 ? <div className="text-muted-foreground">—</div> : <div className="space-y-1">{node.tools.map((t) => <ToolCall key={t.id} t={t} />)}</div>}
        </div>
        {node.item.result !== undefined && (
          <div>
            <div className={SECTION}>Result</div>
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-1.5 font-mono text-[11px]">{excerpt(node.item.result, 8000) || '(empty)'}</pre>
          </div>
        )}
      </div>
    </div>
  )
}

/** Tokens in context: the main agent's own plus everything its sub-agents used. */
export const subTokens = (nodes: AgentNode[]): number => nodes.reduce((n, x) => n + (x.item.agent.tokens ?? 0) + subTokens(x.children), 0)

export function AgentMap({ chat, open, onOpenChange, focusId }: { chat: Chat; open: boolean; onOpenChange: (v: boolean) => void; focusId?: string | null }) {
  const tree = useMemo(() => buildAgentTree(chat.items), [chat.items])
  const total = countAgents(tree) + 1
  const now = useNow(open && anyRunning(tree))
  const [selected, setSelected] = useState<string | null>(null)
  const [detail, setDetail] = useState<string | null>(null)
  useEffect(() => {
    if (open) setDetail(focusId ?? null)
  }, [open, focusId])
  const sel = findNode(tree, selected)
  const det = findNode(tree, detail)
  const parentOf = (id: string) => {
    const it = chat.items.find((i) => i.id === id)
    const p = it && it.kind === 'tool' ? chat.items.find((i) => i.id === it.parentId) : undefined
    return p && p.kind === 'tool' && p.agent ? p.agent.description || p.agent.type : 'the main agent'
  }
  const ctxTotal = (chat.context?.usedTokens ?? 0) + subTokens(tree)

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[85vh] w-[min(960px,92vw)] flex-col p-4">
        {det ? (
          <>
            <DialogTitle className="sr-only">Sub-agent details</DialogTitle>
            <Details node={det} now={now} parentName={parentOf(det.item.id)} onBack={() => setDetail(null)} />
          </>
        ) : (
          <>
        <DialogTitle className="mb-3 pr-8 text-sm font-semibold">
          Agent map <span className="font-normal text-muted-foreground">— {total} agents · click an agent for details</span>
        </DialogTitle>
        <div className="min-h-0 flex-1 overflow-auto">
          <div className="flex w-max items-center py-2">
            <button className={cn(BOX, selected === null ? 'border-primary bg-primary/10' : 'border-border hover:bg-accent')} onClick={() => setSelected(null)}>
              <div className="flex items-center gap-1.5">
                <Bot className="h-3.5 w-3.5 shrink-0" />
                {chat.status === 'running' && <StatusDot status="running" />}
                <span className="truncate font-medium">{chat.title}</span>
              </div>
              <div className="mt-0.5 truncate text-[11px] text-muted-foreground">
                {chat.context?.model ?? 'main agent'}
                {chat.context ? ` · ${fmtTokens(ctxTotal)} tokens in context` : ''}
              </div>
            </button>
            {tree.length > 0 && <Children nodes={tree} now={now} selected={selected} onSelect={(id) => { setSelected(id); setDetail(id) }} />}
          </div>
          {tree.length === 0 && <div className="py-4 text-[12px] text-muted-foreground">No sub-agents in this chat yet.</div>}
        </div>
        <div className="mt-3 max-h-[40vh] overflow-auto border-t border-border pt-3">
          {sel ? (
            <div className="text-[12px] text-muted-foreground">{sel.item.agent.description || sel.item.agent.type} · {agentStats(sel.item.agent, now)} · click again for details</div>
          ) : (
            <div className="text-[12px] text-muted-foreground">
              Main agent · {chat.title} · {countAgents(tree)} sub-agents{chat.context ? ` · ${ctxTotal.toLocaleString()} tokens in context` : ''}
            </div>
          )}
        </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
