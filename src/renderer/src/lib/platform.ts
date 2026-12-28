const nav = typeof navigator !== 'undefined' ? navigator : undefined

export const isMac = /mac|iphone|ipad/i.test(nav?.platform || nav?.userAgent || '')
export const isWindows = /win/i.test(nav?.platform ?? '') || (!isMac && /windows/i.test(nav?.userAgent ?? ''))

/** The primary shortcut modifier: ⌘ on macOS, Ctrl elsewhere. */
export function modKey(e: Pick<KeyboardEvent, 'metaKey' | 'ctrlKey'>): boolean {
  return isMac ? e.metaKey : e.ctrlKey
}
