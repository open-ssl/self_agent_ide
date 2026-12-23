import { bus } from '@/lib/bus'
import { forwardRef, useEffect, useImperativeHandle, useMemo, useRef, useState } from 'react'
import { ArrowLeft, Bot, Download, Eraser, FileText, Plug, RefreshCw, Sparkles, Terminal, Wand2, Layers } from 'lucide-react'
import type { AgentMode, Chat, CustomCommand, ProjectCapabilities } from '@shared/types'
import { api, cn } from '@/lib/utils'

const capsCache = new Map<string, ProjectCapabilities>()
const filesCache = new Map<string, string[]>()

function normalizeCaps(c: ProjectCapabilities): ProjectCapabilities {
  return { ...c, mcpServers: c.mcpServers ?? [], slashCommands: c.slashCommands ?? [], skills: c.skills ?? [], agents: c.agents ?? [] }
}

/** Loads the project's skills and commands before "/" is typed, so the menu opens complete. */
export function prefetchCaps(root: string | undefined) {
  if (!root || capsCache.has(root)) return
  api.agent
    .capabilities(root, false)
    .then((c) => capsCache.set(root, normalizeCaps(c)))
    .catch(() => {})
}

/** Claude commands configured in a dialog instead of being sent as text. */
export const CONFIG_COMMANDS: Record<string, string> = { mcp: 'openMcp' }

/** Claude Code built-ins that work in -p sessions (Go: claude.builtinCommands). Always listed,
 * even before the project's capabilities have loaded. */
export const BUILTIN_CLI_COMMANDS: Record<string, string> = {
  compact: 'Summarize the conversation to free context',
  context: 'Show what fills the context window',
  init: 'Create CLAUDE.md for this project',
  'code-review': 'Review the current changes',
  'security-review': 'Security review of pending changes',
  simplify: 'Simplify the changed code',
  recap: 'Recap of this session',
  debug: 'Debug a problem',
  verify: 'Verify the work',
  batch: 'Run a batch task',
  insights: 'Insights about this session'
}

export interface SlashMenuHandle {
  /** Returns true when the key was consumed by the menu. */
  handleKey(e: React.KeyboardEvent): boolean
}

interface Item {
  key: string
  section: string
  label: string
  hint?: string
  badge?: string
  icon?: React.ReactNode
  status?: { color: string; text: string }
  run(): void
}

interface Props {
  query: string
  projectRoot: string | undefined
  commands: CustomCommand[]
  modes: AgentMode[]
  currentModeId?: string
  chatId: string | null
  onInsert(text: string): void
  onSelectMode(id: string): void
  onClearConversation(): void
  onClose(): void
  /** Open directly in the file picker ("Mention file…"); leaving it closes the menu. */
  startInFilePicker?: boolean
  /** On-demand integrations that can be connected for the next message. */
  integrations?: { id: string; label?: string; summary?: string }[]
  onAddIntegration?(id: string): void
}

/**
 * Relevance for the "/" menu (lower is better, -1 = no match): exact name → prefix →
 * prefix of a segment ("obsidian" in "claude-obsidian:wiki") → substring. No scattered-letter
 * matches, so "/desi" shows design* and not claude-obsidian:*.
 */
