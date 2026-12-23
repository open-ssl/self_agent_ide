import { useEffect } from 'react'
import { ACTIONS, eventToKey } from '@shared/keymap'
import { useApp } from '@/store/app'
import { runAction } from './actions'
import { bus } from './bus'

/** Keymap ids of editor actions implemented by the IDE → Monaco action ids (EditorArea). */
const OWN_EDITOR_ACTIONS: Record<string, string> = {
  'editor.rollbackLines': 'selfide.rollbackLines',
  'editor.caretsAtLineStarts': 'selfide.caretsAtLineStarts',
  'editor.copyPath': 'selfide.copyPath',
  'editor.splitRight': 'selfide.splitRight',
  'editor.splitDown': 'selfide.splitDown'
}

const EDITOR_ONLY = new Set(ACTIONS.filter((a) => a.editor).map((a) => a.id))

/**
 * Global keymap. Runs in the capture phase so IDE shortcuts work everywhere, including inside
 * Monaco and xterm. Editor-only actions are left to Monaco. Double-Shift opens Search Everywhere.
 */
export function useGlobalHotkeys() {
  useEffect(() => {
    let lastShift = 0
    let shiftClean = true
    const onDown = (e: KeyboardEvent) => {
      if (e.key === 'Shift') {
        shiftClean = !e.repeat
        return
      }
      shiftClean = false
      const key = eventToKey(e)
      const { keymap, modes, activeSpaceId, updateSpace, overlay } = useApp.getState()
      // Mode hotkeys (⌃1…⌃9 by default) switch the agent mode of the active space.
      const mode = modes.find((m) => m.hotkey === key)
      if (mode && activeSpaceId && !overlay) {
        e.preventDefault()
        e.stopPropagation()
        updateSpace(activeSpaceId, { modeId: mode.id })
        return
      }
      // Rollback Lines must win over any native ⇧⌘Z (redo) handling in the WebView.
      // The IDE's own editor actions run from here: Monaco keybinding rules do not reliably reach
      // actions added with addAction, and native menus may swallow keys like ⇧⌘Z.
      if ((document.activeElement as HTMLElement | null)?.closest('.monaco-editor')) {
        for (const [action, monacoId] of Object.entries(OWN_EDITOR_ACTIONS)) {
          if (!keymap[action]?.includes(key)) continue
          e.preventDefault()
          e.stopPropagation()
          bus.emit('editorAction', { spaceId: activeSpaceId ?? '', id: monacoId })
          return
        }
        // Monaco's own bindings win over IDE-wide ones inside the editor: ⌘. folds a block
        // instead of interrupting the agent, ⌘F finds in the file, etc.
        if (ACTIONS.some((a) => a.editor && keymap[a.id]?.includes(key))) return
      }
      for (const [action, keys] of Object.entries(keymap)) {
        if (EDITOR_ONLY.has(action) || !keys.includes(key)) continue
        if (overlay && action !== 'settings') return // dialogs own the keyboard
        e.preventDefault()
        e.stopPropagation()
        void runAction(action)
        return
      }
    }
    const onUp = (e: KeyboardEvent) => {
      if (e.key !== 'Shift' || !shiftClean) return
      const now = Date.now()
      const { keymap, overlay } = useApp.getState()
      if (now - lastShift < 350 && !overlay && keymap.searchEverywhere?.includes('shift shift')) {
        lastShift = 0
        void runAction('searchEverywhere')
      } else lastShift = now
    }
    window.addEventListener('keydown', onDown, true)
    window.addEventListener('keyup', onUp, true)
    return () => {
      window.removeEventListener('keydown', onDown, true)
      window.removeEventListener('keyup', onUp, true)
    }
  }, [])
}
