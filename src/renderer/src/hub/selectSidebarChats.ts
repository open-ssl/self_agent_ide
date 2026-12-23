import type { ChatSummary } from '@shared/types'

/** A chat shown in the hub sidebar of one project. `pinned` chats stay until closed by hand. */
export type OpenEntry = { id: string; pinned: boolean }

export const OPEN_KEY = 'self_ide.hub.open.v1'
export const REVIEW_FILTER_KEY = 'self_ide.hub.dashboard.review.v1'

interface KeyValueStore {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
}

/**
 * Chats of one project that the sidebar shows (no search active).
 * Visible: running chats, finished-but-unviewed chats, and chats the user has open.
 * Never visible: archived chats, and chats closed by hand (removed from `entries`).
 * `entries` undefined = nothing stored yet: fall back to the last used (or newest) chat.
 */
export function selectSidebarChats(p: {
  all: ChatSummary[]
  entries: OpenEntry[] | undefined
  lastUsedId?: string
  isUnseen: (c: ChatSummary) => boolean
}): ChatSummary[] {
  const live = p.all.filter((c) => !c.archived)
  let entries = (p.entries ?? []).filter((e) => live.some((c) => c.id === e.id))
  if (!p.entries) {
    const def = live.find((c) => c.id === p.lastUsedId) ?? live[0]
    entries = def ? [{ id: def.id, pinned: false }] : []
  }
  const opened = entries.map((e) => live.find((c) => c.id === e.id)).filter((c): c is ChatSummary => !!c)
  const finished = live.filter((c) => p.isUnseen(c) && !entries.some((e) => e.id === c.id))
  const chats = [...finished, ...opened]
  const extra = live.filter((c) => c.status === 'running' && !chats.some((x) => x.id === c.id))
  return [...extra, ...chats]
}

/** Open-list after a chat was created or opened: it is kept (pinned) until the user closes it. */
export function withOpenChat(cur: OpenEntry[], id: string): OpenEntry[] {
  const i = cur.findIndex((e) => e.id === id)
  if (i < 0) return [...cur, { id, pinned: true }]
  return cur[i].pinned ? cur : cur.map((e, j) => (j === i ? { ...e, pinned: true } : e))
}

function store(s?: KeyValueStore): KeyValueStore | null {
  if (s) return s
  try {
    return typeof localStorage === 'undefined' ? null : localStorage
  } catch {
    return null
  }
}

/** Record a chat created outside the hub (e.g. in the IDE agent panel) as open in its project. */
export function registerOpenChat(root: string, id: string, s?: KeyValueStore) {
  const st = store(s)
  if (!st) return
  try {
    const map = JSON.parse(st.getItem(OPEN_KEY) || '{}') as Record<string, OpenEntry[]>
    map[root] = withOpenChat(map[root] ?? [], id)
    st.setItem(OPEN_KEY, JSON.stringify(map))
  } catch {
    /* storage unavailable or corrupted: the chat still shows as the project's default */
  }
}

/** Dashboard filter "ready for review" (finished, not yet viewed). */
export function loadReviewFilter(s?: KeyValueStore): boolean {
  try {
    return store(s)?.getItem(REVIEW_FILTER_KEY) === '1'
  } catch {
    return false
  }
}

export function saveReviewFilter(v: boolean, s?: KeyValueStore) {
  try {
    store(s)?.setItem(REVIEW_FILTER_KEY, v ? '1' : '0')
  } catch {
    /* ignore */
  }
}
