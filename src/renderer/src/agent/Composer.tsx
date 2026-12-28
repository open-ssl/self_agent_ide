import { restoreList, restoreText } from './restoreInput'
import { AttachmentChips, toPendingAttachments, type PendingAttachment } from './attachments'
import { IntegrationChips, useTurnIntegrations } from './IntegrationChips'
import { RocketButton } from './PlanPanel'
import { DictationButton } from './DictationButton'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import Editor from '@monaco-editor/react'
import { ArrowUp, Eye, EyeOff, FileText, Maximize2, Minimize2, MoreHorizontal, Network, Square, X, ListPlus } from 'lucide-react'
import { buildPrompt, parseSlash } from '@shared/prompt'
import type { AgentMode, Chat, ChatOverrides, CustomCommand, PromptVars } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { GuiViewSwitch } from './GuiViewSwitch'
import { useApp } from '@/store/app'
import { SlashMenu, prefetchCaps, type SlashMenuHandle } from './SlashMenu'
import { bus } from '@/lib/bus'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { editorContext } from '@/editor/EditorArea'
import { GhostTextarea } from '@/components/GhostTextarea'
import { AgentsChip, CacheChip, CompactChip, ModeChip, ModelChip, ModeModelsChip, PlusMenu, SlashButton, loadOverrides, modeIcon, saveOverrides } from './ComposerToolbar'
import { prettyKey } from '@shared/keymap'
import { CONFIG_COMMANDS } from './SlashMenu'
import { MemoryButton } from './MemoryButton'
import { BriefBanner } from './BriefBanner'
import { useDictationAvailable } from './dictationGate'
import { basename } from '@/lib/paths'

const MAX_INLINE_BYTES = 256 * 1024
const extLang = (name: string) => name.split('.').pop()?.toLowerCase() ?? ''

const HISTORY_KEY = 'self_ide.inputHistory'

function loadHistory(): string[] {
  try {
    return JSON.parse(localStorage.getItem(HISTORY_KEY) || '[]')
  } catch {
    return []
  }
}

interface Props {
  spaceId: string
  chatId: string | null
  running: boolean
  mode: AgentMode | undefined
  commands: CustomCommand[]
  getVars: () => PromptVars
  onSend: (text: string, commandId?: string, overrides?: ChatOverrides, files?: PendingAttachment[], integrations?: string[]) => Promise<boolean>
  onStop: () => void
  /** Project root for capabilities/file mentions; derived from the space when omitted. */
  projectRoot?: string
  /** Modes listed in the "/" menu; defaults to the app's modes. */
  modes?: AgentMode[]
  /** Called when a mode is picked in the "/" menu; defaults to updating the space's modeId. */
  onSelectMode?: (id: string) => void
  /** Current chat (for cache/compaction chips). */
  chat?: Chat
  /** Running sub-agents in the chat. */
  runningAgents?: number
  onOpenAgentMap?: () => void
}

/**
 * Agent input. Enter sends, Shift+Enter is a newline, ↑ in an empty box recalls history,
 * "/" opens commands, ⌘⇧E (default) expands into a full Monaco editor. The draft is kept per chat.
 * The eye toggle shows the exact prompt that will be sent after mode/command wrapping.
 */
export type { PendingAttachment } from './attachments'

