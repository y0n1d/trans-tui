package config

import (
	"strings"
	"testing"
)

// --- Per-provider api_key_env defaults -------------------------------------
//
// Regression tests for the default-pollution bug: DefaultConfig used to
// pre-fill OPENAI_API_KEY, so selecting another provider type without writing
// api_key_env left the OpenAI variable name in place and the runtime fallbacks
// for google/deepl never fired.

func TestLoadGoogleDefaultsAPIKeyEnv(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"google\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.APIKeyEnv != DefaultGoogleAPIKeyEnv {
		t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultGoogleAPIKeyEnv)
	}
	if cfg.Provider.Google.BaseURL != DefaultGoogleBaseURL {
		t.Errorf("google.base_url = %q, want %q", cfg.Provider.Google.BaseURL, DefaultGoogleBaseURL)
	}
}

func TestLoadDeepLDefaultsAPIKeyEnv(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.APIKeyEnv != DefaultDeepLAPIKeyEnv {
		t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultDeepLAPIKeyEnv)
	}
	if cfg.Provider.DeepL.BaseURL != DefaultDeepLBaseURL {
		t.Errorf("deepl.base_url = %q, want %q", cfg.Provider.DeepL.BaseURL, DefaultDeepLBaseURL)
	}
}

func TestLoadOpenAICompatibleDefaultsAPIKeyEnv(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
		t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
	}
}

// An explicit api_key_env always wins over the per-type default.
func TestExplicitAPIKeyEnvWins(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"google\"\napi_key_env = \"MY_GOOGLE_KEY\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.APIKeyEnv != "MY_GOOGLE_KEY" {
		t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, "MY_GOOGLE_KEY")
	}
}

// TOML matches struct fields case-insensitively, so API_KEY_ENV really does
// set provider.api_key_env. The reset step used to ask MetaData.IsDefined,
// which is a case-sensitive lookup and therefore said "not defined" — the
// value was then discarded for google/deepl (but kept for openai-compatible,
// which returns early), an inconsistency that silently substituted the
// built-in variable name.
func TestExplicitAPIKeyEnvWinsInAnyCase(t *testing.T) {
	for _, spelling := range []string{"api_key_env", "API_KEY_ENV", "Api_Key_Env"} {
		t.Run(spelling, func(t *testing.T) {
			cfg, err := Load(writeTempConfig(t,
				"[provider]\ntype = \"google\"\n"+spelling+" = \"MY_GOOGLE_KEY\"\n"))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Provider.APIKeyEnv != "MY_GOOGLE_KEY" {
				t.Errorf("%s => api_key_env = %q, want MY_GOOGLE_KEY", spelling, cfg.Provider.APIKeyEnv)
			}
		})
	}
}

// The auto-created template must not pin an OpenAI-specific variable name at
// the top level. Users are told to switch provider.type in that file; a
// concrete api_key_env there is inherited verbatim after the switch, so the
// OpenAI key would be sent to Google or DeepL. Leaving the key commented lets
// Normalize pick the right variable per type.
func TestDefaultTemplateDoesNotPinOpenAIKeyEnv(t *testing.T) {
	// Reproduce the documented edit: create the template, change only type.
	for _, typ := range []string{"google", "deepl"} {
		t.Run(typ, func(t *testing.T) {
			edited := strings.Replace(defaultConfigTemplate,
				`type = "openai-compatible"`, `type = "`+typ+`"`, 1)
			cfg, err := Load(writeTempConfig(t, edited))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Provider.APIKeyEnv == DefaultOpenAIAPIKeyEnv {
				t.Errorf("template edited to type %q still reads %s; the OpenAI key would leak to %s",
					typ, DefaultOpenAIAPIKeyEnv, typ)
			}
			want := DefaultGoogleAPIKeyEnv
			if typ == "deepl" {
				want = DefaultDeepLAPIKeyEnv
			}
			if cfg.Provider.APIKeyEnv != want {
				t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, want)
			}
		})
	}
}

