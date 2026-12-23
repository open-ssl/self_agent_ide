/** Tiny event bus for cross-panel commands (save, focus composer, new terminal…). */
type Handler = (payload: { spaceId: string; [k: string]: unknown }) => void
const handlers = new Map<string, Set<Handler>>()

export const bus = {
  on(event: string, h: Handler) {
    if (!handlers.has(event)) handlers.set(event, new Set())
    handlers.get(event)!.add(h)
    return () => {
      handlers.get(event)!.delete(h)
    }
  },
  emit(event: string, payload: { spaceId: string; [k: string]: unknown }) {
    handlers.get(event)?.forEach((h) => h(payload))
  }
}
