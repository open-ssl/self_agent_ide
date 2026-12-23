// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'

const fs = { copyImage: vi.fn(async () => {}), copyImageData: vi.fn(async () => {}) }
const toast = vi.fn()

vi.stubGlobal('api', { fs })
;(window as unknown as { api: unknown }).api = { fs }

const { copyImage, imageContextMenu } = await import('./attachments')
const { useApp } = await import('@/store/app')

const ev = () => ({ preventDefault() {}, stopPropagation() {}, clientX: 10, clientY: 10 })
const menuItem = () => document.body.querySelector<HTMLElement>('div.fixed')!.firstElementChild as HTMLElement

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  document.body.style.pointerEvents = ''
  useApp.setState({ toast } as never)
  // jsdom has no canvas/image decoding
  vi.stubGlobal('Image', class { src = ''; naturalWidth = 2; naturalHeight = 2; decode = async () => {} })
  HTMLCanvasElement.prototype.getContext = (() => ({ drawImage() {} })) as never
  HTMLCanvasElement.prototype.toDataURL = () => 'data:image/png;base64,AAAA'
})

describe('Copy Image', () => {
  it('before opening: a stored file goes to the native pasteboard', async () => {
    await copyImage({ path: '/p/a.png' })
    expect(fs.copyImage).toHaveBeenCalledWith('/p/a.png')
    expect(toast).toHaveBeenCalledWith('Image copied')
  })

  it('before opening: a preview URL is sent as a PNG data URL', async () => {
    await copyImage({ src: 'blob:x' })
    expect(fs.copyImageData).toHaveBeenCalledWith('data:image/png;base64,AAAA')
  })

  it('reports a failure as an error toast', async () => {
    fs.copyImage.mockRejectedValueOnce(new Error('boom'))
    await copyImage({ path: '/p/a.png' })
    expect(toast).toHaveBeenCalledWith(expect.stringContaining('boom'), 'error')
  })

  it('after opening (dialog sets pointer-events:none on body): the menu is clickable and copies', async () => {
    document.body.style.pointerEvents = 'none' // what an open Radix dialog does
    imageContextMenu(ev(), { src: 'data:image/png;base64,AAAA' })
    const menu = document.body.querySelector<HTMLElement>('div.fixed')!
    expect(menu.style.pointerEvents).toBe('auto')
    menuItem().click()
    await vi.waitFor(() => expect(fs.copyImageData).toHaveBeenCalled())
    expect(document.body.querySelector('div.fixed')).toBeNull()
  })
})
