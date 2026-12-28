/** Backslashes → slashes (the backend may return Windows paths). */
export function toPosix(p: string): string {
  return p.replace(/\\/g, '/')
}

/** Last path segment; accepts both separators and ignores trailing ones. */
export function basename(p: string | null | undefined): string {
  if (typeof p !== 'string') return ''
  return toPosix(p).split('/').filter(Boolean).pop() ?? p
}

/** Everything before the last segment ('' when there is none, '/' for a root child). */
export function dirname(p: string): string {
  const q = toPosix(p).replace(/\/+$/, '')
  const i = q.lastIndexOf('/')
  return i < 0 ? '' : i === 0 ? '/' : q.slice(0, i)
}
