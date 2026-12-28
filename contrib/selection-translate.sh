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
ERRFILE="$(mktemp "$WORK_DIR/err-XXXXXX.txt")"
cleanup() { rm -f "$SEL" "$ERRFILE"; }
trap cleanup EXIT
trap 'cleanup; trap - EXIT INT; kill -INT $$' INT
trap 'cleanup; trap - EXIT TERM; kill -TERM $$' TERM
trap 'cleanup; trap - EXIT HUP; kill -HUP $$' HUP

if ! wl-paste --primary --type "text/plain;charset=utf-8" --no-newline > "$SEL" 2>/dev/null; then
    wl-paste --primary --type "text/plain" --no-newline > "$SEL" 2>/dev/null || exit 0
fi
[ -s "$SEL" ] || exit 0

if trans-tui --check-running >/dev/null 2>&1; then
    if ! trans-tui --no-directives < "$SEL" >/dev/null 2>"$ERRFILE"; then
        notify_err "Selection translate failed" "$(cat "$ERRFILE")"
        exit 1
    fi
else
    if ! footclient -E --override key-bindings.clipboard-copy=none --title=Translate \
        sh -c 'trans-tui --no-directives < "$1"' sh "$SEL" 2>"$ERRFILE"; then
        notify_err "Failed to launch trans-tui" "$(cat "$ERRFILE")"
        exit 1
    fi
fi
