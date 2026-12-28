package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// --- Command provider -------------------------------------------------------

func TestNormalizeCommandTildeExpansionAndNoMutation(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	original := []string{
		"~",
		"~/",
		"~/.local/bin/argos-translate.sh",
		"--flag",
		"/usr/bin/env",
		"~otheruser/bin/tr",
		"~otheruser",
		"--path=~/literal",
	}
	backing := append([]string(nil), original...)

	cfg := DefaultConfig()
	cfg.Provider.Type = "command"
	cfg.Provider.Command.Command = backing
	cfg.Provider.Command.Model = "argos"
	cfg.Normalize()

	want := []string{
		fakeHome,
		fakeHome,
		filepath.Join(fakeHome, ".local/bin/argos-translate.sh"),
		"--flag",
		"/usr/bin/env",
		"~otheruser/bin/tr",
		"~otheruser",
		"--path=~/literal",
	}
	if !reflect.DeepEqual(cfg.Provider.Command.Command, want) {
		t.Errorf("normalized command =\n  %#v\nwant:\n  %#v", cfg.Provider.Command.Command, want)
	}
	if !reflect.DeepEqual(backing, original) {
		t.Errorf("Normalize mutated caller's backing slice:\n  got  = %#v\n  want = %#v", backing, original)
	}

	// Idempotent on second call.
	cfg.Normalize()
	if !reflect.DeepEqual(cfg.Provider.Command.Command, want) {
		t.Errorf("second Normalize changed command = %#v, want %#v", cfg.Provider.Command.Command, want)
	}
}

func TestNormalizeCommandEmptySliceCollapsesToNil(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Provider.Type = "command"
	cfg.Provider.Command.Command = []string{}
	cfg.Normalize()

	if cfg.Provider.Command.Command != nil {
		t.Errorf("empty command slice normalized to %#v, want nil", cfg.Provider.Command.Command)
	}
}

