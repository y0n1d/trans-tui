package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
)

// writeCommandHelper writes a small executable shell script that records each
// invocation to markerPath (when non-empty) and echoes the translation payload
// using stdin and TRANS_SOURCE_LANG/TRANS_TARGET_LANG.
func writeCommandHelper(t *testing.T, markerPath string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "fake-translate.sh")
	var script string
	if markerPath != "" {
		script = fmt.Sprintf(`#!/bin/sh
printf 'called\n' >> %q
input=$(cat)
printf 'cmd[%%s->%%s]:%%s\n' "$TRANS_SOURCE_LANG" "$TRANS_TARGET_LANG" "$input"
`, markerPath)
	} else {
		script = `#!/bin/sh
input=$(cat)
printf 'cmd[%s->%s]:%s\n' "$TRANS_SOURCE_LANG" "$TRANS_TARGET_LANG" "$input"
`
	}
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write command helper: %v", err)
	}
	return scriptPath
}

func TestNewProvider_CommandExecutesHelper(t *testing.T) {
	scriptPath := writeCommandHelper(t, "")

	cfg := config.Config{
		Provider: config.ProviderConfig{
			Type:    "command",
			Timeout: 10,
			Command: config.CommandConfig{
				Command: []string{scriptPath},
				Model:   "argos",
			},
		},
	}

	prov, err := newProvider(cfg)
	if err != nil {
		t.Fatalf("newProvider(command): %v", err)
	}
	if _, ok := prov.(*translator.CommandProvider); !ok {
		t.Fatalf("expected *translator.CommandProvider, got %T", prov)
	}

	res, err := prov.Translate(context.Background(), translator.TranslationRequest{
		Text:       "hello world",
		SourceLang: "en",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("command Translate: %v", err)
	}
	if res.Translation != "cmd[en->zh]:hello world" {
		t.Errorf("Translation = %q, want %q", res.Translation, "cmd[en->zh]:hello world")
	}
	if res.Provider != "command" {
		t.Errorf("Provider = %q, want %q", res.Provider, "command")
	}
	if res.Model != "argos" {
		t.Errorf("Model = %q, want %q", res.Model, "argos")
	}
}

func TestNewProvider_OpenAICompatibleKeylessOmitsAuthHeader(t *testing.T) {
	var sawAuthHeader atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, exists := r.Header["Authorization"]; exists {
			sawAuthHeader.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"你好"}}]}`)
	}))
	defer server.Close()

	// Exercise the full config.Load -> newProvider -> Translate path so explicit
	// api_key_env = "" survives normalization without inventing OPENAI_API_KEY.
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	tomlContent := fmt.Sprintf(`
[provider]
type = "openai-compatible"
api_key_env = ""
timeout = 10
proxy = false

