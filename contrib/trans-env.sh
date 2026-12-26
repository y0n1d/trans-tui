#!/bin/sh
# trans-env.sh — Shared environment and helpers for trans-tui Wayland scripts.
#
# Provides:
#   1. POSIX-safe PATH including ~/go/bin (where trans-tui / trans-ocr are installed)
#   2. Optional POSIX env file at ${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/env
#      (define API keys or proxy vars there; existing user proxy env vars are
#      never clobbered)
#   3. notify_err() helper for surfacing errors from compositor keybindings
#
# Usage: source this file at the top of each helper script.
#   . "$(dirname "$0")/trans-env.sh"

# Ensure ~/go/bin is in PATH without duplicating it.
case ":$PATH:" in
    *":$HOME/go/bin:"*) ;;
    *) PATH="$HOME/go/bin:$PATH" ;;
esac
export PATH

# Optionally load user-defined POSIX sh environment variables (API keys, proxy
# settings, etc.). Never log, print, or commit secret values.
_trans_env_file="${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/env"
if [ -r "$_trans_env_file" ]; then
    . "$_trans_env_file"
fi
unset _trans_env_file

# notify_err prints an error to stderr and shows a desktop notification when
# notify-send is installed so compositor keybinding failures are not silently
# swallowed.
notify_err() {
    if [ $# -ge 2 ] && [ -n "$2" ]; then
        printf '%s: %s\n' "$1" "$2" >&2
        if command -v notify-send >/dev/null 2>&1; then
            notify-send -u normal -a "trans-tui" -- "$1" "$2" >/dev/null 2>&1 || true
        fi
    else
        printf 'trans-tui: %s\n' "${1:-command failed}" >&2
        if command -v notify-send >/dev/null 2>&1; then
            notify-send -u normal -a "trans-tui" -- "trans-tui" "${1:-command failed}" >/dev/null 2>&1 || true
        fi
    fi
}
