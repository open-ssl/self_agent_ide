import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'

/**
 * Replaces native `title` tooltips everywhere with the app's own, shown instantly: on hover the
 * title moves to data-tip (so the system one never appears) and a styled tip is drawn instead.
 */
export function TitleTips() {
  const [tip, setTip] = useState<{ text: string; x: number; y: number; above: boolean } | null>(null)
  useEffect(() => {
    let current: HTMLElement | null = null
    const hide = () => {
      current = null
      setTip(null)
    }
    const onOver = (e: PointerEvent) => {
      const el = (e.target as HTMLElement | null)?.closest?.<HTMLElement>('[title], [data-tip]')
      if (!el) return hide()
      if (el === current) return
      const t = el.getAttribute('title')
      if (t !== null) {
        el.setAttribute('data-tip', t)
        el.removeAttribute('title')
      }
      const text = el.getAttribute('data-tip') ?? ''
      if (!text.trim()) return hide()
      current = el
      const r = el.getBoundingClientRect()
      const above = r.bottom + 40 > window.innerHeight
      setTip({ text, x: Math.min(Math.max(r.left + r.width / 2, 8), window.innerWidth - 8), y: above ? r.top - 6 : r.bottom + 6, above })
    }
    const onOut = (e: PointerEvent) => {
      if (current && !current.contains(e.relatedTarget as Node | null)) hide()
    }
    document.addEventListener('pointerover', onOver, true)
    document.addEventListener('pointerout', onOut, true)
    document.addEventListener('pointerdown', hide, true)
    document.addEventListener('keydown', hide, true)
    window.addEventListener('scroll', hide, true)
    window.addEventListener('blur', hide)
    return () => {
      document.removeEventListener('pointerover', onOver, true)
      document.removeEventListener('pointerout', onOut, true)
      document.removeEventListener('pointerdown', hide, true)
      document.removeEventListener('keydown', hide, true)
      window.removeEventListener('scroll', hide, true)
      window.removeEventListener('blur', hide)
    }
  }, [])
  if (!tip) return null
  return createPortal(
    <div
      className="pointer-events-none fixed z-[300] max-w-[360px] whitespace-pre-wrap break-words rounded-md border border-border bg-panel px-2 py-1 text-[12px] text-foreground shadow-lg"
      style={{ left: tip.x, top: tip.y, transform: `translate(-50%, ${tip.above ? '-100%' : '0'})` }}
    >
      {tip.text}
    </div>,
    document.body
  )
}
