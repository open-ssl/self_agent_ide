#!/bin/sh
# Cross-builds Windows x64 artifacts into dist-windows/. The UI must already be built (make windows does it).
#   SelfIDE.exe              always
#   SelfIDE-Setup.exe        if makensis is on PATH (brew install makensis); printed last
#   SelfIDE-windows-x64.zip  fallback without makensis; printed last
# GUI mode (DeskDive) is not shipped on Windows. Version comes from build/wails/Info.plist.
set -eu
cd "$(dirname "$0")/.."
VERSION=$(sed -n 's/.*CFBundleShortVersionString<\/key><string>\(.*\)<\/string>.*/\1/p' build/wails/Info.plist | head -1)
[ -n "$VERSION" ] || { echo "cannot read version from build/wails/Info.plist" >&2; exit 1; }
OUT=dist-windows
rm -rf "$OUT"; mkdir -p "$OUT"

# icon.ico is committed (256px PNG-in-ICO made from build/icon.png). Manual step if it is lost:
# sips -z 256 256 build/icon.png --out /tmp/i.png, then wrap it into an .ico (any png2ico tool).
[ -f build/windows/icon.ico ] || echo "note: build/windows/icon.ico is missing: installer will fail" >&2

# Optional exe resources (manifest, icon, version) via a pinned pure-Go tool; skipped if it cannot run.
SYSO=cmd/selfide/resource_windows_amd64.syso
trap 'rm -f "$SYSO"' EXIT
MAJ=$(echo "$VERSION" | cut -d. -f1); MIN=$(echo "$VERSION" | cut -d. -f2); PAT=$(echo "$VERSION" | cut -d. -f3)
VI="$OUT/versioninfo.json"
printf '%s\n' \
  "{\"FixedFileInfo\":{\"FileVersion\":{\"Major\":$MAJ,\"Minor\":$MIN,\"Patch\":${PAT:-0},\"Build\":0}," \
  "\"ProductVersion\":{\"Major\":$MAJ,\"Minor\":$MIN,\"Patch\":${PAT:-0},\"Build\":0}}," \
  "\"StringFileInfo\":{\"ProductName\":\"Self IDE\",\"FileDescription\":\"Self IDE\",\"ProductVersion\":\"$VERSION\",\"FileVersion\":\"$VERSION\"}," \
  "\"IconPath\":\"$PWD/build/windows/icon.ico\",\"ManifestPath\":\"$PWD/build/windows/app.manifest\"}" > "$VI"
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.4.1 -64 -o "$SYSO" "$VI" \
  || { echo "note: exe resources not embedded (goversioninfo failed)" >&2; rm -f "$SYSO"; }
rm -f "$VI"

GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -trimpath -ldflags="-w -s -H windowsgui" -o "$OUT/SelfIDE.exe" ./cmd/selfide

if command -v makensis >/dev/null; then
  makensis -V2 -DVERSION="$VERSION" -DSRCDIR="$PWD/$OUT" -DOUTFILE="$PWD/$OUT/SelfIDE-Setup.exe" build/windows/installer.nsi >&2
  echo "$OUT/SelfIDE-Setup.exe"
else
  echo "note: makensis not found (brew install makensis): producing a zip instead of an installer" >&2
  ( cd "$OUT" && zip -q SelfIDE-windows-x64.zip SelfIDE.exe )
  echo "$OUT/SelfIDE-windows-x64.zip"
fi
