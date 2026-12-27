package translator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type stubTranslator struct {
	calls atomic.Int32
	fn    func(ctx context.Context, req TranslationRequest) (TranslationResult, error)
}

func (s *stubTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	s.calls.Add(1)
	return s.fn(ctx, req)
}

type fakeNetError struct {
	msg     string
	timeout bool
}

func (e fakeNetError) Error() string   { return e.msg }
func (e fakeNetError) Timeout() bool   { return e.timeout }
func (e fakeNetError) Temporary() bool { return false }

func TestFallbackTranslator_PrimarySucceeds(t *testing.T) {
	primary := &stubTranslator{
		fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
			return TranslationResult{Translation: "你好", Provider: "openai-compatible", Model: "gpt-4o-mini"}, nil
		},
	}
	fallback := &stubTranslator{
		fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
			t.Error("fallback must not be called when primary succeeds")
			return TranslationResult{}, nil
		},
	}

	ft := NewFallbackTranslator(primary, fallback)
	res, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.Translation != "你好" || res.Model != "gpt-4o-mini" {
		t.Errorf("unexpected result: %+v", res)
	}
	if primary.calls.Load() != 1 || fallback.calls.Load() != 0 {
		t.Errorf("calls primary=%d fallback=%d, want 1/0", primary.calls.Load(), fallback.calls.Load())
	}
}

func TestFallbackTranslator_NeverFallsBackOnCancelOrParentDeadline(t *testing.T) {
	t.Run("context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		primary := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				cancel()
				return TranslationResult{}, context.Canceled
			},
		}
		fallback := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				t.Error("fallback must never be called on context.Canceled")
				return TranslationResult{}, nil
			},
		}

		ft := NewFallbackTranslator(primary, fallback)
		_, err := ft.Translate(ctx, TranslationRequest{Text: "hello", TargetLang: "zh"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if fallback.calls.Load() != 0 {
			t.Errorf("fallback called %d times, want 0", fallback.calls.Load())
		}
	})

	t.Run("parent ctx canceled even if primary returned network error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		primary := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				cancel()
				return TranslationResult{}, syscall.ECONNRESET
			},
		}
		fallback := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				t.Error("fallback must never be called when parent ctx.Err() != nil")
				return TranslationResult{}, nil
			},
		}

		ft := NewFallbackTranslator(primary, fallback)
		_, err := ft.Translate(ctx, TranslationRequest{Text: "hello", TargetLang: "zh"})
		if err == nil {
			t.Fatal("expected error")
		}
		if fallback.calls.Load() != 0 {
			t.Errorf("fallback called %d times, want 0", fallback.calls.Load())
		}
	})

	t.Run("parent ctx deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()

		primary := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				return TranslationResult{}, context.DeadlineExceeded
			},
		}
		fallback := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				t.Error("fallback must never be called when parent ctx deadline expired")
				return TranslationResult{}, nil
			},
		}

		ft := NewFallbackTranslator(primary, fallback)
		_, err := ft.Translate(ctx, TranslationRequest{Text: "hello", TargetLang: "zh"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if fallback.calls.Load() != 0 {
			t.Errorf("fallback called %d times, want 0", fallback.calls.Load())
		}
	})
}

