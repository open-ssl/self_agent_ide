import type { EvidenceItem } from '@shared/types'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

const COLOR: Record<EvidenceItem['result'], string> = {
  pass: 'text-success',
  fail: 'text-destructive',
  not_run: 'text-warning'
}

export function EvidenceReport({ items }: { items: EvidenceItem[] }) {
  if (items.length === 0) {
    return <div className="px-1 text-[12px] text-muted-foreground">No checks reported</div>
  }
  return (
    <div className="overflow-x-auto rounded-md border border-border">
      <table aria-label="Checks" className="w-full text-left text-[12px]">
        <thead className="text-muted-foreground">
          <tr>
            <th className="px-2 py-1 font-medium">ID</th>
            <th className="px-2 py-1 font-medium">Goal</th>
            <th className="px-2 py-1 font-medium">Check</th>
            <th className="px-2 py-1 font-medium">Result</th>
            <th className="px-2 py-1 font-medium">Output</th>
          </tr>
        </thead>
        <tbody>
          {items.map((it) => (
            <tr key={it.id} className="border-t border-border align-top">
              <td className="px-2 py-1 font-mono">{it.id}</td>
              <td className="px-2 py-1">{it.requirement}</td>
              <td className="px-2 py-1">{it.check}</td>
              <td className={cn('px-2 py-1 font-medium', COLOR[it.result])} data-result={it.result}>
                {it.result}
              </td>
              <td className="px-2 py-1 text-muted-foreground">{it.proof}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function TestHookBadge({ result }: { result: 'pass' | 'fail' }) {
  return (
    <Badge variant={result === 'pass' ? 'success' : 'destructive'}>TEST-HOOK: {result}</Badge>
  )
}
