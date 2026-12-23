package agent

import "selfide/internal/claude"

// GUI views: background = a headless browser, nothing on screen (the default); live = DeskDive on
// the real screen while the user watches.
const (
	guiBackground = "background"
	guiLive       = "live"
)

// ApplyGUIView fixes the GUI view of one turn. It is a manual switch: the composer's choice (view)
// is used as it is; without one the mode's setting applies, and the default is background.
func ApplyGUIView(md claude.Mode, view string) claude.Mode {
	if !md.GUI {
		return md
	}
	switch {
	case view == guiLive || view == guiBackground:
		md.GUIView = view
	case md.GUIView == guiLive:
		md.GUIView = guiLive
	default:
		md.GUIView = guiBackground
	}
	return md
}
