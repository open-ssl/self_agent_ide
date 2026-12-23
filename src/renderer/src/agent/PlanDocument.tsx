import { useRef } from 'react'
import { FileText } from 'lucide-react'
import { FindBar } from '@/components/FindBar'
import { useApp } from '@/store/app'
import { usePlans, planAsContext, parsePlan } from '@/store/plans'
import { attachPlanFile } from './attachments'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Markdown } from './Markdown'
import { PlanActions } from './PlanActions'
import { CopyPlanButton } from './CopyPlanButton'

/** A plan as a document, from any screen: the full text, the answers while undecided, and "add to context". */
export function PlanDocument() {
  const overlay = useApp((s) => s.overlay)
  const setOverlay = useApp((s) => s.setOverlay)
  const p = overlay?.kind === 'plan' ? overlay : null
  const wrap = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const tracked = usePlans((s) => (p ? s.plans.find((x) => x.id === p.itemId) : undefined))
  return (
    <Dialog open={!!p} onOpenChange={(o) => !o && setOverlay(null)}>
      {p && (
        <DialogContent className="flex h-[85vh] max-w-[860px] flex-col gap-0 p-0">
          {/* pr-12: room for the dialog's own close button in the corner. */}
          <div className="flex items-center gap-2 border-b border-border py-3 pl-5 pr-12">
            <FileText className="h-4 w-4 text-primary" />
            <DialogTitle className="flex-1 truncate text-[14px] font-semibold">{tracked?.title ?? 'Plan'}</DialogTitle>
            <CopyPlanButton text={p.text} />
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                attachPlanFile(p.spaceId, tracked?.title ?? parsePlan(p.text).title, tracked ? planAsContext(tracked) : p.text)
                setOverlay(null)
              }}
            >
              Add to context
            </Button>
          </div>
          <div ref={wrap} tabIndex={-1} className="relative flex min-h-0 flex-1 flex-col outline-none">
            <FindBar scope={wrap} target={body} />
            <div ref={body} className="min-h-0 flex-1 overflow-auto px-6 py-4 text-[14px] leading-6">
              <Markdown text={p.text || '(empty plan)'} />
            </div>
          </div>
          <div className="border-t border-border px-5 py-4">
            <PlanActions spaceId={p.spaceId} itemId={p.itemId} text={p.text} path={p.path} onAnswered={() => setOverlay(null)} />
          </div>
        </DialogContent>
      )}
    </Dialog>
  )
}
