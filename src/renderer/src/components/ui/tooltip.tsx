import * as React from 'react'
import * as TooltipPrimitive from '@radix-ui/react-tooltip'

/**
 * One provider for the app: tooltips open after a short pause (not on every pass of the mouse),
 * neighbours open at once while one is shown, and a tooltip closes as soon as the pointer leaves
 * its trigger (no hoverable grace area that kept the previous one open over the next button).
 */
export function TooltipProvider({ children }: { children: React.ReactNode }) {
  return (
    <TooltipPrimitive.Provider delayDuration={450} skipDelayDuration={300} disableHoverableContent>
      {children}
    </TooltipPrimitive.Provider>
  )
}

export function Tip({ content, children, side = 'bottom' }: { content: React.ReactNode; children: React.ReactNode; side?: 'top' | 'bottom' | 'left' | 'right' }) {
  return (
    <TooltipPrimitive.Root>
      <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content side={side} sideOffset={4} collisionPadding={8} avoidCollisions className="z-[200] pointer-events-none max-w-[min(16rem,calc(100vw-16px))] break-words rounded-md border border-border bg-panel px-2 py-1 text-xs shadow-lg">
          {content}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  )
}
