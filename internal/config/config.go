package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type OpenAIConfig struct {
	BaseURL string `toml:"base_url"`
	Model   string `toml:"model"`
}

type GoogleConfig struct {
	BaseURL string `toml:"base_url"`
}

type LibreTranslateConfig struct {
	BaseURL   string `toml:"base_url"`
	APIKeyEnv string `toml:"api_key_env"`
}

type DeepLConfig struct {
	BaseURL string `toml:"base_url"`
}

// CommandConfig configures a local translation provider invoked via an
// external command (argv list executed directly without a shell).
type CommandConfig struct {
	Command []string `toml:"command"`
	Model   string   `toml:"model"`
}

// FallbackProviderConfig configures an optional fallback translation provider
// used when the primary provider fails with a retryable/network error.
// An empty Type disables fallback.
type FallbackProviderConfig struct {
	Type           string               `toml:"type"`
	APIKeyEnv      string               `toml:"api_key_env"`
	Timeout        int                  `toml:"timeout"`
	Proxy          bool                 `toml:"proxy"`
	OpenAI         OpenAIConfig         `toml:"openai"`
	Google         GoogleConfig         `toml:"google"`
	DeepL          DeepLConfig          `toml:"deepl"`
	LibreTranslate LibreTranslateConfig `toml:"libretranslate"`
	Command        CommandConfig        `toml:"command"`

	explicitEmptyAPIKeyEnv bool
}

type ProviderConfig struct {
	Type      string `toml:"type"`
	APIKeyEnv string `toml:"api_key_env"`
	Timeout   int    `toml:"timeout"`
	// Proxy selects how API requests reach the network.
	//
	// true (the default): use the Go standard library's environment proxy
	// mechanism (HTTP_PROXY / HTTPS_PROXY / NO_PROXY). Without environment
	// proxy variables requests go direct, so true does not mean "force
	// traffic through a proxy".
	// false: force a direct connection, ignoring HTTP_PROXY/HTTPS_PROXY.
	//
	// Part of the config fingerprint: it changes the network egress of the
	// running server, so client and server must agree on it.
	Proxy          bool                   `toml:"proxy"`
	OpenAI         OpenAIConfig           `toml:"openai"`
	Google         GoogleConfig           `toml:"google"`
	DeepL          DeepLConfig            `toml:"deepl"`
	LibreTranslate LibreTranslateConfig   `toml:"libretranslate"`
	Command        CommandConfig          `toml:"command"`
	Fallback       FallbackProviderConfig `toml:"fallback"`

	explicitEmptyAPIKeyEnv bool
}

type TranslationConfig struct {
	SourceLang string `toml:"source_lang"`
	TargetLang string `toml:"target_lang"`
	// SystemPrompt is the user-editable base translation strategy prompt for
	// LLM providers (currently openai-compatible). It is not the complete
	// system message: trans-tui appends the source/target language sentences
	// and the final "Return ONLY the translated text, nothing else."
	// constraint programmatically. Empty ("" — whether omitted or set
	// explicitly) means "use DefaultSystemPrompt".
	//
	// Part of the config fingerprint: it is fixed in the provider at server
	// start-up, so client and server must agree on it. The languages are
	// deliberately not part of it — they are per-invocation settings.
	SystemPrompt string `toml:"system_prompt"`
	// DirectiveDelimiter separates source text from an optional inline
	// directive (e.g., "你好 | ja" or "hello || formal"). Supports both
	// single-character (such as "|") and multi-character (such as "||", ">>",
	// "::") delimiters. Backslash escapes a literal delimiter ("\|"), so "\"
	// and newlines ("\n", "\r") are not allowed inside the delimiter. Empty
	// ("" — whether omitted or set explicitly) defaults to
	// DefaultDirectiveDelimiter ("|").
	//
	// Part of the config fingerprint: directive parsing runs on the server,
	// so client and server must agree on the configured delimiter.
	DirectiveDelimiter string `toml:"directive_delimiter"`
}

// DefaultSystemPrompt is the built-in base translation strategy prompt. It
// reproduces the prompt that was hard-coded in the OpenAI-compatible provider
// before translation.system_prompt became configurable, so configs without
// the field keep byte-identical behaviour.
const DefaultSystemPrompt = "You are a professional translator. Translate the user's text accurately and naturally."

// DefaultDirectiveDelimiter is the default separator between source text and
// an optional inline directive.
const DefaultDirectiveDelimiter = "|"

// KeyBindingsConfig holds configurable TUI key bindings.
// Each field is a list of key strings accepted by Bubble Tea
// (e.g. "q", "esc", ",", "，", "ctrl+c").
//
// Every action listed by KeyBindingsConfig.actions must be non-empty after
// Load (Validate enforces this) — an action with no key could never be
// triggered. Cross-action key overlap is allowed: the TUI resolves it by a
// fixed dispatch precedence, not by rejecting the config.
type KeyBindingsConfig struct {
	Quit           []string `toml:"quit"`
	ManualInput    []string `toml:"manual_input"`
	ScrollUp       []string `toml:"scroll_up"`
	ScrollDown     []string `toml:"scroll_down"`
	PageUp         []string `toml:"page_up"`
	PageDown       []string `toml:"page_down"`
	GotoTop        []string `toml:"goto_top"`
	GotoBottom     []string `toml:"goto_bottom"`
	PreviousRecord []string `toml:"previous_record"`
	NextRecord     []string `toml:"next_record"`
	CopyRecord     []string `toml:"copy_record"`
	SpeakRecord    []string `toml:"speak_record"`
	Retry          []string `toml:"retry"`
	DismissError   []string `toml:"dismiss_error"`
	CancelInput    []string `toml:"cancel_input"`
	SubmitInput    []string `toml:"submit_input"`
	CopySelection  []string `toml:"copy_selection"`
}

// keyBindingAction pairs one config field with its TOML name so Validate,
// ResolveKeyBindings and their tests iterate every action in one stable
// order instead of keeping three hand-written lists in sync.
type keyBindingAction struct {
	name string
	keys *[]string
}

