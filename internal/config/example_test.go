package config

import (
	"path/filepath"
	"testing"
)

// exampleTomlPath locates the shipped example config from the package
// directory. The repository keeps two config sources — the embedded template
// written on first run and configs/example.toml — and they have drifted
// before (missing proxy, stale target_lang, a DeepL base_url that doubled the
// /v2 path). This test is the guard that keeps them honest.
func exampleTomlPath(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "configs", "example.toml")
}

// The example must load cleanly under the same strictness a user config gets
// — including unknown-key detection.
func TestExampleConfigLoads(t *testing.T) {
	cfg, err := Load(exampleTomlPath(t))
	if err != nil {
		t.Fatalf("configs/example.toml does not load: %v", err)
	}

	want := DefaultConfig()
	if cfg.Provider.APIKeyEnv != want.Provider.APIKeyEnv {
		t.Errorf("provider.api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, want.Provider.APIKeyEnv)
	}
	if cfg.Provider.Proxy != want.Provider.Proxy {
		t.Errorf("provider.proxy = %v, want %v", cfg.Provider.Proxy, want.Provider.Proxy)
	}
	if cfg.Provider.OpenAI != want.Provider.OpenAI {
		t.Errorf("provider.openai = %+v, want %+v", cfg.Provider.OpenAI, want.Provider.OpenAI)
	}
	if cfg.Translation.TargetLang != want.Translation.TargetLang {
		t.Errorf("translation.target_lang = %q, want %q (the example must not pin a language)",
			cfg.Translation.TargetLang, want.Translation.TargetLang)
	}
	if cfg.Translation.SystemPrompt != want.Translation.SystemPrompt {
		t.Errorf("translation.system_prompt = %q, want %q",
			cfg.Translation.SystemPrompt, want.Translation.SystemPrompt)
	}
	if cfg.Translation.DirectiveDelimiter != want.Translation.DirectiveDelimiter {
		t.Errorf("translation.directive_delimiter = %q, want %q",
			cfg.Translation.DirectiveDelimiter, want.Translation.DirectiveDelimiter)
	}
	if cfg.TTS.Command != nil {
		t.Errorf("tts.command = %v, want nil (disabled)", cfg.TTS.Command)
	}
	if len(cfg.KeyBindings.SpeakRecord) != len(want.KeyBindings.SpeakRecord) ||
		cfg.KeyBindings.SpeakRecord[0] != "." || cfg.KeyBindings.SpeakRecord[1] != "。" {
		t.Errorf("keybindings.speak_record = %v, want %v",
			cfg.KeyBindings.SpeakRecord, want.KeyBindings.SpeakRecord)
	}
	if cfg.Fingerprint() != want.Fingerprint() {
		t.Error("configs/example.toml and DefaultConfig must install the same configuration")
	}
}

// Every provider section the example documents must parse under the strict
// unknown-key rule: an example that only works because the loader silently
// ignores keys is worse than no example.
func TestExampleConfigSectionsAreRecognised(t *testing.T) {
	// The example ships the non-default providers commented out; loading
	// each documented key set separately proves the names are real.
	cases := []string{
		"[provider]\ntype = \"google\"\napi_key_env = \"GOOGLE_TRANSLATE_API_KEY\"\ntimeout = 30\n\n[provider.google]\nbase_url = \"https://translation.googleapis.com/language/translate/v2\"\n",
		"[provider]\ntype = \"libretranslate\"\ntimeout = 30\n\n[provider.libretranslate]\nbase_url = \"http://localhost:5000\"\napi_key_env = \"LIBRETRANSLATE_API_KEY\"\n",
		"[provider]\ntype = \"deepl\"\napi_key_env = \"DEEPL_API_KEY\"\ntimeout = 30\n\n[provider.deepl]\nbase_url = \"https://api-free.deepl.com\"\n",
		"[provider]\ntype = \"command\"\ntimeout = 30\n\n[provider.command]\ncommand = [\"~/.config/trans-tui/scripts/argos-translate.sh\"]\nmodel = \"argos\"\n",
		"[provider]\ntype = \"openai-compatible\"\n\n[provider.fallback]\ntype = \"command\"\ntimeout = 30\nproxy = false\n\n[provider.fallback.command]\ncommand = [\"~/.config/trans-tui/scripts/argos-translate.sh\"]\nmodel = \"argos\"\n",
		"[provider]\ntype = \"openai-compatible\"\n\n[provider.fallback]\ntype = \"openai-compatible\"\napi_key_env = \"\"\ntimeout = 30\nproxy = false\n\n[provider.fallback.openai]\nbase_url = \"http://127.0.0.1:11434/v1\"\nmodel = \"qwen2.5:3b\"\n",
		"[tts]\ncommand = [\"~/.config/trans-tui/scripts/tts.sh\"]\n",
	}
	for _, toml := range cases {
		if _, err := Load(writeTempConfig(t, toml)); err != nil {
			t.Errorf("documented provider section rejected: %v\n%s", err, toml)
		}
	}
}
