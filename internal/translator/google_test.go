package translator

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGoogle_Translate_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Query().Get("key") != "test-google-key" {
			t.Errorf("expected key=test-google-key, got %s", r.URL.Query().Get("key"))
		}

		var reqBody googleRequest
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Fatalf("failed to decode request: %v", err)
		}
		if reqBody.Target != "zh" {
			t.Errorf("expected target zh, got %s", reqBody.Target)
		}
		if reqBody.Q != "Hello world" {
			t.Errorf("expected q='Hello world', got %s", reqBody.Q)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{
					{TranslatedText: "你好，世界"},
				},
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_KEY", "test-google-key")
	defer os.Unsetenv("TEST_GOOGLE_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_KEY", 5, true)

	result, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello world",
		SourceLang: "en",
		TargetLang: "zh",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Translation != "你好，世界" {
		t.Errorf("expected '你好，世界', got '%s'", result.Translation)
	}
	if result.Provider != "google" {
		t.Errorf("expected provider 'google', got '%s'", result.Provider)
	}
}

func TestGoogle_Translate_AutoDetect(t *testing.T) {
	var receivedReq googleRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&receivedReq)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{
					{TranslatedText: "translated", DetectedSourceLanguage: "fr"},
				},
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_KEY2", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_KEY2")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_KEY2", 5, true)

	provider.Translate(context.Background(), TranslationRequest{
		Text:       "Bonjour",
		SourceLang: "auto",
		TargetLang: "en",
	})

	if receivedReq.Source != "" {
		t.Errorf("auto source should be omitted, got source='%s'", receivedReq.Source)
	}
}

func TestGoogle_Translate_MissingAPIKey(t *testing.T) {
	os.Unsetenv("MISSING_GOOGLE_KEY")

	provider := NewGoogleProvider("", "MISSING_GOOGLE_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for missing API key")
	}
	if !containsSubstr(err.Error(), "API key not set") {
		t.Errorf("expected 'API key not set' in error, got: %s", err.Error())
	}
}

func TestGoogle_Translate_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(googleErrorResponse{
			Error: struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			}{
				Code:    403,
				Message: "Google API key not valid",
				Status:  "PERMISSION_DENIED",
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_ERR_KEY", "bad-key")
	defer os.Unsetenv("TEST_GOOGLE_ERR_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_ERR_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for 403 response")
	}
	if !containsSubstr(err.Error(), "403") {
		t.Errorf("expected status 403 in error, got: %s", err.Error())
	}
}

func TestGoogle_Translate_EmptyTranslations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{},
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_EMPTY_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_EMPTY_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_EMPTY_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for empty translations")
	}
	if !containsSubstr(err.Error(), "no translations") {
		t.Errorf("expected 'no translations' in error, got: %s", err.Error())
	}
}

func TestGoogle_Translate_EmptyResult(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{
					{TranslatedText: "   "},
				},
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_WS_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_WS_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_WS_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for empty translation after trim")
	}
	if !containsSubstr(err.Error(), "empty translation") {
		t.Errorf("expected 'empty translation' in error, got: %s", err.Error())
	}
}

func TestGoogle_Translate_ContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_CANCEL_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_CANCEL_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_CANCEL_KEY", 10, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := provider.Translate(ctx, TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
	if ctx.Err() == nil {
		t.Error("expected context error")
	}
}

func TestGoogle_Translate_MalformedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"invalid json`))
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_MAL_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_MAL_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_MAL_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for malformed response")
	}
	if !containsSubstr(err.Error(), "failed to decode") {
		t.Errorf("expected 'failed to decode' in error, got: %s", err.Error())
	}
}

func TestGoogle_Translate_NetworkError(t *testing.T) {
	os.Setenv("TEST_GOOGLE_NET_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_NET_KEY")

	provider := NewGoogleProvider("http://localhost:99999", "TEST_GOOGLE_NET_KEY", 2, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})

	if err == nil {
		t.Fatal("expected error for network failure")
	}
}

