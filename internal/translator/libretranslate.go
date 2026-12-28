package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

type LibreTranslateConfig struct {
	BaseURL   string `toml:"base_url"`
	APIKeyEnv string `toml:"api_key_env"`
}

type LibreTranslateProvider struct {
	baseURL   string
	apiKeyEnv string
	client    *http.Client
}

// NewLibreTranslateProvider creates a LibreTranslate translator. proxy=false
// forces a direct connection (HTTP_PROXY/HTTPS_PROXY are ignored); proxy=true
// keeps the Go environment proxy mechanism. Note that the default
// http://localhost:5000 base URL stays direct either way: the Go standard
// library never proxies loopback destinations.
func NewLibreTranslateProvider(baseURL, apiKeyEnv string, timeoutSec int, proxy bool) *LibreTranslateProvider {
	if baseURL == "" {
		baseURL = "http://localhost:5000"
	}
	return &LibreTranslateProvider{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKeyEnv: apiKeyEnv,
		client:    newHTTPClient(timeoutSec, proxy),
	}
}

type libreRequest struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Q      string `json:"q"`
	APIKey string `json:"api_key,omitempty"`
}

type libreResponse struct {
	TranslatedText string `json:"translatedText"`
}

type libreErrorResponse struct {
	Error string `json:"error"`
}

func (p *LibreTranslateProvider) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	sourceLang := req.SourceLang
	if sourceLang == "auto" {
		sourceLang = "auto"
	}

	body := libreRequest{
		Source: sourceLang,
		Target: req.TargetLang,
		Q:      req.Text,
	}

	if p.apiKeyEnv != "" {
		apiKey := os.Getenv(p.apiKeyEnv)
		if apiKey != "" {
			body.APIKey = apiKey
		}
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to marshal request: %w", err)
	}

	apiURL := p.baseURL + "/translate"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return TranslationResult{}, ctx.Err()
		}
		return TranslationResult{}, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := readBody(resp.Body)
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var errResp libreErrorResponse
		if json.Unmarshal(respBody, &errResp) == nil && errResp.Error != "" {
			return TranslationResult{}, &HTTPStatusError{
				StatusCode: resp.StatusCode,
				Message:    fmt.Sprintf("LibreTranslate error (%d): %s", resp.StatusCode, errResp.Error),
			}
		}
		return TranslationResult{}, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("LibreTranslate returned status %d: %s", resp.StatusCode, errorSnippet(respBody)),
		}
	}

	var libreResp libreResponse
	if err := json.Unmarshal(respBody, &libreResp); err != nil {
		return TranslationResult{}, fmt.Errorf("failed to decode response: %w", err)
	}

	translated := strings.TrimSpace(libreResp.TranslatedText)
	if translated == "" {
		return TranslationResult{}, fmt.Errorf("API returned empty translation")
	}

	res := TranslationResult{
		Translation: translated,
		Provider:    "libretranslate",
		TargetLang:  req.TargetLang,
	}
	if strings.TrimSpace(req.Instruction) != "" {
		res.DirectiveIgnored = true
		res.DirectiveNotice = "directive ignored: provider does not support instructions"
	}
	return res, nil
}
