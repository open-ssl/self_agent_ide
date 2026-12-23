// Wails entry: install window.api before any module reads it, then start the app.
import './api'
import '../main'

// An Escape nobody in the page handled goes to macOS, which takes the window out of full screen.
// Mark it handled at the very end of bubbling, after dialogs and menus had their turn.
window.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') e.preventDefault()
})
