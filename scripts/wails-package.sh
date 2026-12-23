#!/bin/sh
# Packages the Wails build into dist-wails/Self IDE.app and a DMG (ad-hoc signed).
set -eu
cd "$(dirname "$0")/.."
OUT=dist-wails
APP="$OUT/Self IDE.app"
VERSION=$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' build/wails/Info.plist)

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp bin/selfide "$APP/Contents/MacOS/Self IDE"
if [ -x bin/deskdive ]; then cp bin/deskdive "$APP/Contents/MacOS/deskdive"; else echo "warning: bin/deskdive missing, GUI mode will not work (make deskdive)" >&2; fi
cp build/wails/Info.plist "$APP/Contents/Info.plist"
cp build/icon.icns "$APP/Contents/Resources/icon.icns"
HELPER=native/ai-helper/.build/release/ai-helper
if [ -x "$HELPER" ]; then cp "$HELPER" "$APP/Contents/Resources/ai-helper"; fi
# A stable identity keeps the macOS privacy grants (Screen Recording, Accessibility) across rebuilds;
# ad-hoc signing changes the code hash every build and macOS then forgets them.
SIGN_ID="${SIGN_ID:-Self IDE Local}"
if security find-identity -p codesigning | grep -q "\"$SIGN_ID\""; then
  codesign --force --deep --sign "$SIGN_ID" "$APP"
else
  echo "warning: no '$SIGN_ID' signing identity, using ad-hoc (privacy grants reset every build)" >&2
  codesign --force --deep --sign - "$APP"
fi

DMG="$OUT/Self IDE-$VERSION-arm64.dmg"
STAGE=$(mktemp -d)
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
rm -f "$DMG"
hdiutil create -volname "Self IDE" -srcfolder "$STAGE" -ov -format UDZO "$DMG" >/dev/null
rm -rf "$STAGE"
echo "$DMG"
