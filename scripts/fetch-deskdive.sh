#!/bin/sh
# Downloads the pinned DeskDive release into bin/deskdive (checksum-verified). Idempotent.
# GUI mode drives the desktop through it (see internal/workspaces/deskdive.go).
set -eu
cd "$(dirname "$0")/.."
VERSION="${DESKDIVE_VERSION:-v0.4.1}"
case "$(uname -m)" in
  arm64) TARGET=aarch64-apple-darwin ;;
  x86_64) TARGET=x86_64-apple-darwin ;;
  *) echo "deskdive: unsupported arch $(uname -m)" >&2; exit 1 ;;
esac
DEST=bin/deskdive
# Fork build with the unattended --auto mode (open-ssl/DeskDive, branch auto-mode):
# `cargo build --release` there, then this script copies it over the pinned release.
LOCAL="${DESKDIVE_LOCAL_BIN:-$HOME/Desktop/dev_archive/DeskDive/target/release/deskdive}"
if [ -x "$LOCAL" ] && [ "${DESKDIVE_USE_RELEASE:-}" != 1 ]; then
  mkdir -p bin
  cp "$LOCAL" "$DEST"
  chmod +x "$DEST"
  rm -f bin/.deskdive-version
  echo "deskdive: using local fork build $LOCAL" >&2
  exit 0
fi
STAMP=bin/.deskdive-version
if [ -x "$DEST" ] && [ "$(cat "$STAMP" 2>/dev/null)" = "$VERSION-$TARGET" ]; then exit 0; fi
ARCHIVE="deskdive-$TARGET.tar.gz"
BASE="https://github.com/lymvista/DeskDive/releases/download/$VERSION"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
curl -fsSL -o "$TMP/$ARCHIVE" "$BASE/$ARCHIVE"
curl -fsSL -o "$TMP/SHA256SUMS" "$BASE/SHA256SUMS"
(cd "$TMP" && grep " $ARCHIVE\$" SHA256SUMS | shasum -a 256 -c -) >&2
mkdir -p bin "$TMP/x"
tar -xzf "$TMP/$ARCHIVE" -C "$TMP/x" deskdive
mv "$TMP/x/deskdive" "$DEST"
chmod +x "$DEST"
echo "$VERSION-$TARGET" > "$STAMP"
echo "deskdive $VERSION installed to $DEST" >&2
