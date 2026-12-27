[English](README.md) | [简体中文](README.zh-CN.md)

# trans-tui

A lightweight terminal translation tool with interactive TUI, stdin support, and optional OCR integration.

## Features

- **Terminal-first** — works in any terminal emulator (foot, kitty, alacritty, etc.)
- **Bubble Tea TUI** — interactive interface with mouse selection and scrollback history
- **Single-instance** — multiple invocations share one TUI window via Unix socket IPC
- **stdin pipeline** — `echo "text" | trans-tui` for scripting and piping
- **Interactive input** — `trans-tui -i` opens an input panel in the TUI
- **Mouse selection** — select translated text in the TUI, auto-copied to clipboard via OSC52
- **Pluggable providers** — OpenAI-compatible (including keyless local servers), Google Translate, DeepL, LibreTranslate, local `command`, and automatic `[provider.fallback]`
- **Auto language detection** — Chinese input translates to English, everything else to Chinese
- **OCR companion CLI** — `trans-ocr` extracts text from images, pipe into `trans-tui`

## Installation

```bash
git clone https://github.com/y0n1d/trans-tui.git
cd trans-tui
go build -o trans-tui ./cmd/trans-tui
go build -o trans-ocr ./cmd/trans-ocr
```

Or install via `go install`:

```bash
go install github.com/y0n1d/trans-tui/cmd/trans-tui@latest
go install github.com/y0n1d/trans-tui/cmd/trans-ocr@latest
```

## Usage

Translate text directly:

```bash
trans-tui "Hello world"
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

Display text without translating (for OCR or pipeline display):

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
| `--display` | Display text without translating (e.g. OCR output) |
| `-c`, `--config PATH` | Use a custom config file instead of the default path |
| `--check-running` | Exit `0` if a server is running, `1` otherwise (first argument only; accepts `-c`/`--config`) |
| `-h`, `--help` | Show usage help and exit (first argument only) |
| `-v`, `--version` | Show version and exit (first argument only) |

Input priority when multiple sources are present: positional text > piped stdin > `-i`/`--input`.

## OCR

`trans-ocr` is a standalone CLI for OCR. It is **not** a built-in TUI mode.

Current OCR providers:

- **Baidu OCR** — requires `BAIDU_OCR_API_KEY` and `BAIDU_OCR_SECRET_KEY` environment variables

## Configuration

Default config location: `$XDG_CONFIG_HOME/trans-tui/config.toml`
(typically `~/.config/trans-tui/config.toml`)

The config file is auto-created on first run with a default template. Override with `-c PATH`.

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

- `proxy = true` (default) — allow the environment proxy: `HTTP_PROXY`,
  `HTTPS_PROXY` and `NO_PROXY` are interpreted by the Go standard library.
  If no proxy environment variable is set, requests go direct. So `true`
  does **not** mean "force traffic through a proxy", it means "use the
  environment proxy when there is one".
- `proxy = false` — always connect directly, ignoring `HTTP_PROXY` /
  `HTTPS_PROXY`.

Config files written before this option existed keep the previous behaviour
unchanged, because the default is `true`. Because the flag changes where
requests leave the network from, it takes part in the config fingerprint: a
client with a different `proxy` value will not attach to an already running
server.

#### `system_prompt`

`[translation].system_prompt` is the base LLM translation strategy prompt —
the role, tone, terminology rules, format preservation and any other
instruction you want the model to follow. It is **not** the complete system
message. trans-tui builds the final system message as:

```text
configured base prompt
+ source language sentence (only when source_lang is not "auto")
+ target language sentence (resolved per request; "auto" -> en/zh)
+ " Return ONLY the translated text, nothing else."
```

Omitting the field — or setting it to `""` — uses the built-in default
prompt, so existing configs keep byte-identical behaviour. The field only
affects providers that accept an LLM system prompt, currently
`openai-compatible` (including when used as `[provider.fallback]`); `google`,
`deepl`, `libretranslate` and `command` ignore it. The prompt is fixed in the
provider when the server starts, so it is part of the config fingerprint: after
changing it, stop the running trans-tui server so the next invocation starts a
new one with the updated prompt.

#### `[provider.fallback]`

You can configure an optional fallback provider under `[provider.fallback]` so
`trans-tui` automatically switches to a local or secondary backend when the
primary provider is unavailable (for example, when offline):

```toml
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
command = ["~/.local/bin/argos-translate.sh"]
model = "argos"
```

Or fall back to a keyless local OpenAI-compatible server (`llama-server` / Ollama):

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

Fallback behaviour:

- **When it triggers** — network / connection errors, timeouts, and transient
  HTTP errors (`5xx`, `408`, `429`).
- **When it is skipped** — user cancellation or supersession by a newer request,
  missing API keys, and non-retryable auth/client errors (`401`, `403`, `400`).
- **UI indicator** — results produced by the fallback provider append
  `(fallback)` to the model label on the card's bottom border (e.g.
  `argos (fallback)`).
- **Config fingerprint** — `[provider.fallback]` participates in the IPC config
  fingerprint, so a client with a different fallback configuration will not
  attach to an already running server. Leave `[provider.fallback]` omitted (or
  `type = ""`) to disable fallback.

### Key Bindings

Default TUI key bindings:

| Action | Default Keys |
|--------|-------------|
| Quit | `q`, `ctrl+c`, `esc` |
| Manual input | `,` (comma), `，` (fullwidth comma) |
| Scroll up / down | `up` / `down`, `k` / `j` |
| Page up / down | `pgup` / `pgdown`, `b` / `f` |
| Go to top / bottom | `home` / `end`, `g` / `G` |
| Previous / next record | `h` / `l` |
| Copy active record | `c` |
| Retry | `r` |
| Dismiss error | `esc` |
| Cancel input | `esc` |
| Submit input | `enter` |
| Copy selection | `ctrl+shift+c` |

To customize, add a `[keybindings]` section (omitted actions keep their defaults):

```toml
[keybindings]
quit = ["q", "ctrl+c", "esc"]
manual_input = [",", "，"]
```

Every action needs at least one key. Overlapping keys across actions are allowed; the TUI resolves them in a fixed order (dismiss error > quit > manual input > scrolling > navigation > copy record > retry; in input mode copy > cancel > submit > typing).

### Navigation

Left-clicking a card (or pressing `h`/`l`) locks that record so `c` (`copy_record`) copies its translation (or OCR text in display mode). The optional `[navigation]` section controls how `h`/`l` interact with manual scrolling:

```toml
[navigation]
follow_viewport = true   # after manual scrolling, h/l anchor to the first visible record header
```

When `follow_viewport = false`, `h`/`l` always step relative to the currently locked record. Navigation settings participate in the IPC config fingerprint.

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

- `transparent_background = false` (default): the TUI paints every cell of its window — including borders, the header row and blank regions — with `background`, so the whole surface is opaque and nothing from the terminal bleeds through (this matters under foot's `alpha-mode = all`, where unpainted cells show the desktop behind). Component backgrounds (status bar, cards, panels) and the selection highlight keep their own colors and take priority over the surface fill. This is a change from earlier releases, where cells without their own background showed the terminal's background instead.
- `background` accepts an ANSI palette number (`"235"`) or a hex color (`"#1e1e1e"`), parsed like every other appearance color. It does not auto-match your terminal background — set it to a color that suits your terminal (it never changes at runtime; the value is part of the IPC config fingerprint, so a second invocation with a different `background` is rejected instead of sending text to the running server). An empty or unparsable value disables the surface fill (component and selection colors still apply).
- `transparent_background = true`: the TUI paints no surface or component backgrounds at all (only the selection highlight), so your terminal or foot background shows through. How transparent the result looks is capped by the terminal itself (foot's `alpha`/`alpha-mode` settings); the TUI never reads or writes the terminal background (no OSC 11).

Each sub-section (`header`, `status_bar`, `record`, `source`, `translation`, `error`, `error_panel`, `loading`, `input`, `selection`, `copy_notice`) also accepts the color and display fields listed in `configs/example.toml`. Navigation, appearance, and keybinding settings are part of the IPC config fingerprint; the translation system prompt is part of it too, while translation languages are not — they are sent with every request.

## Providers

| Type | Env Variable | Notes |
|------|-------------|-------|
| `openai-compatible` | `OPENAI_API_KEY` (or `""`) | Default. Works with OpenAI, DeepSeek, SiliconFlow, etc. Set `api_key_env = ""` explicitly for keyless local servers (`llama-server`, Ollama) |
| `google` | `GOOGLE_TRANSLATE_API_KEY` | Google Cloud Translation API |
| `deepl` | `DEEPL_API_KEY` | Free plan: `api-free.deepl.com`, Pro: `api.deepl.com` |
| `libretranslate` | (optional) | Self-hosted. Set `base_url` in `[provider.libretranslate]` |
| `command` | (unused) | Local command provider (offline scripts/CLIs, e.g. `contrib/argos-translate.sh`) |

### Keyless Local `openai-compatible`

When `api_key_env` is omitted for `openai-compatible`, it defaults to
`OPENAI_API_KEY`. To connect to a local OpenAI-compatible server that does not
require authentication (such as `llama-server` or Ollama), set
`api_key_env = ""` explicitly — `trans-tui` will skip the environment variable
check and omit the `Authorization` header.

### Local `command` Provider

The `command` provider executes an argv list directly via `os/exec` (no shell;
leading `~/` is expanded to `$HOME`):

```toml
[provider]
type = "command"
timeout = 30

