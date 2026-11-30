package ocr

import (
	"context"
	"fmt"
	"io"
)

// Response-size bounds shared by the OCR providers.
const (
	// maxResponseBody caps how much of an OCR response is read. OCR payloads
	// are text; a multi-megabyte body means an error page or a misbehaving
	// peer, and reading it unbounded lets one call exhaust memory.
	maxResponseBody = 1 << 20 // 1 MiB
	// maxErrorSnippet caps the raw body quoted in an error message, which is
	// surfaced in the CLI and the TUI error panel.
	maxErrorSnippet = 512
)

// readBody reads at most maxResponseBody bytes, returning an error instead of
// a silently truncated body so that a cut-off payload is never parsed as
// complete JSON.
func readBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBody {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxResponseBody)
	}
	return data, nil
}

// errorSnippet renders a response body for an error message, capped so a
// large HTML error page cannot flood the display.
func errorSnippet(body []byte) string {
	if len(body) > maxErrorSnippet {
		body = body[:maxErrorSnippet]
	}
	return string(body)
}

// OCRProvider is the contract for all OCR providers.
// Implementations must not depend on TUI or UI frameworks.
type OCRProvider interface {
	// Recognize sends an image to the OCR service and returns the recognized text.
	// The image parameter should contain the raw image bytes (e.g., PNG, JPEG).
	// The returned string is the plain text recognized from the image.
	Recognize(ctx context.Context, image []byte) (string, error)
}

// BaiduConfig holds configuration for the Baidu OCR provider.
type BaiduConfig struct {
	BaseURL      string
	APIKeyEnv    string
	SecretKeyEnv string
}

// Config holds configuration for OCR providers.
type Config struct {
	Provider     string
	Model        string
	LanguageType string
	Timeout      int
	Baidu        BaiduConfig
}

// NewProvider creates an OCR provider based on the given configuration.
func NewProvider(cfg Config) (OCRProvider, error) {
	switch cfg.Provider {
	case "baidu":
		return newBaiduOCR(cfg)
	default:
		return nil, fmt.Errorf("unsupported OCR provider: %s", cfg.Provider)
	}
}