export function Composer({ spaceId, chatId, running, mode, commands, getVars, onSend, onStop, ...rest }: Props) {
  // The draft lives in the store, so every view of this chat (IDE panel, Agents view) shows and
  // keeps the same unsent text; without a chat it is local.
  const [localText, setLocalText] = useState('')
  const draft = useApp((s) => (chatId ? s.drafts[chatId] : undefined))
  const text = chatId ? draft ?? '' : localText
  const chatIdRef = useRef(chatId)
  chatIdRef.current = chatId
  const setText = useCallback((v: string | ((cur: string) => string)) => {
    const id = chatIdRef.current
    if (id) useApp.getState().setDraft(id, v)
    else setLocalText(v)
  }, [])
  const [height, setHeight] = useState<number | null>(null)
  const [expanded, setExpanded] = useState(false)
  const [preview, setPreview] = useState(false)
  const [closedFor, setClosedFor] = useState<string | null>(null)
  /** Menu opened from a toolbar button (not by typing "/"): 'slash' or 'files'. */
  const [forced, setForced] = useState<null | 'slash' | 'files'>(null)
  const [overrides, setOverrides] = useState<ChatOverrides>(() => loadOverrides(chatId))
  const fileInput = useRef<HTMLInputElement>(null)
  const [atts, setAtts] = useState<PendingAttachment[]>([])
  // Toolbar width drives a compact layout so it never wraps (large UI size / narrow panel).
  const barRef = useRef<HTMLDivElement>(null)
  const [barW, setBarW] = useState(1000)
  useEffect(() => {
    const el = barRef.current
    if (!el) return
    const ro = new ResizeObserver(() => setBarW(el.clientWidth))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const [dragOver, setDragOver] = useState(false)
  const menuRef = useRef<SlashMenuHandle>(null)
  const appModes = useApp((s) => s.modes)
  const spaceRoot = useApp((s) => s.spaces.find((x) => x.id === spaceId)?.root)
  const projectRoot = rest.projectRoot ?? spaceRoot
  useEffect(() => prefetchCaps(projectRoot), [projectRoot])
  // Workspace integrations for the next turn (routed locally from the text and attachment names).
  const attNames = useMemo(() => atts.map((a) => a.name), [atts])
  const turnInts = useTurnIntegrations(projectRoot, text, attNames)
  const modes = rest.modes ?? appModes
  // Only the Auto mode takes a model/effort picked here; other modes run their own orchestration.
  const isAuto = mode?.id === 'fast' // the one mode whose model can be picked here
  const histPos = useRef(-1)
  const ta = useRef<HTMLTextAreaElement>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const sendRef = useRef<(commandId?: string) => Promise<void>>(async () => {})
  // True while a queued message is open in edit mode in this chat's queue: Enter / ⌘⏎ must not
  // send the composer text (nor interrupt the agent) while the user is still editing it.
  const editingQueued = useApp((s) => (chatId ? s.queueEditing[chatId] : undefined))

  // Draft per chat.
  useEffect(() => {
    if (!chatId) return
    histPos.current = -1
    setOverrides(loadOverrides(chatId))
    setForced(null)
  }, [chatId])

  // Auto-grow unless the user dragged a manual height.
  useEffect(() => {
    const el = ta.current
    if (!el || height !== null) return
    // Measuring with height:auto momentarily shrinks the composer, which would enlarge the chat
    // scroll container and clamp its scrollTop (the view jumps). Hold the root's height meanwhile.
    const root = rootRef.current
    if (root) root.style.minHeight = `${root.offsetHeight}px`
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 320, Math.round(window.innerHeight * 0.36))}px`
    if (root) root.style.minHeight = ''
  }, [text, height])

  useEffect(() => {
    const offs = [
      bus.on('focusComposer', (p) => p.spaceId === spaceId && ta.current?.focus()),
      bus.on('expandComposer', (p) => p.spaceId === spaceId && setExpanded(true)),
      bus.on('runCommand', (p) => p.spaceId === spaceId && void sendRef.current(p.commandId as string)),
      // "Add to context" from plans: files become attachment chips.
      bus.on('attachFiles', (p) => {
        if (p.spaceId !== spaceId) return
        void onFilesRef.current(p.files as File[])
      }),
      bus.on('insertComposer', (p) => {
        if (p.spaceId !== spaceId) return
        setText((t) => (t ? t + '\n' : '') + String(p.text))
        ta.current?.focus()
      })
    ]
    return () => offs.forEach((o) => o())
  }, [spaceId])

  // "/" opens the menu anywhere: at the start or after a space/newline, for the word at the caret.
  const [caret, setCaret] = useState(0)
  const slashTok = useMemo(() => {
    const before = text.slice(0, Math.min(caret, text.length))
    const m = /(^|\s)\/([^\s/]*)$/.exec(before)
    return m ? { start: before.length - m[2].length - 1, end: before.length, q: m[2].toLowerCase() } : null
  }, [text, caret])
  const slash = slashTok ? slashTok.q : null
  const menuOpen = forced !== null || (slash !== null && closedFor !== text)

  // Close the slash menu: a lone "/" typed by the button is removed as well.
  const closeMenu = () => {
    if (forced) setForced(null)
    else if (text === '/') setText('')
    else setClosedFor(text)
  }
  useEffect(() => {
    if (!menuOpen) return
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) closeMenu()
    }
    document.addEventListener('mousedown', onDown, true)
    return () => document.removeEventListener('mousedown', onDown, true)
  }) // eslint-disable-line react-hooks/exhaustive-deps

  /** Dictated text goes where the caret is (with a space on either side when needed). */
  const dictOk = useDictationAvailable()
  const dictCancel = useRef<(() => void) | null>(null)
  // Send during dictation: the send waits for the final transcript (dictIdle), then goes out with the full text.
  const dictFlush = useRef<(() => boolean) | null>(null)
  const dictPending = useRef<string | null>(null)
  const [dictTick, setDictTick] = useState(0)
  useEffect(() => {
    const p = dictPending.current
    if (p === null) return
    dictPending.current = null
    void sendRef.current(p || undefined)
  }, [dictTick])
  const insertAtCaret = (t: string, prev = '') => {
    const el = ta.current
    setText((cur) => {
      // Replace the previously dictated (interim) text if it is still in the input.
      const i = prev ? cur.lastIndexOf(prev) : -1
      if (i >= 0) {
        const next = cur.slice(0, i) + t + cur.slice(i + prev.length)
        const pos = i + t.length
        requestAnimationFrame(() => el?.setSelectionRange(pos, pos))
        return next
      }
      const at = el && document.activeElement === el ? el.selectionStart ?? cur.length : cur.length
      const before = cur.slice(0, at)
      const after = cur.slice(at)
      const joined = (before && !/\s$/.test(before) ? before + ' ' : before) + t + (after && !/^\s/.test(after) ? ' ' : '') + after
      const pos = joined.length - after.length
      requestAnimationFrame(() => {
        el?.focus()
        el?.setSelectionRange(pos, pos)
      })
      return joined
    })
  }
  const insertText = (t: string) => {
    setText((cur) => (cur && !cur.endsWith('\n') && !cur.endsWith(' ') ? cur + ' ' : cur) + t)
    ta.current?.focus()
  }

  const changeOverrides = (o: ChatOverrides) => {
    setOverrides(o)
    saveOverrides(chatId, o)
  }

  const ctx = () => editorContext[spaceId]?.() ?? {}
  const addFileContext = () => {
    const f = ctx().file
    if (!f) return
    const rel = projectRoot && f.startsWith(projectRoot + '/') ? f.slice(projectRoot.length + 1) : f
    insertText(`@${rel} `)
  }
  const addSelectionContext = () => {
    const c = ctx()
    if (!c.selection) return
    const name = c.file ? basename(c.file) : ''
    insertText(`\n\`\`\`${extLang(name)}${name ? ` title=${name}` : ''}\n${c.selection}\n\`\`\`\n`)
  }

  /** Add pasted / dropped / uploaded files as attachment chips (sent with the next message). */
  const onFiles = async (files: FileList | File[] | null) => {
    const added = await toPendingAttachments(files)
    if (added.length) setAtts((cur) => [...cur, ...added])
    ta.current?.focus()
  }
  const onFilesRef = useRef(onFiles)
  onFilesRef.current = onFiles
  const removeAtt = (id: string) =>
    setAtts((cur) => {
      cur.find((x) => x.id === id)?.url && URL.revokeObjectURL(cur.find((x) => x.id === id)!.url!)
      return cur.filter((x) => x.id !== id)
    })

  const selectMode = (id: string) => {
    if (rest.onSelectMode) rest.onSelectMode(id)
    else useApp.getState().updateSpace(spaceId, { modeId: id })
    setText('')
    setForced(null)
  }

  const clearConversation = async () => {
    setText('')
    if (!projectRoot) return
    try {
      const chat = await api.agent.newChat(projectRoot)
      const app = useApp.getState()
      useApp.setState({ chats: { ...app.chats, [chat.id]: chat } })
      await app.loadChats(projectRoot)
      useApp.getState().updateSpace(spaceId, { activeChatId: chat.id })
    } catch (e) {
      useApp.getState().toast(errMsg(e), 'error')
    }
  }

  const finalPrompt = useMemo(() => {
    if (!mode) return ''
    const s = parseSlash(text)
    const cmd = s ? commands.find((c) => c.name === s.name) : undefined
    return buildPrompt(cmd ? s!.rest : text, mode, cmd, getVars())
  }, [text, mode, commands, getVars, preview]) // eslint-disable-line react-hooks/exhaustive-deps

  const send = async (commandId?: string) => {
    // Nothing is sent while a queued message is still being edited.
    if (editingQueued) return
    if (dictFlush.current?.()) {
      dictPending.current = commandId ?? ''
      return
    }
    // While the agent works, Enter queues the message (Settings → General), otherwise it waits.
    const cfg = /^\/([\w-]+)$/.exec(text.trim())?.[1]
    if (cfg && CONFIG_COMMANDS[cfg] && !commandId) {
      bus.emit(CONFIG_COMMANDS[cfg], { spaceId, root: projectRoot ?? '' })
      setText('')
      return
    }
    const canQueue = useApp.getState().settings?.queuePrompts !== false
    if ((!text.trim() && !commandId && !atts.length) || (running && !canQueue)) return
    const sent = text
    const sentAtts = atts
    // The input is independent of the agent: clear it right away and keep whatever is typed
    // while the send is in flight. On failure the text and files come back (unless retyped).
    if (sent.trim()) {
      const hist = [sent, ...loadHistory().filter((h) => h !== sent)].slice(0, 100)
      try {
        localStorage.setItem(HISTORY_KEY, JSON.stringify(hist))
      } catch {
        /* ignore */
      }
      histPos.current = -1
      setText('')
    }
    if (sentAtts.length) setAtts([])
    setExpanded(false)
    const ok = await onSend(sent, commandId, isAuto && (overrides.model || overrides.effort || overrides.thinking !== undefined) ? overrides : undefined, sentAtts, turnInts.forSend())
    if (ok) {
      turnInts.reset()
      sentAtts.forEach((a) => a.url && URL.revokeObjectURL(a.url))
      return
    }
    if (sent.trim()) setText((cur) => restoreText(cur, sent))
    if (sentAtts.length) setAtts((cur) => restoreList(cur, sentAtts))
  }

  sendRef.current = send

  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (menuOpen && menuRef.current?.handleKey(e)) return
    // ⇧⇥ cycles through modes, like the Claude app.
    if (e.key === 'Tab' && e.shiftKey && !e.metaKey && !e.altKey && modes.length) {
      e.preventDefault()
      const i = modes.findIndex((m) => m.id === mode?.id)
      const next = modes[(i + 1) % modes.length]
      if (rest.onSelectMode) rest.onSelectMode(next.id)
      else useApp.getState().updateSpace(spaceId, { modeId: next.id })
      return
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      // A queued message is being edited in its own textarea: this Enter belongs to that edit.
      if (editingQueued) return
      void send()
      return
    }
    if (e.key === 'Escape' && running) {
      onStop()
      return
    }
    const hist = loadHistory()
    if (e.key === 'ArrowUp' && (!text || histPos.current >= 0) && ta.current?.selectionStart === 0 && hist.length) {
      e.preventDefault()
      histPos.current = Math.min(histPos.current + 1, hist.length - 1)
      setText(hist[histPos.current])
    } else if (e.key === 'ArrowDown' && histPos.current >= 0) {
      e.preventDefault()
      histPos.current -= 1
      setText(histPos.current >= 0 ? hist[histPos.current] : '')
    }
  }

  const startResize = (e: React.MouseEvent) => {
    e.preventDefault()
    const startY = e.clientY
    const startH = ta.current?.offsetHeight ?? 80
    const move = (ev: MouseEvent) => setHeight(Math.max(48, Math.min(window.innerHeight * 0.36, startH + (startY - ev.clientY))))
    const up = () => {
      window.removeEventListener('mousemove', move)
      window.removeEventListener('mouseup', up)
    }
    window.addEventListener('mousemove', move)
    window.addEventListener('mouseup', up)
  }

  /** Bottom toolbar; the expanded editor shows the same one. */
  // The widest toolbar at which its buttons did not fit (they then move into "⋯").
  const leftRef = useRef<HTMLDivElement>(null)
  const [overflowAt, setOverflowAt] = useState(0)
  useEffect(() => {
    const el = leftRef.current
    if (el && el.scrollWidth > el.clientWidth + 1 && barW > overflowAt) setOverflowAt(barW)
  })
  const renderBar = (inModal: boolean) => {
    // Narrow panel or buttons that did not fit: secondary buttons move into "⋯"; the send/stop
    // button is never hidden.
    const narrow = !inModal
    const tight = !inModal && barW < 420
    return (
      <>
        <div ref={inModal ? undefined : leftRef} className="flex min-w-0 flex-1 items-center gap-0.5 overflow-hidden">
          <PlusMenu
            onUpload={() => setTimeout(() => fileInput.current?.click(), 0)}
            onMention={() => setForced('files')}
            onAddFile={addFileContext}
            onAddSelection={addSelectionContext}
            hasFile={!!editorContext[spaceId]}
            hasSelection={!!editorContext[spaceId]}
          />
          <SlashButton
            onClick={() => {
              if (menuOpen) closeMenu()
              else if (!text) {
                setText('/')
                setClosedFor(null)
                ta.current?.focus()
              } else setForced(forced === 'slash' ? null : 'slash')
            }}
          />
          <ModeChip
            modes={modes}
            current={mode}
            onSelect={(id) => (rest.onSelectMode ? rest.onSelectMode(id) : useApp.getState().updateSpace(spaceId, { modeId: id }))}
            effort={overrides.effort}
            modeEffort={mode?.effort}
            onEffort={isAuto ? (effort) => changeOverrides({ ...overrides, effort }) : undefined}
          />
          {mode?.gui && <GuiViewSwitch spaceId={spaceId} fallback={mode.guiView} />}
          {(inModal || barW >= 700) && <CacheChip chat={rest.chat} />}
          {(inModal || barW >= 380) && <CompactChip chat={rest.chat} compact={!inModal && barW < 620} />}
          <div className="flex-1" />
          {!tight && (rest.runningAgents ?? 0) > 0 && <AgentsChip count={rest.runningAgents ?? 0} onClick={() => rest.onOpenAgentMap?.()} compact={!inModal && barW < 560} />}
          <MemoryButton spaceId={spaceId} />
          <RocketButton chat={rest.chat} />
          {isAuto ? <ModelChip mode={mode} overrides={overrides} onChange={changeOverrides} route={rest.chat?.route} /> : <ModeModelsChip mode={mode} />}
          {!narrow && (
            <>
          {inModal ? (
            <Button variant="ghost" size="icon" title="Collapse editor (Esc)" onClick={() => setExpanded(false)}>
              <Minimize2 />
            </Button>
          ) : (
            <Button variant="ghost" size="icon" title="Expand Editor (⌘⇧E)" onClick={() => setExpanded(true)}>
              <Maximize2 />
            </Button>
          )}
            </>
          )}
        </div>
        {narrow && (
          <MoreMenu
            items={[
              { label: preview ? 'Hide sent request' : 'Show sent request', icon: preview ? <EyeOff /> : <Eye />, run: () => setPreview(!preview) },
              { label: 'Expand editor (⌘⇧E)', icon: <Maximize2 />, run: () => setExpanded(true) },
              ...(tight ? [{ label: `Agent map · ${rest.runningAgents ?? 0} running`, icon: <Network />, run: () => rest.onOpenAgentMap?.() }] : [])
            ]}
          />
        )}
        <div className="shrink-0">
          {running && (!text.trim() || useApp.getState().settings?.queuePrompts === false) ? (
            <Button size="icon" variant="destructive" title="Stop (⌘.)" onClick={onStop}>
              <Square className="!h-3 !w-3" />
            </Button>
          ) : running ? (
            <Button size="icon" title="Queue: sent when the agent is free (⏎)" onClick={() => void send()}>
              <ListPlus />
            </Button>
          ) : (
            <Button size="icon" title="Send (⏎)" disabled={!text.trim()} onClick={() => void send()}>
              <ArrowUp />
            </Button>
          )}
        </div>
      </>
    )
  }


  return (
    <div ref={rootRef} className="relative">
      <BriefBanner chat={rest.chat} mode={mode} projectRoot={projectRoot} running={running} />
      {menuOpen && (
        <SlashMenu
          ref={menuRef}
          key={forced ?? 'typed'}
          query={forced ? '' : slash ?? ''}
          startInFilePicker={forced === 'files'}
          projectRoot={projectRoot}
          commands={commands}
          modes={modes}
          currentModeId={mode?.id}
          chatId={chatId}
          onInsert={(t) => {
            if (forced) {
              setForced(null)
              insertText(t)
            } else if (slashTok) {
              // Replace only the "/word" being typed; the rest of the message stays.
              const next = text.slice(0, slashTok.start) + t + text.slice(slashTok.end)
              const pos = slashTok.start + t.length
              setText(next)
              setCaret(pos)
              requestAnimationFrame(() => {
                ta.current?.focus()
                ta.current?.setSelectionRange(pos, pos)
              })
            } else {
              setText(t)
              ta.current?.focus()
            }
          }}
          integrations={turnInts.onDemand.filter((i) => !turnInts.chosen.includes(i.id) && !(rest.chat?.pinnedIntegrations ?? []).includes(i.id))}
          onAddIntegration={(id) => {
            turnInts.add(id)
            if (forced) {
              setForced(null)
              ta.current?.focus()
            } else if (slashTok) {
              const next = text.slice(0, slashTok.start) + text.slice(slashTok.end)
              setText(next)
              setCaret(slashTok.start)
              ta.current?.focus()
            }
          }}
          onSelectMode={selectMode}
          onClearConversation={() => void clearConversation()}
          onClose={closeMenu}
        />
      )}
      {preview && finalPrompt && (
        <div className="mb-1.5 max-h-48 overflow-auto rounded-md border border-dashed border-border bg-background/60 p-2 text-[12px]">
          <div className="mb-1 text-[11px] font-medium text-muted-foreground">Will be sent to the agent:</div>
          <pre className="selectable whitespace-pre-wrap font-sans">{finalPrompt}</pre>
        </div>
      )}
      <div
        className={cn('relative rounded-lg border border-input bg-background focus-within:border-primary/70', dragOver && 'border-primary bg-primary/5')}
        onDragOver={(e) => {
          if (!e.dataTransfer.types.includes('Files')) return
          e.preventDefault()
          setDragOver(true)
        }}
        onDragLeave={() => setDragOver(false)}
        onDrop={(e) => {
          if (!e.dataTransfer.files.length) return
          e.preventDefault()
          setDragOver(false)
          void onFiles(e.dataTransfer.files)
        }}
      >
        <IntegrationChips t={turnInts} chatId={chatId} pinned={rest.chat?.pinnedIntegrations ?? []} />
        <AttachmentChips atts={atts} spaceId={spaceId} onRemove={removeAtt} className="flex flex-wrap gap-1.5 border-b border-border px-2 py-1.5" />
        <div className="h-1.5 cursor-ns-resize" onMouseDown={startResize} onDoubleClick={() => setHeight(null)} title="Drag to resize (double-click for auto)" />
        <div className="absolute right-1.5 top-1.5 z-10">
          {dictOk && <DictationButton spaceId={spaceId} onText={(t, prev) => insertAtCaret(t, prev)} cancelRef={dictCancel} flushRef={dictFlush} onIdle={() => setDictTick((n) => n + 1)} />}
        </div>
        <GhostTextarea
          ref={ta}
          kind="prompt"
          scope="agent"
          ghostDisabled={menuOpen}
          id={`composer-${spaceId}`}
          value={text}
          onChange={(e) => {
            // Typing by hand ends dictation; what is already in the input stays.
            dictCancel.current?.()
            setText(e.target.value)
            setCaret(e.target.selectionStart ?? e.target.value.length)
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
          onKeyDown={onKeyDown}
          onPaste={(e) => {
            // ⌘V with images/documents in the clipboard → attachments; plain text pastes as usual.
            const files = Array.from(e.clipboardData.files)
            if (!files.length) return
            e.preventDefault()
            void onFiles(files)
          }}
          placeholder={mode ? `Task for ${mode.label} mode…` : 'Ask the agent or describe a task'}
          className="block w-full resize-none overflow-x-hidden bg-transparent pl-3 pr-10 text-[13px] leading-relaxed outline-none placeholder:text-muted-foreground"
          style={{ height: height ?? undefined, minHeight: 44, maxHeight: '36vh' }}
          rows={2}
        />
        <input
          ref={fileInput}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            void onFiles(e.target.files)
            e.target.value = ''
          }}
        />
        <div ref={barRef} className="flex min-w-0 flex-nowrap items-center gap-0.5 overflow-hidden px-1.5 pb-1.5">
          {renderBar(false)}
        </div>
      </div>

      <Dialog open={expanded} onOpenChange={setExpanded}>
        <DialogContent className="flex h-[75vh] w-[min(1100px,90vw)] flex-col p-0">
          <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
            <DialogTitle className="text-sm font-semibold">Agent Request {mode && `· ${mode.label}`}</DialogTitle>
            <span className="text-xs text-muted-foreground">⌘⏎ send · Esc close (draft is kept)</span>
          </div>
          <div className="min-h-0 flex-1">
            <Editor
              theme="darcula"
              language="markdown"
              value={text}
              onChange={(v) => setText(v ?? '')}
              onMount={(ed, m) => {
                ed.focus()
                ed.addCommand(m.KeyMod.CtrlCmd | m.KeyCode.Enter, () => {
                  if (!editingQueued) void sendRef.current()
                })
              }}
              options={{ fontSize: 14, minimap: { enabled: false }, wordWrap: 'on', lineNumbers: 'off', automaticLayout: true, padding: { top: 10 } }}
            />
          </div>
          <div className="border-t border-border pt-1.5">
            {modes.some((m) => m.pinned) && (
              <div className="flex flex-wrap gap-1 px-2.5 pb-1.5">
                {modes
                  .filter((m) => m.pinned)
                  .map((m) => {
                    const Icon = modeIcon(m)
                    return (
                      <button
                        key={m.id}
                        title={m.description}
                        onClick={() => selectMode(m.id)}
                        className={cn('flex h-7 items-center gap-1.5 rounded-md border px-2.5 text-[12px]', m.id === mode?.id ? 'border-primary bg-primary/15 text-foreground' : 'border-border text-muted-foreground hover:bg-accent hover:text-foreground')}
                      >
                        <Icon className="h-3.5 w-3.5" />
                        {m.label}
                        {m.hotkey && <span className="text-[10px] opacity-60">{prettyKey(m.hotkey)}</span>}
                      </button>
                    )
                  })}
              </div>
            )}
            <div className="flex min-w-0 flex-nowrap items-center gap-0.5 px-1.5 pb-1.5">{renderBar(true)}</div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  )
}

