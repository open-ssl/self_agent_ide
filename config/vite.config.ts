// Renderer build for the Wails app: src/renderer → cmd/selfide/dist-web (embedded by main.go).
// Run from the repository root: vite -c config/vite.config.ts
import { resolve } from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const ROOT = resolve(__dirname, '..')

export default defineConfig({
  root: 'src/renderer',
  base: './',
  resolve: { alias: { '@shared': resolve(ROOT, 'src/shared'), '@': resolve(ROOT, 'src/renderer/src') } },
  plugins: [react()],
  css: { postcss: __dirname },
  server: { port: 9245, strictPort: true },
  build: {
    outDir: resolve(ROOT, 'cmd/selfide/dist-web'),
    emptyOutDir: true,
    rollupOptions: { input: { index: resolve(ROOT, 'src/renderer/index.html') } }
  }
})