// actions returns the actions in a fixed order. The receiver must be a
// pointer so the returned slice aliases the actual fields.
func (kb *KeyBindingsConfig) actions() []keyBindingAction {
	return []keyBindingAction{
		{"quit", &kb.Quit},
		{"manual_input", &kb.ManualInput},
		{"scroll_up", &kb.ScrollUp},
		{"scroll_down", &kb.ScrollDown},
		{"page_up", &kb.PageUp},
		{"page_down", &kb.PageDown},
		{"goto_top", &kb.GotoTop},
		{"goto_bottom", &kb.GotoBottom},
		{"previous_record", &kb.PreviousRecord},
		{"next_record", &kb.NextRecord},
		{"copy_record", &kb.CopyRecord},
		{"speak_record", &kb.SpeakRecord},
		{"retry", &kb.Retry},
		{"dismiss_error", &kb.DismissError},
		{"cancel_input", &kb.CancelInput},
		{"submit_input", &kb.SubmitInput},
		{"copy_selection", &kb.CopySelection},
	}
}

// ---------------------------------------------------------------------------
// Appearance
// ---------------------------------------------------------------------------

// AppearanceConfig is the [appearance] TOML section: colors, section toggles
// and display flags for the TUI. Colors are ANSI palette numbers ("62",
// "235") or hex ("#rrggbb"); an empty string means "unset" (terminal
// default) for component colors. Defaults reproduce the hard-coded styles of
// the pre-config TUI, with one deliberate change: the surface-level
// background defaults to opaque ("235") instead of relying on the terminal
// background (see Background).
type AppearanceConfig struct {
	// TransparentBackground controls the surface-level background.
	//
	// false: the TUI must fill the whole terminal surface (width × height)
	// with Background, so every cell has an explicit background and the
	// window is opaque.
	// true: no surface-level background is painted at all — the terminal's
	// own background shows through. Component backgrounds stay dropped as
	// before, foregrounds/borders are kept, and the selection highlight is
	// kept. Background is not used in this mode.
	TransparentBackground bool `toml:"transparent_background"`
	// Background is the surface-level fallback background painted under the
	// entire TUI when TransparentBackground is false. It uses the same
	// parsing as the other appearance colors: an ANSI palette number
	// ("235") or hex ("#rrggbb"). Cells that already carry a component
	// background (status bar, record cards, selection, ...) keep that color.
	//
	// The default is the non-empty "235": an empty value would produce
	// default-background cells again and contradict the opaque-surface
	// meaning of transparent_background = false. An explicitly empty or
	// unparsable value disables the surface fill (no color can be painted),
	// which is documented in the README as a non-opaque configuration.
	Background  string                `toml:"background"`
	Header      HeaderAppearance      `toml:"header"`
	StatusBar   StatusBarAppearance   `toml:"status_bar"`
	Record      RecordAppearance      `toml:"record"`
	Source      SourceAppearance      `toml:"source"`
	Translation TranslationAppearance `toml:"translation"`
	Error       ErrorAppearance       `toml:"error"`
	ErrorPanel  ErrorPanelAppearance  `toml:"error_panel"`
	Loading     LoadingAppearance     `toml:"loading"`
	Input       InputAppearance       `toml:"input"`
	Selection   SelectionAppearance   `toml:"selection"`
	CopyNotice  CopyNoticeAppearance  `toml:"copy_notice"`
}

type HeaderAppearance struct {
	Enabled         bool   `toml:"enabled"`
	Title           string `toml:"title"`
	ShowRecordCount bool   `toml:"show_record_count"`
	Foreground      string `toml:"foreground"`
	Background      string `toml:"background"`
	Bold            bool   `toml:"bold"`
	PaddingLeft     int    `toml:"padding_left"`
	PaddingRight    int    `toml:"padding_right"`
}

type StatusBarAppearance struct {
	Enabled            bool   `toml:"enabled"`
	ShowRecordCount    bool   `toml:"show_record_count"`
	ShowScrollPosition bool   `toml:"show_scroll_position"`
	ShowInputHint      bool   `toml:"show_input_hint"`
	ShowQuitHint       bool   `toml:"show_quit_hint"`
	ShowCancelHint     bool   `toml:"show_cancel_hint"`
	Foreground         string `toml:"foreground"`
	Background         string `toml:"background"`
	PaddingLeft        int    `toml:"padding_left"`
	PaddingRight       int    `toml:"padding_right"`
}

type RecordAppearance struct {
	BorderForeground       string `toml:"border_foreground"`
	Background             string `toml:"background"`
	ActiveBorderForeground string `toml:"active_border_foreground"`
	ActiveBackground       string `toml:"active_background"`
}

type SourceAppearance struct {
	Foreground string `toml:"foreground"`
	Bold       bool   `toml:"bold"`
}

type TranslationAppearance struct {
	Foreground string `toml:"foreground"`
}

type ErrorAppearance struct {
	Foreground string `toml:"foreground"`
	Bold       bool   `toml:"bold"`
}

type ErrorPanelAppearance struct {
	BorderForeground string `toml:"border_foreground"`
	Foreground       string `toml:"foreground"`
	Background       string `toml:"background"`
}

type LoadingAppearance struct {
	Foreground string `toml:"foreground"`
	Bold       bool   `toml:"bold"`
	Text       string `toml:"text"`
}

type InputAppearance struct {
	BorderForeground string `toml:"border_foreground"`
	Background       string `toml:"background"`
	PromptForeground string `toml:"prompt_foreground"`
	PromptBold       bool   `toml:"prompt_bold"`
}

type SelectionAppearance struct {
	Background string `toml:"background"`
	Foreground string `toml:"foreground"`
}

type CopyNoticeAppearance struct {
	Enabled    bool   `toml:"enabled"`
	Text       string `toml:"text"`
	DurationMs int    `toml:"duration_ms"`
	Foreground string `toml:"foreground"`
	Background string `toml:"background"`
	Bold       bool   `toml:"bold"`
}

