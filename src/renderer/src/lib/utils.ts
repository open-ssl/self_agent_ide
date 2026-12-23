import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export const api = window.api

/** Last path segment; '' for a missing path (data from the backend can lack a field). */
export function basename(p: string | null | undefined) {
  if (typeof p !== 'string') return ''
  return p.split('/').filter(Boolean).pop() ?? p
}

export function relPath(root: string, p: string) {
  return p.startsWith(root + '/') ? p.slice(root.length + 1) : p
}

export function uid() {
  return Math.random().toString(36).slice(2, 10)
}

export function fmtTokens(n: number) {
  return n >= 1_000_000 ? `${(n / 1_000_000).toFixed(1)}M` : n >= 1000 ? `${Math.round(n / 1000)}k` : String(n)
}

export function errMsg(e: unknown) {
  const m = e instanceof Error ? e.message : String(e)
  return m.replace(/^Error invoking remote method '[^']+': (Error: )?/, '')
}
