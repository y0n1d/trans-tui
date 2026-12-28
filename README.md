[English](README.md) | [简体中文](README.zh-CN.md)

# trans-tui

A lightweight, on-demand terminal translation tool with an interactive Bubble Tea TUI, Unix-socket single-instance IPC, stdin pipelines, and strictly modular optional extensions.

`trans-tui` follows a **minimal core + decoupled extensions** design:

- **Minimal core**: a single pure-Go binary (`trans-tui`) plus any online provider API key. No background daemon, no Python runtime, no OCR/TTS stack, and no monolithic installer required.
- **Optional extensions**: OCR (`trans-ocr`), local English TTS (`[tts]`), offline translation & automatic fallback (`contrib/setup-argos.sh` + `contrib/argos-translate.sh`, or a keyless local LLM via `llama-server` / Ollama), and Wayland compositor helper scripts (`contrib/`) can each be adopted independently.

## Features

- **Terminal-first** — works in any terminal emulator (foot, kitty, alacritty, etc.)
- **Bubble Tea TUI** — interactive interface with scrollback history, card locking, and mouse selection
- **Single-instance** — multiple invocations share one TUI window via Unix socket IPC
- **stdin pipeline** — `echo "text" | trans-tui` for scripting and piping
- **Interactive input** — `trans-tui -i` opens an input panel in the TUI
- **Mouse selection & clipboard** — drag-select source, translation, or OCR text to auto-copy via OSC52 (`stderr`, works over SSH); plain click locks a card for `c` (`copy_record`)
- **Pluggable providers** — OpenAI-compatible (including keyless local servers), Google Translate, DeepL, LibreTranslate, local `command`, and automatic `[provider.fallback]`
- **Auto language detection** — Chinese input translates to English, everything else to Chinese
- **Inline translation directives** — append `| <lang/instruction>` in TUI input or CLI text to override the target language or add LLM instructions (configurable delimiter, live preview, online-only with safe fallback degradation)
- **Optional modular extensions** — standalone OCR CLI (`trans-ocr`), external local English TTS hook (`[tts]`), offline Argos / local LLM fallback, and optional Wayland compositor scripts

## Minimal Core vs. Optional Extensions

To get started, you only need the `trans-tui` binary and an API key for an online provider (such as OpenAI-compatible, DeepL, or Google Translate). Everything else is opt-in and decoupled:

| Add-on | Entry Point | Purpose | Extra Requirements |
|--------|-------------|---------|--------------------|
| **OCR (`trans-ocr`)** | `cmd/trans-ocr` | Standalone CLI that extracts text from an image file or binary stdin and pipes into `trans-tui` / `trans-tui --display` | Baidu OCR API credentials (`BAIDU_OCR_API_KEY`, `BAIDU_OCR_SECRET_KEY`) |
| **Local English TTS (`[tts]`)** | `[tts].command` + `.` / `。` | Pipes English text to any user-supplied external TTS command; exclusive and interruptible; no personal TTS scripts bundled | Any local TTS command/script reading text from stdin |
| **Offline Translation & Fallback** | `contrib/setup-argos.sh` + `contrib/argos-translate.sh` **or** keyless `openai-compatible` | Local offline `en <-> zh` translation as `[provider]` or automatic `[provider.fallback]` | **Argos**: `uv` (recommended) or `python3.12` (isolated CPU-only venv); **Local LLM**: `llama-server` or Ollama |
| **Wayland Compositor Scripts** | `contrib/*.sh` | Optional example scripts for selection, manual input, and screenshot-OCR keybindings | Wayland tools (`footclient`, `wl-paste`, `slurp`, `grim`, optional `notify-send`); examples only, not core dependencies |

## Installation

### Minimal Core (`trans-tui`)

Build from source:

```bash
git clone https://github.com/y0n1d/trans-tui.git
cd trans-tui
go build -o trans-tui ./cmd/trans-tui
```

Or install via `go install`:

```bash
go install github.com/y0n1d/trans-tui/cmd/trans-tui@latest
```

### Optional OCR Companion (`trans-ocr`)

Only needed if you want image/screenshot OCR:

```bash
go build -o trans-ocr ./cmd/trans-ocr
# or
go install github.com/y0n1d/trans-tui/cmd/trans-ocr@latest
```

## Usage

Translate text directly (optionally with an inline directive or `-t`/`--target`):

