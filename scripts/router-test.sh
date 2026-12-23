#!/bin/bash
# Router backtest: routing and effort of every mode, from the config in ~/.self_ide (read at run time).
# Prints the table; exits non-zero when any check fails (make dmg stops then).
set -o pipefail
export CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 MACOSX_DEPLOYMENT_TARGET=12.0
ROUTER_BACKTEST=1 go test ./internal/agent -run TestRouterBacktest -count=1 -v 2>&1 |
  grep -v -E '^(ld: |# |=== RUN)|warning:|note:|^[[:space:]]+\^'
