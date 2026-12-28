//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// platformWindowOptions: nothing extra off Windows (macOS hidden-inset title bar is set in main.go).
func platformWindowOptions(*application.WebviewWindowOptions) {}