// LibreTranslate has no built-in variable name (self-hosted instances often
// need no key), but the top-level provider.api_key_env must reach it — it
// used to be ignored entirely, because only the sub-section was read.
func TestLoadLibreTranslateInheritsTopLevelAPIKeyEnv(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"libretranslate\"\napi_key_env = \"LIBRE_KEY\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.LibreTranslate.APIKeyEnv != "LIBRE_KEY" {
		t.Errorf("libretranslate.api_key_env = %q, want %q",
			cfg.Provider.LibreTranslate.APIKeyEnv, "LIBRE_KEY")
	}
}

// An explicit empty api_key_env in the sub-section means "this instance needs
// no key" and must not be replaced by the inherited top-level name. The
// inheritance rule cannot tell empty-from-omitted on its own, so Load handles
// it; without that, the key meant for another provider would be sent to a
// keyless self-hosted instance.
func TestLoadLibreTranslateExplicitEmptyKeyIsNotInherited(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `[provider]
type = "libretranslate"
api_key_env = "SOME_OTHER_KEY"

[provider.libretranslate]
api_key_env = ""
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.LibreTranslate.APIKeyEnv != "" {
		t.Errorf("libretranslate.api_key_env = %q, want empty (explicit \"\" means send no key)",
			cfg.Provider.LibreTranslate.APIKeyEnv)
	}
}

// The sub-section value is more specific and must not be overwritten.
func TestLoadLibreTranslateSubSectionWins(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, `[provider]
type = "libretranslate"
api_key_env = "TOP_LEVEL_KEY"

[provider.libretranslate]
api_key_env = "SUB_SECTION_KEY"
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider.LibreTranslate.APIKeyEnv != "SUB_SECTION_KEY" {
		t.Errorf("libretranslate.api_key_env = %q, want %q",
			cfg.Provider.LibreTranslate.APIKeyEnv, "SUB_SECTION_KEY")
	}
}

// --- Normalize is the single source of defaults ----------------------------