// DefaultAppearance returns the appearance defaults. They reproduce the
// hard-coded styles of the original TUI exactly, so omitting [appearance]
// changes nothing about the rendered output.
func DefaultAppearance() AppearanceConfig {
	return AppearanceConfig{
		TransparentBackground: false,
		// Non-empty on purpose: with transparent_background = false the
		// surface must be fillable, so there is never a default of "".
		Background: "235",
		Header: HeaderAppearance{
			Enabled:         true,
			Title:           "trans-tui",
			ShowRecordCount: true,
			Foreground:      "229",
			Background:      "",
			Bold:            true,
			PaddingLeft:     1,
			PaddingRight:    1,
		},
		StatusBar: StatusBarAppearance{
			Enabled:            true,
			ShowRecordCount:    true,
			ShowScrollPosition: true,
			ShowInputHint:      true,
			ShowQuitHint:       true,
			ShowCancelHint:     true,
			Foreground:         "241",
			Background:         "235",
			PaddingLeft:        1,
			PaddingRight:       1,
		},
		Record: RecordAppearance{
			BorderForeground:       "62",
			Background:             "",
			ActiveBorderForeground: "86",
			ActiveBackground:       "",
		},
		Source: SourceAppearance{
			Foreground: "241",
			Bold:       true,
		},
		Translation: TranslationAppearance{
			Foreground: "86",
		},
		Error: ErrorAppearance{
			Foreground: "196",
			Bold:       true,
		},
		ErrorPanel: ErrorPanelAppearance{
			BorderForeground: "196",
			Foreground:       "196",
			Background:       "",
		},
		Loading: LoadingAppearance{
			Foreground: "205",
			Bold:       true,
			Text:       "Translating...",
		},
		Input: InputAppearance{
			BorderForeground: "62",
			Background:       "",
			PromptForeground: "86",
			PromptBold:       true,
		},
		Selection: SelectionAppearance{
			Background: "240",
			Foreground: "15",
		},
		CopyNotice: CopyNoticeAppearance{
			Enabled:    true,
			Text:       "Copied",
			DurationMs: 1500,
			Foreground: "86",
			Background: "",
			Bold:       true,
		},
	}
}

// NavigationConfig controls how record-level navigation (h/l) interacts
// with manual viewport scrolling.
type NavigationConfig struct {
	FollowViewport bool `toml:"follow_viewport"`
}

// DefaultNavigation returns the default navigation settings.
func DefaultNavigation() NavigationConfig {
	return NavigationConfig{
		FollowViewport: true,
	}
}

type BaiduOCRConfig struct {
	BaseURL      string `toml:"base_url"`
	APIKeyEnv    string `toml:"api_key_env"`
	SecretKeyEnv string `toml:"secret_key_env"`
}

type OCRConfig struct {
	Provider     string         `toml:"provider"`
	Model        string         `toml:"model"`
	LanguageType string         `toml:"language_type"`
	Timeout      int            `toml:"timeout"`
	Baidu        BaiduOCRConfig `toml:"baidu"`
}

// TTSConfig configures local text-to-speech playback via an external command.
// An empty Command disables TTS.
type TTSConfig struct {
	Command []string `toml:"command"`
}

type Config struct {
	Provider    ProviderConfig    `toml:"provider"`
	Translation TranslationConfig `toml:"translation"`
	OCR         OCRConfig         `toml:"ocr"`
	TTS         TTSConfig         `toml:"tts"`
	Navigation  NavigationConfig  `toml:"navigation"`
	KeyBindings KeyBindingsConfig `toml:"keybindings"`
	Appearance  AppearanceConfig  `toml:"appearance"`
	SocketPath  string            `toml:"-"`
}

func DefaultConfig() Config {
	cfg := Config{
		Provider: ProviderConfig{
			Type: "openai-compatible",
			// APIKeyEnv is deliberately not pre-filled here: the environment
			// variable name depends on the selected provider type, and a
			// default baked in at this level would survive DecodeFile when the
			// user selects another type. Normalize fills it per type.
			// true = Go's environment proxy (HTTP_PROXY/HTTPS_PROXY/NO_PROXY);
			// direct connection when no proxy variables are set.
			Proxy: true,
			// Fallback is disabled by default (Type == ""), while its Proxy
			// default matches the primary provider when enabled.
			Fallback: FallbackProviderConfig{
				Proxy: true,
			},
		},
		Translation: TranslationConfig{
			SourceLang: "auto",
			// "auto": Chinese input is translated to English, anything else
			// to Chinese. Resolved by the core service before the provider
			// is called. Any explicit language code passes through unchanged.
			TargetLang: "auto",
		},
		Navigation:  DefaultNavigation(),
		KeyBindings: DefaultKeyBindings(),
		Appearance:  DefaultAppearance(),
	}
	// Every remaining default (api_key_env per provider type, timeouts,
	// base URLs, the system prompt, the socket path) has exactly one source:
	// Normalize.
	cfg.Normalize()
	return cfg
}

