import { useEffect, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { api, errMsg } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { imageContextMenu } from '@/agent/attachments'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

/** Full-size image viewer: bus.emit('previewImage', { src? , path?, name }). */
export function ImagePreview() {
  const [img, setImg] = useState<{ src?: string; path?: string; name: string } | null>(null)
  const [src, setSrc] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => bus.on('previewImage', (p) => setImg({ src: p.src as string | undefined, path: p.path as string | undefined, name: String(p.name ?? '') })), [])
  useEffect(() => {
    setSrc(null)
    setError(null)
    if (!img) return
    if (img.src) return setSrc(img.src)
    if (img.path) void api.fs.dataUrl(img.path).then(setSrc, (e) => setError(errMsg(e)))
  }, [img])
  return (
    <Dialog open={!!img} onOpenChange={(o) => !o && setImg(null)}>
      <DialogContent className="flex max-h-[92vh] max-w-[92vw] flex-col p-0">
        <DialogTitle className="truncate border-b border-border px-4 py-2.5 pr-10 text-[13px] font-semibold">{img?.name}</DialogTitle>
        <div className="flex min-h-[200px] min-w-[300px] items-center justify-center overflow-auto bg-background p-2">
          {error ? <div className="text-[13px] text-destructive">{error}</div> : src ? <img src={src} alt={img?.name} onContextMenu={(e) => imageContextMenu(e, { src })} className="max-h-[82vh] max-w-[88vw] object-contain" /> : <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />}
        </div>
      </DialogContent>
    </Dialog>
  )
}