/** "⋯" overflow menu for toolbar buttons that do not fit (portal: the toolbar clips overflow). */
function MoreMenu({ items }: { items: { label: string; icon: JSX.Element; run: () => void }[] }) {
  const [pos, setPos] = useState<{ right: number; bottom: number } | null>(null)
  const btn = useRef<HTMLDivElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!pos) return
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node
      if (!menu.current?.contains(t) && !btn.current?.contains(t)) setPos(null)
    }
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setPos(null)
    document.addEventListener('mousedown', onDown, true)
    window.addEventListener('keydown', onKey, true)
    return () => {
      document.removeEventListener('mousedown', onDown, true)
      window.removeEventListener('keydown', onKey, true)
    }
  }, [pos])
  const toggle = () => {
    if (pos) return setPos(null)
    const r = btn.current?.getBoundingClientRect()
    if (r) setPos({ right: Math.max(8, window.innerWidth - r.right), bottom: window.innerHeight - r.top + 4 })
  }
  return (
    <div ref={btn} className="shrink-0">
      <Button variant="ghost" size="icon" title="More" onClick={toggle}>
        <MoreHorizontal />
      </Button>
      {pos &&
        createPortal(
          <div ref={menu} className="fixed z-[90] min-w-[220px] rounded-md border border-border bg-panel p-1 shadow-xl" style={{ right: pos.right, bottom: pos.bottom }}>
            {items.map((it) => (
              <button
                key={it.label}
                className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-[13px] hover:bg-accent [&_svg]:h-4 [&_svg]:w-4 [&_svg]:text-muted-foreground"
                onClick={() => (setPos(null), it.run())}
              >
                {it.icon}
                {it.label}
              </button>
            ))}
          </div>,
          document.body
        )}
    </div>
  )
}
