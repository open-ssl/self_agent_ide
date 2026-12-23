import { resolve } from 'node:path'
import { defineConfig } from 'vitest/config'
const ROOT = resolve(__dirname, '..')
export default defineConfig({
  resolve: { alias: { '@': resolve(ROOT, 'src/renderer/src'), '@shared': resolve(ROOT, 'src/shared') } },
  root: ROOT,
  test: { include: ['tests/**/*.test.ts', 'src/renderer/src/**/*.test.ts', 'src/shared/**/*.test.ts'], environment: 'node' }
})