func TestLoadCommandProviderFromTOML(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	cfg, err := Load(writeTempConfig(t, `[provider]
type = "command"

[provider.command]
command = ["~/.local/bin/argos-translate.sh", "--quiet"]
model = "argos"
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Provider.APIKeyEnv != "" {
		t.Errorf("command provider api_key_env = %q, want empty", cfg.Provider.APIKeyEnv)
	}
	if cfg.Provider.Timeout != 30 {
		t.Errorf("command provider timeout = %d, want 30", cfg.Provider.Timeout)
	}
	want := []string{filepath.Join(fakeHome, ".local/bin/argos-translate.sh"), "--quiet"}
	if !reflect.DeepEqual(cfg.Provider.Command.Command, want) {
		t.Errorf("provider.command.command = %#v, want %#v", cfg.Provider.Command.Command, want)
	}
	if cfg.Provider.Command.Model != "argos" {
		t.Errorf("provider.command.model = %q, want %q", cfg.Provider.Command.Model, "argos")
	}
}

func TestValidateCommandProvider(t *testing.T) {
	invalidCases := []struct {
		name string
		cmd  []string
		want string
	}{
		{"nil command", nil, "provider.command.command"},
		{"empty slice", []string{}, "provider.command.command"},
		{"empty executable", []string{""}, "provider.command.command[0]"},
		{"spaces executable", []string{"   ", "--arg"}, "provider.command.command[0]"},
		{"tab executable", []string{"\t"}, "provider.command.command[0]"},
	}
	for _, tc := range invalidCases {
		t.Run("Validate rejects "+tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Provider.Type = "command"
			cfg.Provider.Command.Command = tc.cmd
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() accepted command=%#v, want error", tc.cmd)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to mention %q", err, tc.want)
			}
		})
	}

	t.Run("Load rejects missing command", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, "[provider]\ntype = \"command\"\n"))
		if err == nil {
			t.Fatal("Load accepted type=\"command\" without command")
		}
		if !strings.Contains(err.Error(), "provider.command.command") {
			t.Errorf("error = %q, want it to mention provider.command.command", err)
		}
	})

	t.Run("Load rejects blank command[0]", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, "[provider]\ntype = \"command\"\n[provider.command]\ncommand = [\"  \"]\n"))
		if err == nil {
			t.Fatal("Load accepted blank provider.command.command[0]")
		}
		if !strings.Contains(err.Error(), "provider.command.command[0]") {
			t.Errorf("error = %q, want it to mention provider.command.command[0]", err)
		}
	})
}

func TestFingerprintCommandProvider(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	absPath := filepath.Join(fakeHome, ".local/bin/argos-translate.sh")
	tildeCfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"command\"\n[provider.command]\ncommand = [\"~/.local/bin/argos-translate.sh\"]\nmodel = \"argos\"\n"))
	if err != nil {
		t.Fatalf("Load(tilde): %v", err)
	}
	absCfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"command\"\n[provider.command]\ncommand = [\""+absPath+"\"]\nmodel = \"argos\"\n"))
	if err != nil {
		t.Fatalf("Load(abs): %v", err)
	}
	if tildeCfg.Fingerprint() != absCfg.Fingerprint() {
		t.Errorf("tilde and absolute command paths differ:\n  tilde = %s\n  abs   = %s",
			tildeCfg.Fingerprint(), absCfg.Fingerprint())
	}

	// Changing model changes fingerprint.
	otherModel, err := Load(writeTempConfig(t, "[provider]\ntype = \"command\"\n[provider.command]\ncommand = [\""+absPath+"\"]\nmodel = \"other\"\n"))
	if err != nil {
		t.Fatalf("Load(otherModel): %v", err)
	}
	if absCfg.Fingerprint() == otherModel.Fingerprint() {
		t.Error("changing provider.command.model did not change fingerprint")
	}

	// Fingerprint must be pure (does not mutate caller's slice).
	raw := DefaultConfig()
	raw.Provider.Type = "command"
	raw.Provider.Command.Command = []string{"~/.local/bin/argos-translate.sh"}
	raw.Provider.Command.Model = "argos"
	if raw.Fingerprint() != absCfg.Fingerprint() {
		t.Error("un-normalized programmatic command config hashes differently from loaded config")
	}
	if raw.Provider.Command.Command[0] != "~/.local/bin/argos-translate.sh" {
		t.Errorf("Fingerprint mutated raw.Provider.Command.Command[0] to %q", raw.Provider.Command.Command[0])
	}

	// Differs from all other provider types.
	for _, typ := range []string{"openai-compatible", "google", "deepl", "libretranslate"} {
		other, err := Load(writeTempConfig(t, "[provider]\ntype = \""+typ+"\"\n"))
		if err != nil {
			t.Fatalf("Load(%s): %v", typ, err)
		}
		if other.Fingerprint() == absCfg.Fingerprint() {
			t.Errorf("command provider shares fingerprint with %q", typ)
		}
	}

	// Editing unused [provider.command] does not affect other provider types.
	baseOpenAI, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
	if err != nil {
		t.Fatalf("Load(baseOpenAI): %v", err)
	}
	withUnusedCmd, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.command]\ncommand = [\"/usr/bin/foo\"]\nmodel = \"m\"\n"))
	if err != nil {
		t.Fatalf("Load(withUnusedCmd): %v", err)
	}
	if baseOpenAI.Fingerprint() != withUnusedCmd.Fingerprint() {
		t.Error("unused [provider.command] changed openai-compatible fingerprint")
	}
}

// --- Keyless openai-compatible via explicit api_key_env = "" ----------------

func TestLoadOpenAICompatibleExplicitEmptyAPIKeyEnv(t *testing.T) {
	for _, spelling := range []string{"api_key_env", "API_KEY_ENV", "Api_Key_Env"} {
		t.Run(spelling, func(t *testing.T) {
			cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
`+spelling+` = ""

[provider.openai]
base_url = "http://127.0.0.1:11434/v1"
model = "qwen2.5:3b"
`))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Provider.APIKeyEnv != "" {
				t.Errorf("api_key_env = %q, want empty", cfg.Provider.APIKeyEnv)
			}
			// Idempotent across repeated Normalize calls.
			cfg.Normalize()
			if cfg.Provider.APIKeyEnv != "" {
				t.Errorf("after Normalize, api_key_env = %q, want empty", cfg.Provider.APIKeyEnv)
			}
		})
	}

	t.Run("omitted type with explicit empty api_key_env", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, "[provider]\napi_key_env = \"\"\n"))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Provider.Type != "openai-compatible" {
			t.Errorf("type = %q, want openai-compatible", cfg.Provider.Type)
		}
		if cfg.Provider.APIKeyEnv != "" {
			t.Errorf("api_key_env = %q, want empty", cfg.Provider.APIKeyEnv)
		}
	})

	t.Run("omitted api_key_env keeps OPENAI_API_KEY default", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
			t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
		}
	})

	t.Run("programmatic Config still defaults empty api_key_env to OPENAI_API_KEY", func(t *testing.T) {
		cfg := Config{Provider: ProviderConfig{Type: "openai-compatible"}}
		cfg.Normalize()
		if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
			t.Errorf("programmatic api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
		}
	})

	t.Run("keyless openai-compatible has distinct fingerprint from keyed", func(t *testing.T) {
		keyed, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load(keyed): %v", err)
		}
		keyless, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"\"\n"))
		if err != nil {
			t.Fatalf("Load(keyless): %v", err)
		}
		if keyed.Fingerprint() == keyless.Fingerprint() {
			t.Error("keyless and keyed openai-compatible configs produced the same fingerprint")
		}
		// Calling Fingerprint must preserve keyless state across calls.
		if keyless.Fingerprint() != keyless.Fingerprint() {
			t.Error("keyless fingerprint is not deterministic")
		}
		if keyless.Provider.APIKeyEnv != "" {
			t.Errorf("Fingerprint mutated keyless.Provider.APIKeyEnv = %q", keyless.Provider.APIKeyEnv)
		}
	})

	t.Run("setting non-empty api_key_env clears explicit-empty flag", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"\"\n"))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		cfg.Provider.APIKeyEnv = "CUSTOM_KEY"
		cfg.Normalize()
		if cfg.Provider.APIKeyEnv != "CUSTOM_KEY" {
			t.Errorf("api_key_env = %q, want CUSTOM_KEY", cfg.Provider.APIKeyEnv)
		}
		cfg.Provider.APIKeyEnv = ""
		cfg.Normalize()
		if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
			t.Errorf("after clearing programmatic key, api_key_env = %q, want %q",
				cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
		}
	})
}

