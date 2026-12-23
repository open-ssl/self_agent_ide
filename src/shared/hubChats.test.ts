import { describe, expect, it } from 'vitest'
import type { ChatSummary } from './types'
import { isAwaitingUser } from './hubChats'

function summary(patch: Partial<ChatSummary> = {}): ChatSummary {
  return {
    id: 'chat-1',
    title: 'Test chat',
    projectRoot: '/tmp/project',
    sessionId: null,
    updatedAt: 1,
    status: 'idle',
    ...patch
  }
}

describe('isAwaitingUser', () => {
  it('classifies idle chats as awaiting the user', () => {
    expect(isAwaitingUser(summary({ status: 'idle' }))).toBe(true)
  })

  it('keeps ordinary running chats active', () => {
    expect(isAwaitingUser(summary({ status: 'running' }))).toBe(false)
  })

  it('keeps checking corrections active when auto-fixes are off', () => {
    expect(isAwaitingUser(summary({ status: 'running', phase: 'checking corrections', fixAuto: false }))).toBe(false)
  })

  it('keeps checking corrections active when auto-fixes are on', () => {
    expect(isAwaitingUser(summary({ status: 'running', phase: 'checking corrections', fixAuto: true }))).toBe(false)
  })
})