```bash
trans-tui "Hello world"
trans-tui "今天天气不错 | ja"
trans-tui "把这段话翻译一下 | 简写"
trans-tui -t ja "你好"
trans-tui --no-directives "cat a | grep b"
```

Pipe text via stdin:

```bash
echo "Hello world" | trans-tui
cat file.txt | trans-tui
```

Open interactive input mode:

```bash
trans-tui -i
```

OCR pipeline — extract text from an image and translate it:

```bash
trans-ocr screenshot.png | trans-tui
cat image.png | trans-ocr - | trans-tui
```

Use a custom config file:

```bash
trans-tui -c /path/to/config.toml "Hello world"
```

Display text without translating (renders with an `[OCR]` card header, useful for OCR or pipeline display):

```bash
trans-ocr screenshot.png | trans-tui --display
```

Check if a `trans-tui` instance is already running (exits `0` if running, `1` otherwise; useful for launcher scripts):

```bash
trans-tui --check-running
trans-tui --check-running -c /path/to/config.toml
```

### CLI Options

| Flag | Description |
|------|-------------|
| `-i`, `--input` | Open interactive input mode on startup |
| `-t`, `--target LANG` | Override target language for this invocation (e.g. `trans-tui -t ja "你好"`) |
| `--no-directives` | Disable inline directive parsing for this invocation |
| `--display` | Display text without translating (e.g. OCR output) |
| `-c`, `--config PATH` | Use a custom config file instead of the default path |
| `--check-running` | Exit `0` if a server is running, `1` otherwise (first argument only; accepts `-c`/`--config`) |
| `-h`, `--help` | Show usage help and exit (first argument only) |
| `-v`, `--version` | Show version and exit (first argument only) |

**Input resolution:** positional text wins over everything (including `-i` and piped stdin); when `-i`/`--input` is given without positional text, interactive input opens immediately without reading piped stdin; otherwise piped stdin is read when present.

### Inline Translation Directives

In TUI manual input (`,` or `-i`) and CLI positional text (`trans-tui "text | directive"`), you can append the configured delimiter (default `|`) followed by a target language and/or a free-form instruction:

- **Target language override** (all online providers: `openai-compatible`, `google`, `deepl`, `libretranslate`):
  - `今天天气不错 | ja`
  - `今天天气不错 | 日语`
  - `Hello | fr`
- **Free-form LLM instructions** (`openai-compatible` only):
  - `把这段话翻译一下 | 简写`
  - `你好 | 日语 简写`
  - `今天开会 | 翻译成日语并更正式`
- **Escaping a literal delimiter** — prefix with `\` to keep the delimiter as normal text (e.g. `cat a \| grep b`, or `\||` when `directive_delimiter = "||"`).
- **Safety guard for piped text** — piped stdin (including Wayland `contrib/selection-translate.sh` and `contrib/grim-ocr-translate.sh`) does **not** parse inline directives by default, so shell pipes, Markdown tables, code, and OCR output containing `|` are never truncated. For CLI positional calls, pass `--no-directives` to disable parsing for that invocation.
- **Live preview** — while typing in TUI input mode, the status bar previews the detected target language and/or directive before you submit.
- **Online-only & provider degradation**:
  - **Offline fallback** (e.g. local Argos `command` provider) — directives are online-only. When offline fallback handles a request, `trans-tui` strips the instruction, reverts any directive-overridden target language back to the default auto target (`en`/`zh`), continues translating normally, and notifies you in the TUI status bar and card top border (`ignored`).
  - **Online non-LLM providers** (`google`, `deepl`, `libretranslate`) — honor structured target-language overrides (e.g. `| ja`) and ignore free-form instructions with a status-bar notice while continuing to translate.

## Configuration

Default config location: `$XDG_CONFIG_HOME/trans-tui/config.toml`
(typically `~/.config/trans-tui/config.toml`)

The config file is auto-created on first run with a default template (when `-c` is omitted). Unknown TOML keys are strictly rejected on load. See [`configs/example.toml`](configs/example.toml) for a full annotated reference.

Minimal config:

```toml
[provider]
type = "openai-compatible"
api_key_env = "OPENAI_API_KEY"
timeout = 30
proxy = true

[provider.openai]
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"