// --- [provider.fallback] defaults, normalization, validation, fingerprint ---

func TestFallbackDefaultsDisabled(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Provider.Fallback.Type != "" {
		t.Errorf("default fallback.type = %q, want empty", cfg.Provider.Fallback.Type)
	}
	if !cfg.Provider.Fallback.Proxy {
		t.Error("default fallback.proxy = false, want true")
	}
	if cfg.Provider.Fallback.Timeout != 0 {
		t.Errorf("inactive fallback.timeout = %d, want 0", cfg.Provider.Fallback.Timeout)
	}
	if cfg.Provider.Fallback.APIKeyEnv != "" {
		t.Errorf("inactive fallback.api_key_env = %q, want empty", cfg.Provider.Fallback.APIKeyEnv)
	}
	if cfg.Provider.Fallback.OpenAI != (OpenAIConfig{}) {
		t.Errorf("inactive fallback.openai = %+v, want zero", cfg.Provider.Fallback.OpenAI)
	}
}

func TestFallbackNormalizationPerType(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	t.Run("openai-compatible omits api_key_env -> OPENAI_API_KEY", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "deepl"

[provider.fallback]
type = "openai-compatible"
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		fb := cfg.Provider.Fallback
		if fb.Timeout != 30 {
			t.Errorf("fallback.timeout = %d, want 30", fb.Timeout)
		}
		if !fb.Proxy {
			t.Error("fallback.proxy = false, want true")
		}
		if fb.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
			t.Errorf("fallback.api_key_env = %q, want %q", fb.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
		}
		if fb.OpenAI.BaseURL != DefaultOpenAIBaseURL {
			t.Errorf("fallback.openai.base_url = %q, want %q", fb.OpenAI.BaseURL, DefaultOpenAIBaseURL)
		}
		if fb.OpenAI.Model != DefaultOpenAIModel {
			t.Errorf("fallback.openai.model = %q, want %q", fb.OpenAI.Model, DefaultOpenAIModel)
		}
	})

	t.Run("openai-compatible explicit empty api_key_env stays empty", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[provider.fallback]
type = "openai-compatible"
api_key_env = ""
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:11434/v1"
model = "qwen2.5:3b"
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
			t.Errorf("primary api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
		}
		fb := cfg.Provider.Fallback
		if fb.APIKeyEnv != "" {
			t.Errorf("fallback.api_key_env = %q, want empty", fb.APIKeyEnv)
		}
		if fb.Proxy {
			t.Error("fallback.proxy = true, want false")
		}
		cfg.Normalize()
		if cfg.Provider.Fallback.APIKeyEnv != "" {
			t.Errorf("after Normalize, fallback.api_key_env = %q, want empty", cfg.Provider.Fallback.APIKeyEnv)
		}
	})

	t.Run("google does not inherit primary OPENAI_API_KEY", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
api_key_env = "PRIMARY_KEY"

[provider.fallback]
type = "google"
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Provider.Fallback.APIKeyEnv != DefaultGoogleAPIKeyEnv {
			t.Errorf("fallback.api_key_env = %q, want %q", cfg.Provider.Fallback.APIKeyEnv, DefaultGoogleAPIKeyEnv)
		}
		if cfg.Provider.Fallback.Google.BaseURL != DefaultGoogleBaseURL {
			t.Errorf("fallback.google.base_url = %q, want %q", cfg.Provider.Fallback.Google.BaseURL, DefaultGoogleBaseURL)
		}
	})

	t.Run("deepl defaults its own key env and base_url", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[provider.fallback]
type = "deepl"
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Provider.Fallback.APIKeyEnv != DefaultDeepLAPIKeyEnv {
			t.Errorf("fallback.api_key_env = %q, want %q", cfg.Provider.Fallback.APIKeyEnv, DefaultDeepLAPIKeyEnv)
		}
		if cfg.Provider.Fallback.DeepL.BaseURL != DefaultDeepLBaseURL {
			t.Errorf("fallback.deepl.base_url = %q, want %q", cfg.Provider.Fallback.DeepL.BaseURL, DefaultDeepLBaseURL)
		}
	})

	t.Run("libretranslate does not inherit primary key and honours explicit empty", func(t *testing.T) {
		noKey, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
api_key_env = "PRIMARY_KEY"

[provider.fallback]
type = "libretranslate"
`))
		if err != nil {
			t.Fatalf("Load(noKey): %v", err)
		}
		if noKey.Provider.Fallback.LibreTranslate.APIKeyEnv != "" {
			t.Errorf("fallback libretranslate inherited key %q, want empty",
				noKey.Provider.Fallback.LibreTranslate.APIKeyEnv)
		}
		if noKey.Provider.Fallback.LibreTranslate.BaseURL != DefaultLibreTranslateBaseURL {
			t.Errorf("fallback libretranslate base_url = %q, want %q",
				noKey.Provider.Fallback.LibreTranslate.BaseURL, DefaultLibreTranslateBaseURL)
		}

		inherited, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[provider.fallback]
type = "libretranslate"
api_key_env = "FB_LT_KEY"
`))
		if err != nil {
			t.Fatalf("Load(inherited): %v", err)
		}
		if inherited.Provider.Fallback.LibreTranslate.APIKeyEnv != "FB_LT_KEY" {
			t.Errorf("fallback libretranslate key = %q, want FB_LT_KEY",
				inherited.Provider.Fallback.LibreTranslate.APIKeyEnv)
		}

		explicitEmpty, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[provider.fallback]
