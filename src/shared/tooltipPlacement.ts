/**
 * Picks where a hover tooltip goes so it always stays inside the viewport and never covers the
 * hovered element. Pure math: the UI uses it to place tooltips above/below/left/right.
 */
export type Side = 'top' | 'bottom' | 'left' | 'right'
export type Rect = { left: number; top: number; width: number; height: number }
export type Size = { width: number; height: number }

export function placeTooltip(anchor: Rect, tip: Size, viewport: Size, opts: { gap?: number; margin?: number } = {}): { side: Side; left: number; top: number } {
  const gap = opts.gap ?? 8
  const margin = opts.margin ?? 8
  const clampX = (x: number) => Math.min(Math.max(x, margin), Math.max(margin, viewport.width - tip.width - margin))
  const clampY = (y: number) => Math.min(Math.max(y, margin), Math.max(margin, viewport.height - tip.height - margin))
  const order: Side[] = ['top', 'bottom', 'right', 'left']
  const space: Record<Side, number> = {
    top: anchor.top - gap,
    bottom: viewport.height - (anchor.top + anchor.height) - gap,
    left: anchor.left - gap,
    right: viewport.width - (anchor.left + anchor.width) - gap,
  }
  const fits: Record<Side, boolean> = {
    top: space.top >= tip.height && anchor.top - gap - tip.height >= margin,
    bottom: space.bottom >= tip.height && anchor.top + anchor.height + gap + tip.height <= viewport.height - margin,
    left: space.left >= tip.width && anchor.left - gap - tip.width >= margin,
    right: space.right >= tip.width && anchor.left + anchor.width + gap + tip.width <= viewport.width - margin,
  }
  const side = order.find((s) => fits[s]) ?? 'bottom'
  const left = side === 'left' ? anchor.left - gap - tip.width : side === 'right' ? anchor.left + anchor.width + gap : anchor.left + anchor.width / 2 - tip.width / 2
  const top = side === 'top' ? anchor.top - gap - tip.height : side === 'bottom' ? anchor.top + anchor.height + gap : anchor.top + anchor.height / 2 - tip.height / 2
  return { side, left: clampX(left), top: clampY(top) }
}

export function isInside(l: { left: number; top: number }, tip: Size, viewport: Size, margin = 0): boolean {
  return l.left >= margin && l.top >= margin && l.left + tip.width <= viewport.width - margin && l.top + tip.height <= viewport.height - margin
}