[translation]
source_lang = "auto"
target_lang = "auto"
```

API keys are read from environment variables — never store actual keys in the config file.

#### `proxy`

`[provider].proxy` decides how API requests reach the network:

- `proxy = true` (default) — allow the environment proxy: `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY` are interpreted by the Go standard library. If no proxy environment variable is set, requests go direct. So `true` does **not** mean "force traffic through a proxy"; it means "use the environment proxy when there is one".
- `proxy = false` — always connect directly, ignoring `HTTP_PROXY` / `HTTPS_PROXY`.

Because `proxy` changes where requests leave the network from, it participates in the IPC config fingerprint: a client with a different `proxy` value will not attach to an already running server.

#### `system_prompt`

`[translation].system_prompt` is the base LLM translation strategy prompt — the role, tone, terminology rules, format preservation, and any other instruction you want the model to follow. It is **not** the complete system message. `trans-tui` builds the final system message as:

```text
configured base prompt
+ source language sentence (only when source_lang is not "auto")
+ target language sentence (resolved per request; "auto" -> en/zh)
+ " Return ONLY the translated text, nothing else."
```

Omitting the field — or setting it to `""` — uses the built-in default prompt. The field only affects providers that accept an LLM system prompt, currently `openai-compatible` (including when used as `[provider.fallback]`); `google`, `deepl`, `libretranslate`, and `command` ignore it. Because the prompt is fixed when the server starts, it participates in the IPC config fingerprint: restart the running server after changing it.

#### `directive_delimiter`

`[translation].directive_delimiter` configures the delimiter separating source text from an optional inline directive (see [Inline Translation Directives](#inline-translation-directives)). It defaults to `"|"` (omitting the field or setting it to `""` uses `"|"`).

```toml
[translation]
directive_delimiter = "|"    # or multi-character, e.g. "||", ">>", "::", " -> "
```

- Accepts any single-character or multi-character string (for example `"|"`, `"||"`, `">>"`, `"::"`, `" -> "`).
- Must **not** be whitespace-only, and must **not** contain newlines (`\n`, `\r`) or `\` (since `\` escapes a literal delimiter).
- Participates in the IPC config fingerprint: restart a running `trans-tui` instance after changing it.

#### `[provider.fallback]`

You can configure an optional fallback provider under `[provider.fallback]` so `trans-tui` automatically switches to a local or secondary backend when the primary provider is unavailable (for example, when offline). `[provider.fallback].proxy` defaults to `true` (set `proxy = false` for local backends) and `timeout` defaults to `30`.

```toml
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

Fallback behavior:

- **When it triggers** — network / connection errors (DNS failures, connection refused/reset/unreachable, unexpected EOF), timeouts (HTTP connect/request timeout or `command` timeout), and transient HTTP status codes (`5xx`, `408`, `429`).
- **When it is skipped** — user cancellation or supersession by a newer request, missing API key environment variables, all other HTTP `4xx` errors (`400`, `401`, `403`, `404`, `422`, etc.) and non-200 `<400` responses, JSON decode / empty translation / >1 MiB body errors, and non-timeout `command` exit failures or missing executables.
- **Inline directives** — inline directives are online-only. When offline fallback handles a request, `trans-tui` strips the instruction, reverts any directive-overridden target language back to the default auto target (`en`/`zh`), continues translating normally, and notifies you in the TUI status bar and card top border (`ignored`).
- **UI indicator** — results produced by the fallback provider append `(fallback)` to the model label on the card's bottom border (e.g. `argos (fallback)`, or `<provider> (fallback)` when the provider has no model name).
- **Config fingerprint** — `[provider.fallback]` participates in the IPC config fingerprint. Leave `[provider.fallback]` omitted (or `type = ""`) to disable fallback.

### Key Bindings

Default TUI key bindings:

| Action | Config Key | Default Keys |
|--------|------------|-------------|
| Quit | `quit` | `q`, `ctrl+c`, `esc` |
| Manual input | `manual_input` | `,` (comma), `，` (fullwidth comma) |
| Scroll up / down | `scroll_up` / `scroll_down` | `up` / `down`, `k` / `j` |
| Half-page up / down | `page_up` / `page_down` | `pgup` / `pgdown`, `b` / `f` |
| Go to top / bottom | `goto_top` / `goto_bottom` | `home` / `end`, `g` / `G` |
| Previous / next record | `previous_record` / `next_record` | `h` / `l` |
| Copy active record | `copy_record` | `c` |
| Speak English text (TTS) | `speak_record` | `.`, `。` |
| Retry | `retry` | `r` |
| Dismiss error | `dismiss_error` | `esc` |
| Cancel input | `cancel_input` | `esc` |
| Submit input | `submit_input` | `enter` |
| Copy selection | `copy_selection` | `ctrl+shift+c` |

