import { create } from 'zustand'

/**
 * When the user last looked at each chat (per-viewer, local). A chat whose agent finished after
 * that moment is "finished, not viewed" in the dashboard. Chats from before the first run count
 * as seen, so the list does not start full of old conversations.
 */
const KEY = 'self_ide.chatSeen.v1'

interface Seen {
  since: number
  at: Record<string, number>
}

function load(): Seen {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || 'null') as Seen | null
    if (v && typeof v.since === 'number') return v
  } catch {
    /* storage unavailable */
  }
  return { since: Date.now(), at: {} }
}

export const useSeen = create<Seen>(() => load())

function save(s: Seen) {
  try {
    localStorage.setItem(KEY, JSON.stringify(s))
  } catch {
    /* storage unavailable */
  }
}
save(useSeen.getState())

export function markSeen(chatId: string) {
  const s = useSeen.getState()
  const next = { ...s, at: { ...s.at, [chatId]: Date.now() } }
  useSeen.setState(next)
  save(next)
}

/** Finished (not running) and changed after the user last opened it. */
export function isUnseen(s: Seen, chat: { id: string; status: string; updatedAt: number }): boolean {
  if (chat.status === 'running') return false
  return chat.updatedAt > Math.max(s.since, s.at[chat.id] ?? 0)
}
