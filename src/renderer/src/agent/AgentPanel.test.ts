// @vitest-environment jsdom
import * as React from 'react'
import { createRoot } from 'react-dom/client'
import { act } from 'react-dom/test-utils'
import { afterAll, beforeAll, expect, it, vi } from 'vitest'
import type { Chat, ChatSummary } from '@shared/types'
import type { Space } from '@/store/app'

vi.mock('./ContextInspector', () => ({ ContextInspector: () => null, categoryLabel: (k: string) => k }))
vi.mock('./PlanPanel', () => ({
  PlanPanel: () => null,
  PlanProposal: () => null,
  planProgress: () => ({ done: 0, total: 0 })
}))
vi.mock('./FixesPanel', () => ({ FixesPanel: () => null }))
vi.mock('./PlansWindow', () => ({ PlansWindow: () => null }))
vi.mock('./QuestionsCard', () => ({ PlanCard: () => null }))
vi.mock('@/store/plans', () => ({ planVersions: () => [] }))
vi.mock('@/components/PromptHost', () => ({
  askConfirm: async () => true,
  askText: async () => null,
  chooseOne: async () => null
}))
vi.mock('@/lib/models', () => ({ modelList: () => [] }))
vi.mock('@/lib/seen', () => ({ markSeen: () => {} }))
vi.mock('@/lib/bus', () => ({ bus: { on: () => () => {}, emit: () => {} } }))
vi.mock('@/editor/EditorArea', () => ({ editorContext: {} }))
vi.mock('@/components/ui/select', () => ({ Select: () => null }))
vi.mock('@/components/ui/tooltip', () => ({ Tip: ({ children }: { children?: React.ReactNode }) => children ?? null }))
vi.mock('./ChatHistory', () => ({ ChatHistory: () => null }))
vi.mock('./ComposerToolbar', () => ({ modeIcon: () => () => null }))
vi.mock('./Composer', () => ({ Composer: () => null }))
vi.mock('./AgentMap', () => ({
  AgentMap: () => null,
  anyRunning: () => false,
  buildAgentTree: () => [],
  countAgents: () => 0
}))
vi.mock('./ChatView', async () => {
  const react = await import('react')
  return {
    ChatView: ({ chat }: { chat: Chat }) =>
      react.createElement('div', { 'data-testid': 'chat-view', 'data-chat-id': chat.id }, `${chat.id}:${chat.title}`)
  }
})

const ROOT = '/tmp/self-ide-new-chat-test'
const SPACE_ID = 'space-1'

interface AgentStub {
  newChat: (root: string) => Promise<Chat>
  listChats: (root: string) => Promise<ChatSummary[]>
  getChat: (id: string) => Promise<Chat | null>
}

const agentStub: AgentStub = {
  newChat: async () => {
    throw new Error('newChat mock not configured')
  },
  listChats: async () => [],
  getChat: async () => null
}

let AgentPanel: typeof import('./AgentPanel').AgentPanel
let useApp: typeof import('@/store/app').useApp

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

beforeAll(async () => {
  ;(window as unknown as { api: { agent: AgentStub } }).api = { agent: agentStub }
  ;(globalThis as unknown as { ResizeObserver: typeof ResizeObserverStub }).ResizeObserver = ResizeObserverStub
  ;(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true
  ;({ AgentPanel } = await import('./AgentPanel'))
  ;({ useApp } = await import('@/store/app'))
})

afterAll(() => {
  delete (window as unknown as { api?: { agent: AgentStub } }).api
})

it('selects and shows a newly created chat after clicking New Chat while history is still loading', async () => {
  const oldChat: Chat = {
    id: 'old-chat',
    title: 'Old Chat',
    projectRoot: ROOT,
    sessionId: null,
    updatedAt: Date.now() - 1000,
    status: 'idle',
    items: [],
    context: null
  }
  const newChat: Chat = {
    id: 'new-chat',
    title: 'Fresh Chat',
    projectRoot: ROOT,
    sessionId: null,
    updatedAt: Date.now(),
    status: 'idle',
    items: [],
    context: null
  }
  const space: Space = {
    id: SPACE_ID,
    root: ROOT,
    name: 'test-project',
    openFiles: [],
    activeFile: null,
    history: [],
    historyIndex: -1,
    leftTool: 'project',
    showTerminal: false,
    showAgent: true,
    terminals: [],
    activeTerminal: null,
    activeChatId: oldChat.id,
    draftChat: false,
    modeId: 'code'
  }

  useApp.setState({
    spaces: [space],
    activeSpaceId: space.id,
    modes: [],
    commands: [],
    chats: { [oldChat.id]: oldChat },
    chatLists: { [ROOT]: [oldChat] as ChatSummary[] }
  })

  let resolveChats!: (list: ChatSummary[]) => void
  const pendingChats = new Promise<ChatSummary[]>((resolve) => {
    resolveChats = resolve
  })
  const listChatsMock = vi.fn((_root: string) => pendingChats)
  const newChatMock = vi.fn(async (_root: string) => newChat)
  agentStub.newChat = newChatMock
  agentStub.listChats = listChatsMock

  function Wrapper() {
    const current = useApp((s) => s.spaces[0])
    return current ? React.createElement(AgentPanel, { space: current }) : null
  }

  const container = document.createElement('div')
  document.body.appendChild(container)
  let root: ReturnType<typeof createRoot> | undefined
  try {
    await act(async () => {
      root = createRoot(container)
      root.render(React.createElement(Wrapper))
    })

    const button = container.querySelector<HTMLButtonElement>('button[title="New chat"]')
    expect(button).not.toBeNull()

    await act(async () => {
      button!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
      for (let i = 0; i < 10 && listChatsMock.mock.calls.length === 0; i++) await Promise.resolve()
    })

    expect(newChatMock).toHaveBeenCalledWith(ROOT)
    expect(listChatsMock).toHaveBeenCalledWith(ROOT)
    // The history refresh stays pending: the selection must already point at the new chat.
    expect(useApp.getState().spaces.find((s) => s.id === SPACE_ID)?.activeChatId).toBe(newChat.id)
    expect(useApp.getState().chatLists[ROOT]?.map((c) => c.id)).toContain(newChat.id)

    const title = container.querySelector<HTMLElement>('[title="Fresh Chat"]')
    expect(title).not.toBeNull()
    expect(title?.textContent).toContain('Fresh Chat')
    expect(container.querySelector('[data-testid="chat-view"]')?.getAttribute('data-chat-id')).toBe(newChat.id)
    expect(container.textContent).not.toContain('Old Chat')

    // A stale history refresh that only lists the old chat must not roll the selection back.
    await act(async () => {
      resolveChats([oldChat] as ChatSummary[])
      for (let i = 0; i < 10; i++) await Promise.resolve()
    })

    expect(useApp.getState().spaces.find((s) => s.id === SPACE_ID)?.activeChatId).toBe(newChat.id)
    const staleTitle = container.querySelector<HTMLElement>('[title="Fresh Chat"]')
    expect(staleTitle).not.toBeNull()
    expect(staleTitle?.textContent).toContain('Fresh Chat')
    expect(container.querySelector('[data-testid="chat-view"]')?.getAttribute('data-chat-id')).toBe(newChat.id)
    expect(container.textContent).not.toContain('Old Chat')
  } finally {
    resolveChats([])
    await act(async () => {
      await Promise.resolve()
      root?.unmount()
    })
    container.remove()
  }
})
