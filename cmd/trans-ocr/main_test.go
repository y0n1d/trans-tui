package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestConfig(t *testing.T, baseURL string) string {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	content := `[provider]
type = "openai-compatible"
api_key_env = "OPENAI_API_KEY"

[ocr]
provider = "baidu"
model = "general_basic"
language_type = "CHN_ENG"
timeout = 5

[ocr.baidu]
base_url = "` + baseURL + `"
api_key_env = "TEST_OCR_API_KEY"
secret_key_env = "TEST_OCR_SECRET_KEY"
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return cfgPath
}

func newFakeBaiduOCRServer(t *testing.T, expectedImageBase64Prefix string, words []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/oauth/") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "test-access-token",
				"expires_in":   3600,
			})
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if expectedImageBase64Prefix != "" && !strings.HasPrefix(r.FormValue("image"), expectedImageBase64Prefix) {
			t.Errorf("image form value = %q, want prefix %q", r.FormValue("image"), expectedImageBase64Prefix)
		}
		items := make([]map[string]string, 0, len(words))
		for _, wText := range words {
			items = append(items, map[string]string{"words": wText})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"words_result_num": len(items),
			"words_result":     items,
		})
	}))
}

func TestParseArgs_Help(t *testing.T) {
	for _, flag := range []string{"-h", "--help"} {
		t.Run(flag, func(t *testing.T) {
			opts, err := parseArgs([]string{flag})
			if err != nil {
				t.Fatalf("parseArgs(%q): %v", flag, err)
			}
			if !opts.showHelp {
				t.Errorf("showHelp = false, want true")
			}

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{flag}, strings.NewReader(""), &stdout, &stderr)
			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			if stdout.String() != usage {
				t.Errorf("stdout mismatch: got %q", stdout.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("unexpected stderr: %q", stderr.String())
			}
		})
	}
}

func TestParseArgs_ConfigFlags(t *testing.T) {
	t.Run("short and long config flags", func(t *testing.T) {
		for _, flag := range []string{"-c", "--config"} {
			opts, err := parseArgs([]string{flag, "/tmp/custom.toml", "shot.png"})
			if err != nil {
				t.Fatalf("parseArgs(%q): %v", flag, err)
			}
			if opts.cfgPath != "/tmp/custom.toml" {
				t.Errorf("cfgPath = %q, want %q", opts.cfgPath, "/tmp/custom.toml")
			}
			if opts.input != "shot.png" {
				t.Errorf("input = %q, want %q", opts.input, "shot.png")
			}
		}
	})

	t.Run("missing config value", func(t *testing.T) {
		for _, flag := range []string{"-c", "--config"} {
			_, err := parseArgs([]string{flag})
			if !errors.Is(err, errMissingConfigArg) {
				t.Errorf("parseArgs(%q) err = %v, want %v", flag, err, errMissingConfigArg)
			}

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{flag}, strings.NewReader(""), &stdout, &stderr)
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if stdout.Len() != 0 {
				t.Errorf("unexpected stdout: %q", stdout.String())
			}
			if stderr.String() != "Error: -c requires an argument\n" {
				t.Errorf("stderr = %q, want %q", stderr.String(), "Error: -c requires an argument\n")
			}
		}
	})
}

func TestRun_WrongPositionalArgCount(t *testing.T) {
	cases := [][]string{
		nil,
		{"a.png", "b.png"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		if code != 1 {
			t.Errorf("run(%v) exit code = %d, want 1", args, code)
		}
		if stdout.Len() != 0 {
			t.Errorf("run(%v) unexpected stdout: %q", args, stdout.String())
		}
		if !strings.Contains(stderr.String(), "Error: exactly one argument required") || !strings.Contains(stderr.String(), usage) {
			t.Errorf("run(%v) stderr = %q, want error + usage", args, stderr.String())
		}
	}
}

func TestRun_MissingConfigFile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	missingCfg := filepath.Join(t.TempDir(), "does-not-exist.toml")
	code := run(context.Background(), []string{"-c", missingCfg, "img.png"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "Error loading config:") {
		t.Errorf("stderr = %q, want config load error", stderr.String())
	}
}

func TestRun_UnreadableImageFile(t *testing.T) {
	t.Setenv("TEST_OCR_API_KEY", "key")
	t.Setenv("TEST_OCR_SECRET_KEY", "secret")

	cfgPath := writeTestConfig(t, "http://127.0.0.1:1")
	missingImg := filepath.Join(t.TempDir(), "missing.png")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-c", cfgPath, missingImg}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Error: failed to read file:") {
		t.Errorf("stderr = %q, want file read error", stderr.String())
	}
}

func TestRun_RecognizeFromFile(t *testing.T) {
	t.Setenv("TEST_OCR_API_KEY", "key")
	t.Setenv("TEST_OCR_SECRET_KEY", "secret")

	// "hello" base64 is "aGVsbG8="
	srv := newFakeBaiduOCRServer(t, "aGVsbG8=", []string{"Line 1", "Line 2"})
	defer srv.Close()

	cfgPath := writeTestConfig(t, srv.URL)
	imgPath := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(imgPath, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-c", cfgPath, imgPath}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "Line 1\nLine 2\n" {
		t.Errorf("stdout = %q, want %q", stdout.String(), "Line 1\nLine 2\n")
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
}

func TestRun_RecognizeFromStdin(t *testing.T) {
	t.Setenv("TEST_OCR_API_KEY", "key")
	t.Setenv("TEST_OCR_SECRET_KEY", "secret")

	// "stdin" base64 is "c3RkaW4="
	srv := newFakeBaiduOCRServer(t, "c3RkaW4=", []string{"From stdin"})
	defer srv.Close()

	cfgPath := writeTestConfig(t, srv.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--config", cfgPath, "-"}, strings.NewReader("stdin"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "From stdin\n" {
		t.Errorf("stdout = %q, want %q", stdout.String(), "From stdin\n")
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
}