To customize, add a `[keybindings]` section (omitted actions keep their defaults):

```toml
[keybindings]
quit = ["q", "ctrl+c", "esc"]
manual_input = [",", "，"]
speak_record = [".", "。"]
```

Every action needs at least one key; an empty list is a config error. Overlapping keys across actions are allowed and resolved in a fixed order:

- **Normal mode**: `dismiss error > quit > manual input > scrolling > navigation > copy record > speak record > retry`
- **Input mode**: `copy selection > cancel > submit > typing` (`ctrl+v` is disabled in the input textarea; use terminal bracketed paste such as `ctrl+shift+v`)

### Navigation

Left-clicking a card (or pressing `h`/`l`) locks that record so `c` (`copy_record`) copies its translation (or source/OCR text when in `--display` mode) and `.`/`。` (`speak_record`) can speak its English text. Drag-selecting text in the history view works across source, translation, and OCR text, auto-copying on release via OSC52 (`stderr`).

The optional `[navigation]` section controls how `h`/`l` interact with manual scrolling:

```toml
[navigation]
follow_viewport = true   # after manual scrolling, h/l anchor to the first visible record header
```

When `follow_viewport = false`, `h`/`l` always step relative to the currently locked record.

### Appearance

The optional `[appearance]` section controls colors and which sections are shown. Omitting it keeps the default look:

```toml
[appearance]
background = "235"                 # surface fill: ANSI palette number or hex ("#1e1e1e")
transparent_background = false     # true = don't paint TUI backgrounds

[appearance.header]
enabled = true                   # false = hide the title row

[appearance.status_bar]
enabled = true                   # false = hide the info row

[appearance.record]
active_border_foreground = "86"  # border color for the locked active record
active_background = ""           # optional background for the locked active record

[appearance.copy_notice]
enabled = true                   # show a brief top-right notice on copy
text = "Copied"
duration_ms = 1500
```

Background behavior:

- `transparent_background = false` (default): the TUI paints every cell of its window — including borders, the header row, and blank regions — with `background`, so the whole surface is opaque and nothing from the terminal bleeds through (important under foot's `alpha-mode = all`, where unpainted cells show the desktop behind). Component backgrounds (status bar, cards, panels) and the selection highlight take priority over the surface fill.
- `background` accepts an ANSI palette number (`"235"`) or a hex color (`"#1e1e1e"`). It does not auto-match your terminal background — set it to a color that suits your terminal. An empty or unparsable value disables the surface fill (component and selection colors still apply).
- `transparent_background = true`: the TUI paints no surface or component backgrounds at all (only the selection highlight), so your terminal background shows through. Actual transparency is capped by the terminal itself; the TUI never reads or writes the terminal background (no OSC 11).

Each sub-section (`header`, `status_bar`, `record`, `source`, `translation`, `error`, `error_panel`, `loading`, `input`, `selection`, `copy_notice`) accepts the color and display fields listed in [`configs/example.toml`](configs/example.toml).

### IPC Config Fingerprint

The Unix socket lives at `$XDG_RUNTIME_DIR/trans-tui.sock` (falling back to `$TMPDIR/trans-tui/trans-tui.sock`). When a second `trans-tui` invocation connects to a running server, it compares a SHA-256 config fingerprint and refuses to attach on mismatch:

- **Included in fingerprint**: active primary `[provider]` settings, active `[provider.fallback]` settings, `[appearance]`, `[keybindings]`, `[navigation]`, `[tts]`, and the resolved `[translation].system_prompt` and `[translation].directive_delimiter`.
- **Excluded from fingerprint**: `[translation].source_lang` / `target_lang` (sent with every request), `[ocr]`, and inactive provider sub-blocks.

## Providers

| Type | Default Env Variable | Notes |
|------|----------------------|-------|
| `openai-compatible` | `OPENAI_API_KEY` (or `""`) | Default. Works with OpenAI, DeepSeek, SiliconFlow, etc. Set `api_key_env = ""` explicitly for keyless local servers (`llama-server`, Ollama) |
| `google` | `GOOGLE_TRANSLATE_API_KEY` | Google Cloud Translation API |
| `deepl` | `DEEPL_API_KEY` | Free plan: `https://api-free.deepl.com`, Pro: `https://api.deepl.com`. Appends `/v2/translate` automatically (do not include `/v2` in `base_url`) and normalizes target `en` to `EN-US` |
| `libretranslate` | (optional) | Self-hosted. Set `base_url` in `[provider.libretranslate]`; inherits `[provider].api_key_env` unless `[provider.libretranslate].api_key_env` is explicitly set (including `""`) |
| `command` | (unused) | Local command provider (offline scripts/CLIs, e.g. `contrib/argos-translate.sh`) |

### Keyless Local `openai-compatible`

When `api_key_env` is omitted for `openai-compatible`, it defaults to `OPENAI_API_KEY`. To connect to a local OpenAI-compatible server that does not require authentication (such as `llama-server` or Ollama), set `api_key_env = ""` explicitly — `trans-tui` skips the environment variable check and omits the `Authorization` header (works for both `[provider]` and `[provider.fallback]`).

### Local `command` Provider

The `command` provider executes an argv list directly via `os/exec` without a shell. Leading `~` and `~/` are expanded to `$HOME` on **every** argv element, and the child runs in a dedicated process group (`Setpgid`) so cancellations and timeouts cleanly terminate the whole process tree (`SIGTERM` → 200ms → `SIGKILL`):

```toml
[provider]
type = "command"
timeout = 30

[provider.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

Process contract:

- **stdin** — receives the UTF-8 source text, followed by EOF.
- **environment** — receives `TRANS_SOURCE_LANG` and `TRANS_TARGET_LANG` (e.g. `auto`, `en`, `zh`), overriding any existing values.
- **stdout** — returns the translated text (trimmed, 1 MiB cap; empty stdout or non-zero exit status is treated as an error; up to 4 KiB of stderr is captured for error reporting).
- **`model` (optional)** — display label shown on the card bottom border; defaults to the basename of `command[0]`.

## Optional Extensions

### 1. Offline Translation & Local LLM Upgrade Path

#### Recommended: Online Primary + Argos Offline Fallback

For zero-daemon offline `en <-> zh` fallback, run the optional idempotent setup script:

```sh
./contrib/setup-argos.sh
```

What `contrib/setup-argos.sh` does (and does not do):

- Creates an isolated Python 3.12 virtualenv at `${XDG_DATA_HOME:-$HOME/.local/share}/trans-tui/argos-venv` using `uv` (preferred) or `python3.12` (it refuses to fall back to arbitrary system `python3` versions such as 3.14 that lack prebuilt wheels).
- Installs `argostranslate` using CPU-only PyTorch wheels (avoiding multi-gigabyte CUDA downloads).
- Idempotently installs the `en -> zh` and `zh -> en` language packages (skips network index updates when both are already present).
- Warms up MiniSBD (`ARGOS_CHUNK_TYPE=MINISBD`) in both directions and verifies on disk that both `en.onnx` and `zh-hans.onnx` exist.
- Atomically installs `contrib/argos-translate.sh` to `${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/scripts/argos-translate.sh` (`0755`) **without touching your `config.toml`**.
- Runs a 100% offline bidirectional self-check against the installed wrapper (blocking Python `AF_INET`/`AF_INET6` sockets & DNS, unsetting proxy variables, and opportunistically using `unshare -rn` when supported).
- Respects `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` during downloads; pass `--upgrade` to upgrade/reinstall `argostranslate` inside the venv.
- Prints a ready-to-paste `[provider.fallback]` TOML snippet:

```toml
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

Manual offline verification of the installed wrapper:

```sh
printf 'Hello world. This is an offline translation test.\n' \
  | TRANS_SOURCE_LANG=auto TRANS_TARGET_LANG=zh ~/.config/trans-tui/scripts/argos-translate.sh

printf '你好世界。这是一次离线翻译测试。\n' \
  | TRANS_SOURCE_LANG=auto TRANS_TARGET_LANG=en ~/.config/trans-tui/scripts/argos-translate.sh
```

#### Low-Friction Upgrade Path: Local LLMs (`llama-server` / Ollama)

When you want higher translation quality than lightweight NMT (Argos) — or want a local LLM as your primary or fallback backend — no wrapper script is needed. Simply switch `[provider]` or `[provider.fallback]` to `type = "openai-compatible"` with `api_key_env = ""` and `proxy = false`.

**`llama-server` (`llama.cpp`):**

```toml
[provider.fallback]
type = "openai-compatible"
api_key_env = ""
timeout = 30
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:8080/v1"
model = "qwen2.5-7b-instruct"
```

**Ollama:**

```toml
[provider.fallback]
type = "openai-compatible"
api_key_env = ""
timeout = 30
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:11434/v1"
model = "qwen2.5:3b"
```

To use a local LLM as your **primary** translator instead of fallback, place the same fields under `[provider]` and `[provider.openai]`.

### 2. OCR (`trans-ocr`)

`trans-ocr` is a standalone companion CLI, **not** a built-in TUI mode.

CLI usage:

```bash
trans-ocr [-c PATH] <image-file | ->
trans-ocr -h | --help
```

- Pass an image file path or `-` to read binary image data from stdin.
- `-c` / `--config PATH` selects a custom config file (otherwise uses the default `config.toml`).
- Pipe stdout into `trans-tui` to translate, or `trans-tui --display` to inspect the recognized text directly (cards render with an `[OCR]` header).

Configuration (`[ocr]` in `config.toml`):

```toml
[ocr]
provider = "baidu"
model = "general_basic"          # general_basic | accurate_basic | general | accurate
language_type = "CHN_ENG"
timeout = 30

[ocr.baidu]
base_url = "https://aip.baidubce.com"
api_key_env = "BAIDU_OCR_API_KEY"
secret_key_env = "BAIDU_OCR_SECRET_KEY"
```

Current OCR provider notes:

- **Baidu OCR** — requires `BAIDU_OCR_API_KEY` and `BAIDU_OCR_SECRET_KEY` environment variables.
- Supports models `general_basic` (default), `accurate_basic`, `general`, and `accurate`.
- Enforces Baidu's 4 MiB limit on the base64 + URL-encoded image payload.

### 3. Local English TTS (`[tts]`)

`trans-tui` includes an optional, decoupled TTS hook (`[tts]`) so you can bind `.` / `。` (`speak_record`) to any local speech synthesizer script or CLI. No personal TTS scripts or desktop audio configurations are bundled in this repository.

Configuration (disabled by default with `command = []`):

```toml
[tts]
command = ["~/.config/trans-tui/scripts/tts.sh"]
```

How it works:

- **Process contract** — `command` is an argv list executed directly via `os/exec` (no shell), expanding leading `~` and `~/` on every argv element. Selected English text is piped to stdin followed by EOF; stdout is discarded and up to 4 KiB of stderr is captured on error.
- **Exclusive & interruptible** — runs in its own process group (`Setpgid`). Starting new playback, pressing `.`/`。` again on the same text, or quitting `trans-tui` cleanly terminates the active TTS process group (`SIGTERM` → 200ms → `SIGKILL`).
- **Text selection priority (`speak_record`)** — when a mouse selection is active, speaks it if non-Chinese and reports `No English text to speak` if the selection is Chinese (without falling back to the active card); when no selection is active, uses the active card's translation (if non-Chinese), or falls back to the active card's source text (if non-Chinese, e.g. EN→ZH translation or `--display` English OCR).
- **Status bar feedback** — displays `Speaking...` while playing, and 3-second transient notices for `TTS not configured`, `No English text to speak`, `TTS stopped`, and `TTS error: ...`.

### 4. Wayland Compositor & Helper Scripts (`contrib/`)

The `contrib/` directory provides **optional** POSIX helper scripts for offline Argos setup and Wayland compositor keybindings (originally written for Niri + `footclient`, easily adaptable to other Wayland compositors/terminals). None of these scripts or desktop tools are core dependencies of `trans-tui`.

| Script | Purpose | Dependencies | Install / Invocation |
|--------|---------|--------------|----------------------|
| [`contrib/setup-argos.sh`](contrib/setup-argos.sh) | Idempotent offline Argos `en <-> zh` installer (Python 3.12 venv, CPU-only PyTorch, MiniSBD `en.onnx`/`zh-hans.onnx` warm-up, installs `argos-translate.sh`, offline bidirectional self-check, prints TOML snippet; supports `--upgrade`, `-h`/`--help`) | POSIX `sh`, `uv` (recommended) or `python3.12`, network on initial setup (honors `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`) | Run directly from checkout: `./contrib/setup-argos.sh` (or `./contrib/setup-argos.sh --upgrade`) |
| [`contrib/argos-translate.sh`](contrib/argos-translate.sh) | `command` provider wrapper for local Argos Translate (`ARGOS_CHUNK_TYPE=MINISBD`, `OMP_NUM_THREADS=4`, `CT2_INTER_THREADS=1`, `TRANS_ARGOS_PYTHON` override) | Argos venv (installed by `setup-argos.sh`) or `argostranslate` Python / CLI | Installed to `~/.config/trans-tui/scripts/argos-translate.sh` by `setup-argos.sh`; referenced in `[provider.command]` or `[provider.fallback.command]` |
| [`contrib/trans-env.sh`](contrib/trans-env.sh) | Shared helper sourced by the Wayland scripts: prepends `~/go/bin` to `PATH`, optionally sources `${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/env`, defines `notify_err()` | POSIX `sh`, optional `notify-send` | Keep in the same directory as the Wayland scripts below (sourced automatically via `dirname "$0"`) |
| [`contrib/selection-translate.sh`](contrib/selection-translate.sh) | Reads Wayland primary selection (`wl-paste --primary`) and sends to `trans-tui` (via IPC if running, else launches `footclient`) | `trans-env.sh`, `wl-paste` (`wl-clipboard`), `footclient`, `trans-tui`, optional `notify-send` | Bind to a compositor keybinding, e.g. `~/.config/trans-tui/scripts/selection-translate.sh` |
| [`contrib/input-translate.sh`](contrib/input-translate.sh) | Opens `trans-tui -i` interactive input (via IPC if running, else launches `footclient`) | `trans-env.sh`, `footclient`, `trans-tui`, optional `notify-send` | Bind to a compositor keybinding, e.g. `~/.config/trans-tui/scripts/input-translate.sh` |
| [`contrib/grim-ocr-translate.sh`](contrib/grim-ocr-translate.sh) | Region screenshot → `trans-ocr` → `trans-tui` (runs OCR before opening a window; transfers OCR text via temp file) | `trans-env.sh`, `slurp`, `grim`, `trans-ocr`, `footclient`, `trans-tui`, optional `notify-send` | Bind to a compositor keybinding, e.g. `~/.config/trans-tui/scripts/grim-ocr-translate.sh` |
| [`contrib/grim-ocr-display.sh`](contrib/grim-ocr-display.sh) | Region screenshot → `trans-ocr` → `trans-tui --display` (displays OCR text without translating) | `trans-env.sh`, `slurp`, `grim`, `trans-ocr`, `footclient`, `trans-tui`, optional `notify-send` | Bind to a compositor keybinding, e.g. `~/.config/trans-tui/scripts/grim-ocr-display.sh` |

**Using the Wayland scripts:**

1. Copy `trans-env.sh` and whichever launcher scripts you want into a script directory (for example `~/.config/trans-tui/scripts/`), or invoke them directly from your git checkout.
2. Optionally create `~/.config/trans-tui/env` (POSIX `export` statements, mode `0600`, never committed) to supply API keys or proxy variables to compositor-launched scripts when your shell profile is not loaded:
   ```sh
   export OPENAI_API_KEY="..."
   export BAIDU_OCR_API_KEY="..."
   export BAIDU_OCR_SECRET_KEY="..."
   ```
3. Bind the scripts in your Wayland compositor config (the scripts launch `footclient -E --override key-bindings.clipboard-copy=none --title=Translate` so `ctrl+shift+c` reaches `trans-tui` inside that dedicated window without changing your normal terminal bindings).

## Architecture

```text
trans-tui
├── CLI (cmd/trans-tui)              — argument parsing, stdin detection
├── config (internal/config)         — strict TOML loader, defaults, IPC fingerprint
├── runtime (internal/runtime)       — single-instance orchestration, IPC server lifecycle
├── IPC (internal/ipc)               — Unix socket protocol (length-prefixed JSON)
├── core (internal/core)             — service layer, language detection, framework-free events
├── translator (internal/translator) — pluggable translation backends & fallback logic
├── tts (internal/tts)               — optional external TTS process runner
└── TUI (ui/tui)                     — Bubble Tea v2 interface

trans-ocr (cmd/trans-ocr)            — standalone OCR CLI
└── OCR (internal/ocr)               — OCR provider implementations
```

Key design principles:

- **On-demand** — no background daemon or systemd service. The TUI process starts on first invocation and exits when closed.
- **Pipeline-friendly** — stdin/stdout works naturally with shell pipes.
- **Decoupled & modular** — pure-Go core with strictly opt-in extensions (`trans-ocr`, `[tts]`, offline Argos / local LLM, Wayland scripts) and no monolithic all-in-one installer.

## License

Not yet specified.