func TestGoogle_Translate_SourceSpecificLang(t *testing.T) {
	var receivedReq googleRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&receivedReq)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{
					{TranslatedText: "translated"},
				},
			},
		})
	}))
	defer server.Close()

	os.Setenv("TEST_GOOGLE_SRC_KEY", "test-key")
	defer os.Unsetenv("TEST_GOOGLE_SRC_KEY")

	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_SRC_KEY", 5, true)

	provider.Translate(context.Background(), TranslationRequest{
		Text:       "Bonjour",
		SourceLang: "fr",
		TargetLang: "en",
	})

	if receivedReq.Source != "fr" {
		t.Errorf("expected source='fr', got '%s'", receivedReq.Source)
	}
	if receivedReq.Target != "en" {
		t.Errorf("expected target='en', got '%s'", receivedReq.Target)
	}
}

type failingRoundTripper struct {
	err error
}

func (f failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestGoogle_Translate_TransportErrorRedactsAPIKey(t *testing.T) {
	const secretKey = "super-secret-google-key-xyz"
	t.Setenv("TEST_GOOGLE_REDACT_KEY", secretKey)

	sentinel := errors.New("dial tcp: connection refused")
	provider := &GoogleProvider{
		baseURL:   "https://translation.googleapis.com/language/translate/v2",
		apiKeyEnv: "TEST_GOOGLE_REDACT_KEY",
		client:    &http.Client{Transport: failingRoundTripper{err: sentinel}},
	}

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})
	if err == nil {
		t.Fatal("expected error for transport failure")
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Fatalf("error leaked API key: %v", err)
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("expected wrapped sentinel error via errors.Is, got: %v", err)
	}
}

func TestGoogle_Translate_InvalidURLRedactsAPIKey(t *testing.T) {
	const secretKey = "super-secret-google-key-invalid-url"
	t.Setenv("TEST_GOOGLE_INVALID_URL_KEY", secretKey)

	provider := NewGoogleProvider("http://example.com/\x7f", "TEST_GOOGLE_INVALID_URL_KEY", 5, true)

	_, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		TargetLang: "zh",
	})
	if err == nil {
		t.Fatal("expected error for invalid URL")
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Fatalf("error leaked API key on invalid URL: %v", err)
	}
}

func TestGoogle_Translate_DirectiveHandlingAndTargetLang(t *testing.T) {
	var receivedReq googleRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&receivedReq); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(googleResponse{
			Data: struct {
				Translations []googleTranslation `json:"translations"`
			}{
				Translations: []googleTranslation{{TranslatedText: "こんにちは"}},
			},
		})
	}))
	defer server.Close()

	t.Setenv("TEST_GOOGLE_DIRECTIVE_KEY", "test-key")
	provider := NewGoogleProvider(server.URL, "TEST_GOOGLE_DIRECTIVE_KEY", 5, true)

	t.Run("without instruction keeps DirectiveIgnored false", func(t *testing.T) {
		res, err := provider.Translate(context.Background(), TranslationRequest{
			Text:       "你好",
			SourceLang: "zh",
			TargetLang: "ja",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.TargetLang != "ja" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "ja")
		}
		if res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = true, want false")
		}
		if res.DirectiveNotice != "" {
			t.Errorf("DirectiveNotice = %q, want empty", res.DirectiveNotice)
		}
	})

	t.Run("with instruction translates cleanly and marks DirectiveIgnored", func(t *testing.T) {
		res, err := provider.Translate(context.Background(), TranslationRequest{
			Text:        "你好",
			SourceLang:  "zh",
			TargetLang:  "ja",
			Instruction: "更正式",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if receivedReq.Q != "你好" || receivedReq.Target != "ja" {
			t.Errorf("unexpected wire request: %+v", receivedReq)
		}
		if res.TargetLang != "ja" {
			t.Errorf("TargetLang = %q, want %q", res.TargetLang, "ja")
		}
		if !res.DirectiveIgnored {
			t.Errorf("DirectiveIgnored = false, want true")
		}
		if res.DirectiveNotice == "" {
			t.Errorf("expected non-empty DirectiveNotice")
		}
	})
}