const defaultConfigTemplate = `# trans-tui default configuration
# API keys are never stored in this file — only the environment variable name.

[provider]
# Provider type: "openai-compatible", "google", "deepl", "libretranslate", or "command"
type = "openai-compatible"

# Name of the environment variable containing the API key.
# Left commented so the value follows provider.type: a concrete
# OPENAI_API_KEY here would be inherited verbatim after switching type, and
# the OpenAI key would be sent to Google or DeepL.
# Set api_key_env = "" explicitly for a keyless local openai-compatible server.
# api_key_env = "OPENAI_API_KEY"

# Request timeout in seconds
timeout = 30

# Proxy for API requests:
#   true  = use the environment proxy (HTTP_PROXY / HTTPS_PROXY / NO_PROXY)
#           when those are set; without them requests go direct
#   false = always connect directly, ignoring HTTP_PROXY / HTTPS_PROXY
# true does not force traffic through a proxy — no environment proxy means
# a direct connection either way.
proxy = true

# api_key_env defaults per provider type when omitted:
#   openai-compatible → OPENAI_API_KEY (or set api_key_env = "" for keyless local endpoints)
#   google            → GOOGLE_TRANSLATE_API_KEY
#   deepl             → DEEPL_API_KEY
#   libretranslate    → unset (optional)
#   command           → unused

[provider.openai]
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"

# [provider.google]
# base_url = "https://translation.googleapis.com/language/translate/v2"

# [provider.deepl]
# The provider appends "/v2/translate" to this URL, so base_url must NOT
# include "/v2". Free plan: api-free.deepl.com — Pro: api.deepl.com
# base_url = "https://api-free.deepl.com"

# [provider.libretranslate]
# base_url = "http://localhost:5000"
# api_key_env = ""

# [provider.command]
# Local command provider (argv list, executed directly without a shell).
# Source text is piped to stdin; TRANS_SOURCE_LANG and TRANS_TARGET_LANG are
# passed in the environment; translated text is read from stdout. Leading "~/"
# is expanded to your home directory. See contrib/argos-translate.sh.
# command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
# model = "argos"

# [provider.fallback]
# Optional fallback provider used automatically when the primary provider
# fails due to network, timeout, or transient server errors (e.g. offline).
# Leave type unset (or commented out) to disable fallback.
# type = "command"
# timeout = 30
# proxy = false
#
# [provider.fallback.command]
# command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
# model = "argos"
#
# Or fall back to a keyless local OpenAI-compatible server (e.g. Ollama):
# [provider.fallback]
# type = "openai-compatible"
# api_key_env = ""
# timeout = 30
# proxy = false
#
# [provider.fallback.openai]
# base_url = "http://127.0.0.1:11434/v1"
# model = "qwen2.5:3b"

[translation]
# Source language ("auto" = detect automatically)
source_lang = "auto"
# Target language ("auto" = Chinese input -> English, otherwise -> Chinese)
target_lang = "auto"
# Base system prompt for LLM translation (openai-compatible today;
# google / deepl / libretranslate / command ignore it). It only
# describes the translation strategy — role, tone, terminology, format
# preservation. The source/target language sentences and the final
# "Return ONLY the translated text, nothing else." constraint are appended
# automatically by trans-tui. Empty string = use the built-in default prompt.
system_prompt = """You are a professional translator. Translate the user's text accurately and naturally."""
# Inline directive delimiter (default "|"). Appending "<delimiter> <directive>"
# after source text overrides the target language or adds instructions (e.g.
# "你好 | ja", "hello | formal"). Supports single-character ("|") and
# multi-character ("||", ">>", "::") delimiters. Escape a literal delimiter
# with a backslash (e.g. "\|"). Empty string = default "|".
directive_delimiter = "|"

[ocr]
# OCR provider: "baidu"
provider = "baidu"

# OCR model/endpoint: "general_basic" (standard), "accurate_basic" (high precision),
# "general", or "accurate"
model = "general_basic"

# Language type for Baidu OCR
language_type = "CHN_ENG"

# Request timeout in seconds
timeout = 30

[ocr.baidu]
base_url = "https://aip.baidubce.com"
api_key_env = "BAIDU_OCR_API_KEY"
secret_key_env = "BAIDU_OCR_SECRET_KEY"

[tts]
# Local TTS command to speak the active record's English text (argv list,
# executed directly without a shell; text is piped to stdin). Leading "~/"
# is expanded to your home directory. Empty list disables TTS.
# command = ["~/.config/trans-tui/scripts/tts.sh"]
command = []

[navigation]
# When true, after manually scrolling the viewport, pressing previous_record (h)
# or next_record (l) anchors to the first record header visible in the viewport:
# h selects the record above it (or clamps to the current record when none
# precedes it), and l selects that first visible header. Consecutive h/l presses
# step across records directly so navigation never stalls on short or tall cards.
# When false, h/l always step relative to the currently active record.
follow_viewport = true

[appearance]
# Surface-level background of the TUI.
#   false = paint background across the whole terminal surface (width x
#           height) so the window is opaque; cells that belong to a
#           component with its own background keep that color.
#   true  = don't paint a surface-level background; let the terminal/foot
#           background show through. Component backgrounds are dropped and
#           the selection highlight is kept. background is then unused.
transparent_background = false
# Surface background color: ANSI palette number or hex. Must be non-empty
# for an opaque window; the default "235" guarantees that.
background = "235"

[appearance.header]
# The one-line title row at the top of the window.
enabled = true
title = "trans-tui"
show_record_count = true
foreground = "229"
background = ""
bold = true
padding_left = 1
padding_right = 1

[appearance.status_bar]
# The one-line info row at the bottom of the window.
enabled = true
show_record_count = true
show_scroll_position = true
show_input_hint = true
show_quit_hint = true
show_cancel_hint = true
foreground = "241"
background = "235"
padding_left = 1
padding_right = 1

[appearance.record]
# Translation cards in the history list.
border_foreground = "62"
background = ""
active_border_foreground = "86"
active_background = ""

[appearance.source]
foreground = "241"
bold = true

[appearance.translation]
foreground = "86"

[appearance.error]
# Error text inside a translation card.
foreground = "196"
bold = true

[appearance.error_panel]
# The bordered warning panel below the history list.
border_foreground = "196"
foreground = "196"
background = ""

[appearance.loading]
foreground = "205"
bold = true
text = "Translating..."

[appearance.input]
# The bordered text input panel.
border_foreground = "62"
background = ""
prompt_foreground = "86"
prompt_bold = true

[appearance.selection]
# Highlight applied to mouse-selected history text.
background = "240"
foreground = "15"

[appearance.copy_notice]
# Brief top-right indicator shown when text is copied to the clipboard.
enabled = true
text = "Copied"
duration_ms = 1500
foreground = "86"
background = ""
bold = true

[keybindings]
# Every action needs at least one key; an empty list is a config error.
# Keys are Bubble Tea key names: "q", "esc", "enter", "up", "pgdown",
# "ctrl+c", "ctrl+shift+c", ... Overlapping keys across actions are allowed;
# the TUI resolves them in a fixed order (dismiss error > quit > manual
# input > scrolling > navigation > copy record > speak record > retry; in
# input mode copy > cancel > submit > typing).
quit = ["q", "ctrl+c", "esc"]
manual_input = [",", "，"]
scroll_up = ["up", "k"]
scroll_down = ["down", "j"]
page_up = ["pgup", "b"]
page_down = ["pgdown", "f"]
goto_top = ["home", "g"]
goto_bottom = ["end", "G"]
previous_record = ["h"]
next_record = ["l"]
copy_record = ["c"]
speak_record = [".", "。"]
retry = ["r"]
dismiss_error = ["esc"]
cancel_input = ["esc"]
submit_input = ["enter"]
copy_selection = ["ctrl+shift+c"]
`

// defaultConfigPath returns the platform-standard default config path:
// ${XDG_CONFIG_HOME}/trans-tui/config.toml (or equivalent via os.UserConfigDir).
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "trans-tui", "config.toml")
}

// ensureDefaultConfig creates the default config directory and template file
// if they do not yet exist. Only called when no explicit -c/--config was given.
func ensureDefaultConfig(path string) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, []byte(defaultConfigTemplate), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Created default config: %s\n", path)
	}
	return nil
}

