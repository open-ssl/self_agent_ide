import type { ChatSummary } from './types'

/** A chat waiting on the user: any chat that is not running. Every running chat stays active. */
export function isAwaitingUser(c: Pick<ChatSummary, 'status'>): boolean {
  return c.status !== 'running'
}

/**
 * Chats listed under a project in the sidebar. In the "chats" grouping running chats live in the
 * separate Active section, so they are left out here; in the "workspaces" grouping there is no
 * such section and a running chat must stay under its project.
 */
export function projectChatsInSidebar(chats: ChatSummary[], activeIds: Set<string>, grouping: 'workspaces' | 'chats'): ChatSummary[] {
  return grouping === 'chats' ? chats.filter((c) => !activeIds.has(c.id)) : chats
}

/** A chat is shown once on the dashboard: those in "Finished — not viewed" are not repeated below. */
export function withoutIds<T extends { id: string }>(list: T[], hidden: Set<string>): T[] {
  return list.filter((c) => !hidden.has(c.id))
}

/** Running chats first, then the open ones that are not running (no repeats). */
export function runningThenOpen(all: ChatSummary[], open: ChatSummary[]): ChatSummary[] {
  const running = all.filter((c) => c.status === 'running' && !c.archived)
  return [...running, ...open.filter((c) => !running.some((r) => r.id === c.id))]
}
