#!/bin/sh
# Installs dist-wails/Self IDE.app into /Applications: quits the running app, moves the old bundle
# to the Trash, copies the new one in and starts it. The work runs in a detached session, so it
# survives the app quitting even when `make dmg` runs in the IDE's own terminal.
# Log: dist-wails/install.log.
set -eu
cd "$(dirname "$0")/.."
SRC="$PWD/dist-wails/Self IDE.app"
LOG="$PWD/dist-wails/install.log"
[ -d "$SRC" ] || { echo "no build at $SRC: run make dmg" >&2; exit 1; }

# The steps get SRC as $1; every other path is fixed.
STEPS='
set -u
SRC=$1
DEST="/Applications/Self IDE.app"
PROC="Self IDE.app/Contents/MacOS/Self IDE"
echo "== $(date "+%F %T") install $SRC"
if pgrep -f "$PROC" >/dev/null; then
  osascript -e "tell application id \"dev.self-ide.app\" to quit" || true
  i=0
  while pgrep -f "$PROC" >/dev/null && [ $i -lt 30 ]; do sleep 0.5; i=$((i+1)); done
  pkill -TERM -f "$PROC" 2>/dev/null || true
  sleep 1
  pkill -KILL -f "$PROC" 2>/dev/null || true
fi
if [ -d "$DEST" ]; then
  mv "$DEST" "$HOME/.Trash/Self IDE $(date +%Y%m%d-%H%M%S).app" || { echo "cannot move the old app to the Trash"; exit 1; }
fi
ditto "$SRC" "$DEST" || { echo "copy failed"; exit 1; }
xattr -dr com.apple.quarantine "$DEST" 2>/dev/null || true
open "$DEST" && echo "installed and started"
'

# Detach: double fork + new session, no controlling terminal.
python3 -c 'import os,sys
if os.fork(): sys.exit(0)
os.setsid()
if os.fork(): sys.exit(0)
log=open(sys.argv[3],"a"); os.dup2(log.fileno(),1); os.dup2(log.fileno(),2)
os.execvp("sh",["sh","-c",sys.argv[1],"install",sys.argv[2]])' "$STEPS" "$SRC" "$LOG"
echo "Installing into /Applications in the background (the app restarts); log: $LOG"
