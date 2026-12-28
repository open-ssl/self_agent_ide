import { useEffect, useState } from 'react'

/** True only when the backend reports dictation support; a missing method means unavailable. */
export async function queryDictationAvailable(): Promise<boolean> {
  try {
    const w = (globalThis as { window?: { api?: { dictationAvailable?: () => Promise<boolean> } } }).window
    return (await w?.api?.dictationAvailable?.()) === true
  } catch {
    return false
  }
}

export function useDictationAvailable(): boolean {
  const [ok, setOk] = useState(false)
  useEffect(() => {
    let live = true
    void queryDictationAvailable().then((v) => live && setOk(v))
    return () => {
      live = false
    }
  }, [])
  return ok
}