[provider.openai]
base_url = %q
model = "qwen2.5:3b"
`, server.URL)
	if err := os.WriteFile(cfgPath, []byte(tomlContent), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Provider.APIKeyEnv != "" {
		t.Fatalf("cfg.Provider.APIKeyEnv = %q, want empty", cfg.Provider.APIKeyEnv)
	}

	prov, err := newProvider(cfg)
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}

	res, err := prov.Translate(context.Background(), translator.TranslationRequest{
		Text:       "hello",
		SourceLang: "en",
		TargetLang: "zh",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if sawAuthHeader.Load() {
		t.Error("expected NO Authorization header for keyless openai-compatible provider")
	}
	if res.Translation != "你好" {
		t.Errorf("Translation = %q, want %q", res.Translation, "你好")
	}
	if res.Model != "qwen2.5:3b" {
		t.Errorf("Model = %q, want %q", res.Model, "qwen2.5:3b")
	}
}

func TestNewProvider_FallbackWiring(t *testing.T) {
	fallbackCfg := func(primaryURL, scriptPath string) config.Config {
		return config.Config{
			Provider: config.ProviderConfig{
				Type:      "openai-compatible",
				APIKeyEnv: "",
				Timeout:   5,
				Proxy:     false,
				OpenAI: config.OpenAIConfig{
					BaseURL: primaryURL,
					Model:   "primary-model",
				},
				Fallback: config.FallbackProviderConfig{
					Type:    "command",
					Timeout: 10,
					Command: config.CommandConfig{
						Command: []string{scriptPath},
						Model:   "argos",
					},
				},
			},
			Translation: config.TranslationConfig{
				SourceLang: "auto",
				TargetLang: "auto",
			},
		}
	}

	t.Run("primary succeeds without invoking fallback", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"primary-ok"}}]}`)
		}))
		defer primary.Close()

		prov, err := newProvider(fallbackCfg(primary.URL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}
		if _, ok := prov.(*translator.FallbackTranslator); !ok {
			t.Fatalf("expected *translator.FallbackTranslator, got %T", prov)
		}

		res, err := prov.Translate(context.Background(), translator.TranslationRequest{
			Text:       "hello",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "primary-ok" {
			t.Errorf("Translation = %q, want %q", res.Translation, "primary-ok")
		}
		if res.Model != "primary-model" {
			t.Errorf("Model = %q, want %q", res.Model, "primary-model")
		}
		if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
			t.Fatalf("fallback command was unexpectedly invoked (marker stat err=%v)", err)
		}
	})

	t.Run("primary unreachable falls back to command with fallback label", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		// Start and immediately close a local listener so the port refuses connections.
		closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closedSrv.URL
		closedSrv.Close()

		prov, err := newProvider(fallbackCfg(closedURL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}

		res, err := prov.Translate(context.Background(), translator.TranslationRequest{
			Text:       "offline text",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "cmd[en->zh]:offline text" {
			t.Errorf("Translation = %q, want %q", res.Translation, "cmd[en->zh]:offline text")
		}
		if !strings.Contains(res.Model, "(fallback)") {
			t.Errorf("Model = %q, want substring %q", res.Model, "(fallback)")
		}
		if _, err := os.Stat(markerPath); err != nil {
			t.Errorf("expected fallback marker file to exist, got err=%v", err)
		}
	})

	t.Run("primary HTTP 500 falls back to command with fallback label", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}))
		defer primary.Close()

		prov, err := newProvider(fallbackCfg(primary.URL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}

		res, err := prov.Translate(context.Background(), translator.TranslationRequest{
			Text:       "server down",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "cmd[en->zh]:server down" {
			t.Errorf("Translation = %q, want %q", res.Translation, "cmd[en->zh]:server down")
		}
		if res.Model != "argos (fallback)" {
			t.Errorf("Model = %q, want %q", res.Model, "argos (fallback)")
		}
	})

	t.Run("primary HTTP 401 does not fall back", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "invalid api key", http.StatusUnauthorized)
		}))
		defer primary.Close()

		prov, err := newProvider(fallbackCfg(primary.URL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}

		_, err = prov.Translate(context.Background(), translator.TranslationRequest{
			Text:       "hello",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err == nil {
			t.Fatal("expected auth error on HTTP 401")
		}
		if !strings.Contains(err.Error(), "401") {
			t.Errorf("error = %q, want substring %q", err.Error(), "401")
		}
		if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
			t.Fatalf("fallback command must not run on HTTP 401 (marker stat err=%v)", statErr)
		}
	})

	t.Run("context cancelled does not fall back", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		started := make(chan struct{}, 1)
		release := make(chan struct{})
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer primary.Close()
		defer close(release)

		prov, err := newProvider(fallbackCfg(primary.URL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, tErr := prov.Translate(ctx, translator.TranslationRequest{
				Text:       "cancel me",
				SourceLang: "en",
				TargetLang: "zh",
			})
			errCh <- tErr
		}()

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for primary request to start")
		}
		cancel()

		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for cancelled Translate to return")
		}

		if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
			t.Fatalf("fallback command must not run on context cancel (marker stat err=%v)", statErr)
		}
	})

	t.Run("superseded request in core.Service does not fall back", func(t *testing.T) {
		markerPath := filepath.Join(t.TempDir(), "fallback.called")
		scriptPath := writeCommandHelper(t, markerPath)

		firstStarted := make(chan struct{}, 1)
		release := make(chan struct{})
		var reqNum atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if reqNum.Add(1) == 1 {
				select {
				case firstStarted <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"second-ok"}}]}`)
		}))
		defer primary.Close()
		defer close(release)

		prov, err := newProvider(fallbackCfg(primary.URL, scriptPath))
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}
		svc := core.NewService(prov)

		firstErrCh := make(chan error, 1)
		go func() {
			_, tErr := svc.Translate(context.Background(), translator.TranslationRequest{
				Text:       "first",
				SourceLang: "en",
				TargetLang: "zh",
			})
			firstErrCh <- tErr
		}()

		select {
		case <-firstStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first request to hit primary")
		}

		secondRes, err := svc.Translate(context.Background(), translator.TranslationRequest{
			Text:       "second",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("second Translate: %v", err)
		}
		if secondRes.Translation != "second-ok" {
			t.Errorf("second Translation = %q, want %q", secondRes.Translation, "second-ok")
		}

		select {
		case firstErr := <-firstErrCh:
			if !errors.Is(firstErr, core.ErrSuperseded) {
				t.Errorf("first error = %v, want core.ErrSuperseded", firstErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for superseded first request")
		}

		if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
			t.Fatalf("fallback command must not run when primary request is superseded (marker stat err=%v)", statErr)
		}
	})

	t.Run("openai-compatible fallback receives translation system_prompt", func(t *testing.T) {
		const customPrompt = "Translate concisely for a local offline fallback."

		closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closedSrv.URL
		closedSrv.Close()

		var gotSystemPrompt string
		fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode fallback request: %v", err)
			}
			if len(body.Messages) > 0 {
				gotSystemPrompt = body.Messages[0].Content
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"local-ok"}}]}`)
		}))
		defer fallbackSrv.Close()

		cfg := config.Config{
			Provider: config.ProviderConfig{
				Type:    "openai-compatible",
				Timeout: 5,
				Proxy:   false,
				OpenAI: config.OpenAIConfig{
					BaseURL: closedURL,
					Model:   "cloud-model",
				},
				Fallback: config.FallbackProviderConfig{
					Type:      "openai-compatible",
					APIKeyEnv: "",
					Timeout:   5,
					Proxy:     false,
					OpenAI: config.OpenAIConfig{
						BaseURL: fallbackSrv.URL,
						Model:   "local-llm",
					},
				},
			},
			Translation: config.TranslationConfig{
				SourceLang:   "en",
				TargetLang:   "zh",
				SystemPrompt: customPrompt,
			},
		}

		prov, err := newProvider(cfg)
		if err != nil {
			t.Fatalf("newProvider: %v", err)
		}
		res, err := prov.Translate(context.Background(), translator.TranslationRequest{
			Text:       "hello",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "local-ok" || res.Model != "local-llm (fallback)" {
			t.Errorf("got (%q, %q), want (%q, %q)", res.Translation, res.Model, "local-ok", "local-llm (fallback)")
		}
		if !strings.HasPrefix(gotSystemPrompt, customPrompt) {
			t.Errorf("fallback system prompt = %q, want prefix %q", gotSystemPrompt, customPrompt)
		}
	})

	t.Run("unknown fallback provider type returns error", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.Provider.Fallback.Type = "unknown-fallback"

		_, err := newProvider(cfg)
		if err == nil {
			t.Fatal("expected error for unknown fallback provider type")
		}
		if !strings.Contains(err.Error(), "fallback provider") {
			t.Errorf("error = %q, want substring %q", err.Error(), "fallback provider")
		}
	})
}

