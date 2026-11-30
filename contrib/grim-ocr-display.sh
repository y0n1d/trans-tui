#!/bin/sh
# grim-ocr-display.sh — Screenshot → OCR → Display (no translation)
#
# Stage 1: slurp + grim (no foot window)
# Stage 2: OCR runs here, before anything is opened: a failed or empty
#          recognition must not flash an empty trans-tui window.
# Stage 3: If trans-tui server is running, send the text directly via IPC.
#          Otherwise open a dedicated footclient window.
#
# Usage: called from Niri keybinding

. "$(dirname "$0")/trans-env.sh"

set -e

WORK_DIR="${XDG_RUNTIME_DIR:-/tmp}/trans-tui"
mkdir -p "$WORK_DIR"
IMG="$(mktemp "$WORK_DIR/screenshot-XXXXXX.png")"
# TEXTFILE carries the OCR result into whatever runs next. It must be a file,
# not an exported variable: a dense screenshot page produces OCR text well
# beyond the ~128 KiB a single argument+environment may hold (E2BIG, exit
# 126), while a file has no size limit. Same lifetime as the screenshot.
TEXTFILE="$(mktemp "$WORK_DIR/ocr-text-XXXXXX")"
trap 'rm -f "$IMG" "$TEXTFILE"' EXIT

# Stage 1: capture region to file (no foot window)
GEOM="$(slurp)" || exit 0  # slurp cancelled → exit silently
grim -g "$GEOM" - > "$IMG"

# Stage 2: OCR before opening anything. trans-ocr reads the file directly
# (no pipe to -). On error it has already printed the reason to stderr; an
# empty result (blank region, nothing recognized) means nothing to display.
trans-ocr "$IMG" > "$TEXTFILE" || exit 1
[ -s "$TEXTFILE" ] || exit 0

# Stage 3: display, reusing the existing TUI if possible. The text is piped
# from the file, so neither the command line nor the environment ever carries
# it: the inner sh -c reads the file itself, which stays correct at any size.
if trans-tui --check-running >/dev/null 2>&1; then
    trans-tui --display < "$TEXTFILE"
else
    footclient -E --override key-bindings.clipboard-copy=none --title=Translate \
        sh -c 'trans-tui --display < "$1"' sh "$TEXTFILE"
fi
