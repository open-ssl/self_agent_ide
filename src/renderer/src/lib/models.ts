import { create } from 'zustand'
import type { ModelOption, ModelPrice } from '@shared/types'
import { api } from './utils'
import { useApp } from '@/store/app'

/** Models of the signed-in subscription (from the Claude CLI); empty until loaded: never a built-in list. */
export const useModels = create<{ list: ModelOption[] }>(() => ({ list: [] }))

export const modelList = () => useModels.getState().list

let modelsFocus = false
let modelsRetry: ReturnType<typeof setTimeout> | undefined

/** Asks the backend for the Claude model list; re-asks on window focus and, while the list is empty, every 10 s. */
export function loadModels() {
  if (!modelsFocus && typeof window !== 'undefined') {
    modelsFocus = true
    window.addEventListener('focus', loadModels)
  }
  api.providers
    .models('claude')
    .then((l) => {
      if (!l?.length) {
        clearTimeout(modelsRetry)
        modelsRetry = setTimeout(loadModels, 10_000)
        return
      }
      // Keep a saved id that the account no longer lists selectable (shown by its raw id).
      useModels.setState({ list: l })
    })
    .catch(() => undefined)
}

// ---------- Options with provider, price and context ----------

/** An OpenCode model as the inference API reports it. */
export interface OpenCodeEntry {
  /** Id passed to the CLI: "opencode-go/deepseek-v4.1-flash". */
  id: string
  /** Readable name from the API: "DeepSeek V4.1 Flash 1017". */
  name: string
  /** Canonical id from the API: "deepseek/deepseek-v4.1-flash-1017". */
  canonical: string
  description?: string
}

interface Catalog {
  /** "provider/model" → price and context (models.dev). */
  info: Record<string, ModelPrice>
  /** OpenCode models with their names and canonical ids. */
  openCode: OpenCodeEntry[]
  /** Codex models ('codex:<model>'). */
  codex: ModelOption[]
}
const useCatalog = create<Catalog>(() => ({ info: {}, openCode: [], codex: [] }))
// In-flight guard only; a result is never cached forever. Empty or failed lists are re-requested
// (backend caches good lists itself), and every reload trigger forces a fresh request.
let loading = false
let lastOk = 0
let retryAt = 0
let listeners = false

/** Re-reads the OpenCode model list and prices (Providers → Check Again, settings opened, focus). */
export function reloadCatalog() {
  lastOk = 0
  retryAt = 0
  loadCatalog()
}

function loadCatalog() {
  if (!listeners && typeof window !== 'undefined') {
    listeners = true
    window.addEventListener('focus', reloadCatalog)
  }
  if (loading || Date.now() < retryAt) return
  // A good catalog is reused for a minute between renders; an empty one is retried every render.
  const st = useCatalog.getState()
  if (st.openCode.length && Object.keys(st.info).length && Date.now() - lastOk < 60_000) return
  loading = true
  const info = api.providers.modelInfo().then((i) => { if (i && Object.keys(i).length) useCatalog.setState({ info: i }) }, () => undefined)
  const oc = api.providers.models('opencode').then(
    (l) => {
      // The API's readable name is the label; a nameless model falls back to its id.
      const models = (l ?? []).map((m) => ({
        id: m.id,
        name: (m.label || '').trim() || m.id.slice(m.id.indexOf('/') + 1) || m.id,
        canonical: m.canonical ?? '',
        description: m.description
      }))
      // Keep a previous non-empty list over a transient empty answer.
      if (models.length) useCatalog.setState({ openCode: models })
    },
    () => undefined
  )
  const cx = api.providers.models('codex').then(
    (l) => { if (l?.length) useCatalog.setState({ codex: l }) },
    () => undefined
  )
  void Promise.all([info, oc, cx]).finally(() => {
    loading = false
    const st2 = useCatalog.getState()
    if (st2.openCode.length && Object.keys(st2.info).length) lastOk = Date.now()
    // Empty/failed: retry soon (next render after 5s), not never; renders must not hammer the backend.
    else retryAt = Date.now() + 5_000
  })
}

/** OpenCode models with names and canonical ids; for selects outside useModelOptions. */
export function useOpenCodeEntries(): OpenCodeEntry[] {
  const list = useCatalog((s) => s.openCode)
  // Settings → Providers → OpenCode: show only the chosen catalog (Go, Zen or both).
  const show = useApp((s) => s.settings?.providers.openCodeModels ?? 'both')
  loadCatalog()
  if (show === 'both') return list
  const prefix = show === 'go' ? 'opencode-go/' : 'opencode/'
  return list.filter((m) => m.id.startsWith(prefix))
}

