/// <reference types="vite/client" />
import type { Api } from '@shared/api'

declare global {
  interface Window {
    /** Installed by src/renderer/src/wails/api.ts before the app starts. */
    api: Api
  }
}

export {}
