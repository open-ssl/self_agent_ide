import { AlertTriangle, CheckCircle2, XCircle } from 'lucide-react'
import { Markdown } from './Markdown'
import { cn } from '@/lib/utils'

/** Verdict of the plan reviewer: a visible answer, green on pass, red on fail, amber when it did not finish. */
export function ReviewBlock({ text, status }: { text: string; status?: string }) {
  const nl = text.indexOf('\n')
  const head = nl < 0 ? text : text.slice(0, nl)
  const body = nl < 0 ? '' : text.slice(nl + 1).trim()
  const pass = status === 'pass'
  const fail = status === 'fail'
  const Icon = pass ? CheckCircle2 : fail ? XCircle : AlertTriangle
  return (
    <div className={cn('rounded-lg border px-3 py-2 text-[13px]', pass ? 'border-success/50 bg-success/5' : fail ? 'border-destructive/60 bg-destructive/10' : 'border-warning/50 bg-warning/5')}>
      <div className={cn('flex items-center gap-1.5 font-medium', pass ? 'text-success' : fail ? 'text-destructive' : 'text-warning')}>
        <Icon className="h-4 w-4 shrink-0" />
        <span className="selectable">{head}</span>
      </div>
      {body && (
        <div className="selectable mt-2 text-foreground">
          <Markdown text={body} />
        </div>
      )}
    </div>
  )
}
