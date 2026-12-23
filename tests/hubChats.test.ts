import { describe, expect, it } from 'vitest'
import { projectChatsInSidebar, runningThenOpen, withoutIds } from '../src/shared/hubChats'
import type { ChatSummary } from '../src/shared/types'

const chat = (id: string, status: string, extra: Partial<ChatSummary> = {}) => ({ id, status, archived: false, updatedAt: 1, ...extra }) as ChatSummary

describe('sidebar "By workspace"', () => {
  it('keeps a running chat under its project (no Active section in this grouping)', () => {
    const run = chat('r', 'running')
    const idle = chat('i', 'idle')
    const activeIds = new Set(['r'])
    expect(projectChatsInSidebar([run, idle], activeIds, 'workspaces').map((c) => c.id)).toEqual(['r', 'i'])
    // "Chats only" shows running chats in the Active section instead, not twice.
    expect(projectChatsInSidebar([run, idle], activeIds, 'chats').map((c) => c.id)).toEqual(['i'])
  })
})

describe('dashboard', () => {
  it('shows a chat once: the not-viewed section takes it out of the project cards', () => {
    const a = chat('a', 'idle')
    const b = chat('b', 'running')
    const cards = withoutIds(runningThenOpen([a, b], [a]), new Set(['a']))
    expect(cards.map((c) => c.id)).toEqual(['b'])
  })
  it('lists a running chat once even when it is also among the open ones', () => {
    const r = chat('r', 'running')
    expect(runningThenOpen([r], [r]).map((c) => c.id)).toEqual(['r'])
  })
})