export function relevance(q: string, s: string): number {
  if (!q) return 0
  const t = s.toLowerCase().replace(/^\//, '')
  const ql = q.toLowerCase()
  const last = t.split(':').pop()!
  if (t === ql || last === ql) return 0
  if (t.startsWith(ql) || last.startsWith(ql)) return 1
  if (t.split(/[:\-_\s/.]+/).some((seg) => seg.startsWith(ql))) return 2
  if (t.includes(ql)) return 3
  return -1
}

/** Subsequence fuzzy score; lower is better, -1 = no match. */
function fuzzy(q: string, s: string): number {
  if (!q) return 0
  const t = s.toLowerCase()
  const idx = t.indexOf(q)
  if (idx >= 0) return idx
  let pos = 0
  let gaps = 0
  for (const ch of q) {
    const n = t.indexOf(ch, pos)
    if (n < 0) return -1
    gaps += n - pos
    pos = n + 1
  }
  return 100 + gaps
}

function statusOf(status: string): { color: string; text: string } {
  const s = status.toLowerCase()
  if (s.includes('connect') && !s.includes('fail') && !s.includes('dis')) return { color: 'bg-success', text: status }
  if (s.includes('fail') || s.includes('error')) return { color: 'bg-destructive', text: status }
  return { color: 'bg-warning', text: status }
}

function chatToMarkdown(chat: Chat): string {
  const out = [`# ${chat.title}`, '']
  for (const it of chat.items) {
    if (it.kind === 'user') out.push('## User', '', it.text, '')
    else if (it.kind === 'assistant') out.push('## Assistant', '', it.text, '')
    else if (it.kind === 'tool') out.push(`> Tool: \`${it.name}\`${it.isError ? ' (error)' : ''}`, '')
    else out.push(`> ${it.text}`, '')
  }
  return out.join('\n')
}

async function exportChat(chatId: string | null) {
  if (!chatId) return
  const chat = await api.agent.getChat(chatId)
  if (!chat) return
  const blob = new Blob([chatToMarkdown(chat)], { type: 'text/markdown' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `${chat.title.replace(/[^\w.-]+/g, '_').slice(0, 60) || 'conversation'}.md`
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export const SlashMenu = forwardRef<SlashMenuHandle, Props>(function SlashMenu(p, ref) {
  const q = p.query.toLowerCase()
  const [caps, setCaps] = useState<ProjectCapabilities | null>(() => (p.projectRoot ? capsCache.get(p.projectRoot) ?? null : null))
  const [refreshing, setRefreshing] = useState(false)
  const [filePicker, setFilePickerRaw] = useState(!!p.startInFilePicker)
  const setFilePicker = (v: boolean) => (!v && p.startInFilePicker ? p.onClose() : setFilePickerRaw(v))
  const [fileQuery, setFileQuery] = useState('')
  const [files, setFiles] = useState<string[]>(() => (p.projectRoot ? filesCache.get(p.projectRoot) ?? [] : []))
  const [idx, setIdx] = useState(0)
  const listRef = useRef<HTMLDivElement>(null)

  const loadCaps = (refresh = false) => {
    const root = p.projectRoot
    if (!root) return
    if (refresh) setRefreshing(true)
    api.agent
      .capabilities(root, refresh)
      .then((c) => {
        const next = normalizeCaps(c)
        const prev = capsCache.get(root)
        if (prev && !next.skills.length) {
          next.skills = prev.skills
          next.slashCommands = prev.slashCommands
          next.agents = prev.agents
        }
        capsCache.set(root, next)
        setCaps(next)
      })
      .catch(() => {})
      .finally(() => setRefreshing(false))
  }

  useEffect(() => {
    if (!p.projectRoot) return
    setCaps(capsCache.get(p.projectRoot) ?? null)
    loadCaps()
  }, [p.projectRoot]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const root = p.projectRoot
    if (!filePicker || !root) return
    api.fs
      .allFiles(root)
      .then((f) => {
        filesCache.set(root, f)
        setFiles(f)
      })
      .catch(() => {})
  }, [filePicker, p.projectRoot])

  const items = useMemo<Item[]>(() => {
    if (filePicker) {
      const fq = fileQuery.toLowerCase()
      return files
        .map((f) => ({ f, s: fuzzy(fq, f) }))
        .filter((x) => x.s >= 0)
        .sort((a, b) => a.s - b.s || a.f.length - b.f.length)
        .slice(0, 200)
        .map(({ f }) => ({ key: `file:${f}`, section: 'Files', label: f, icon: <FileText />, run: () => p.onInsert(`@${f} `) }))
    }
    const all: Item[] = []
    const score = new Map<Item, number>()
    let pendingScore = 0
    const match = (...s: string[]) => {
      if (!q) return true
      const r = s.map((x) => relevance(q, x)).filter((x) => x >= 0)
      if (!r.length) return false
      pendingScore = Math.min(...r)
      return true
    }
    const push = all.push.bind(all)
    all.push = (...items: Item[]) => {
      items.forEach((it) => score.set(it, pendingScore))
      return push(...items)
    }
    for (const c of p.commands)
      if (match(c.name, c.label))
        all.push({
          key: `cmd:${c.id}`,
          section: 'Commands',
          label: c.label,
          hint: `/${c.name}`,
          badge: c.modeId ? p.modes.find((m) => m.id === c.modeId)?.label ?? c.modeId : undefined,
          icon: <Wand2 />,
          run: () => p.onInsert(`/${c.name} `)
        })
    for (const m of p.modes)
      if (match(m.label, m.id, 'mode'))
        all.push({ key: `mode:${m.id}`, section: 'Modes', label: m.label, hint: m.id === p.currentModeId ? 'current' : undefined, icon: <Layers />, run: () => p.onSelectMode(m.id) })
    const ctx: Item[] = [
      { key: 'ctx:file', section: 'Context', label: 'Mention file from this project…', icon: <FileText />, run: () => (setFilePicker(true), setFileQuery(''), setIdx(0)) },
      { key: 'ctx:clear', section: 'Context', label: 'Clear conversation', icon: <Eraser />, run: p.onClearConversation },
      { key: 'ctx:export', section: 'Context', label: 'Export conversation', icon: <Download />, run: () => void exportChat(p.chatId) }
    ]
    for (const c of ctx) if ((c.key !== 'ctx:file' || p.projectRoot) && match(c.label)) all.push(c)
    if (caps) {
      for (const s of caps.skills) if (match(s)) all.push({ key: `skill:${s}`, section: 'Skills', label: s, hint: `/${s}`, icon: <Sparkles />, run: () => p.onInsert(`/${s} `) })
    }
    {
      const cli = [...new Set([...Object.keys(BUILTIN_CLI_COMMANDS), ...(caps?.slashCommands ?? [])])]
      for (const s of cli)
        if (!caps?.skills.includes(s) && match(s, BUILTIN_CLI_COMMANDS[s] ?? ''))
          all.push({
            key: `cc:${s}`,
            section: 'Agent commands',
            label: `/${s}`,
            hint: BUILTIN_CLI_COMMANDS[s],
            icon: <Terminal />,
            // Commands with their own dialog open it instead of being sent to the agent.
            run: () => (CONFIG_COMMANDS[s] ? (p.onClose(), bus.emit(CONFIG_COMMANDS[s], { spaceId: '', root: p.projectRoot ?? '' })) : p.onInsert(`/${s} `))
          })
    }
    if (caps) {
      for (const a of caps.agents) if (match(a)) all.push({ key: `agent:${a}`, section: 'Agents', label: a, icon: <Bot />, run: () => p.onInsert(`Use the ${a} agent to `) })
      for (const m of caps.mcpServers)
        if (match(m.name))
          all.push({ key: `mcp:${m.name}`, section: 'MCP connectors', label: m.name, icon: <Plug />, status: statusOf(m.status), run: () => p.onInsert(`Use the ${m.name} MCP server to `) })
    }
    for (const i of p.integrations ?? [])
      if (match(i.label || i.id, i.id, 'integration'))
        all.push({ key: `int:${i.id}`, section: 'Integrations', label: i.label || i.id, hint: i.summary || 'Connect for this message', icon: <Plug />, run: () => p.onAddIntegration?.(i.id) })
    // "/connector <name>": ask this session to check that connector with a harmless call.
    {
      const names = new Set<string>([...(caps?.mcpServers ?? []).map((m) => m.name), ...(p.integrations ?? []).map((i) => i.id)])
      for (const n of names)
        if (match(`connector ${n}`, 'connector', n))
          all.push({
            key: `conn:${n}`,
            section: 'Check connector',
            label: `/connector ${n}`,
            hint: 'Check this connector in this session',
            icon: <Plug />,
            run: () => (p.onAddIntegration?.(n), p.onInsert(`Check the ${n} connector in this session: call one cheap read-only tool of mcp__${n}__* and report whether it works or the exact error.`))
          })
    }
    // Always listed (even before capabilities load): "/mcp" opens the MCP dialog.
    if (match('mcp', 'mcp servers manage configure'))
      all.push({ key: 'mcp:manage', section: 'MCP connectors', label: 'Manage MCP servers…', hint: '/mcp', icon: <Plug />, run: () => (p.onClose(), bus.emit('openMcp', { spaceId: '', root: p.projectRoot ?? '' })) })
    if (!q) return all
    // Best matches first: sections ordered by their best item, items by relevance then length.
    const sectionBest = new Map<string, number>()
    for (const it of all) sectionBest.set(it.section, Math.min(sectionBest.get(it.section) ?? 9, score.get(it) ?? 9))
    const order = [...new Set(all.map((i) => i.section))]
    return [...all].sort(
      (a, b) =>
        sectionBest.get(a.section)! - sectionBest.get(b.section)! ||
        order.indexOf(a.section) - order.indexOf(b.section) ||
        (score.get(a) ?? 9) - (score.get(b) ?? 9) ||
        a.label.length - b.label.length
    )
  }, [filePicker, fileQuery, files, q, p, caps])

  useEffect(() => setIdx(0), [q, fileQuery, filePicker])
  const cur = Math.min(idx, Math.max(0, items.length - 1))

  useEffect(() => {
    listRef.current?.querySelector(`[data-idx="${cur}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [cur])

  const select = (it: Item | undefined) => {
    if (!it) return
    it.run()
  }

  useImperativeHandle(ref, () => ({
    handleKey(e) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        if (items.length) setIdx((cur + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length)
        return true
      }
      if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) {
        if (!items.length) return false
        e.preventDefault()
        select(items[cur])
        return true
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        if (filePicker) setFilePicker(false)
        else p.onClose()
        return true
      }
      if (filePicker) {
        if (e.key === 'Backspace') {
          e.preventDefault()
          if (fileQuery) setFileQuery(fileQuery.slice(0, -1))
          else setFilePicker(false)
          return true
        }
        if (e.key.length === 1 && !e.metaKey && !e.ctrlKey) {
          e.preventDefault()
          setFileQuery(fileQuery + e.key)
          return true
        }
      }
      return false
    }
  }))

  let lastSection = ''
  return (
    <div className="absolute bottom-full left-0 right-0 z-20 mb-1 flex max-h-[60vh] flex-col rounded-md border border-border bg-panel shadow-lg">
      {filePicker && (
        <div className="flex items-center gap-2 border-b border-border px-2 py-1.5 text-[12px]">
          <button className="text-muted-foreground hover:text-foreground" onMouseDown={(e) => (e.preventDefault(), setFilePicker(false))} title="Back">
            <ArrowLeft className="h-3.5 w-3.5" />
          </button>
          <span className="text-muted-foreground">@</span>
          <span className={cn(!fileQuery && 'text-muted-foreground')}>{fileQuery || 'Type to filter files…'}</span>
        </div>
      )}
      <div ref={listRef} className="min-h-0 flex-1 overflow-auto p-1 text-[12px]">
        {items.length === 0 && <div className="px-2 py-1.5 text-muted-foreground">{filePicker && !files.length ? 'Loading files…' : 'No matches'}</div>}
        {items.map((it, i) => {
          const header = it.section !== lastSection && !filePicker
          lastSection = it.section
          return (
            <div key={it.key}>
              {header && (
                <div className="flex items-center gap-2 px-2 pb-0.5 pt-2 text-[10.5px] font-medium uppercase tracking-wide text-muted-foreground first:pt-1">
                  <span className="flex-1">{it.section}</span>
                  {it.section === 'MCP connectors' && (
                    <button
                      title="Refresh"
                      className="rounded p-0.5 hover:bg-accent hover:text-foreground"
                      onMouseDown={(e) => {
                        e.preventDefault()
                        loadCaps(true)
                      }}
                    >
                      <RefreshCw className={cn('h-3 w-3', refreshing && 'animate-spin')} />
                    </button>
                  )}
                </div>
              )}
              <div
                data-idx={i}
                className={cn('flex cursor-default items-center gap-2 rounded px-2 py-1 [&_svg]:h-3.5 [&_svg]:w-3.5 [&_svg]:shrink-0 [&_svg]:text-muted-foreground', i === cur && 'bg-accent')}
                onMouseMove={() => i !== cur && setIdx(i)}
                onMouseDown={(e) => {
                  e.preventDefault()
                  select(it)
                }}
              >
                {it.icon}
                <span className="truncate">{it.label}</span>
                {it.hint && <span className="truncate font-mono text-[11px] text-muted-foreground">{it.hint}</span>}
                {it.badge && <span className="rounded border border-border px-1 text-[10px] text-muted-foreground">{it.badge}</span>}
                <div className="flex-1" />
                {it.status && (
                  <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                    <span className={cn('h-1.5 w-1.5 rounded-full', it.status.color)} />
                    {it.status.text}
                  </span>
                )}
              </div>
            </div>
          )
        })}
      </div>
      {!filePicker && caps?.origin === 'probe' && (
        <div className="border-t border-border px-3 py-1.5 text-[11px] text-muted-foreground">Skills and commands appear after the first message in this project</div>
      )}
    </div>
  )
})
