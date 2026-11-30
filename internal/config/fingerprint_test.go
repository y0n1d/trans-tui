package config

import "testing"

// --- Default-vs-explicit equivalence ---------------------------------------

// Omitting a provider setting and writing the resolved default must be
// indistinguishable to a running server. Before Normalize existed these
// differed, so a client with a hand-written default could not attach to a
// server started with an omitted one.
func TestFingerprintOmittedEqualsExplicitProviderDefaults(t *testing.T) {
	cases := []struct {
		name     string
		omitted  string
		explicit string
	}{
		{
			name:     "deepl base_url",
			omitted:  "[provider]\ntype = \"deepl\"\n",
			explicit: "[provider]\ntype = \"deepl\"\napi_key_env = \"DEEPL_API_KEY\"\n[provider.deepl]\nbase_url = \"https://api-free.deepl.com\"\n",
		},
		{
			name:     "google base_url",
			omitted:  "[provider]\ntype = \"google\"\n",
			explicit: "[provider]\ntype = \"google\"\napi_key_env = \"GOOGLE_TRANSLATE_API_KEY\"\n[provider.google]\nbase_url = \"https://translation.googleapis.com/language/translate/v2\"\n",
		},
		{
			name:    "openai base_url and model",
			omitted: "[provider]\ntype = \"openai-compatible\"\n",
			explicit: "[provider]\ntype = \"openai-compatible\"\n" +
				"api_key_env = \"" + DefaultOpenAIAPIKeyEnv + "\"\n" +
				"[provider.openai]\n" +
				"base_url = \"" + DefaultOpenAIBaseURL + "\"\n" +
				"model = \"" + DefaultOpenAIModel + "\"\n",
		},
		{
			name:     "provider timeout",
			omitted:  "[provider]\ntype = \"openai-compatible\"\n",
			explicit: "[provider]\ntype = \"openai-compatible\"\ntimeout = 30\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			omitted, err := Load(writeTempConfig(t, tc.omitted))
			if err != nil {
				t.Fatalf("Load(omitted): %v", err)
			}
			explicit, err := Load(writeTempConfig(t, tc.explicit))
			if err != nil {
				t.Fatalf("Load(explicit): %v", err)
			}
			if omitted.Fingerprint() != explicit.Fingerprint() {
				t.Errorf("omitted and explicit-default configs differ:\n  omitted  = %s\n  explicit = %s",
					omitted.Fingerprint(), explicit.Fingerprint())
			}
		})
	}
}

// A Config built in code (never decoded, never explicitly Normalized) must
// hash the same as the equivalent file: Fingerprint normalizes its own copy.
//
// The comparison starts from DefaultConfig because a zero Config is a
// legitimately different configuration — its zero Appearance means "every
// section disabled", not "the default look".
func TestFingerprintNormalizesProgrammaticConfig(t *testing.T) {
	loaded, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	built := DefaultConfig()
	built.Provider.Type = "deepl"
	built.Provider.APIKeyEnv = "" // let Normalize resolve the deepl default

	if loaded.Fingerprint() != built.Fingerprint() {
		t.Errorf("programmatic config hashes differently:\n  loaded = %s\n  built  = %s",
			loaded.Fingerprint(), built.Fingerprint())
	}
}

// --- Only the active provider participates ---------------------------------

// Editing a provider block that is not selected cannot change what the server
// does, so it must not invalidate the running server's fingerprint.
func TestFingerprintIgnoresInactiveProviderBlocks(t *testing.T) {
	base := `[provider]
type = "deepl"
api_key_env = "DEEPL_API_KEY"
`
	variants := []struct {
		name  string
		extra string
	}{
		{"openai model", "\n[provider.openai]\nmodel = \"gpt-4o\"\n"},
		{"openai base_url", "\n[provider.openai]\nbase_url = \"https://example.invalid\"\n"},
		{"google base_url", "\n[provider.google]\nbase_url = \"https://example.invalid\"\n"},
		{"libretranslate base_url", "\n[provider.libretranslate]\nbase_url = \"http://example.invalid:5000\"\n"},
	}

	baseCfg, err := Load(writeTempConfig(t, base))
	if err != nil {
		t.Fatalf("Load(base): %v", err)
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			cfg, err := Load(writeTempConfig(t, base+v.extra))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Fingerprint() != baseCfg.Fingerprint() {
				t.Error("unused provider block changed the fingerprint")
			}
		})
	}
}

// The active provider's block still matters, of course.
func TestFingerprintTracksActiveProviderBlock(t *testing.T) {
	a, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n[provider.deepl]\nbase_url = \"https://api-free.deepl.com\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	b, err := Load(writeTempConfig(t, "[provider]\ntype = \"deepl\"\n[provider.deepl]\nbase_url = \"https://api.deepl.com\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("changing the active provider base_url must change the fingerprint")
	}
}

// Switching provider type changes identity even when the textual difference
// is small.
func TestFingerprintDiffersByProviderType(t *testing.T) {
	types := []string{"openai-compatible", "google", "deepl", "libretranslate"}
	seen := map[string]string{}
	for _, tp := range types {
		cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \""+tp+"\"\n"))
		if err != nil {
			t.Fatalf("Load(%s): %v", tp, err)
		}
		fp := cfg.Fingerprint()
		if other, dup := seen[fp]; dup {
			t.Errorf("provider types %q and %q share fingerprint %s", tp, other, fp)
		}
		seen[fp] = tp
	}
}

// --- Determinism -----------------------------------------------------------

// Fingerprint must be stable across calls and must not mutate the receiver
// (Normalize runs on a copy).
func TestFingerprintIsPure(t *testing.T) {
	cfg, err := Load(writeTempConfig(t, "[provider]\ntype = \"google\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	first := cfg.Fingerprint()
	second := cfg.Fingerprint()
	if first != second {
		t.Errorf("fingerprint not deterministic: %s != %s", first, second)
	}

	// A config whose fields are all zero except the type must not be
	// modified by having its fingerprint computed.
	raw := Config{Provider: ProviderConfig{Type: "google"}}
	_ = raw.Fingerprint()
	if raw.Provider.APIKeyEnv != "" || raw.Provider.Google.BaseURL != "" || raw.SocketPath != "" {
		t.Error("Fingerprint mutated the receiver")
	}
}
