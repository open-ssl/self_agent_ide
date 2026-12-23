import * as React from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { cn } from '@/lib/utils'

export const Dialog = DialogPrimitive.Root
export const DialogTitle = DialogPrimitive.Title

const buttonsOf = (root: HTMLElement) =>
  [...root.querySelectorAll<HTMLButtonElement>('button:not([disabled])')].filter(
    // Not offsetParent: WebKit returns null for everything inside a position:fixed dialog.
    (b) => b.getClientRects().length > 0 && b.getAttribute('aria-hidden') !== 'true' && !b.hasAttribute('data-dialog-close')
  )

const isTextField = (el: Element | null) =>
  !!el && (el.tagName === 'TEXTAREA' || (el as HTMLElement).isContentEditable || (el.tagName === 'INPUT' && !['checkbox', 'radio', 'button', 'submit'].includes((el as HTMLInputElement).type)) || !!el.closest('.monaco-editor'))

/** Topmost open dialog (dialogs can stack: a confirm over the Copy dialog). */
const topDialog = () => {
  const all = document.querySelectorAll<HTMLElement>('[role="dialog"][data-state="open"]')
  return all[all.length - 1] ?? null
}

/**
 * Keyboard for every dialog: ←/→ (↑/↓ when a button is focused) move between its buttons even if
 * focus is on a checkbox or was taken by something behind the dialog; text fields keep their
 * arrows. Esc always closes the topmost dialog. Enter activates the focused button natively.
 */
function useDialogKeys(ref: React.RefObject<HTMLDivElement>, closeRef: React.RefObject<HTMLButtonElement>) {
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const root = ref.current
      if (!root || topDialog() !== root || e.defaultPrevented) return
      const cur = document.activeElement
      if (e.key === 'Escape') {
        // Radix closes it when focus is inside; this also covers focus stolen by the editor.
        if (root.contains(cur)) return
        e.preventDefault()
        e.stopPropagation()
        closeRef.current?.click()
        return
      }
      const onButton = cur?.tagName === 'BUTTON' && root.contains(cur)
      const dir = e.key === 'ArrowRight' || (onButton && e.key === 'ArrowDown') ? 1 : e.key === 'ArrowLeft' || (onButton && e.key === 'ArrowUp') ? -1 : 0
      // Text fields inside the dialog keep their arrows; focus stolen by an editor behind it does not.
      if (!dir || e.metaKey || e.ctrlKey || e.altKey || (root.contains(cur) && isTextField(cur))) return
      const buttons = buttonsOf(root)
      if (!buttons.length) return
      e.preventDefault()
      e.stopPropagation()
      const i = buttons.indexOf(cur as HTMLButtonElement)
      const next = i < 0 ? (dir > 0 ? buttons[0] : buttons[buttons.length - 1]) : buttons[(i + dir + buttons.length) % buttons.length]
      next.focus({ focusVisible: true } as FocusOptions)
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [ref, closeRef])
}

export function DialogContent({ className, children, hideClose, ...props }: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & { hideClose?: boolean }) {
  const ref = React.useRef<HTMLDivElement>(null)
  const closeRef = React.useRef<HTMLButtonElement>(null)
  useDialogKeys(ref, closeRef)
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/50" />
      <DialogPrimitive.Content
        ref={ref}
        aria-describedby={undefined}
        className={cn('fixed left-1/2 top-1/2 z-50 -translate-x-1/2 -translate-y-1/2 rounded-lg border border-border bg-panel shadow-2xl focus:outline-none', className)}
        {...props}
      >
        {children}
        <DialogPrimitive.Close ref={closeRef} data-dialog-close="" tabIndex={-1} aria-hidden className="hidden" />
        {!hideClose && (
          <DialogPrimitive.Close data-dialog-close="" className="absolute right-3 top-3 rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground">
            <X className="h-4 w-4" />
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  )
}
