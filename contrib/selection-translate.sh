#!/bin/sh
# selection-translate.sh — Translate primary selection text
#
# If a trans-tui server is already running, pipe selection directly via IPC
# (no new foot window). Otherwise open a dedicated footclient window.
#
# Usage: called from Niri keybinding

. "$(dirname "$0")/trans-env.sh"

set -e

WORK_DIR="${XDG_RUNTIME_DIR:-/tmp}/trans-tui"
mkdir -p "$WORK_DIR"
SEL="$(mktemp "$WORK_DIR/selection-XXXXXX.txt")"
trap 'rm -f "$SEL"' EXIT

if ! wl-paste --primary --type "text/plain;charset=utf-8" --no-newline > "$SEL" 2>/dev/null; then
    wl-paste --primary --type "text/plain" --no-newline > "$SEL" 2>/dev/null || exit 0
fi
[ -s "$SEL" ] || exit 0

if trans-tui --check-running >/dev/null 2>&1; then
    trans-tui < "$SEL"
else
    footclient -E --override key-bindings.clipboard-copy=none --title=Translate \
        sh -c 'trans-tui < "$1"' sh "$SEL"
fi
