# Project Instructions

## Architecture Boundaries

- `internal/core` must not import `bubbletea` or any UI framework; its event structs stay framework-free so `ui/tui` can use them directly as Tea messages.
- `ui/tui` must not import `internal/ipc`; TUI ↔ backend communication goes through `internal/core` events, wired only in `internal/runtime`.
- `internal/translator`, `internal/ocr`, and `internal/tts` are leaf packages with no imports from other packages in this repo.

## Stack

- Uses Bubble Tea **v2**: import `charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, and `charm.land/lipgloss/v2` (not `github.com/charmbracelet/*`).

## Platform & Security Constraints

- Linux + Wayland only; clipboard uses OSC52 (`stderr`, works over SSH).
- Do not introduce X11 dependencies.
- Do not create a systemd service or permanent daemon.
- Never store API keys in TOML or any file (store only env var names such as `api_key_env`), never hardcode keys, and never log `Authorization` headers.
