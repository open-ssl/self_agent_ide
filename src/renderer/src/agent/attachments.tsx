import { FileText, X } from 'lucide-react'
import { cn } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { api, errMsg } from '@/lib/utils'

/** A file picked/pasted/dropped for the next message (uploaded on send). */
export interface PendingAttachment {
  id: string
  file: File
  name: string
  kind: 'image' | 'file'
  size: number
  width?: number
  height?: number
  url?: string
}

export const fmtSize = (n: number) => (n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} kB`)

/** Files → attachment chips: size limit, names for pasted images, image size and preview URL. */
export async function toPendingAttachments(files: FileList | File[] | null): Promise<PendingAttachment[]> {
  if (!files) return []
  const toast = useApp.getState().toast
  const added: PendingAttachment[] = []
  for (const f of Array.from(files)) {
    if (f.size > 30 * 1024 * 1024) {
      toast(`${f.name} is larger than 30 MB`, 'error')
      continue
    }
    const isImage = f.type.startsWith('image/')
    const name = f.name && f.name !== 'image.png' ? f.name : isImage ? `image-${new Date().toISOString().slice(11, 19).replace(/:/g, '')}.${(f.type.split('/')[1] || 'png').replace('jpeg', 'jpg')}` : f.name || 'file'
    const a: PendingAttachment = { id: Math.random().toString(36).slice(2), file: f, name, kind: isImage ? 'image' : 'file', size: f.size }
    if (isImage) {
      a.url = URL.createObjectURL(f)
      await new Promise<void>((res) => {
        const img = new Image()
        img.onload = () => ((a.width = img.naturalWidth), (a.height = img.naturalHeight), res())
        img.onerror = () => res()
        img.src = a.url!
      })
    }
    added.push(a)
  }
  return added
}

export const releaseAttachments = (atts: PendingAttachment[]) => atts.forEach((a) => a.url && URL.revokeObjectURL(a.url))

/** Attachment chips with preview (images) and ✕ to remove. */
export function AttachmentChips({ atts, spaceId, onRemove, className }: { atts: PendingAttachment[]; spaceId: string; onRemove: (id: string) => void; className?: string }) {
  if (!atts.length) return null
  return (
    <div className={className ?? 'flex flex-wrap gap-1.5'}>
      {atts.map((a) => (
        <div
          key={a.id}
          className={cn('group flex h-7 items-center gap-1.5 rounded-md border border-border bg-panel pl-1 pr-1.5 text-[12px]', a.url && 'cursor-pointer hover:border-primary')}
          title={a.url ? `Open ${a.name}` : a.name}
          onClick={() => a.url && bus.emit('previewImage', { spaceId, src: a.url, name: a.name })}
          onContextMenu={(e) => a.url && imageContextMenu(e, { src: a.url })}
        >
          {a.url ? (
            <img src={a.url} alt="" className="h-5 w-5 rounded object-cover" />
          ) : (
            <FileText className="h-4 w-4 text-muted-foreground" />
          )}
          <span className="max-w-[160px] truncate">{a.name}</span>
          <span className="text-[11px] text-muted-foreground">{a.width ? `${a.width}×${a.height}` : fmtSize(a.size)}</span>
          <button className="rounded p-0.5 text-muted-foreground hover:bg-accent hover:text-foreground" title="Remove" onClick={(e) => (e.stopPropagation(), onRemove(a.id))}>
            <X className="h-3 w-3" />
          </button>
        </div>
      ))}
    </div>
  )
}

/** Attach a plan to the composer as a Markdown file (a chip, sent with the next message). */
export function attachPlanFile(spaceId: string, title: string, text: string) {
  const slug = title.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-+|-+$/g, '').slice(0, 60) || 'plan'
  const file = new File([text], `plan-${slug}.md`, { type: 'text/markdown' })
  bus.emit('attachFiles', { spaceId, files: [file] })
  bus.emit('focusComposer', { spaceId })
}

/** Image (data/blob URL) → base64 PNG data URL for the native pasteboard. */
export async function toPngDataUrl(src: string): Promise<string> {
  const img = new Image()
  img.src = src
  await img.decode()
  const c = document.createElement('canvas')
  c.width = img.naturalWidth
  c.height = img.naturalHeight
  c.getContext('2d')!.drawImage(img, 0, 0)
  return c.toDataURL('image/png')
}

/** Copy an image to the clipboard: from a preview URL (`src`) or a stored file (`path`). The native
 *  pasteboard is used: WebKit refuses navigator.clipboard.write outside a live user gesture. */
export async function copyImage(img: { src?: string; path?: string }) {
  const toast = useApp.getState().toast
  try {
    if (img.path) await api.fs.copyImage(img.path)
    else await api.fs.copyImageData(await toPngDataUrl(img.src!))
    toast('Image copied')
  } catch (e) {
    toast(`Copy failed: ${errMsg(e)}`, 'error')
  }
}

/** Right-click menu with "Copy Image" (a tiny imperative popup, closed by any outside press). */
export function imageContextMenu(e: { preventDefault(): void; stopPropagation(): void; clientX: number; clientY: number }, img: { src?: string; path?: string }) {
  e.preventDefault()
  e.stopPropagation()
  const menu = document.createElement('div')
  menu.className = 'fixed z-[91] min-w-40 rounded-md border border-border bg-panel p-1 text-[13px] shadow-lg'
  menu.style.pointerEvents = 'auto' // an open Radix dialog sets pointer-events:none on <body>
  menu.style.left = `${Math.min(e.clientX, window.innerWidth - 170)}px`
  menu.style.top = `${Math.min(e.clientY, window.innerHeight - 50)}px`
  const item = document.createElement('div')
  item.className = 'cursor-default rounded px-2 py-1 hover:bg-primary hover:text-primary-foreground'
  item.textContent = 'Copy Image'
  const close = () => {
    menu.remove()
    window.removeEventListener('mousedown', off, true)
    window.removeEventListener('keydown', esc, true)
  }
  const off = (ev: Event) => !menu.contains(ev.target as Node) && close()
  const esc = (ev: KeyboardEvent) => ev.key === 'Escape' && close()
  item.onclick = () => (close(), void copyImage(img))
  menu.oncontextmenu = (ev) => ev.preventDefault()
  menu.appendChild(item)
  document.body.appendChild(menu)
  window.addEventListener('mousedown', off, true)
  window.addEventListener('keydown', esc, true)
}
