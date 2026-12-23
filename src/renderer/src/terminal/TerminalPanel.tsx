import { useEffect, useRef } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { ChevronDown, Minus, Plus, X } from 'lucide-react'
import { api, basename, cn, uid } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp, type Space } from '@/store/app'
import { Button } from '@/components/ui/button'

/**
 * Terminal instances live outside React so switching spaces/tabs never kills the shell or loses
 * scrollback. React only attaches the DOM node.
 */
interface Inst {
  term: Terminal
  fit: FitAddon
  el: HTMLDivElement
  opened: boolean
  started: boolean
  start: () => Promise<void>
}
const instances = new Map<string, Inst>()

let ptyListener: (() => void) | null = null
function ensurePtyListener() {
  if (ptyListener) return
  ptyListener = api.on.pty((e) => {
    const inst = instances.get(e.id)
    if (!inst) return
    if (e.data) inst.term.write(e.data)
    if (e.exit !== undefined) inst.term.write(`\r\n\x1b[90m[process exited with code ${e.exit}. Press Enter to restart]\x1b[0m\r\n`), (inst.started = false)
  })
}

/**
 * Readline/zle sequences for macOS editing keys: ⌘⌫ kill to line start, ⌘⌦ kill to line end,
 * ⌘←/⌘→ line start/end, ⌥←/⌥→ word left/right. Null = not one of these keys.
 */
export function macEditSeq(e: Pick<KeyboardEvent, 'key' | 'metaKey' | 'altKey' | 'ctrlKey' | 'shiftKey'>): string | null {
  if (e.ctrlKey || e.shiftKey) return null
  if (e.metaKey && !e.altKey) {
    switch (e.key) {
      case 'Backspace':
        return '\x15'
      case 'Delete':
        return '\x0b'
      case 'ArrowLeft':
        return '\x01'
      case 'ArrowRight':
        return '\x05'
    }
  }
  if (e.altKey && !e.metaKey) {
    if (e.key === 'ArrowLeft') return '\x1bb'
    if (e.key === 'ArrowRight') return '\x1bf'
  }
  return null
}

function getInstance(id: string, cwd: string, fontSize: number) {
  let inst = instances.get(id)
  if (inst) return inst
  ensurePtyListener()
  const term = new Terminal({
    fontFamily: '"JetBrains Mono", Menlo, monospace',
    fontSize,
    cursorBlink: true,
    allowProposedApi: true,
    scrollback: 2000,
    macOptionIsMeta: true,
    theme: { background: '#1E1F22', foreground: '#BCBEC4', cursor: '#CED0D6', selectionBackground: '#214283' }
  })
  const fit = new FitAddon()
  term.loadAddon(fit)
  const el = document.createElement('div')
  el.style.height = '100%'
  const start = async () => {
    inst!.started = true
    await api.pty.spawn(id, cwd, term.cols, term.rows).catch((e) => {
      term.write(`\x1b[31m${e}\x1b[0m\r\n`)
      inst!.started = false
    })
  }
  inst = { term, fit, el, opened: false, started: false, start }
  term.onData((d) => {
    if (!inst!.started) {
      if (d === '\r') void start()
      return
    }
    api.pty.write(id, d)
  })
  term.onResize(({ cols, rows }) => api.pty.resize(id, cols, rows))
  term.attachCustomKeyEventHandler((e) => {
    // macOS line editing like iTerm / the IDE terminal ("natural text editing").
    const seq = macEditSeq(e)
    if (seq !== null) {
      if (e.type === 'keydown') {
        e.preventDefault()
        if (inst!.started) api.pty.write(id, seq)
      }
      return false
    }
    // Let global IDE shortcuts (⌘-combos) pass through instead of being typed into the shell.
    return !(e.metaKey && e.type === 'keydown' && !['c', 'v', 'a'].includes(e.key))
  })
  instances.set(id, inst)
  return inst
}

export function disposeTerminal(id: string) {
  const inst = instances.get(id)
  if (!inst) return
  inst.term.dispose()
  instances.delete(id)
  void api.pty.kill(id)
}

