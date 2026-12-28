#!/bin/sh
# Publishes a GitHub release: builds the DMG, tags v<version> (version from build/wails/Info.plist)
# and uploads the DMG with gh. Refuses on a dirty tree, an existing tag or a missing gh login.
# SKIP_TESTS=1 skips the tests; NOTES="text" sets the release notes (default: generated).
set -eu
cd "$(dirname "$0")/.."
VERSION=$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' build/wails/Info.plist)
TAG="v$VERSION"
command -v gh >/dev/null || { echo "gh is not installed" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh is not logged in: run gh auth login" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "working tree is not clean: commit or stash first" >&2; exit 1; }
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null || git ls-remote --exit-code --tags origin "$TAG" >/dev/null 2>&1; then
  echo "tag $TAG already exists: bump CFBundleShortVersionString in build/wails/Info.plist" >&2; exit 1
fi
[ -n "${SKIP_TESTS:-}" ] || make test
make build ai-helper
DMG=$(./scripts/wails-package.sh | tail -1)
[ -f "$DMG" ] || { echo "no DMG produced: $DMG" >&2; exit 1; }
# Windows artifacts (same version, read from Info.plist by the script): installer or zip fallback.
make windows
WIN="dist-windows/SelfIDE-Setup.exe"; [ -f "$WIN" ] || WIN="dist-windows/SelfIDE-windows-x64.zip"
[ -f "$WIN" ] || { echo "no Windows artifact produced" >&2; exit 1; }
git tag -a "$TAG" -m "Self IDE $VERSION"
git push origin "$(git rev-parse --abbrev-ref HEAD)" "$TAG"
if [ -n "${NOTES:-}" ]; then gh release create "$TAG" "$DMG" "$WIN" --title "Self IDE $VERSION" --notes "$NOTES"
else gh release create "$TAG" "$DMG" "$WIN" --title "Self IDE $VERSION" --generate-notes; fi
echo "released $TAG"
