#!/bin/sh
# input-translate.sh — Open input translation window
#
# If a trans-tui server is already running, send -i directly via IPC
# (no new foot window). Otherwise open a dedicated footclient window.
#
# Usage: called from Niri keybinding

. "$(dirname "$0")/trans-env.sh"

set -e

WORK_DIR="${XDG_RUNTIME_DIR:-/tmp}/trans-tui"
mkdir -p "$WORK_DIR"
ERRFILE="$(mktemp "$WORK_DIR/err-XXXXXX.txt")"
cleanup() { rm -f "$ERRFILE"; }
trap cleanup EXIT
trap 'cleanup; trap - EXIT INT; kill -INT $$' INT
trap 'cleanup; trap - EXIT TERM; kill -TERM $$' TERM
trap 'cleanup; trap - EXIT HUP; kill -HUP $$' HUP

if trans-tui --check-running >/dev/null 2>&1; then
    if ! trans-tui -i >/dev/null 2>"$ERRFILE"; then
        notify_err "Input mode failed" "$(cat "$ERRFILE")"
        exit 1
    fi
    exit 0
fi

# Release Ctrl+Shift+C only in this dedicated trans-tui footclient window.
# Normal foot windows keep their configured clipboard-copy binding unchanged.
if ! footclient -E --override key-bindings.clipboard-copy=none --title=Translate \
    sh -c 'trans-tui -i' 2>"$ERRFILE"; then
    notify_err "Failed to launch trans-tui" "$(cat "$ERRFILE")"
    exit 1
fi
