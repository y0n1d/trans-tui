#!/bin/sh
# argos-translate.sh — Offline translator wrapper for trans-tui (type = "command")
#
# Implements the trans-tui CommandProvider contract using local Argos Translate:
#   - Reads UTF-8 source text from stdin
#   - Reads TRANS_SOURCE_LANG (default "auto") and TRANS_TARGET_LANG (default "zh")
#   - Writes ONLY the translated text to stdout (errors go to stderr)
#
# Environment variables:
#   TRANS_SOURCE_LANG   Source language code (default: "auto"; infers en<->zh)
#   TRANS_TARGET_LANG   Target language code (default: "zh")
#   TRANS_ARGOS_PYTHON  Override path to Python interpreter with argostranslate
#   OMP_NUM_THREADS     OpenMP thread limit (default: 4)
#   CT2_INTER_THREADS   CTranslate2 inter-op thread limit (default: 1)

set -eu

export OMP_NUM_THREADS="${OMP_NUM_THREADS:-4}"
export CT2_INTER_THREADS="${CT2_INTER_THREADS:-1}"
export ARGOS_INTRA_THREADS="${ARGOS_INTRA_THREADS:-$OMP_NUM_THREADS}"
export ARGOS_INTER_THREADS="${ARGOS_INTER_THREADS:-$CT2_INTER_THREADS}"
export ARGOS_CHUNK_TYPE="${ARGOS_CHUNK_TYPE:-MINISBD}"

normalize_lang() {
    _lang="$(printf '%s' "$1" | tr '[:upper:]_' '[:lower:]-' | tr -d '[:space:]')"
    case "$_lang" in
        "")
            printf ''
            ;;
        auto)
            printf 'auto'
            ;;
        zh|zh-*)
            printf 'zh'
            ;;
        en|en-*)
            printf 'en'
            ;;
        *-*)
            printf '%s' "${_lang%%-*}"
            ;;
        *)
            printf '%s' "$_lang"
            ;;
    esac
}

TARGET_LANG="$(normalize_lang "${TRANS_TARGET_LANG:-zh}")"
[ -n "$TARGET_LANG" ] || TARGET_LANG="zh"

SOURCE_LANG="$(normalize_lang "${TRANS_SOURCE_LANG:-auto}")"
if [ -z "$SOURCE_LANG" ] || [ "$SOURCE_LANG" = "auto" ]; then
    case "$TARGET_LANG" in
        en) SOURCE_LANG="zh" ;;
        zh) SOURCE_LANG="en" ;;
        *)
            printf 'argos-translate.sh: cannot infer source language for target "%s"; set TRANS_SOURCE_LANG explicitly\n' "$TARGET_LANG" >&2
            exit 1
            ;;
    esac
fi

DEFAULT_PYTHON="${XDG_DATA_HOME:-$HOME/.local/share}/trans-tui/argos-venv/bin/python3"
ARGOS_PYTHON=""

if [ -n "${TRANS_ARGOS_PYTHON:-}" ]; then
    if [ -x "$TRANS_ARGOS_PYTHON" ]; then
        ARGOS_PYTHON="$TRANS_ARGOS_PYTHON"
    elif command -v "$TRANS_ARGOS_PYTHON" >/dev/null 2>&1; then
        ARGOS_PYTHON="$(command -v "$TRANS_ARGOS_PYTHON")"
    else
        printf 'argos-translate.sh: TRANS_ARGOS_PYTHON is not executable: %s\n' "$TRANS_ARGOS_PYTHON" >&2
        exit 1
    fi
elif [ -x "$DEFAULT_PYTHON" ]; then
    ARGOS_PYTHON="$DEFAULT_PYTHON"
elif command -v argos-translate >/dev/null 2>&1; then
    if [ "$SOURCE_LANG" = "$TARGET_LANG" ]; then
        exec cat
    fi
    exec argos-translate --from-lang "$SOURCE_LANG" --to-lang "$TARGET_LANG"
elif command -v python3 >/dev/null 2>&1; then
    ARGOS_PYTHON="$(command -v python3)"
else
    printf 'argos-translate.sh: argostranslate runtime not found.\n' >&2
    printf 'Install into %s/trans-tui/argos-venv with:\n' "${XDG_DATA_HOME:-$HOME/.local/share}" >&2
    printf '  uv venv --python 3.12 %s/trans-tui/argos-venv\n' "${XDG_DATA_HOME:-$HOME/.local/share}" >&2
    printf '  uv pip install --python %s --torch-backend=cpu argostranslate\n' "$DEFAULT_PYTHON" >&2
    exit 1
fi

exec "$ARGOS_PYTHON" -W ignore -c '
import os
import sys
import warnings

warnings.filterwarnings("ignore")

# Keep fd 1 clean for ONLY the final translation output.
real_stdout_fd = os.dup(1)
devnull_fd = os.open(os.devnull, os.O_WRONLY)
try:
    os.dup2(devnull_fd, 1)
finally:
    os.close(devnull_fd)
sys.stdout = open(os.devnull, "w", encoding="utf-8")

src = sys.argv[1]
tgt = sys.argv[2]
text = sys.stdin.read()

if not text.strip():
    sys.stderr.write("argos-translate.sh: empty input text\n")
    sys.exit(1)

if src == tgt:
    with os.fdopen(real_stdout_fd, "w", encoding="utf-8") as out:
        out.write(text)
    sys.exit(0)

try:
    import argostranslate.translate as argos_translate
except ImportError as exc:
    sys.stderr.write(
        f"argos-translate.sh: argostranslate is not installed ({exc}).\n"
        "Install it into ~/.local/share/trans-tui/argos-venv with:\n"
        "  uv venv --python 3.12 ~/.local/share/trans-tui/argos-venv\n"
        "  uv pip install --python ~/.local/share/trans-tui/argos-venv/bin/python3 --torch-backend=cpu argostranslate\n"
    )
    sys.exit(1)

installed = argos_translate.get_installed_languages()
src_lang = next((lang for lang in installed if lang.code == src), None)
tgt_lang = next((lang for lang in installed if lang.code == tgt), None)
translation = src_lang.get_translation(tgt_lang) if (src_lang and tgt_lang) else None

if translation is None:
    avail = ", ".join(
        f"{lang.code}->{tr.to_lang.code}"
        for lang in installed
        for tr in getattr(lang, "translations_from", [])
        if tr.to_lang.code != lang.code
    ) or "none"
    sys.stderr.write(
        f"argos-translate.sh: Argos Translate language pair {src}->{tgt} is not installed (installed: {avail}).\n"
        "Install it with:\n"
        f"  ~/.local/share/trans-tui/argos-venv/bin/argospm update && "
        f"~/.local/share/trans-tui/argos-venv/bin/argospm install translate-{src}_{tgt}\n"
    )
    sys.exit(1)

try:
    result = translation.translate(text)
except Exception as exc:
    sys.stderr.write(f"argos-translate.sh: translation failed ({src}->{tgt}): {exc}\n")
    sys.exit(1)
with os.fdopen(real_stdout_fd, "w", encoding="utf-8") as out:
    out.write(result)
    if result and not result.endswith("\n"):
        out.write("\n")
' "$SOURCE_LANG" "$TARGET_LANG"