func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	var md toml.MetaData

	if path != "" {
		// Explicit -c/--config: file must exist.
		var err error
		md, err = toml.DecodeFile(path, &cfg)
		if err != nil {
			return Config{}, err
		}
	} else {
		// No -c: auto-discover default config path.
		dp := DefaultConfigPath()
		if dp != "" {
			if err := ensureDefaultConfig(dp); err != nil {
				// Creation failed (e.g. permission denied). Not fatal —
				// fall through to DecodeFile which handles missing file.
			}
			var err error
			md, err = toml.DecodeFile(dp, &cfg)
			if err != nil && !os.IsNotExist(err) {
				return Config{}, err
			}
		}
	}

	if err := rejectUnknownKeys(md); err != nil {
		return Config{}, err
	}
	resetProviderDefaultsForReplacedType(&cfg, md)
	markExplicitEmptyOpenAIAPIKeyEnv(&cfg, md)
	clearInheritedLibreTranslateKeyOnExplicitEmpty(&cfg, md)
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// resetProviderDefaultsForReplacedType undoes the one default that decoding
// alone cannot get right.
//
// Load starts from DefaultConfig (fully normalized, so provider.api_key_env
// is OPENAI_API_KEY). toml.DecodeFile only overwrites keys the file actually
// contains. A file that says only type = "google" therefore keeps
// OPENAI_API_KEY, and Normalize sees a non-empty value it must respect — the
// exact bug that made google/deepl default variable names unreachable.
//
// The fix is to drop the carried-over value when the file selected a
// different provider type without naming its own variable; Normalize then
// applies that type's default. An api_key_env the file does define is never
// touched, whatever its value.
func resetProviderDefaultsForReplacedType(cfg *Config, md toml.MetaData) {
	if cfg.Provider.Type == "openai-compatible" {
		// The default already belongs to this type; nothing was replaced.
		return
	}
	if !definesKey(md, "provider", "api_key_env") {
		cfg.Provider.APIKeyEnv = ""
	}
}

// markExplicitEmptyOpenAIAPIKeyEnv records when the TOML file explicitly sets
// api_key_env = "" for an openai-compatible provider (primary or fallback).
//
// Normalize defaults an empty api_key_env to OPENAI_API_KEY so configs that
// omit the field remain backwards-compatible, and cannot distinguish "omitted"
// from "explicitly set to the empty string" on its own. An explicit empty
// string is how a user configures a keyless local OpenAI-compatible server
// (e.g. Ollama or llama.cpp), so Load records that intent from the decoded
// metadata before Normalize runs.
func markExplicitEmptyOpenAIAPIKeyEnv(cfg *Config, md toml.MetaData) {
	if cfg.Provider.Type == "openai-compatible" &&
		definesKey(md, "provider", "api_key_env") &&
		cfg.Provider.APIKeyEnv == "" {
		cfg.Provider.explicitEmptyAPIKeyEnv = true
	}
	if cfg.Provider.Fallback.Type == "openai-compatible" &&
		definesKey(md, "provider", "fallback", "api_key_env") &&
		cfg.Provider.Fallback.APIKeyEnv == "" {
		cfg.Provider.Fallback.explicitEmptyAPIKeyEnv = true
	}
}

// clearInheritedLibreTranslateKeyOnExplicitEmpty honours an explicit empty
// api_key_env in [provider.libretranslate] and [provider.fallback.libretranslate].
//
// Normalize inherits the provider's api_key_env into the LibreTranslate
// sub-section when the sub-section leaves it empty, because a self-hosted
// instance usually has no key of its own. That rule cannot distinguish
// "omitted" from "explicitly set to the empty string", and the latter is how
// a user says "this instance needs no key". Without this step the inherited
// provider-level name would win and a key meant for another provider would be
// sent to a keyless instance.
//
// Only Load can see the difference (through the decoded metadata), so it
// neutralizes the provider-level value before Normalize runs; Normalize itself
// stays the single place that fills defaults.
func clearInheritedLibreTranslateKeyOnExplicitEmpty(cfg *Config, md toml.MetaData) {
	if cfg.Provider.Type == "libretranslate" &&
		definesKey(md, "provider", "libretranslate", "api_key_env") &&
		cfg.Provider.LibreTranslate.APIKeyEnv == "" {
		cfg.Provider.APIKeyEnv = ""
	}
	if cfg.Provider.Fallback.Type == "libretranslate" &&
		definesKey(md, "provider", "fallback", "libretranslate", "api_key_env") &&
		cfg.Provider.Fallback.LibreTranslate.APIKeyEnv == "" {
		cfg.Provider.Fallback.APIKeyEnv = ""
	}
}