type = "libretranslate"
api_key_env = "FB_OTHER_KEY"

[provider.fallback.libretranslate]
api_key_env = ""
`))
		if err != nil {
			t.Fatalf("Load(explicitEmpty): %v", err)
		}
		if explicitEmpty.Provider.Fallback.LibreTranslate.APIKeyEnv != "" {
			t.Errorf("fallback libretranslate explicit empty key = %q, want empty",
				explicitEmpty.Provider.Fallback.LibreTranslate.APIKeyEnv)
		}
	})

	t.Run("command fallback expands tilde without mutating caller slice", func(t *testing.T) {
		cfg, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"

[provider.fallback]
type = "command"
proxy = false

[provider.fallback.command]
command = ["~/.local/bin/argos-translate.sh", "~"]
model = "argos"
`))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []string{filepath.Join(fakeHome, ".local/bin/argos-translate.sh"), fakeHome}
		if !reflect.DeepEqual(cfg.Provider.Fallback.Command.Command, want) {
			t.Errorf("fallback.command.command = %#v, want %#v", cfg.Provider.Fallback.Command.Command, want)
		}
		if cfg.Provider.Fallback.Timeout != 30 {
			t.Errorf("fallback.timeout = %d, want 30", cfg.Provider.Fallback.Timeout)
		}
		if cfg.Provider.Fallback.APIKeyEnv != "" {
			t.Errorf("fallback.api_key_env = %q, want empty", cfg.Provider.Fallback.APIKeyEnv)
		}

		// Programmatic slice must not be mutated in place.
		original := []string{"~/bin/tr", "-"}
		backing := append([]string(nil), original...)
		prog := DefaultConfig()
		prog.Provider.Fallback.Type = "command"
		prog.Provider.Fallback.Command.Command = backing
		prog.Normalize()
		if !reflect.DeepEqual(backing, original) {
			t.Errorf("Normalize mutated fallback backing slice: got %#v, want %#v", backing, original)
		}
	})
}

