#!/bin/sh
# setup-argos.sh — Idempotent offline Argos Translate (en <-> zh) installer for trans-tui
#
# Sets up a local, CPU-only Argos Translate runtime with MiniSBD sentence
# boundary detection, installs the trans-tui command-provider wrapper script,
# and verifies 100% offline bidirectional (en <-> zh) translation.
#
# Usage:
#   ./contrib/setup-argos.sh [--upgrade] [-h|--help]
#
# Options:
#   --upgrade   Reinstall/upgrade argostranslate inside the venv even if present
#   -h, --help  Show this help message and exit
#
# Paths:
#   Venv:     ${XDG_DATA_HOME:-$HOME/.local/share}/trans-tui/argos-venv
#   Wrapper:  ${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/scripts/argos-translate.sh
#
# Notes:
#   - Never reads, creates, or modifies config.toml.
#   - Inherits HTTP_PROXY / HTTPS_PROXY / NO_PROXY from the caller environment.

set -eu

UPGRADE=0
TMP_DIR=""
STAGE_FILE=""

usage() {
    cat <<'EOF'
Usage: setup-argos.sh [--upgrade] [-h|--help]

Idempotently sets up local offline Argos Translate (en <-> zh) for trans-tui:
  1. Creates a Python 3.12 venv at ${XDG_DATA_HOME:-$HOME/.local/share}/trans-tui/argos-venv
     (via uv with --torch-backend=cpu, or python3.12 with the PyTorch CPU index)
  2. Installs missing en->zh and zh->en Argos language packages
  3. Warms up MiniSBD (ARGOS_CHUNK_TYPE=MINISBD) and verifies en.onnx & zh-hans.onnx on disk
  4. Installs contrib/argos-translate.sh to
     ${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/scripts/argos-translate.sh (mode 0755)
     without modifying config.toml
  5. Runs a 100% offline bidirectional self-check against the installed wrapper
  6. Prints a ready-to-paste [provider.fallback] TOML snippet

Options:
  --upgrade   Upgrade/reinstall argostranslate in the existing venv
  -h, --help  Show this help message and exit
EOF
}

log() {
    printf '[setup-argos] %s\n' "$*"
}

warn() {
    printf '[setup-argos] WARNING: %s\n' "$*" >&2
}

die() {
    printf '[setup-argos] ERROR: %s\n' "$*" >&2
    exit 1
}

cleanup() {
    if [ -n "${STAGE_FILE:-}" ]; then
        rm -f "$STAGE_FILE"
    fi
    if [ -n "${TMP_DIR:-}" ]; then
        rm -rf "$TMP_DIR"
    fi
}

trap cleanup EXIT
trap 'cleanup; trap - EXIT INT; kill -INT $$' INT
trap 'cleanup; trap - EXIT TERM; kill -TERM $$' TERM
trap 'cleanup; trap - EXIT HUP; kill -HUP $$' HUP

while [ $# -gt 0 ]; do
    case "$1" in
        --upgrade)
            UPGRADE=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        --)
            shift
            break
            ;;
        *)
            printf 'setup-argos.sh: unknown option: %s\n\n' "$1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

if [ $# -gt 0 ]; then
    printf 'setup-argos.sh: unexpected positional argument: %s\n\n' "$1" >&2
    usage >&2
    exit 2
fi

[ -n "${HOME:-}" ] || die "HOME is not set"

SCRIPT_DIR="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)"
SRC_SCRIPT="$SCRIPT_DIR/argos-translate.sh"
[ -r "$SRC_SCRIPT" ] || die "sibling wrapper script not found or unreadable: $SRC_SCRIPT"

HOME_DIR="${HOME%/}"
[ -n "$HOME_DIR" ] || HOME_DIR="/"
DATA_HOME="${XDG_DATA_HOME:-$HOME_DIR/.local/share}"
CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME_DIR/.config}"
case "$DATA_HOME" in */) [ "$DATA_HOME" = "/" ] || DATA_HOME="${DATA_HOME%/}" ;; esac
case "$CONFIG_HOME" in */) [ "$CONFIG_HOME" = "/" ] || CONFIG_HOME="${CONFIG_HOME%/}" ;; esac
VENV_DIR="$DATA_HOME/trans-tui/argos-venv"
VENV_PYTHON="$VENV_DIR/bin/python3"
INSTALL_DIR="$CONFIG_HOME/trans-tui/scripts"
INSTALL_SCRIPT="$INSTALL_DIR/argos-translate.sh"

