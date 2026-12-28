package config

import (
	"strings"
	"testing"
)

// --- Unknown TOML keys -----------------------------------------------------
//
// A misspelled key used to be silently ignored: the program ran with defaults
// and the user had no way to see why their setting had no effect.

func TestLoadRejectsUnknownKeys(t *testing.T) {
	cases := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "misspelled appearance field",
			toml: "[provider]\ntype = \"openai-compatible\"\n\n[appearance]\ntransparent_bg = true\n",
			want: "appearance.transparent_bg",
		},
		{
			name: "misspelled section",
			toml: "[provider]\ntype = \"openai-compatible\"\n\n[keybinding]\nquit = [\"q\"]\n",
			want: "keybinding",
		},
		{
			name: "misspelled provider field",
			toml: "[provider]\ntype = \"openai-compatible\"\nmodel = \"x\"\n",
			want: "provider.model",
		},
		{
			name: "unknown provider sub-section",
			toml: "[provider]\ntype = \"openai-compatible\"\n\n[provider.gemini]\nbase_url = \"x\"\n",
			want: "provider.gemini",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tc.toml))
			if err == nil {
				t.Fatalf("Load accepted a config with an unknown key; want an error mentioning %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to name %q", err, tc.want)
			}
		})
	}
}

// Unknown keys are reported all at once, not one per run.
func TestLoadRejectsUnknownKeysReportsAll(t *testing.T) {
	_, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\nbogus_one = 1\nbogus_two = 2\n"))
	if err == nil {
		t.Fatal("Load accepted unknown keys")
	}
	for _, want := range []string{"provider.bogus_one", "provider.bogus_two"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
}

// A valid config must keep loading: the strictness check cannot reject keys
// the code does understand.
func TestLoadAcceptsEveryDocumentedSection(t *testing.T) {
	_, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
api_key_env = "K"
timeout = 30
proxy = false

[provider.openai]
base_url = "https://example.invalid"
model = "m"

[provider.google]
base_url = "https://example.invalid"

[provider.deepl]
base_url = "https://example.invalid"

[provider.libretranslate]
base_url = "http://example.invalid"
api_key_env = "L"

[provider.command]
command = ["/usr/bin/argos-translate.sh"]
model = "argos"

[provider.fallback]
type = "command"
api_key_env = ""
timeout = 20
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:11434/v1"
model = "qwen2.5:3b"

[provider.fallback.google]
base_url = "https://example.invalid"

[provider.fallback.deepl]
base_url = "https://example.invalid"

[provider.fallback.libretranslate]
base_url = "http://example.invalid"
api_key_env = "FL"

[provider.fallback.command]
command = ["/usr/bin/argos-translate.sh"]
model = "argos"

[translation]
source_lang = "auto"
target_lang = "auto"
system_prompt = "p"
directive_delimiter = "||"

[ocr]
provider = "baidu"
model = "general_basic"
language_type = "CHN_ENG"
timeout = 10

[ocr.baidu]
base_url = "https://example.invalid"
api_key_env = "A"
secret_key_env = "S"

[tts]
command = ["/usr/bin/echo", "-"]

[navigation]
follow_viewport = false

[appearance.record]
border_foreground = "62"
background = ""
active_border_foreground = "86"
active_background = "236"

[appearance.copy_notice]
enabled = true
text = "Copied"
duration_ms = 1200
foreground = "86"
background = ""
bold = true

[keybindings]
quit = ["q"]
copy_record = ["c"]
speak_record = [".", "。"]
`))
	if err != nil {
		t.Fatalf("Load rejected a fully-populated valid config: %v", err)
	}
}

// --- Validate -------------------------------------------------------------

func TestValidateRejectsUnknownProviderType(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Provider.Type = "bogus"
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate accepted provider.type = bogus")
	}
	if !strings.Contains(err.Error(), "bogus") {
		t.Errorf("error = %q, want it to name the offending type", err)
	}
}

func TestValidateRejectsUnknownOCRProvider(t *testing.T) {
	cfg := DefaultConfig()
	cfg.OCR.Provider = "tesseract"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted an unknown ocr.provider")
	}
}

// Negative timeouts are not "a very short timeout" in net/http: a
// non-positive Client.Timeout disables the timeout entirely, so the value is
// silently the opposite of what the user wrote.
func TestValidateRejectsNegativeTimeouts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Provider.Timeout = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted a negative provider timeout")
	}

	cfg = DefaultConfig()
	cfg.OCR.Timeout = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted a negative ocr timeout")
	}
}

func TestValidateRejectsNegativePadding(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Appearance.Header.PaddingLeft = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted negative header padding")
	}

	cfg = DefaultConfig()
	cfg.Appearance.StatusBar.PaddingRight = -2
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted negative status bar padding")
	}
}

// A key list of blank strings passes a length check but can never match a key
// press, silently disabling the action.
func TestValidateRejectsBlankKeys(t *testing.T) {
	cases := []struct {
		name string
		set  func(*KeyBindingsConfig)
	}{
		{"empty string", func(kb *KeyBindingsConfig) { kb.Quit = []string{""} }},
		{"spaces", func(kb *KeyBindingsConfig) { kb.Quit = []string{"   "} }},
		{"tab", func(kb *KeyBindingsConfig) { kb.ManualInput = []string{"\t"} }},
		{"one blank among valid", func(kb *KeyBindingsConfig) { kb.Retry = []string{"r", ""} }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kb := DefaultKeyBindings()
			tc.set(&kb)
			if err := kb.Validate(); err == nil {
				t.Fatal("Validate accepted a blank key")
			}
		})
	}
}

// Loading a config with a blank key must fail too, not just the direct
// Validate call.
func TestLoadRejectsBlankKey(t *testing.T) {
	_, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[keybindings]\nquit = [\"  \"]\n"))
	if err == nil {
		t.Fatal("Load accepted quit = [\"  \"]")
	}
}

func TestValidateAcceptsDefaultConfig(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Errorf("DefaultConfig does not validate: %v", err)
	}
}

// An explicitly empty language is not "auto": ResolveTargetLang special-cases
// only "auto", and the providers disagree on what "" means (openai-compatible
// silently omits the sentence; google/deepl send an empty target to the API
// and fail there). The config file is the right place to catch it.
func TestValidateRejectsEmptyLanguages(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{"empty source_lang", "[provider]\ntype = \"deepl\"\n\n[translation]\nsource_lang = \"\"\ntarget_lang = \"en\"\n"},
		{"empty target_lang", "[provider]\ntype = \"deepl\"\n\n[translation]\nsource_lang = \"auto\"\ntarget_lang = \"\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeTempConfig(t, tc.toml))
			if err == nil {
				t.Fatal("Load accepted an empty language")
			}
			if !strings.Contains(err.Error(), "must not be empty") {
				t.Errorf("error = %q, want it to name the empty language", err)
			}
		})
	}

	// "auto" and explicit codes stay valid.
	if _, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n\n[translation]\nsource_lang = \"auto\"\ntarget_lang = \"en\"\n")); err != nil {
		t.Errorf("Load rejected auto/en: %v", err)
	}
}

// Validate must not reject a legitimate zero timeout: it means "unset" and
// Normalize resolves it to the default before Validate runs in Load.
func TestValidateRejectsNegativeCopyNoticeDuration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Appearance.CopyNotice.DurationMs = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted negative copy_notice.duration_ms")
	}

	cfg.Appearance.CopyNotice.DurationMs = 0
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate rejected zero copy_notice.duration_ms: %v", err)
	}
}

func TestValidateAcceptsZeroTimeout(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Provider.Timeout = 0
	cfg.OCR.Timeout = 0
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate rejected a zero timeout: %v", err)
	}
}