func TestIPCRejectsAttachWhenFallbackConfigDiffers(t *testing.T) {
	base := config.DefaultConfig()

	withArgos := config.DefaultConfig()
	withArgos.Provider.Fallback = config.FallbackProviderConfig{
		Type:    "command",
		Timeout: 30,
		Proxy:   false,
		Command: config.CommandConfig{
			Command: []string{"/usr/local/bin/argos-translate.sh"},
			Model:   "argos",
		},
	}

	withOtherCommand := config.DefaultConfig()
	withOtherCommand.Provider.Fallback = config.FallbackProviderConfig{
		Type:    "command",
		Timeout: 30,
		Proxy:   false,
		Command: config.CommandConfig{
			Command: []string{"/usr/local/bin/other-translate.sh"},
			Model:   "other",
		},
	}

	const wantErr = "existing server uses a different configuration.\nStop the running server or use matching configuration."

	cases := []struct {
		name   string
		server config.Config
		client config.Config
	}{
		{
			name:   "no fallback server vs command fallback client",
			server: base,
			client: withArgos,
		},
		{
			name:   "command fallback server vs no fallback client",
			server: withArgos,
			client: base,
		},
		{
			name:   "different fallback command configs",
			server: withArgos,
			client: withOtherCommand,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.server.Fingerprint() == tc.client.Fingerprint() {
				t.Fatal("test config bug: server and client fingerprints must differ")
			}
			socketPath, _ := startProductionIPCServer(t, tc.server)

			var stdout bytes.Buffer
			err := clientExchange(&stdout, socketPath, "hello", false, false, tc.client)
			if err == nil {
				t.Fatal("clientExchange must reject server with differing fallback config")
			}
			if err.Error() != wantErr {
				t.Errorf("error = %q, want %q", err.Error(), wantErr)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty on mismatch", stdout.String())
			}
		})
	}

	t.Run("matching fallback config attaches cleanly", func(t *testing.T) {
		socketPath, _ := startProductionIPCServer(t, withArgos)

		var stdout bytes.Buffer
		if err := clientExchange(&stdout, socketPath, "hello", false, false, withArgos); err != nil {
			t.Fatalf("clientExchange with matching fallback config failed: %v", err)
		}
		if stdout.String() != "translated\n" {
			t.Errorf("stdout = %q, want %q", stdout.String(), "translated\n")
		}
	})
}