// DefaultConfig must already be normalized: callers use it directly (tests,
// runtime. SocketPath) and a config that only resolves its defaults inside
// Load would silently differ between the two paths.
func TestDefaultConfigIsNormalized(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.Provider.APIKeyEnv != DefaultOpenAIAPIKeyEnv {
		t.Errorf("provider.api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, DefaultOpenAIAPIKeyEnv)
	}
	if cfg.Provider.Timeout != 30 {
		t.Errorf("provider.timeout = %d, want 30", cfg.Provider.Timeout)
	}
	if cfg.Provider.OpenAI.BaseURL != DefaultOpenAIBaseURL {
		t.Errorf("openai.base_url = %q, want %q", cfg.Provider.OpenAI.BaseURL, DefaultOpenAIBaseURL)
	}
	if cfg.Provider.OpenAI.Model != DefaultOpenAIModel {
		t.Errorf("openai.model = %q, want %q", cfg.Provider.OpenAI.Model, DefaultOpenAIModel)
	}
	if cfg.Translation.SystemPrompt != DefaultSystemPrompt {
		t.Errorf("system_prompt not normalized")
	}
	if cfg.Translation.DirectiveDelimiter != DefaultDirectiveDelimiter {
		t.Errorf("directive_delimiter = %q, want %q", cfg.Translation.DirectiveDelimiter, DefaultDirectiveDelimiter)
	}
	if cfg.OCR.Provider != "baidu" || cfg.OCR.Timeout != 30 || cfg.OCR.Baidu.BaseURL != DefaultBaiduOCRBaseURL {
		t.Errorf("ocr defaults not normalized: %+v", cfg.OCR)
	}
	if cfg.SocketPath == "" {
		t.Error("socket path not normalized")
	}
}

// Normalize must be idempotent: running it twice cannot change anything.
func TestNormalizeIsIdempotent(t *testing.T) {
	cfg := DefaultConfig()
	before := cfg
	cfg.Normalize()
	if cfg.Fingerprint() != before.Fingerprint() {
		t.Error("second Normalize changed the fingerprint")
	}
	if cfg.SocketPath != before.SocketPath {
		t.Error("second Normalize changed the socket path")
	}
}

// A programmatically built Config and the equivalent TOML must resolve to the
// same values, so code paths and Load cannot drift.
func TestNormalizeMatchesLoadForEquivalentConfig(t *testing.T) {
	fromFile, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	built := Config{Provider: ProviderConfig{Type: "deepl"}}
	built.Normalize()

	if built.Provider.APIKeyEnv != fromFile.Provider.APIKeyEnv {
		t.Errorf("api_key_env: built=%q loaded=%q",
			built.Provider.APIKeyEnv, fromFile.Provider.APIKeyEnv)
	}
	if built.Provider.DeepL.BaseURL != fromFile.Provider.DeepL.BaseURL {
		t.Errorf("deepl.base_url: built=%q loaded=%q",
			built.Provider.DeepL.BaseURL, fromFile.Provider.DeepL.BaseURL)
	}
}

// Normalize must not invent a provider type: doing so would mask a
// misconfiguration. Validate is what rejects an empty type.
func TestNormalizeDoesNotDefaultProviderType(t *testing.T) {
	cfg := Config{}
	cfg.Normalize()
	if cfg.Provider.Type != "" {
		t.Errorf("Normalize set provider.type = %q, want it left empty", cfg.Provider.Type)
	}
}

// --- Template correctness --------------------------------------------------

// The DeepL provider appends "/v2/translate" to base_url. A template that
// unprecomments into "https://api-free.deepl.com/v2" therefore doubles the
// path segment and 404s, which is what the old template shipped.
func TestDefaultTemplateDeepLBaseURLHasNoV2Suffix(t *testing.T) {
	if strings.Contains(defaultConfigTemplate, `"https://api-free.deepl.com/v2"`) {
		t.Fatal("default template still suggests a base_url containing /v2")
	}
	if !strings.Contains(defaultConfigTemplate, `# base_url = "https://api-free.deepl.com"`) {
		t.Error("default template lost the DeepL base_url example")
	}
}

// Uncommenting the template's DeepL example must produce a working URL when
// the provider appends its own path.
func TestTemplateDeepLExampleProducesCorrectPath(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n[provider.deepl]\nbase_url = \"https://api-free.deepl.com\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if strings.HasSuffix(cfg.Provider.DeepL.BaseURL, "/v2") {
		t.Errorf("base_url = %q ends in /v2; the provider adds /v2/translate itself",
			cfg.Provider.DeepL.BaseURL)
	}
}

// The auto-created template must round-trip: loading it reproduces the
// defaults it documents.
func TestTemplateRoundTripsToDefaults(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	want := DefaultConfig()

	if cfg.Provider.APIKeyEnv != want.Provider.APIKeyEnv {
		t.Errorf("api_key_env = %q, want %q", cfg.Provider.APIKeyEnv, want.Provider.APIKeyEnv)
	}
	if cfg.Provider.OpenAI.BaseURL != want.Provider.OpenAI.BaseURL ||
		cfg.Provider.OpenAI.Model != want.Provider.OpenAI.Model {
		t.Errorf("openai section = %+v, want %+v", cfg.Provider.OpenAI, want.Provider.OpenAI)
	}
	if cfg.Translation.TargetLang != want.Translation.TargetLang {
		t.Errorf("target_lang = %q, want %q", cfg.Translation.TargetLang, want.Translation.TargetLang)
	}
	if cfg.OCR != want.OCR {
		t.Errorf("ocr = %+v, want %+v", cfg.OCR, want.OCR)
	}
	if cfg.Fingerprint() != want.Fingerprint() {
		t.Error("template does not fingerprint like DefaultConfig")
	}
}
