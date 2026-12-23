package main

import (
	"encoding/json"

	"github.com/wailsapp/wails/v3/pkg/application"

	"selfide/internal/bridge"
)

// Bridge is the only bound service: the renderer calls main.Bridge.Invoke("ns.method", args).
type Bridge struct {
	reg *bridge.Registry
	win *application.WebviewWindow
}

func (b *Bridge) Invoke(channel string, args []json.RawMessage) (any, error) {
	return b.reg.Invoke(channel, args)
}
