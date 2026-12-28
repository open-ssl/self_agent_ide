//go:build windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// platformWindowOptions: Windows uses a normal framed window (native title bar and min/max/close
// buttons), so the renderer needs no custom title bar and no --wails-draggable region.
//
// WebView2 missing (wails v3.1.0, webview_window_windows.go setupChromium): the window creation
// logs "error getting WebView2 version" and returns false; Wails does NOT install the runtime
// or show a dialog. Installing it is the NSIS installer's job (build/windows/installer.nsi).
func platformWindowOptions(o *application.WebviewWindowOptions) {
	o.Frameless = false
	o.Windows = application.WindowsWindow{}
}