/** Codex models ({id:'codex:<model>', name}); for pickers. */
export function useCodexModels(): ModelOption[] {
  const list = useCatalog((s) => s.codex)
  loadCatalog()
  return list
}

/** Non-hook getter of the loaded Codex models. */
export const codexModels = (): ModelOption[] => useCatalog.getState().codex

/** OpenCode model ids as the backend reports them ("provider/model"). */
export function useOpenCodeModels(): string[] {
  return useOpenCodeEntries().map((m) => m.id)
}

const OC_PROVIDERS: Record<string, string> = { ollama: 'Ollama', opencode: 'OpenCode Zen', 'opencode-go': 'OpenCode Go', openai: 'OpenAI', anthropic: 'Anthropic', openrouter: 'OpenRouter', google: 'Google', groq: 'Groq', deepseek: 'DeepSeek' }

const money = (v: number) => String(Math.round(v * 100) / 100)
const ctxSize = (n: number) => (n >= 1_000_000 ? `${n / 1_000_000}M` : `${Math.round(n / 1000)}k`)

/** "$4 / $20 per 1M in/out · 1M context"; "free"; "" when the catalog does not know the model. */
export function priceText(p: ModelPrice | undefined, local = false): string {
  if (local) return 'local · free'
  if (!p) return ''
  const cost = p.input < 0 ? '' : p.input === 0 && p.output === 0 ? 'free' : `$${money(p.input)} / $${money(p.output)} per 1M in/out`
  return [cost, p.context ? `${ctxSize(p.context)} context` : ''].filter(Boolean).join(' · ')
}

/** CLI ids are aliases ("opus") or full ids; the catalog knows full ids ("claude-opus-5-5"). */
const claudeKey = (m: ModelOption) =>
  `anthropic/${m.id.startsWith('claude-') ? m.id.replace(/-\d{8}$/, '') : `claude-${m.label.replace(' (latest)', '').toLowerCase().replace(/[ .]+/g, '-')}`}`

export interface PickOption {
  value: string
  label: string
  group?: string
}

/**
 * Model choices for a select: "Provider · Model — price · context · description". Claude models
 * always; OpenCode models (stored as "opencode:<provider/model>") when withOpenCode. Re-renders
 * when the lists arrive, so a saved value is never shown blank.
 */
export function useModelOptions(withOpenCode = false): PickOption[] {
  const list = useModels((s) => s.list)
  const info = useCatalog((s) => s.info)
  const openCode = useOpenCodeEntries()
  const codexList = useCatalog((s) => s.codex)
  const claude = list.map((m) => {
    const extra = [priceText(info[claudeKey(m)]), m.description].filter(Boolean).join(' · ')
    return { group: 'Claude', value: m.id, label: `Claude · ${m.label.replace(' (latest)', '')}${extra ? ` — ${extra}` : ''}` }
  })
  if (!withOpenCode) return claude
  // Sorted by the readable name (then id) so one family stays together across providers.
  const sorted = [...openCode].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }) || a.id.localeCompare(b.id))
  const oc = sorted.map((m) => {
    const i = m.id.indexOf('/')
    const prov = i < 0 ? '' : m.id.slice(0, i)
    // The canonical id comes first in the second line: the name alone does not tell the model apart
    // (the same name can be served by Go and Zen).
    const extra = [m.canonical, priceText(info[m.id]), 'via OpenCode'].filter(Boolean).join(' · ')
    return { group: 'OpenCode', value: `opencode:${m.id}`, label: `${OC_PROVIDERS[prov] ?? (prov || 'OpenCode')} · ${m.name} — ${extra}` }
  })
  const cx = codexList.map((m) => ({ group: 'Codex', value: m.id, label: `Codex · ${m.name ?? m.label ?? m.id} — via Codex (ChatGPT)` }))
  return [...claude, ...oc, ...cx]
}

/** A model id typed by hand: "provider/model" is an OpenCode model, anything else a Claude id. */
export function customModelValue(typed: string): string {
  const t = typed.trim()
  return t.includes('/') && !t.startsWith('opencode:') && !t.startsWith('codex:') ? `opencode:${t}` : t
}

/** DeepSeek models (via OpenCode) reason by default; the IDE keeps thinking off unless it is switched on. */
export const isDeepSeek = (id?: string): boolean => !!id && id.toLowerCase().includes('deepseek')
