package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- [translation].directive_delimiter ---

func TestDefaultDirectiveDelimiter(t *testing.T) {
	if DefaultDirectiveDelimiter != "|" {
		t.Errorf("DefaultDirectiveDelimiter = %q, want %q", DefaultDirectiveDelimiter, "|")
	}
	if got := DefaultConfig().Translation.DirectiveDelimiter; got != DefaultDirectiveDelimiter {
		t.Errorf("DefaultConfig().Translation.DirectiveDelimiter = %q, want %q", got, DefaultDirectiveDelimiter)
	}
}

func TestLoadDirectiveDelimiterDefaultsAndValidValues(t *testing.T) {
	cases := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "omitted defaults to pipe",
			toml: "[translation]\nsource_lang = \"auto\"\ntarget_lang = \"auto\"\n",
			want: "|",
		},
		{
			name: "explicit empty defaults to pipe",
			toml: "[translation]\ndirective_delimiter = \"\"\n",
			want: "|",
		},
		{
			name: "single char pipe",
			toml: "[translation]\ndirective_delimiter = \"|\"\n",
			want: "|",
		},
		{
			name: "single char hash",
			toml: "[translation]\ndirective_delimiter = \"#\"\n",
			want: "#",
		},
		{
			name: "multi char double pipe",
			toml: "[translation]\ndirective_delimiter = \"||\"\n",
			want: "||",
		},
		{
			name: "multi char chevrons",
			toml: "[translation]\ndirective_delimiter = \">>\"\n",
			want: ">>",
		},
		{
			name: "multi char double colon",
			toml: "[translation]\ndirective_delimiter = \"::\"\n",
			want: "::",
		},
		{
			name: "multi char with intentional surrounding spaces preserved",
			toml: "[translation]\ndirective_delimiter = \" -> \"\n",
			want: " -> ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(writeTempConfig(t, tc.toml))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Translation.DirectiveDelimiter != tc.want {
				t.Errorf("directive_delimiter = %q, want %q", cfg.Translation.DirectiveDelimiter, tc.want)
			}
		})
	}
}

func TestValidateRejectsInvalidDirectiveDelimiter(t *testing.T) {
	cases := []struct {
		name      string
		delimiter string
		wantErr   string
	}{
		{"spaces only", "   ", "whitespace-only"},
		{"tab only", "\t", "whitespace-only"},
		{"newline", "|\n", "newlines or backslash"},
		{"carriage return", "|\r", "newlines or backslash"},
		{"single backslash", "\\", "newlines or backslash"},
		{"backslash with pipe", "\\|", "newlines or backslash"},
		{"pipe with backslash", "|\\", "newlines or backslash"},
	}

	for _, tc := range cases {
		t.Run("Load/"+tc.name, func(t *testing.T) {
			// Escape Go string into a TOML basic string literal.
			escaped := strings.NewReplacer(
				"\\", "\\\\",
				"\n", "\\n",
				"\r", "\\r",
				"\t", "\\t",
				"\"", "\\\"",
			).Replace(tc.delimiter)
			toml := "[translation]\ndirective_delimiter = \"" + escaped + "\"\n"
			_, err := Load(writeTempConfig(t, toml))
			if err == nil {
				t.Fatalf("Load accepted invalid directive_delimiter %q", tc.delimiter)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err, tc.wantErr)
			}
		})

		t.Run("Validate/"+tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Translation.DirectiveDelimiter = tc.delimiter
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate accepted invalid directive_delimiter %q", tc.delimiter)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err, tc.wantErr)
			}
		})
	}

	t.Run("Validate/empty unnormalized", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Translation.DirectiveDelimiter = ""
		if err := cfg.Validate(); err == nil {
			t.Fatal("Validate accepted empty unnormalized directive_delimiter")
		}
	})
}

func TestDirectiveDelimiterFingerprint(t *testing.T) {
	omitted, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"TEST_KEY\"\n[translation]\nsource_lang = \"auto\"\ntarget_lang = \"auto\"\n"))
	if err != nil {
		t.Fatalf("Load(omitted): %v", err)
	}
	explicitPipe, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"TEST_KEY\"\n[translation]\nsource_lang = \"auto\"\ntarget_lang = \"auto\"\ndirective_delimiter = \"|\"\n"))
	if err != nil {
		t.Fatalf("Load(explicitPipe): %v", err)
	}
	explicitEmpty, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"TEST_KEY\"\n[translation]\ndirective_delimiter = \"\"\n"))
	if err != nil {
		t.Fatalf("Load(explicitEmpty): %v", err)
	}
	doublePipe, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"TEST_KEY\"\n[translation]\ndirective_delimiter = \"||\"\n"))
	if err != nil {
		t.Fatalf("Load(doublePipe): %v", err)
	}
	arrowWithSpaces, err := Load(writeTempConfig(t, "[provider]\ntype = \"openai-compatible\"\napi_key_env = \"TEST_KEY\"\n[translation]\ndirective_delimiter = \" -> \"\n"))
	if err != nil {
		t.Fatalf("Load(arrowWithSpaces): %v", err)
	}

	if omitted.Fingerprint() != explicitPipe.Fingerprint() {
		t.Error("omitted and explicit \"|\" directive_delimiter must share one fingerprint")
	}
	if omitted.Fingerprint() != explicitEmpty.Fingerprint() {
		t.Error("empty directive_delimiter must fingerprint identically to \"|\"")
	}
	if explicitPipe.Fingerprint() == doublePipe.Fingerprint() {
		t.Error("\"|\" and \"||\" directive_delimiter must produce different fingerprints")
	}
	if doublePipe.Fingerprint() == arrowWithSpaces.Fingerprint() {
		t.Error("\"||\" and \" -> \" directive_delimiter must produce different fingerprints")
	}

	// Programmatic config with empty DirectiveDelimiter matches explicit "|",
	// and Fingerprint does not mutate the receiver.
	progEmpty := DefaultConfig()
	progEmpty.Provider.APIKeyEnv = "TEST_KEY"
	progEmpty.Translation.DirectiveDelimiter = ""
	if progEmpty.Fingerprint() != explicitPipe.Fingerprint() {
		t.Error("programmatic empty directive_delimiter must match explicit \"|\" fingerprint")
	}
	if progEmpty.Translation.DirectiveDelimiter != "" {
		t.Errorf("Fingerprint mutated DirectiveDelimiter to %q", progEmpty.Translation.DirectiveDelimiter)
	}

	// Reverting to default restores the original fingerprint.
	restored := doublePipe
	restored.Translation.DirectiveDelimiter = DefaultDirectiveDelimiter
	if restored.Fingerprint() != explicitPipe.Fingerprint() {
		t.Error("restoring default directive_delimiter did not restore fingerprint")
	}
}

func TestCreatedTemplateDirectiveDelimiterRoundTrips(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	if cfg.Translation.DirectiveDelimiter != DefaultDirectiveDelimiter {
		t.Errorf("template directive_delimiter = %q, want %q", cfg.Translation.DirectiveDelimiter, DefaultDirectiveDelimiter)
	}

	data, err := os.ReadFile(filepath.Join(tmp, "trans-tui", "config.toml"))
	if err != nil {
		t.Fatalf("read default config: %v", err)
	}
	if !strings.Contains(string(data), `directive_delimiter = "|"`) {
		t.Error("auto-created default config template missing directive_delimiter = \"|\"")
	}
}
