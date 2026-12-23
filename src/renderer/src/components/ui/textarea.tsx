import * as React from 'react'
import { cn } from '@/lib/utils'
import { GhostTextarea, type GhostOptions } from '@/components/GhostTextarea'

type Props = React.TextareaHTMLAttributes<HTMLTextAreaElement> &
  Pick<GhostOptions, 'kind' | 'ghostContext'> & {
    /** Inline AI suggestions on local models (Settings → General → Inline autocomplete → Forms).
     *  On by default for every text field; pass false for code/JSON fields. */
    autocomplete?: boolean
  }

export const Textarea = React.forwardRef<HTMLTextAreaElement, Props>(({ className, autocomplete, kind, ghostContext, ...props }, ref) => {
  const cls = cn(
    'flex min-h-[60px] w-full rounded-md border border-input bg-background px-2.5 py-2 text-[13px] placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:opacity-50',
    className
  )
  if (autocomplete !== false) return <GhostTextarea ref={ref} className={cls} kind={kind ?? 'prompt'} scope="forms" ghostContext={ghostContext} {...props} />
  return <textarea ref={ref} className={cls} {...props} />
})
Textarea.displayName = 'Textarea'