venv_ready() {
    [ -x "$VENV_PYTHON" ] && "$VENV_PYTHON" -W ignore -c '
import argostranslate
import argostranslate.package
import argostranslate.sbd
import argostranslate.translate
import minisbd
' >/dev/null 2>&1
}

check_existing_venv_python() {
    if [ -x "$VENV_PYTHON" ]; then
        _venv_py_ver="$("$VENV_PYTHON" -W ignore -c 'import sys; print(f"{sys.version_info.major}.{sys.version_info.minor}")' 2>/dev/null || printf 'unknown')"
        if [ "$_venv_py_ver" != "3.12" ]; then
            die "existing venv at $VENV_DIR uses Python $_venv_py_ver (expected 3.12). Remove it with: rm -rf \"$VENV_DIR\" and re-run."
        fi
    fi
}

# ---------------------------------------------------------------------------
# 1. Create Python 3.12 venv and install argostranslate (CPU-only PyTorch)
# ---------------------------------------------------------------------------
if [ "$UPGRADE" -eq 0 ] && venv_ready; then
    log "Python venv already ready: $VENV_DIR (pass --upgrade to upgrade packages)"
else
    check_existing_venv_python
    mkdir -p "$DATA_HOME/trans-tui"
    if command -v uv >/dev/null 2>&1; then
        if [ ! -x "$VENV_PYTHON" ]; then
            log "Creating Python 3.12 venv with uv: $VENV_DIR"
            uv venv --python 3.12 "$VENV_DIR"
        else
            log "Reusing existing venv with uv: $VENV_DIR"
        fi

        if uv pip install --help 2>&1 | grep -q -- '--torch-backend'; then
            log "Installing argostranslate via uv (--torch-backend=cpu)..."
            if [ "$UPGRADE" -eq 1 ]; then
                uv pip install --python "$VENV_PYTHON" --upgrade --torch-backend=cpu argostranslate
            else
                uv pip install --python "$VENV_PYTHON" --torch-backend=cpu argostranslate
            fi
        else
            log "Installing argostranslate via uv (PyTorch CPU wheel index fallback)..."
            if [ "$UPGRADE" -eq 1 ]; then
                uv pip install --python "$VENV_PYTHON" --upgrade \
                    --extra-index-url https://download.pytorch.org/whl/cpu argostranslate
            else
                uv pip install --python "$VENV_PYTHON" \
                    --extra-index-url https://download.pytorch.org/whl/cpu argostranslate
            fi
        fi
    elif command -v python3.12 >/dev/null 2>&1; then
        if [ ! -x "$VENV_PYTHON" ]; then
            log "Creating Python 3.12 venv with python3.12: $VENV_DIR"
            python3.12 -m venv "$VENV_DIR"
        else
            log "Reusing existing venv with python3.12: $VENV_DIR"
        fi

        if ! "$VENV_PYTHON" -m pip --version >/dev/null 2>&1; then
            "$VENV_PYTHON" -m ensurepip --upgrade >/dev/null 2>&1 || \
                die "pip is unavailable in $VENV_DIR; install uv or python3.12-venv/pip and re-run"
        fi

        log "Installing argostranslate via pip (PyTorch CPU wheel index)..."
        if [ "$UPGRADE" -eq 1 ]; then
            "$VENV_PYTHON" -m pip install --upgrade \
                --extra-index-url https://download.pytorch.org/whl/cpu argostranslate
        else
            "$VENV_PYTHON" -m pip install \
                --extra-index-url https://download.pytorch.org/whl/cpu argostranslate
        fi
    else
        cat >&2 <<'EOF'
[setup-argos] ERROR: Neither `uv` nor `python3.12` was found in PATH.

Argos Translate requires Python 3.12 for reliable prebuilt binary wheels
(system python3 such as 3.14 is intentionally not used automatically).

Install `uv` (recommended — manages Python 3.12 automatically):
  Arch Linux:  sudo pacman -S uv
  Generic:     curl -LsSf https://astral.sh/uv/install.sh | sh

Or install `python3.12` (with venv & pip) and re-run this script.
EOF
        exit 1
    fi

    venv_ready || die "argostranslate and minisbd failed to import from $VENV_PYTHON after installation"
