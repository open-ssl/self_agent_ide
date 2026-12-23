import { focusedTreeDir } from '@/explorer/FileTree'
import { useApp } from '@/store/app'
import { api, errMsg } from './utils'
import { bus } from './bus'
import { registerOpenChat } from '@/hub/selectSidebarChats'

/** Global IDE actions, invoked by hotkeys, menu and buttons. Editor-only actions are handled by Monaco. */
export async function runAction(id: string) {
  const st = useApp.getState()
  const space = st.spaces.find((s) => s.id === st.activeSpaceId)
  const sid = space?.id ?? ''
  if (id.startsWith('modelMissing:')) {
    st.toast(id.slice('modelMissing:'.length), 'error')
    return st.setOverlay({ kind: 'settings', section: 'general' })
  }
  if (id.startsWith('toast:')) return st.toast(id.slice('toast:'.length), 'error')
  try {
    switch (id) {
      case 'findInFiles':
        return st.setOverlay({ kind: 'findInFiles', dir: focusedTreeDir() ?? undefined })
      case 'searchEverywhere':
      case 'gotoFile':
      case 'recentProjects':
      case 'recentFiles':
        return st.setOverlay({ kind: id })
      case 'settings':
        return st.setOverlay({ kind: 'settings' })
      case 'openFile':
      case 'newSpace': {
        const dir = await api.app.pickFolder()
        // Esc closes the picker without a folder: nothing to open.
        if (typeof dir === 'string' && dir) await st.openProject(dir, true)
        return
      }
      case 'fullscreen:on':
      case 'fullscreen:off':
        if (id === 'fullscreen:on') document.documentElement.dataset.fullscreen = '1'
        else delete document.documentElement.dataset.fullscreen
        window.dispatchEvent(new Event('fullscreenchange-native'))
        return
      case 'agentsHub':
        return st.setView(st.view === 'agents' ? 'ide' : 'agents')
      case 'agentsDashboard':
        if (st.view === 'agents' && st.hubDashboard) return st.setView('ide')
        st.setHubDashboard(true)
        return st.setView('agents')
      case 'splitSpaces':
        return st.toggleSplit()
      case 'nextProject':
      case 'prevProject': {
        const n = st.spaces.length
        if (n < 2) return
        const i = st.spaces.findIndex((s) => s.id === st.activeSpaceId)
        return st.setActiveSpace(st.spaces[(i + (id === 'nextProject' ? 1 : -1) + n) % n].id)
      }
    }
    if (!space) return
    switch (id) {
      case 'toggleProject': {
        // the IDE: hidden → show and focus; shown but unfocused → focus; focused → hide.
        const focused = !!(document.activeElement as HTMLElement | null)?.closest('[data-project-tree]')
        if (space.leftTool === 'project' && focused) {
          st.updateSpace(sid, { leftTool: null })
          return bus.emit('focusEditor', { spaceId: sid })
        }
        st.updateSpace(sid, { leftTool: 'project' })
        return setTimeout(() => bus.emit('focusProjectTree', { spaceId: sid }), 30)
      }
      case 'selectInProject':
        st.updateSpace(sid, { leftTool: 'project' })
        return setTimeout(() => bus.emit('selectInProject', { spaceId: sid, path: space.activeFile ?? '' }), 0)
      case 'push':
        return st.setOverlay({ kind: 'push' })
      case 'commit':
        return st.setOverlay({ kind: 'commit' })
      case 'toggleGit':
        return st.updateSpace(sid, (s) => ({ leftTool: s.leftTool !== 'git' ? 'git' : null }))
      case 'toggleTerminal': {
        // the IDE: hidden → show and focus; shown but unfocused → focus; focused → hide.
        const focused = !!(document.activeElement as HTMLElement | null)?.closest('[data-focus-zone="terminal"]')
        if (space.showTerminal && focused) {
          st.updateSpace(sid, { showTerminal: false })
          return bus.emit('focusEditor', { spaceId: sid })
        }
        st.updateSpace(sid, { showTerminal: true })
        return setTimeout(() => bus.emit('focusTerminal', { spaceId: sid }), 50)
      }
      case 'vcsHistory':
        st.updateSpace(sid, { leftTool: 'git' })
        return bus.emit('vcsHistory', { spaceId: sid })
      case 'save':
        return bus.emit('save', { spaceId: sid })
      case 'closeTab':
        // The editor closes what is in front: a diff, the focused split pane, or the file (saved first).
        return bus.emit('closeActiveTab', { spaceId: sid })
      case 'nextTab':
      case 'prevTab': {
        if (!space.openFiles.length) return
        const i = space.openFiles.indexOf(space.activeFile ?? '')
        const n = space.openFiles.length
        return st.openFile(sid, space.openFiles[(i + (id === 'nextTab' ? 1 : -1) + n) % n], { noHistory: true })
      }
      case 'back':
      case 'forward': {
        const idx = space.historyIndex + (id === 'back' ? -1 : 1)
        const path = space.history[idx]
        if (!path) return
        st.updateSpace(sid, { historyIndex: idx })
        return st.openFile(sid, path, { noHistory: true })
      }
      case 'nextSplitter':
      case 'prevSplitter':
        return bus.emit('cycleFocus', { spaceId: sid, dir: id === 'nextSplitter' ? 1 : -1 })
      case 'toggleAgent': {
        const show = !space.showAgent
        st.updateSpace(sid, { showAgent: show })
        if (show) setTimeout(() => bus.emit('focusComposer', { spaceId: sid }), 30)
        return
      }
      case 'focusAgent':
        st.updateSpace(sid, { showAgent: true })
        return setTimeout(() => bus.emit('focusComposer', { spaceId: sid }), 30)
      case 'agent.newSession': {
        // Same as the panel's "New Chat" button: a fresh chat for this project, selected here.
        const c = await api.agent.newChat(space.root)
        useApp.setState((s) => ({ chats: { ...s.chats, [c.id]: c } }))
        // Visible in the Agents sidebar from the start, until the user closes it.
        registerOpenChat(space.root, c.id)
        await st.loadChats(space.root)
        st.updateSpace(sid, { activeChatId: c.id, showAgent: true })
        return setTimeout(() => bus.emit('focusComposer', { spaceId: sid }), 30)
      }
      case 'interruptAgent':
        return space.activeChatId && api.agent.interrupt(space.activeChatId)
      case 'agentFocus':
        st.updateSpace(sid, (s) => ({ agentFocus: !s.agentFocus, showAgent: true }))
        return setTimeout(() => bus.emit('focusComposer', { spaceId: sid }), 50)
      case 'dictate':
        st.updateSpace(sid, { showAgent: true })
        bus.emit('focusComposer', { spaceId: sid })
        // Own recording (no macOS dictation sounds): the composer's mic button toggles it.
        return setTimeout(() => bus.emit('dictateToggle', { spaceId: sid }), 60)
      case 'expandComposer':
        return bus.emit('expandComposer', { spaceId: sid })
      case 'newTerminal':
        st.updateSpace(sid, { showTerminal: true })
        return bus.emit('newTerminal', { spaceId: sid })
    }
  } catch (e) {
    st.toast(errMsg(e), 'error')
  }
}
