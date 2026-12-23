import { useEffect, useState } from 'react'
import { Input } from './input'

/**
 * Number field you can clear and retype. The value is committed on blur or Enter; empty or
 * invalid input reverts to the previous number, out-of-range values are clamped. Esc reverts.
 */
export function NumberInput({ value, onChange, min, max, className }: { value: number; onChange(v: number): void; min?: number; max?: number; className?: string }) {
  const [draft, setDraft] = useState(String(value))
  useEffect(() => setDraft(String(value)), [value])
  const commit = () => {
    const n = Number(draft.trim().replace(',', '.'))
    if (!draft.trim() || !Number.isFinite(n)) return setDraft(String(value))
    const clamped = Math.round(Math.min(max ?? Infinity, Math.max(min ?? -Infinity, n)))
    setDraft(String(clamped))
    if (clamped !== value) onChange(clamped)
  }
  return (
    <Input
      inputMode="numeric"
      value={draft}
      className={className}
      onChange={(e) => setDraft(e.target.value.replace(/[^\d.,-]/g, ''))}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === 'Enter') commit()
        if (e.key === 'Escape') setDraft(String(value))
      }}
      placeholder={String(value)}
    />
  )
}