fi

# ---------------------------------------------------------------------------
# 2. Idempotently install en->zh and zh->en language packages
# ---------------------------------------------------------------------------
log "Checking Argos language packages (en->zh, zh->en)..."
"$VENV_PYTHON" -W ignore -c '
import sys
from argostranslate import package, translate

required = [("en", "zh"), ("zh", "en")]
installed = {(p.from_code, p.to_code) for p in package.get_installed_packages()}
missing = [pair for pair in required if pair not in installed]

if not missing:
    print("[setup-argos] Language packages already installed: en->zh, zh->en")
else:
    labels = ", ".join(f"{s}->{t}" for s, t in missing)
    print(f"[setup-argos] Updating package index and installing missing pairs: {labels}")
    package.update_package_index()
    available = package.get_available_packages()

    for src, tgt in missing:
        matches = [p for p in available if p.from_code == src and p.to_code == tgt]
        if not matches:
            sys.stderr.write(f"[setup-argos] ERROR: package {src}->{tgt} not found in Argos index\n")
            sys.exit(1)
        try:
            pkg = max(matches, key=lambda p: p.package_version)
        except Exception:
            pkg = matches[0]
        ver = getattr(pkg, "package_version", "unknown")
        print(f"[setup-argos] Downloading {src}->{tgt} ({ver})...")
        download_path = pkg.download()
        package.install_from_path(download_path)
        print(f"[setup-argos] Installed {src}->{tgt}")

# Verify both translation paths resolve locally.
langs = translate.get_installed_languages()
for src, tgt in required:
    src_lang = next((l for l in langs if l.code == src), None)
    tgt_lang = next((l for l in langs if l.code == tgt), None)
    tr = src_lang.get_translation(tgt_lang) if (src_lang and tgt_lang) else None
    if tr is None:
        sys.stderr.write(f"[setup-argos] ERROR: translation pair {src}->{tgt} is unavailable after install\n")
        sys.exit(1)
'

# ---------------------------------------------------------------------------
# 3. Warm up MiniSBD (ARGOS_CHUNK_TYPE=MINISBD) and verify ONNX models on disk
# ---------------------------------------------------------------------------
log "Warming up MiniSBD sentence boundary models (en.onnx, zh-hans.onnx)..."
OMP_NUM_THREADS="${OMP_NUM_THREADS:-4}" \
CT2_INTER_THREADS="${CT2_INTER_THREADS:-1}" \
ARGOS_INTRA_THREADS="${ARGOS_INTRA_THREADS:-${OMP_NUM_THREADS:-4}}" \
ARGOS_INTER_THREADS="${ARGOS_INTER_THREADS:-${CT2_INTER_THREADS:-1}}" \
ARGOS_CHUNK_TYPE=MINISBD \
"$VENV_PYTHON" -W ignore -c '
import sys
from pathlib import Path
from argostranslate import sbd, settings, translate
from minisbd import models as minisbd_models

samples = [
    ("en", "zh", "Hello world. This is an offline translation warm-up."),
    ("zh", "en", "你好世界。这是一个离线翻译预热测试。"),
]

langs = translate.get_installed_languages()
for src, tgt, text in samples:
    src_lang = next((l for l in langs if l.code == src), None)
    tgt_lang = next((l for l in langs if l.code == tgt), None)
    tr = src_lang.get_translation(tgt_lang) if (src_lang and tgt_lang) else None
    if tr is None:
        sys.stderr.write(f"[setup-argos] ERROR: missing translation pair {src}->{tgt}\n")
        sys.exit(1)
    out = tr.translate(text).strip()
    if not out:
        sys.stderr.write(f"[setup-argos] ERROR: empty warm-up translation for {src}->{tgt}\n")
        sys.exit(1)

candidate_dirs = []
for raw in (
    getattr(minisbd_models, "cache_dir", None),
    Path(settings.data_dir) / "minisbd",
    getattr(settings, "package_data_dir", None),
    Path.home() / ".cache" / "minisbd",
):
    if not raw:
        continue
    p = Path(raw)
    if p.exists() and p not in candidate_dirs:
        candidate_dirs.append(p)