// definesKey reports whether the file declared the given key path, matching
// each segment case-insensitively the way the decoder matches struct fields.
// toml.MetaData.IsDefined is a case-sensitive map lookup, so a file that
// spells a key API_KEY_ENV sets the field while IsDefined reports false.
func definesKey(md toml.MetaData, path ...string) bool {
	for _, key := range md.Keys() {
		if len(key) != len(path) {
			continue
		}
		match := true
		for i := range path {
			if !strings.EqualFold(key[i], path[i]) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// rejectUnknownKeys turns silently ignored TOML into a load error. Without
// this, a typo like transparent_bg = true or [keybinding] falls back to the
// defaults with no diagnostic at all, which is very hard to debug. The error
// names every undecoded key, in the stable order the parser reports them.
func rejectUnknownKeys(md toml.MetaData) error {
	keys := md.Undecoded()
	if len(keys) == 0 {
		return nil
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.String()
	}
	return fmt.Errorf("unknown configuration key(s): %s", strings.Join(names, ", "))
}

// Default API key environment variable names per provider type. These used to
// be scattered as fallbacks in the runtime and the provider constructors;
// Normalize is now their only source, so a loaded config and a config built
// in code resolve the same values.
const (
	DefaultOpenAIAPIKeyEnv       = "OPENAI_API_KEY"
	DefaultGoogleAPIKeyEnv       = "GOOGLE_TRANSLATE_API_KEY"
	DefaultDeepLAPIKeyEnv        = "DEEPL_API_KEY"
	DefaultLibreTranslateBaseURL = "http://localhost:5000"
	DefaultOpenAIBaseURL         = "https://api.openai.com/v1"
	DefaultOpenAIModel           = "gpt-4o-mini"
	DefaultGoogleBaseURL         = "https://translation.googleapis.com/language/translate/v2"
	DefaultDeepLBaseURL          = "https://api-free.deepl.com"
	DefaultBaiduOCRBaseURL       = "https://aip.baidubce.com"
	DefaultBaiduOCRAPIKeyEnv     = "BAIDU_OCR_API_KEY"
	DefaultBaiduOCRSecretKeyEnv  = "BAIDU_OCR_SECRET_KEY"
	defaultProviderTimeout       = 30
	defaultOCRProvider           = "baidu"
	defaultOCRModel              = "general_basic"
	defaultOCRLanguageType       = "CHN_ENG"
)

// Normalize resolves every "unset means default" field to its concrete value
// in one place. It is idempotent and safe to call on a Config that was built
// in code rather than decoded from TOML, which is what makes Load, the
// runtime and Fingerprint agree on defaults.
//
// What it does NOT do: pick a provider type. Type is identity, and silently
// substituting one would hide a misconfiguration; Validate rejects an empty
// or unknown type instead.
func (c *Config) Normalize() {
	c.normalizeProvider()
	c.normalizeTranslation()
	c.normalizeOCR()
	c.normalizeTTS()

	if c.SocketPath == "" {
		c.SocketPath = defaultSocketPath()
	}
}

// normalizeProvider fills the default that belongs to the selected provider
// type (and the fallback provider when fallback.type is non-empty). The
// api_key_env fallback is keyed on Type: a config that only says
// type = "google" must read GOOGLE_TRANSLATE_API_KEY, never OPENAI_API_KEY.
func (c *Config) normalizeProvider() {
	p := &c.Provider
	normalizeProviderFields(
		p.Type,
		&p.APIKeyEnv,
		&p.explicitEmptyAPIKeyEnv,
		&p.Timeout,
		&p.OpenAI,
		&p.Google,
		&p.DeepL,
		&p.LibreTranslate,
		&p.Command,
	)

	// Fallback is disabled when Type is empty; do not populate defaults into
	// an inactive fallback section.
	if p.Fallback.Type != "" {
		fb := &p.Fallback
		normalizeProviderFields(
			fb.Type,
			&fb.APIKeyEnv,
			&fb.explicitEmptyAPIKeyEnv,
			&fb.Timeout,
			&fb.OpenAI,
			&fb.Google,
			&fb.DeepL,
			&fb.LibreTranslate,
			&fb.Command,
		)
	}
}

func normalizeProviderFields(
	providerType string,
	apiKeyEnv *string,
	explicitEmptyAPIKeyEnv *bool,
	timeout *int,
	openai *OpenAIConfig,
	google *GoogleConfig,
	deepl *DeepLConfig,
	libre *LibreTranslateConfig,
	cmd *CommandConfig,
) {
	if *timeout == 0 {
		*timeout = defaultProviderTimeout
	}

	switch providerType {
	case "openai-compatible":
		if *apiKeyEnv == "" {
			if !*explicitEmptyAPIKeyEnv {
				*apiKeyEnv = DefaultOpenAIAPIKeyEnv
			}
		} else {
			*explicitEmptyAPIKeyEnv = false
		}
		if openai.BaseURL == "" {
			openai.BaseURL = DefaultOpenAIBaseURL
		}
		if openai.Model == "" {
			openai.Model = DefaultOpenAIModel
		}
	case "google":
		if *apiKeyEnv == "" {
			*apiKeyEnv = DefaultGoogleAPIKeyEnv
		}
		if google.BaseURL == "" {
			google.BaseURL = DefaultGoogleBaseURL
		}
	case "deepl":
		if *apiKeyEnv == "" {
			*apiKeyEnv = DefaultDeepLAPIKeyEnv
		}
		if deepl.BaseURL == "" {
			deepl.BaseURL = DefaultDeepLBaseURL
		}
	case "libretranslate":
		// LibreTranslate's key is optional (self-hosted instances often run
		// without one), and its own section wins over the provider-level field
		// so a config can keep the provider-wide setting for other types. Load
		// additionally clears the provider-level value when the sub-section
		// set an explicit empty string ("send no key"), which this function
		// cannot distinguish from an omitted key.
		if libre.APIKeyEnv == "" && *apiKeyEnv != "" {
			libre.APIKeyEnv = *apiKeyEnv
		}
		if libre.BaseURL == "" {
			libre.BaseURL = DefaultLibreTranslateBaseURL
		}
	case "command":
		cmd.Command = normalizeCommandSlice(cmd.Command)
	}
}

// normalizeTranslation treats an explicitly empty system_prompt or
// directive_delimiter exactly like an omitted one, so behaviour and
// fingerprints stay identical for both. Intentional spaces in a non-blank
// multi-character directive_delimiter (e.g. " -> ") are preserved verbatim;
// whitespace-only values are left intact for Validate to reject.
func (c *Config) normalizeTranslation() {
	if c.Translation.SystemPrompt == "" {
		c.Translation.SystemPrompt = DefaultSystemPrompt
	}
	if c.Translation.DirectiveDelimiter == "" {
		c.Translation.DirectiveDelimiter = DefaultDirectiveDelimiter
	}
}

func (c *Config) normalizeOCR() {
	o := &c.OCR
	if o.Timeout == 0 {
		o.Timeout = defaultProviderTimeout
	}
	if o.Provider == "" {
		o.Provider = defaultOCRProvider
	}
	if o.Model == "" {
		o.Model = defaultOCRModel
	}
	if o.LanguageType == "" {
		o.LanguageType = defaultOCRLanguageType
	}
	if o.Baidu.BaseURL == "" {
		o.Baidu.BaseURL = DefaultBaiduOCRBaseURL
	}
	if o.Baidu.APIKeyEnv == "" {
		o.Baidu.APIKeyEnv = DefaultBaiduOCRAPIKeyEnv
	}
	if o.Baidu.SecretKeyEnv == "" {
		o.Baidu.SecretKeyEnv = DefaultBaiduOCRSecretKeyEnv
	}
}

// normalizeCommandSlice collapses an empty command slice to nil (so omitted
// commands and explicit command = [] produce identical normalized configs and
// fingerprints) and expands leading "~" or "~/" on command elements without
// mutating any shared backing array.
func normalizeCommandSlice(cmd []string) []string {
	if len(cmd) == 0 {
		return nil
	}
	home, err := os.UserHomeDir()
	expanded := make([]string, len(cmd))
	for i, arg := range cmd {
		if err == nil && home != "" {
			if arg == "~" {
				arg = home
			} else if strings.HasPrefix(arg, "~/") {
				arg = filepath.Join(home, arg[2:])
			}
		}
		expanded[i] = arg
	}
	return expanded
}

// normalizeTTS collapses an empty command slice to nil and expands leading
// "~" or "~/" on command elements without mutating any shared backing array.
func (c *Config) normalizeTTS() {
	c.TTS.Command = normalizeCommandSlice(c.TTS.Command)
}

// Valid provider and OCR provider types. Kept as explicit lists so Validate
// and the runtime's provider switch cannot drift apart silently.
var (
	validProviderTypes    = []string{"openai-compatible", "google", "deepl", "libretranslate", "command"}
	validOCRProviderTypes = []string{"baidu"}
)

func (c Config) Validate() error {
	if c.Provider.Type == "" {
		return fmt.Errorf("provider type is required")
	}
	if !contains(validProviderTypes, c.Provider.Type) {
		return fmt.Errorf("unknown provider type %q (supported: %s)",
			c.Provider.Type, strings.Join(validProviderTypes, ", "))
	}
	if c.Provider.Type == "command" {
		if err := validateCommandConfig("provider.command.command", c.Provider.Command); err != nil {
			return err
		}
	}
	if !contains(validOCRProviderTypes, c.OCR.Provider) {
		return fmt.Errorf("unknown ocr provider %q (supported: %s)",
			c.OCR.Provider, strings.Join(validOCRProviderTypes, ", "))
	}
	if c.Provider.Timeout < 0 {
		return fmt.Errorf("provider.timeout must not be negative (got %d)", c.Provider.Timeout)
	}
	if c.Provider.Fallback.Type != "" {
		if !contains(validProviderTypes, c.Provider.Fallback.Type) {
			return fmt.Errorf("unknown provider.fallback.type %q (supported: %s)",
				c.Provider.Fallback.Type, strings.Join(validProviderTypes, ", "))
		}
		if c.Provider.Fallback.Timeout < 0 {
			return fmt.Errorf("provider.fallback.timeout must not be negative (got %d)", c.Provider.Fallback.Timeout)
		}
		if c.Provider.Fallback.Type == "command" {
			if err := validateCommandConfig("provider.fallback.command.command", c.Provider.Fallback.Command); err != nil {
				return err
			}
		}
	}
	if c.OCR.Timeout < 0 {
		return fmt.Errorf("ocr.timeout must not be negative (got %d)", c.OCR.Timeout)
	}
	for _, a := range []struct {
		name        string
		left, right int
	}{
		{"header", c.Appearance.Header.PaddingLeft, c.Appearance.Header.PaddingRight},
		{"status_bar", c.Appearance.StatusBar.PaddingLeft, c.Appearance.StatusBar.PaddingRight},
	} {
		if a.left < 0 || a.right < 0 {
			return fmt.Errorf("appearance.%s padding must not be negative (got left=%d right=%d)",
				a.name, a.left, a.right)
		}
	}
	if c.Appearance.CopyNotice.DurationMs < 0 {
		return fmt.Errorf("appearance.copy_notice.duration_ms must not be negative (got %d)", c.Appearance.CopyNotice.DurationMs)
	}
	// An explicitly empty language is not "auto" — ResolveTargetLang only
	// special-cases "auto", and the providers do not agree on what "" means
	// (openai-compatible silently omits the sentence; google and deepl send
	// an empty target to the API and the request fails there with the
	// provider's own message). Reject it at load time with a name the user
	// can find in their config file.
	if c.Translation.SourceLang == "" {
		return fmt.Errorf("translation.source_lang must not be empty (use \"auto\" or a language code)")
	}
	if c.Translation.TargetLang == "" {
		return fmt.Errorf("translation.target_lang must not be empty (use \"auto\" or a language code)")
	}
	if strings.TrimSpace(c.Translation.DirectiveDelimiter) == "" {
		return fmt.Errorf("translation.directive_delimiter must not be empty or whitespace-only")
	}
	if strings.ContainsAny(c.Translation.DirectiveDelimiter, "\n\r\\") {
		return fmt.Errorf("translation.directive_delimiter must not contain newlines or backslash (got %q)", c.Translation.DirectiveDelimiter)
	}
	if len(c.TTS.Command) > 0 && strings.TrimSpace(c.TTS.Command[0]) == "" {
		return fmt.Errorf("tts.command[0] must not be empty")
	}
	if err := c.KeyBindings.Validate(); err != nil {
		return err
	}
	return nil
}

func validateCommandConfig(field string, cmd CommandConfig) error {
	if len(cmd.Command) == 0 {
		return fmt.Errorf("%s must not be empty", field)
	}
	if strings.TrimSpace(cmd.Command[0]) == "" {
		return fmt.Errorf("%s[0] must not be empty", field)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// DefaultKeyBindings returns the program's hardcoded default key bindings.
func DefaultKeyBindings() KeyBindingsConfig {
	return KeyBindingsConfig{
		Quit:           []string{"q", "ctrl+c", "esc"},
		ManualInput:    []string{",", "，"},
		ScrollUp:       []string{"up", "k"},
		ScrollDown:     []string{"down", "j"},
		PageUp:         []string{"pgup", "b"},
		PageDown:       []string{"pgdown", "f"},
		GotoTop:        []string{"home", "g"},
		GotoBottom:     []string{"end", "G"},
		PreviousRecord: []string{"h"},
		NextRecord:     []string{"l"},
		CopyRecord:     []string{"c"},
		SpeakRecord:    []string{".", "。"},
		Retry:          []string{"r"},
		DismissError:   []string{"esc"},
		CancelInput:    []string{"esc"},
		SubmitInput:    []string{"enter"},
		CopySelection:  []string{"ctrl+shift+c"},
	}
}

// Validate checks that every configurable action has at least one key.
// Cross-action overlaps (esc on several actions, for example) are legal —
// the TUI resolves them by dispatch precedence — so only empty lists fail.
func (kb KeyBindingsConfig) Validate() error {
	for _, a := range kb.actions() {
		if len(*a.keys) == 0 {
			return fmt.Errorf("keybindings.%s must not be empty", a.name)
		}
		// A whitespace-only key is not a Bubble Tea key name: it would pass
		// the length check but can never match a key press, silently
		// disabling the action.
		for _, k := range *a.keys {
			if strings.TrimSpace(k) == "" {
				return fmt.Errorf("keybindings.%s contains a blank key", a.name)
			}
		}
	}
	return nil
}

// ResolveKeyBindings merges user-supplied keybindings with the program
// defaults: any action left empty (section omitted, field omitted, or a
// programmatically built Config{}) falls back to its default keys.
func ResolveKeyBindings(kb KeyBindingsConfig) KeyBindingsConfig {
	def := DefaultKeyBindings()
	got, want := kb.actions(), def.actions()
	for i := range got {
		if len(*got[i].keys) == 0 {
			*got[i].keys = *want[i].keys
		}
	}
	return kb
}

// ResolveKeyBindings merges the user-supplied keybindings with the program
// defaults. Empty/missing fields fall back to the program defaults.
func (c Config) ResolveKeyBindings() KeyBindingsConfig {
	return ResolveKeyBindings(c.KeyBindings)
}

// fallbackFingerprintInput is the hashed view of an active [provider.fallback]
// configuration. When Fallback.Type is empty, fingerprintInput.Fallback stays
// nil (and is omitted by json:"fallback,omitempty") so existing configs without
// fallback produce the exact same SHA-256 fingerprint as before.
type fallbackFingerprintInput struct {
	Type           string                `json:"type"`
	Timeout        int                   `json:"timeout"`
	Proxy          bool                  `json:"proxy"`
	APIKeyEnv      string                `json:"api_key_env,omitempty"`
	OpenAI         *OpenAIConfig         `json:"openai,omitempty"`
	Google         *GoogleConfig         `json:"google,omitempty"`
	DeepL          *DeepLConfig          `json:"deepl,omitempty"`
	LibreTranslate *LibreTranslateConfig `json:"libretranslate,omitempty"`
	Command        *CommandConfig        `json:"command,omitempty"`
}

// fingerprintInput is the hashed view of a Config: the provider identity that
// the running server actually uses, plus the settings that change how a client
// renders. It is serialized as JSON — the previous fmt.Sprintf("%+v") ignored
// the struct tags and produced a positional dump that changed whenever a field
// was added, which is not a contract worth pinning.
type fingerprintInput struct {
	Type    string `json:"type"`
	Timeout int    `json:"timeout"`
	Proxy   bool   `json:"proxy"`
	// APIKeyEnv is included per active provider only (below), because that is
	// where the variable name actually lives for each type.
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// Exactly one provider block is populated, selected by Type. Fields of
	// providers that are not in use never reach the hash: editing an unused
	// [provider.openai] model must not invalidate a running deepl server.
	OpenAI         *OpenAIConfig             `json:"openai,omitempty"`
	Google         *GoogleConfig             `json:"google,omitempty"`
	DeepL          *DeepLConfig              `json:"deepl,omitempty"`
	LibreTranslate *LibreTranslateConfig     `json:"libretranslate,omitempty"`
	Command        *CommandConfig            `json:"command,omitempty"`
	Fallback       *fallbackFingerprintInput `json:"fallback,omitempty"`
	// Appearance, keybindings, navigation, and TTS are part of the fingerprint:
	// a client whose TUI would render, bind keys, or speak text differently
	// from the running server must not attach to it. The translation system
	// prompt and directive delimiter are part of it too: they are fixed in the
	// server at start-up, so a client with different settings must not reuse
	// that server. Translation languages are deliberately excluded — they are
	// per-invocation settings, sent with every request, not provider identity.
	Appearance  AppearanceConfig  `json:"appearance"`
	KeyBindings KeyBindingsConfig `json:"keybindings"`
	Navigation  NavigationConfig  `json:"navigation"`
	TTS         TTSConfig         `json:"tts"`
	// TranslationSystemPrompt is the resolved translation.system_prompt.
	TranslationSystemPrompt string `json:"translation_system_prompt"`
	// TranslationDirectiveDelimiter is the resolved translation.directive_delimiter.
	TranslationDirectiveDelimiter string `json:"translation_directive_delimiter"`
}

// Fingerprint identifies the configuration a server was started with, so a
// client can refuse to attach to a server that would behave differently.
//
// Two invariants make it trustworthy:
//
//   - Omitted and explicitly-default fields hash the same, because Normalize
//     resolves both to the same value before anything is hashed.
//   - Only the active provider's block participates, so a config change that
//     cannot affect the running process does not invalidate it.
//
// Fingerprint works on a copy: it never mutates the receiver.
func (c Config) Fingerprint() string {
	c.Normalize()

	input := fingerprintInput{
		Type:    c.Provider.Type,
		Timeout: c.Provider.Timeout,
		// Proxy is deliberately part of the fingerprint: proxy=true and
		// proxy=false leave the process through different network egresses,
		// so a client and server disagreeing on it must not share a socket.
		Proxy:                         c.Provider.Proxy,
		Appearance:                    c.Appearance,
		KeyBindings:                   c.KeyBindings,
		Navigation:                    c.Navigation,
		TTS:                           c.TTS,
		TranslationSystemPrompt:       c.Translation.SystemPrompt,
		TranslationDirectiveDelimiter: c.Translation.DirectiveDelimiter,
	}

	switch c.Provider.Type {
	case "openai-compatible":
		input.APIKeyEnv = c.Provider.APIKeyEnv
		block := c.Provider.OpenAI
		input.OpenAI = &block
	case "google":
		input.APIKeyEnv = c.Provider.APIKeyEnv
		block := c.Provider.Google
		input.Google = &block
	case "deepl":
		input.APIKeyEnv = c.Provider.APIKeyEnv
		block := c.Provider.DeepL
		input.DeepL = &block
	case "libretranslate":
		// LibreTranslate reads its key variable from its own section (the
		// one Normalize resolved), not the top-level field.
		block := c.Provider.LibreTranslate
		input.LibreTranslate = &block
	case "command":
		block := c.Provider.Command
		input.Command = &block
	}

	if c.Provider.Fallback.Type != "" {
		fb := &fallbackFingerprintInput{
			Type:    c.Provider.Fallback.Type,
			Timeout: c.Provider.Fallback.Timeout,
			Proxy:   c.Provider.Fallback.Proxy,
		}
		switch c.Provider.Fallback.Type {
		case "openai-compatible":
			fb.APIKeyEnv = c.Provider.Fallback.APIKeyEnv
			block := c.Provider.Fallback.OpenAI
			fb.OpenAI = &block
		case "google":
			fb.APIKeyEnv = c.Provider.Fallback.APIKeyEnv
			block := c.Provider.Fallback.Google
			fb.Google = &block
		case "deepl":
			fb.APIKeyEnv = c.Provider.Fallback.APIKeyEnv
			block := c.Provider.Fallback.DeepL
			fb.DeepL = &block
		case "libretranslate":
			block := c.Provider.Fallback.LibreTranslate
			fb.LibreTranslate = &block
		case "command":
			block := c.Provider.Fallback.Command
			fb.Command = &block
		}
		input.Fallback = fb
	}

	data, err := json.Marshal(input)
	if err != nil {
		// Every field is a plain string/bool/int/slice: marshalling cannot
		// fail. Fall back to the type name rather than panicking in a server
		// process.
		data = []byte(c.Provider.Type)
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func defaultSocketPath() string {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = filepath.Join(os.TempDir(), "trans-tui")
	}
	return filepath.Join(runtimeDir, "trans-tui.sock")
}
