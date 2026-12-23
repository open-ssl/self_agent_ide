import { cn } from '@/lib/utils'

/** Thin progress bar shared by the chat plan, the Plans window and checklist commands. */
export function ProgressBar({ done, total, tone = 'primary', className }: { done: number; total: number; tone?: 'primary' | 'success' | 'destructive'; className?: string }) {
  const bar = { primary: 'bg-primary', success: 'bg-success', destructive: 'bg-destructive' }[tone]
  return (
    <div className={cn('h-1 overflow-hidden rounded bg-muted', className)}>
      <div className={cn('h-full transition-all', bar)} style={{ width: `${total ? Math.round((done / total) * 100) : 0}%` }} />
    </div>
  )
}