func TestValidateFallback(t *testing.T) {
	t.Run("rejects unknown fallback type", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.fallback]\ntype = \"bogus\"\n"))
		if err == nil {
			t.Fatal("Load accepted unknown provider.fallback.type")
		}
		if !strings.Contains(err.Error(), "bogus") {
			t.Errorf("error = %q, want it to mention bogus", err)
		}
	})

	t.Run("rejects negative fallback timeout", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Provider.Fallback.Type = "google"
		cfg.Provider.Fallback.Timeout = -5
		if err := cfg.Validate(); err == nil {
			t.Fatal("Validate accepted negative provider.fallback.timeout")
		}

		cfg.Provider.Fallback.Timeout = 0
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate rejected zero provider.fallback.timeout: %v", err)
		}
	})

	t.Run("rejects empty or blank fallback command", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.fallback]\ntype = \"command\"\n"))
		if err == nil || !strings.Contains(err.Error(), "provider.fallback.command.command") {
			t.Errorf("Load error = %v, want error mentioning provider.fallback.command.command", err)
		}

		_, err = Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.fallback]\ntype = \"command\"\n[provider.fallback.command]\ncommand = [\"  \"]\n"))
		if err == nil || !strings.Contains(err.Error(), "provider.fallback.command.command[0]") {
			t.Errorf("Load error = %v, want error mentioning provider.fallback.command.command[0]", err)
		}
	})

	t.Run("rejects unknown keys under provider.fallback", func(t *testing.T) {
		_, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.fallback]\ntype = \"google\"\nbogus_key = 1\n"))
		if err == nil || !strings.Contains(err.Error(), "provider.fallback.bogus_key") {
			t.Errorf("Load error = %v, want unknown key error for provider.fallback.bogus_key", err)
		}
	})
}

func TestFingerprintBackwardCompatibilityAndFallback(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	// Verify exact SHA-256 backward compatibility against the pre-fallback JSON
	// schema when Fallback.Type is empty.
	t.Run("exact pre-fallback SHA-256 when fallback omitted", func(t *testing.T) {
		type legacyFingerprintInput struct {
			Type                    string                `json:"type"`
			Timeout                 int                   `json:"timeout"`
			Proxy                   bool                  `json:"proxy"`
			APIKeyEnv               string                `json:"api_key_env,omitempty"`
			OpenAI                  *OpenAIConfig         `json:"openai,omitempty"`
			Google                  *GoogleConfig         `json:"google,omitempty"`
			DeepL                   *DeepLConfig          `json:"deepl,omitempty"`
			LibreTranslate          *LibreTranslateConfig `json:"libretranslate,omitempty"`
			Appearance              AppearanceConfig      `json:"appearance"`
			KeyBindings             KeyBindingsConfig     `json:"keybindings"`
			Navigation                    NavigationConfig      `json:"navigation"`
			TTS                           TTSConfig             `json:"tts"`
			TranslationSystemPrompt       string                `json:"translation_system_prompt"`
			TranslationDirectiveDelimiter string                `json:"translation_directive_delimiter"`
		}

		cfg := DefaultConfig()
		openai := cfg.Provider.OpenAI
		legacy := legacyFingerprintInput{
			Type:                          cfg.Provider.Type,
			Timeout:                       cfg.Provider.Timeout,
			Proxy:                         cfg.Provider.Proxy,
			APIKeyEnv:                     cfg.Provider.APIKeyEnv,
			OpenAI:                        &openai,
			Appearance:                    cfg.Appearance,
			KeyBindings:                   cfg.KeyBindings,
			Navigation:                    cfg.Navigation,
			TTS:                           cfg.TTS,
			TranslationSystemPrompt:       cfg.Translation.SystemPrompt,
			TranslationDirectiveDelimiter: cfg.Translation.DirectiveDelimiter,
		}
		data, err := json.Marshal(legacy)
		if err != nil {
			t.Fatalf("json.Marshal(legacy): %v", err)
		}
		sum := sha256.Sum256(data)
		want := hex.EncodeToString(sum[:])

		if got := cfg.Fingerprint(); got != want {
			t.Errorf("DefaultConfig().Fingerprint() changed!\n  got  = %s\n  want = %s", got, want)
		}

		// Explicit empty fallback.type also produces the exact same hash.
		explicitDisabled, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n[provider.fallback]\ntype = \"\"\n"))
		if err != nil {
			t.Fatalf("Load(explicitDisabled): %v", err)
		}
		if explicitDisabled.Fingerprint() != want {
			t.Errorf("explicit fallback.type=\"\" changed fingerprint:\n  got  = %s\n  want = %s",
				explicitDisabled.Fingerprint(), want)
		}
	})

	t.Run("enabling or modifying fallback changes fingerprint", func(t *testing.T) {
		noFallback, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
		if err != nil {
			t.Fatalf("Load(noFallback): %v", err)
		}
		cmdA, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
[provider.fallback.command]
command = ["/usr/bin/a"]
model = "argos"
`))
		if err != nil {
			t.Fatalf("Load(cmdA): %v", err)
		}
		cmdB, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
[provider.fallback.command]
command = ["/usr/bin/b"]
model = "argos"
`))
		if err != nil {
			t.Fatalf("Load(cmdB): %v", err)
		}
		cmdProxyFalse, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
