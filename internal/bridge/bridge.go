// Package bridge: a channel-name RPC layer ("ns.method" handlers), so the
// renderer keeps calling api.ns.method(...) unchanged. Errors become rejections; panics are
// recovered — the backend must never crash.
package bridge

import (
	"encoding/json"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
)

type Args []json.RawMessage

type Handler func(a Args) (any, error)

type Registry struct{ handlers map[string]Handler }

func NewRegistry() *Registry { return &Registry{handlers: map[string]Handler{}} }

func (r *Registry) Handle(channel string, h Handler) { r.handlers[channel] = h }

func (r *Registry) Invoke(channel string, args Args) (res any, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("[bridge] panic in %s: %v\n%s", channel, p, debug.Stack())
			err = fmt.Errorf("%s: internal error: %v", channel, p)
		}
	}()
	h, ok := r.handlers[channel]
	if !ok {
		return nil, fmt.Errorf("Unknown channel %s", channel)
	}
	return h(args)
}

// Arg decodes argument i into T. Missing/null → zero value (optional args).
func Arg[T any](a Args, i int) (T, error) {
	var v T
	if i >= len(a) || string(a[i]) == "null" {
		return v, nil
	}
	if err := json.Unmarshal(a[i], &v); err != nil {
		return v, fmt.Errorf("argument %d: %w", i+1, err)
	}
	return v, nil
}

// AbsPath decodes a required absolute path argument.
func AbsPath(a Args, i int) (string, error) {
	p, err := Arg[string](a, i)
	if err == nil && !strings.HasPrefix(p, "/") {
		err = fmt.Errorf("argument %d: expected absolute path", i+1)
	}
	return p, err
}

// NonEmpty decodes a required non-empty string argument.
func NonEmpty(a Args, i int) (string, error) {
	s, err := Arg[string](a, i)
	if err == nil && s == "" {
		err = fmt.Errorf("argument %d: must not be empty", i+1)
	}
	return s, err
}
