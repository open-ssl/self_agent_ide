import './lib/monaco'
import './index.css'
import { createRoot } from 'react-dom/client'
import { App } from './App'

// Show a scrollbar only while its area scrolls (and ~1s after), like macOS overlay scrollbars.
const scrollTimers = new WeakMap<Element, ReturnType<typeof setTimeout>>()
document.addEventListener(
  'scroll',
  (e) => {
    const el = e.target instanceof Element ? e.target : document.scrollingElement
    if (!el) return
    el.classList.add('is-scrolling')
    clearTimeout(scrollTimers.get(el))
    scrollTimers.set(el, setTimeout(() => el.classList.remove('is-scrolling'), 1000))
  },
  true
)

createRoot(document.getElementById('root')!).render(<App />)