proxy = false
[provider.fallback.command]
command = ["/usr/bin/a"]
model = "argos"
`))
		if err != nil {
			t.Fatalf("Load(cmdProxyFalse): %v", err)
		}
		keylessOpenAI, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "openai-compatible"
api_key_env = ""
`))
		if err != nil {
			t.Fatalf("Load(keylessOpenAI): %v", err)
		}
		keyedOpenAI, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "openai-compatible"
`))
		if err != nil {
			t.Fatalf("Load(keyedOpenAI): %v", err)
		}

		fps := map[string]string{
			"noFallback":    noFallback.Fingerprint(),
			"cmdA":          cmdA.Fingerprint(),
			"cmdB":          cmdB.Fingerprint(),
			"cmdProxyFalse": cmdProxyFalse.Fingerprint(),
			"keylessOpenAI": keylessOpenAI.Fingerprint(),
			"keyedOpenAI":   keyedOpenAI.Fingerprint(),
		}
		seen := map[string]string{}
		for name, fp := range fps {
			if other, dup := seen[fp]; dup {
				t.Errorf("%s and %s share fingerprint %s", name, other, fp)
			}
			seen[fp] = name
		}
	})

	t.Run("inactive fallback sub-blocks do not change fingerprint", func(t *testing.T) {
		base, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
[provider.fallback.command]
command = ["/usr/bin/a"]
`))
		if err != nil {
			t.Fatalf("Load(base): %v", err)
		}
		withUnused, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
[provider.fallback.command]
command = ["/usr/bin/a"]
[provider.fallback.openai]
model = "unused-model"
`))
		if err != nil {
			t.Fatalf("Load(withUnused): %v", err)
		}
		if base.Fingerprint() != withUnused.Fingerprint() {
			t.Error("unused fallback sub-block changed fingerprint")
		}
	})

	t.Run("fallback omitted defaults equal explicit defaults and tilde equals abs", func(t *testing.T) {
		absPath := filepath.Join(fakeHome, ".local/bin/argos-translate.sh")
		omitted, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
[provider.fallback.command]
command = ["~/.local/bin/argos-translate.sh"]
`))
		if err != nil {
			t.Fatalf("Load(omitted): %v", err)
		}
		explicit, err := Load(writeTempConfig(t, `[provider]
type = "openai-compatible"
[provider.fallback]
type = "command"
timeout = 30
proxy = true
[provider.fallback.command]
command = ["`+absPath+`"]
`))
		if err != nil {
			t.Fatalf("Load(explicit): %v", err)
		}
		if omitted.Fingerprint() != explicit.Fingerprint() {
			t.Errorf("fallback omitted/tilde vs explicit/abs differ:\n  omitted  = %s\n  explicit = %s",
				omitted.Fingerprint(), explicit.Fingerprint())
		}

		// Purity: Fingerprint must not mutate programmatic fallback command slice.
		raw := DefaultConfig()
		raw.Provider.Fallback.Type = "command"
		raw.Provider.Fallback.Command.Command = []string{"~/.local/bin/argos-translate.sh"}
		if raw.Fingerprint() != explicit.Fingerprint() {
			t.Error("programmatic fallback config hashes differently from loaded config")
		}
		if raw.Provider.Fallback.Command.Command[0] != "~/.local/bin/argos-translate.sh" {
			t.Errorf("Fingerprint mutated raw.Provider.Fallback.Command.Command[0] to %q",
				raw.Provider.Fallback.Command.Command[0])
		}
	})
}
