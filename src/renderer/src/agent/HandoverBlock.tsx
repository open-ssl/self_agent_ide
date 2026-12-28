import { useState } from 'react'
import { ChevronDown, ChevronRight, FileInput } from 'lucide-react'
import { Markdown } from './Markdown'
import { CopyPlanButton } from './CopyPlanButton'

/** Context carried over from a previous chat: collapsed by default, with its size. */
export function HandoverBlock({ text, meta }: { text: string; meta?: string }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="rounded-lg border border-border bg-background/60 text-[12px]">
      <div className="flex items-center gap-1.5 px-2.5 py-1.5">
        <button className="flex min-w-0 flex-1 items-center gap-1.5 text-left" onClick={() => setOpen((o) => !o)}>
          {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0" />}
          <FileInput className="h-3.5 w-3.5 shrink-0 text-primary" />
          <span className="font-medium">Summary from the previous chat</span>
          {meta && <span className="truncate text-muted-foreground">{meta}</span>}
        </button>
        {open && <CopyPlanButton text={text} />}
      </div>
      {open && (
        <div className="max-h-[40vh] overflow-auto border-t border-border px-3 py-2">
          <Markdown text={text} />
        </div>
      )}
    </div>
  )
}