function TerminalView({ id, cwd, active }: { id: string; cwd: string; active: boolean }) {
  const host = useRef<HTMLDivElement>(null)
  const fontSize = useApp((s) => s.settings?.terminal.fontSize ?? 13)

  useEffect(() => {
    const inst = getInstance(id, cwd, fontSize)
    if (inst.term.options.fontSize !== fontSize) {
      inst.term.options.fontSize = fontSize
      requestAnimationFrame(() => {
        try {
          inst.fit.fit()
        } catch {
          /* hidden */
        }
      })
    }
    host.current?.appendChild(inst.el)
    if (!inst.opened) {
      // Open only once attached to the DOM so xterm can measure glyphs, then spawn with real size.
      inst.term.open(inst.el)
      inst.opened = true
      requestAnimationFrame(() => {
        try {
          inst.fit.fit()
        } catch {
          /* hidden */
        }
        void inst.start()
      })
    }
    const ro = new ResizeObserver(() => {
      if (!host.current?.offsetParent) return
      try {
        inst.fit.fit()
      } catch {
        /* hidden */
      }
    })
    if (host.current) ro.observe(host.current)
    return () => {
      ro.disconnect()
      inst.el.remove()
    }
  }, [id, cwd, fontSize])

  useEffect(() => {
    if (active) instances.get(id)?.term.focus()
  }, [active, id])

  return <div ref={host} className={cn('absolute inset-0', !active && 'invisible')} />
}

export function TerminalPanel({ space }: { space: Space }) {
  const { updateSpace, settings } = useApp()
  const shellName = basename(settings?.terminal.shell || '') || 'shell'

  const add = () => {
    const id = uid()
    updateSpace(space.id, (s) => ({ terminals: [...s.terminals, { id, title: `Local (${s.terminals.length + 1})` }], activeTerminal: id, showTerminal: true }))
  }
  const close = (id: string) => {
    disposeTerminal(id)
    updateSpace(space.id, (s) => {
      const terminals = s.terminals.filter((t) => t.id !== id)
      return { terminals, activeTerminal: s.activeTerminal === id ? (terminals[terminals.length - 1]?.id ?? null) : s.activeTerminal, showTerminal: terminals.length > 0 }
    })
  }

  useEffect(() => {
    const offs = [
      bus.on('newTerminal', (p) => p.spaceId === space.id && add()),
      bus.on('focusTerminal', (p) => p.spaceId === space.id && space.activeTerminal && instances.get(space.activeTerminal)?.term.focus())
    ]
    return () => offs.forEach((o) => o())
  })

  return (
    <div className="flex h-full flex-col bg-background" data-focus-zone="terminal">
      <div className="flex h-9 shrink-0 items-center gap-1 border-b border-border bg-panel px-2">
        <span className="px-2 font-semibold">Terminal</span>
        {space.terminals.map((t) => (
          <div
            key={t.id}
            onClick={() => updateSpace(space.id, { activeTerminal: t.id })}
            className={cn('group flex h-full cursor-default items-center gap-1 border-b-2 px-2', t.id === space.activeTerminal ? 'border-primary' : 'border-transparent text-muted-foreground hover:text-foreground')}
            title={shellName}
          >
            {t.title}
            <X className="h-3 w-3 opacity-50 hover:opacity-100" onClick={(e) => (e.stopPropagation(), close(t.id))} />
          </div>
        ))}
        <Button variant="ghost" size="icon" title="New Terminal Tab" onClick={add}>
          <Plus />
        </Button>
        <ChevronDown className="h-3.5 w-3.5 opacity-40" />
        <div className="flex-1" />
        <Button variant="ghost" size="icon" title="Hide" onClick={() => updateSpace(space.id, { showTerminal: false })}>
          <Minus />
        </Button>
      </div>
      <div className="relative min-h-0 flex-1">
        {space.terminals.map((t) => (
          <TerminalView key={t.id} id={t.id} cwd={space.root} active={t.id === space.activeTerminal} />
        ))}
        {space.terminals.length === 0 && (
          <div className="flex h-full items-center justify-center text-muted-foreground">
            <Button variant="outline" onClick={add}>
              <Plus /> New Terminal
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}