def find_onnx(filename):
    for d in candidate_dirs:
        direct = d / filename
        if direct.is_file() and direct.stat().st_size > 0:
            return direct
    for d in candidate_dirs:
        for match in d.rglob(filename):
            if match.is_file() and match.stat().st_size > 0:
                return match
    return None

missing = []
for fname in ("en.onnx", "zh-hans.onnx"):
    found = find_onnx(fname)
    if found is None:
        missing.append(fname)
    else:
        size = found.stat().st_size
        print(f"[setup-argos] Verified MiniSBD model: {found} ({size} bytes)")

if missing:
    searched = ", ".join(str(d) for d in candidate_dirs) or "(none)"
    missing_str = ", ".join(missing)
    sys.stderr.write(
        f"[setup-argos] ERROR: missing MiniSBD model file(s): {missing_str} "
        f"(searched: {searched})\n"
    )
    sys.exit(1)
'

# ---------------------------------------------------------------------------
# 4. Atomically install contrib/argos-translate.sh (0755); never touch config.toml
# ---------------------------------------------------------------------------
mkdir -p "$INSTALL_DIR"
INSTALL_DIR_REAL="$(CDPATH='' cd -- "$INSTALL_DIR" && pwd -P)"

if [ "$SRC_SCRIPT" = "$INSTALL_DIR_REAL/argos-translate.sh" ]; then
    chmod 0755 "$INSTALL_SCRIPT"
    log "Wrapper script already in place: $INSTALL_SCRIPT"
elif [ -f "$INSTALL_SCRIPT" ] && cmp -s "$SRC_SCRIPT" "$INSTALL_SCRIPT"; then
    chmod 0755 "$INSTALL_SCRIPT"
    log "Wrapper script already up to date (mode 0755): $INSTALL_SCRIPT"
else
    if [ -e "$INSTALL_SCRIPT" ]; then
        _install_verb="Updated"
    else
        _install_verb="Installed"
    fi
    STAGE_FILE="$(mktemp "$INSTALL_DIR/.argos-translate.sh.XXXXXX")"
    cp "$SRC_SCRIPT" "$STAGE_FILE"
    chmod 0755 "$STAGE_FILE"
    mv -f "$STAGE_FILE" "$INSTALL_SCRIPT"
    STAGE_FILE=""
    log "$_install_verb wrapper script (mode 0755): $INSTALL_SCRIPT"
fi

log "Note: $CONFIG_HOME/trans-tui/config.toml was not modified."

# ---------------------------------------------------------------------------
# 5. 100% offline bidirectional self-check via the installed wrapper
# ---------------------------------------------------------------------------
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/setup-argos-XXXXXX")"

cat > "$TMP_DIR/sitecustomize.py" <<'EOF'
import socket

_orig_socket = socket.socket


class _OfflineSocket(_orig_socket):
    def connect(self, *args, **kwargs):
        if self.family in (socket.AF_INET, socket.AF_INET6):
            raise OSError("network disabled during offline self-check")
        return super().connect(*args, **kwargs)

    def connect_ex(self, *args, **kwargs):
        if self.family in (socket.AF_INET, socket.AF_INET6):
            raise OSError("network disabled during offline self-check")
        return super().connect_ex(*args, **kwargs)


def _blocked(*args, **kwargs):
    raise OSError("network disabled during offline self-check")


socket.socket = _OfflineSocket
socket.create_connection = _blocked
socket.getaddrinfo = _blocked
socket.gethostbyname = _blocked
socket.gethostbyname_ex = _blocked
socket.gethostbyaddr = _blocked
EOF

# Sanity-check that our sitecustomize offline guard actually loads in the venv.
(
    export PYTHONPATH="$TMP_DIR${PYTHONPATH:+:$PYTHONPATH}"
    "$VENV_PYTHON" -W ignore -c '
import socket, sys
try:
    socket.getaddrinfo("example.com", 443)
except OSError:
    sys.exit(0)
sys.stderr.write("[setup-argos] ERROR: offline socket guard did not activate\n")
sys.exit(1)
'
) || die "failed to activate offline network guard in $VENV_PYTHON"

USE_UNSHARE=0
if command -v unshare >/dev/null 2>&1 && unshare -rn true >/dev/null 2>&1; then
    USE_UNSHARE=1
    log "Running 100% offline self-check (unshare -rn + Python socket block)..."
else
    log "Running 100% offline self-check (Python socket block; unshare -rn unavailable)..."
