import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'

/** Copies a plan's markdown to the clipboard; shows "Copied" for a moment. */
export function CopyPlanButton({ text, className }: { text: string; className?: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      title="Copy the plan (Markdown)"
      className={cn('flex items-center gap-1 rounded-md px-2 py-1 text-[12px] font-normal text-muted-foreground hover:bg-accent hover:text-foreground', className)}
      onClick={() =>
        navigator.clipboard.writeText(text).then(
          () => {
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          },
          (e) => useApp.getState().toast(errMsg(e), 'error')
        )
      }
    >
      {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
      {copied ? 'Copied' : 'Copy'}
    </button>
  )
}