[provider.command]
command = ["~/.local/bin/argos-translate.sh"]
model = "argos"
```

Process contract:

- **stdin** — receives the source text to translate, followed by EOF.
- **environment** — receives `TRANS_SOURCE_LANG` and `TRANS_TARGET_LANG` (e.g.
  `auto`, `en`, `zh`).
- **stdout** — returns the translated text (trimmed; empty stdout or non-zero
  exit status is treated as an error).
- **`model` (optional)** — display label shown on the card bottom border; when
  omitted, defaults to the basename of `command[0]`.

See `contrib/argos-translate.sh` for a ready-to-use local offline `en <-> zh`
Argos Translate wrapper script.

## Architecture

```
trans-tui
├── CLI (cmd/trans-tui)       — argument parsing, stdin detection
├── runtime                   — single-instance orchestration, IPC server lifecycle
├── IPC (internal/ipc)        — Unix socket protocol (length-prefixed JSON)
├── core (internal/core)      — service layer, language detection, state
├── translator providers      — pluggable translation backends
└── TUI (ui/tui)              — Bubble Tea interface

trans-ocr (cmd/trans-ocr)     — standalone OCR CLI
└── OCR providers (internal/ocr)
```

Key design principles:

- **On-demand** — no background daemon. The TUI process starts on first invocation and exits when closed.
- **Pipeline-friendly** — stdin/stdout works naturally with shell pipes.
- **Decoupled** — OCR and translation are independent. `trans-ocr` outputs text, `trans-tui` translates it.

## License

Not yet specified.
