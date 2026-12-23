import type { Integration } from '@shared/types'

/** The backend may send null for empty lists/objects (Go nil slices); the UI needs real ones. */
export function normalizeIntegration(i: Partial<Integration> & { id: string }): Integration {
  const t = (i.triggers ?? {}) as Partial<Integration['triggers']>
  return {
    ...i,
    id: i.id,
    label: i.label ?? i.id,
    summary: i.summary ?? '',
    policy: i.policy ?? 'always',
    server: i.server ?? {},
    tools: i.tools ?? [],
    triggers: { keywords: t.keywords ?? [], urls: t.urls ?? [], files: t.files ?? [] }
  } as Integration
}