fi

run_offline_check() {
    _label="$1"
    _tgt="$2"
    _input="$3"
    _expect="$4"
    _out_file="$TMP_DIR/out.txt"
    _err_file="$TMP_DIR/err.txt"

    rm -f "$_out_file" "$_err_file"

    if ! (
        unset TRANS_ARGOS_PYTHON
        unset HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY
        unset http_proxy https_proxy all_proxy no_proxy
        export HF_HUB_OFFLINE=1
        export ARGOS_CHUNK_TYPE=MINISBD
        export TRANS_SOURCE_LANG=auto
        export TRANS_TARGET_LANG="$_tgt"
        export PYTHONPATH="$TMP_DIR${PYTHONPATH:+:$PYTHONPATH}"
        if [ "$USE_UNSHARE" -eq 1 ]; then
            printf '%s\n' "$_input" | unshare -rn "$INSTALL_SCRIPT" >"$_out_file" 2>"$_err_file"
        else
            printf '%s\n' "$_input" | "$INSTALL_SCRIPT" >"$_out_file" 2>"$_err_file"
        fi
    ); then
        printf '[setup-argos] ERROR: offline self-check failed for %s\n' "$_label" >&2
        if [ -s "$_err_file" ]; then
            printf '%s\n' '--- stderr ---' >&2
            cat "$_err_file" >&2
        fi
        if [ -s "$_out_file" ]; then
            printf '%s\n' '--- stdout ---' >&2
            cat "$_out_file" >&2
        fi
        exit 1
    fi

    if [ -s "$_err_file" ]; then
        warn "offline self-check ($_label) produced stderr output:"
        cat "$_err_file" >&2
    fi

    _preview="$("$VENV_PYTHON" -W ignore -c '
import sys
from pathlib import Path

label, expect, src_text, out_path = sys.argv[1:5]
raw = Path(out_path).read_text(encoding="utf-8")
out = raw.strip()
if not out:
    sys.stderr.write(f"[setup-argos] ERROR: {label} produced empty stdout\n")
    sys.exit(1)
if out == src_text.strip():
    sys.stderr.write(f"[setup-argos] ERROR: {label} echoed input unchanged: {out!r}\n")
    sys.exit(1)
if "Traceback (most recent call last)" in out:
    sys.stderr.write(f"[setup-argos] ERROR: {label} leaked traceback to stdout\n")
    sys.exit(1)
if expect == "zh":
    if not any("\u4e00" <= ch <= "\u9fff" for ch in out):
        sys.stderr.write(f"[setup-argos] ERROR: {label} output does not contain Chinese characters: {out!r}\n")
        sys.exit(1)
elif expect == "en":
    if not any(("A" <= ch <= "Z") or ("a" <= ch <= "z") for ch in out):
        sys.stderr.write(f"[setup-argos] ERROR: {label} output does not contain English letters: {out!r}\n")
        sys.exit(1)
print(" ".join(out.splitlines()))
' "$_label" "$_expect" "$_input" "$_out_file")" || exit 1

    log "Offline self-check passed ($_label): $_preview"
}

run_offline_check "en->zh (auto)" "zh" "Hello world. Offline translation works." "zh"
run_offline_check "zh->en (auto)" "en" "你好世界。离线翻译正常工作。" "en"

# ---------------------------------------------------------------------------
# 6. Print ready-to-paste [provider.fallback] TOML snippet
# ---------------------------------------------------------------------------
DEFAULT_INSTALL_SCRIPT="$HOME_DIR/.config/trans-tui/scripts/argos-translate.sh"
if [ "$INSTALL_SCRIPT" = "$DEFAULT_INSTALL_SCRIPT" ]; then
    SNIPPET_PATH="~/.config/trans-tui/scripts/argos-translate.sh"
else
    SNIPPET_PATH="$(printf '%s' "$INSTALL_SCRIPT" | sed 's/\\/\\\\/g; s/"/\\"/g')"
fi

printf '\n'
log "Setup complete! Paste the following into $CONFIG_HOME/trans-tui/config.toml:"
printf '\n'
cat <<'EOF'
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
EOF
printf 'command = ["%s"]\n' "$SNIPPET_PATH"
printf 'model = "argos"\n\n'
log "If a trans-tui server is already running, stop/restart it so the updated config fingerprint takes effect."
