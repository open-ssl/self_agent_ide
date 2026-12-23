import * as React from 'react'
import * as SelectPrimitive from '@radix-ui/react-select'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface Option {
  value: string
  label: string
  /** Secondary line in the dropdown. "Name — explanation" labels are split automatically. */
  description?: string
  /** Group heading shown above the first option of each group. */
  group?: string
}

/** "auto — everything allowed…" → { title: "auto", desc: "everything allowed…" }. */
function split(o: Option): { title: string; desc?: string } {
  if (o.description) return { title: o.label, desc: o.description }
  const i = o.label.indexOf(' — ')
  return i > 0 ? { title: o.label.slice(0, i), desc: o.label.slice(i + 3) } : { title: o.label }
}

// Radix Select forbids empty-string item values; map '' to a sentinel internally.
const EMPTY = '__empty__'
const enc = (v: string) => (v === '' ? EMPTY : v)
const dec = (v: string) => (v === EMPTY ? '' : v)

/** shadcn Select wrapped into a single convenient component. '' is a valid option value. */
/**
 * custom: shows a text field above the list that filters it; Enter picks the typed text
 * (mapped to a value by custom) when no option matches exactly.
 */
export function Select({ value, onChange, options: given, className, placeholder, custom }: { value: string; onChange: (v: string) => void; options: Option[]; className?: string; placeholder?: string; custom?: (typed: string) => string }) {
  const [query, setQuery] = React.useState('')
  const [open, setOpen] = React.useState(false)
  // A saved value missing from the list (e.g. a full model id the CLI lists under an alias) is shown as is, never blank.
  const options = value && !given.some((o) => o.value === value) ? [{ value, label: value }, ...given] : given
  const current = options.find((o) => o.value === value)
  const q = query.trim().toLowerCase()
  const shown = custom && q ? options.filter((o) => o.value === value || `${o.label} ${o.value}`.toLowerCase().includes(q)) : options
  const commit = () => {
    if (!custom || !query.trim()) return
    onChange(custom(query))
    setQuery('')
    setOpen(false)
  }
  return (
    <SelectPrimitive.Root
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) setQuery('')
      }}
      value={options.some((o) => o.value === value) ? enc(value) : undefined}
      onValueChange={(v) => onChange(dec(v))}
    >
      <SelectPrimitive.Trigger
        className={cn('flex h-8 w-full min-w-0 items-center justify-between gap-2 rounded-md border border-input bg-background px-2.5 text-left text-[13px] focus:outline-none focus:ring-1 focus:ring-ring', className)}
        title={current?.label}
      >
        {/* Only the short name in the field; the full text is in the list and the tooltip. */}
        <span className="min-w-0 flex-1 truncate">
          <SelectPrimitive.Value placeholder={placeholder}>{current ? split(current).title : undefined}</SelectPrimitive.Value>
        </span>
        <SelectPrimitive.Icon>
          <ChevronDown className="h-3.5 w-3.5 opacity-60" />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Content
          position="popper"
          sideOffset={4}
          className="z-[100] max-h-[min(24rem,var(--radix-select-content-available-height))] min-w-[var(--radix-select-trigger-width)] max-w-[min(560px,90vw)] overflow-auto rounded-md border border-border bg-panel shadow-lg"
        >
          {custom && (
            <div className="sticky top-0 z-10 border-b border-border bg-panel p-1">
              <input
                autoFocus
                value={query}
                placeholder="Filter or type a model id (provider/model), Enter to use it"
                className="h-7 w-full rounded border border-input bg-background px-2 text-[12px] focus:outline-none focus:ring-1 focus:ring-ring"
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  // Radix Select uses keys for typeahead/navigation; keep typing in the field.
                  if (e.key === 'Enter') {
                    e.preventDefault()
                    commit()
                  }
                  if (e.key !== 'Escape' && e.key !== 'ArrowDown' && e.key !== 'ArrowUp') e.stopPropagation()
                }}
              />
            </div>
          )}
          <SelectPrimitive.Viewport className="p-1">
            {shown.map((o, idx) => {
              const { title, desc } = split(o)
              return (
                <React.Fragment key={o.value}>
                {o.group && o.group !== shown[idx - 1]?.group && (
                  <div className="px-2 pb-0.5 pt-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{o.group}</div>
                )}
                <SelectPrimitive.Item
                  value={enc(o.value)}
                  className="relative flex cursor-default select-none flex-col rounded py-1.5 pl-7 pr-2 text-[13px] outline-none data-[highlighted]:bg-accent"
                >
                  <SelectPrimitive.ItemIndicator className="absolute left-2 top-2">
                    <Check className="h-3.5 w-3.5" />
                  </SelectPrimitive.ItemIndicator>
                  <SelectPrimitive.ItemText>{title}</SelectPrimitive.ItemText>
                  {desc && <span className="text-[11px] leading-snug text-muted-foreground">{desc}</span>}
                </SelectPrimitive.Item>
                </React.Fragment>
              )
            })}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  )
}