func TestShouldFallback_ErrorClassification(t *testing.T) {
	var syntaxErr *json.SyntaxError
	_ = json.Unmarshal([]byte("{bad"), &syntaxErr)

	cases := []struct {
		name string
		err  error
		want bool
	}{
		// Non-retryable client HTTP errors
		{name: "HTTP 400", err: &HTTPStatusError{StatusCode: 400, Message: "bad request"}, want: false},
		{name: "HTTP 401", err: &HTTPStatusError{StatusCode: 401, Message: "unauthorized"}, want: false},
		{name: "HTTP 403", err: &HTTPStatusError{StatusCode: 403, Message: "forbidden"}, want: false},
		{name: "HTTP 404", err: &HTTPStatusError{StatusCode: 404, Message: "not found"}, want: false},
		{name: "HTTP 422", err: &HTTPStatusError{StatusCode: 422, Message: "unprocessable"}, want: false},

		// Retryable HTTP errors
		{name: "HTTP 408", err: &HTTPStatusError{StatusCode: 408, Message: "request timeout"}, want: true},
		{name: "HTTP 429", err: &HTTPStatusError{StatusCode: 429, Message: "rate limited"}, want: true},
		{name: "HTTP 500", err: &HTTPStatusError{StatusCode: 500, Message: "internal error"}, want: true},
		{name: "HTTP 502", err: &HTTPStatusError{StatusCode: 502, Message: "bad gateway"}, want: true},
		{name: "HTTP 503", err: &HTTPStatusError{StatusCode: 503, Message: "service unavailable"}, want: true},
		{name: "HTTP 504", err: &HTTPStatusError{StatusCode: 504, Message: "gateway timeout"}, want: true},

		// Non-retryable config / request build / decode / cancel errors
		{name: "nil error", err: nil, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "wrapped context canceled", err: fmt.Errorf("request failed: %w", context.Canceled), want: false},
		{name: "missing API key", err: errors.New("API key not set: environment variable OPENAI_API_KEY is empty or missing"), want: false},
		{name: "request marshal error", err: errors.New("failed to marshal request: unsupported type"), want: false},
		{name: "request build url.Error parse", err: fmt.Errorf("failed to create request: %w", &url.Error{Op: "parse", URL: "://bad", Err: errors.New("missing protocol scheme")}), want: false},
		{name: "unsupported scheme url.Error", err: fmt.Errorf("request failed: %w", &url.Error{Op: "Post", URL: "ftp://example.com", Err: errors.New("unsupported protocol scheme \"ftp\"")}), want: false},
		{name: "invalid JSON decode", err: fmt.Errorf("failed to decode response: %w", syntaxErr), want: false},
		{name: "empty translation", err: errors.New("API returned empty translation"), want: false},

		// Network / reachability / timeout errors
		{name: "ECONNREFUSED", err: fmt.Errorf("request failed: %w", syscall.ECONNREFUSED), want: true},
		{name: "ENETUNREACH", err: fmt.Errorf("request failed: %w", syscall.ENETUNREACH), want: true},
		{name: "EHOSTUNREACH", err: fmt.Errorf("request failed: %w", syscall.EHOSTUNREACH), want: true},
		{name: "ECONNRESET", err: fmt.Errorf("request failed: %w", syscall.ECONNRESET), want: true},
		{name: "ETIMEDOUT", err: fmt.Errorf("request failed: %w", syscall.ETIMEDOUT), want: true},
		{name: "io.EOF", err: fmt.Errorf("request failed: %w", io.EOF), want: true},
		{name: "io.ErrUnexpectedEOF", err: fmt.Errorf("failed to read response body: %w", io.ErrUnexpectedEOF), want: true},
		{name: "context.DeadlineExceeded", err: fmt.Errorf("request failed: %w", context.DeadlineExceeded), want: true},
		{name: "net.OpError", err: fmt.Errorf("request failed: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route")}), want: true},
		{name: "net.DNSError", err: fmt.Errorf("request failed: %w", &net.DNSError{Err: "no such host", Name: "api.example.invalid"}), want: true},
		{name: "custom net.Error", err: fakeNetError{msg: "network down", timeout: false}, want: true},
		{name: "url.Error wrapping net.OpError", err: &url.Error{Op: "Post", URL: "https://api.example.com", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}, want: true},
		{name: "url.Error wrapping EOF", err: &url.Error{Op: "Post", URL: "https://api.example.com", Err: io.EOF}, want: true},
		{name: "url.Error wrapping timeout", err: &url.Error{Op: "Post", URL: "https://api.example.com", Err: fakeNetError{msg: "i/o timeout", timeout: true}}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldFallback(tc.err); got != tc.want {
				t.Errorf("shouldFallback(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestFallbackTranslator_ModelLabeling(t *testing.T) {
	cases := []struct {
		name      string
		res       TranslationResult
		wantModel string
	}{
		{
			name:      "empty model uses provider",
			res:       TranslationResult{Translation: "你好", Provider: "google", Model: ""},
			wantModel: "google (fallback)",
		},
		{
			name:      "non-empty model appends fallback",
			res:       TranslationResult{Translation: "你好", Provider: "command", Model: "argos-en-zh"},
			wantModel: "argos-en-zh (fallback)",
		},
		{
			name:      "model already containing fallback (mixed case) is unchanged",
			res:       TranslationResult{Translation: "你好", Provider: "command", Model: "LocalFallback"},
			wantModel: "LocalFallback",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			primary := &stubTranslator{
				fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
					return TranslationResult{}, &HTTPStatusError{StatusCode: 503, Message: "unavailable"}
				},
			}
			fallback := &stubTranslator{
				fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
					return tc.res, nil
				},
			}

			ft := NewFallbackTranslator(primary, fallback)
			got, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
			if err != nil {
				t.Fatalf("Translate: %v", err)
			}
			if got.Model != tc.wantModel {
				t.Errorf("Model = %q, want %q", got.Model, tc.wantModel)
			}
			if got.Translation != "你好" {
				t.Errorf("Translation = %q, want %q", got.Translation, "你好")
			}
		})
	}
}

