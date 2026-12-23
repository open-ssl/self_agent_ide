import { describe, expect, it } from 'vitest'
import type { ChatSummary } from '@shared/types'
import { loadReviewFilter, registerOpenChat, saveReviewFilter, selectSidebarChats, withOpenChat, OPEN_KEY } from './selectSidebarChats'

const chat = (id: string, p: Partial<ChatSummary> = {}): ChatSummary => ({ id, title: id, status: 'idle', updatedAt: 1, ...p }) as ChatSummary
const none = () => false
const ids = (l: ChatSummary[]) => l.map((c) => c.id)

function mem() {
  const m = new Map<string, string>()
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) }
}

describe('selectSidebarChats', () => {
  it('shows a new empty chat that is in the open list', () => {
    const all = [chat('old'), chat('new')]
    expect(ids(selectSidebarChats({ all, entries: [{ id: 'old', pinned: true }, { id: 'new', pinned: true }], isUnseen: none }))).toEqual(['old', 'new'])
  })
  it('hides a chat closed by hand', () => {
    const all = [chat('a'), chat('b')]
    expect(ids(selectSidebarChats({ all, entries: [{ id: 'a', pinned: true }], isUnseen: none }))).toEqual(['a'])
  })
  it('hides archived chats even if open, unseen or running', () => {
    const all = [chat('a', { archived: true, status: 'running' })]
    expect(selectSidebarChats({ all, entries: [{ id: 'a', pinned: true }], isUnseen: () => true })).toEqual([])
  })
  it('shows running and unviewed chats that are not in the open list', () => {
    const all = [chat('run', { status: 'running' }), chat('done'), chat('quiet')]
    const out = selectSidebarChats({ all, entries: [], isUnseen: (c) => c.id === 'done' })
    expect(ids(out)).toEqual(['run', 'done'])
  })
  it('falls back to the last used chat when nothing is stored', () => {
    const all = [chat('a'), chat('b')]
    expect(ids(selectSidebarChats({ all, entries: undefined, lastUsedId: 'b', isUnseen: none }))).toEqual(['b'])
  })
})

describe('open list helpers', () => {
  it('withOpenChat appends a pinned entry once', () => {
    const a = withOpenChat([], 'x')
    expect(a).toEqual([{ id: 'x', pinned: true }])
    expect(withOpenChat(a, 'x')).toBe(a)
    expect(withOpenChat([{ id: 'x', pinned: false }], 'x')).toEqual([{ id: 'x', pinned: true }])
  })
  it('registerOpenChat stores the id for the project', () => {
    const s = mem()
    registerOpenChat('/p', 'c1', s)
    registerOpenChat('/p', 'c2', s)
    expect(JSON.parse(s.getItem(OPEN_KEY)!)).toEqual({ '/p': [{ id: 'c1', pinned: true }, { id: 'c2', pinned: true }] })
  })
  it('review filter persists', () => {
    const s = mem()
    expect(loadReviewFilter(s)).toBe(false)
    saveReviewFilter(true, s)
    expect(loadReviewFilter(s)).toBe(true)
  })
})