func TestFallbackTranslator_BothFailWrapsBothErrors(t *testing.T) {
	primaryErr := &HTTPStatusError{StatusCode: 502, Message: "API returned status 502: bad gateway"}
	fallbackErr := errors.New("command \"argos\" failed: exit status 1")

	primary := &stubTranslator{
		fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
			return TranslationResult{}, primaryErr
		},
	}
	fallback := &stubTranslator{
		fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
			return TranslationResult{}, fallbackErr
		},
	}

	ft := NewFallbackTranslator(primary, fallback)
	_, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
	if err == nil {
		t.Fatal("expected error when both primary and fallback fail")
	}
	if !errors.Is(err, primaryErr) {
		t.Errorf("error should wrap primary error: %v", err)
	}
	if !errors.Is(err, fallbackErr) {
		t.Errorf("error should wrap fallback error: %v", err)
	}
	if !strings.Contains(err.Error(), primaryErr.Error()) || !strings.Contains(err.Error(), fallbackErr.Error()) {
		t.Errorf("error message should contain both errors, got: %s", err.Error())
	}
}

func TestFallbackTranslator_EndToEndWithRealProviders(t *testing.T) {
	t.Setenv("GO_WANT_COMMAND_HELPER_PROCESS", "1")
	t.Setenv("FALLBACK_E2E_KEY", "test-key")

	t.Run("unreachable primary falls back to CommandProvider", func(t *testing.T) {
		// Reserve and immediately close a localhost port so dial fails with ECONNREFUSED.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		primary := NewOpenAICompatibleProvider(OpenAICompatibleConfig{
			BaseURL:    "http://" + addr,
			Model:      "gpt-4o-mini",
			APIKeyEnv:  "FALLBACK_E2E_KEY",
			TimeoutSec: 2,
			Proxy:      false,
		})
		fallback := NewCommandProvider(CommandConfig{
			Command: helperCommand("echo"),
			Model:   "argos-local",
		})

		ft := NewFallbackTranslator(primary, fallback)
		res, err := ft.Translate(context.Background(), TranslationRequest{
			Text:       "offline text",
			SourceLang: "en",
			TargetLang: "zh",
		})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "[en->zh] offline text" {
			t.Errorf("Translation = %q, want %q", res.Translation, "[en->zh] offline text")
		}
		if res.Provider != "command" {
			t.Errorf("Provider = %q, want %q", res.Provider, "command")
		}
		if res.Model != "argos-local (fallback)" {
			t.Errorf("Model = %q, want %q", res.Model, "argos-local (fallback)")
		}
	})

	t.Run("primary HTTP 401 does NOT fall back", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid key"}`))
		}))
		defer srv.Close()

		primary := NewOpenAICompatibleProvider(OpenAICompatibleConfig{
			BaseURL:    srv.URL,
			Model:      "gpt-4o-mini",
			APIKeyEnv:  "FALLBACK_E2E_KEY",
			TimeoutSec: 2,
		})
		fallback := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				t.Error("fallback must not run on HTTP 401")
				return TranslationResult{}, nil
			},
		}

		ft := NewFallbackTranslator(primary, fallback)
		_, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
		if err == nil {
			t.Fatal("expected 401 error")
		}
		var httpErr *HTTPStatusError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected HTTPStatusError(401), got %T: %v", err, err)
		}
		if fallback.calls.Load() != 0 {
			t.Errorf("fallback called %d times, want 0", fallback.calls.Load())
		}
	})

	t.Run("primary internal client timeout falls back while parent ctx is active", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-done:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(done)
			srv.Close()
		}()

		primary := NewOpenAICompatibleProvider(OpenAICompatibleConfig{
			BaseURL:    srv.URL,
			Model:      "gpt-4o-mini",
			APIKeyEnv:  "FALLBACK_E2E_KEY",
			TimeoutSec: 1,
		})
		primary.client.Timeout = 120 * time.Millisecond

		fallback := &stubTranslator{
			fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
				return TranslationResult{Translation: "fallback-ok", Provider: "command", Model: "local"}, nil
			},
		}

		ft := NewFallbackTranslator(primary, fallback)
		res, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello", TargetLang: "zh"})
		if err != nil {
			t.Fatalf("Translate: %v", err)
		}
		if res.Translation != "fallback-ok" || res.Model != "local (fallback)" {
			t.Errorf("unexpected result: %+v", res)
		}
	})
}

func TestFallbackTranslator_NilGuards(t *testing.T) {
	if _, err := (*FallbackTranslator)(nil).Translate(context.Background(), TranslationRequest{}); err == nil {
		t.Error("expected error for nil FallbackTranslator")
	}

	primaryErr := &HTTPStatusError{StatusCode: 503, Message: "down"}
	ft := NewFallbackTranslator(&stubTranslator{
		fn: func(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
			return TranslationResult{}, primaryErr
		},
	}, nil)
	_, err := ft.Translate(context.Background(), TranslationRequest{Text: "hello"})
	if !errors.Is(err, primaryErr) {
		t.Errorf("err = %v, want primaryErr when fallback is nil", err)
	}
}
