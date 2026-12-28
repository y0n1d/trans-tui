package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type GoogleConfig struct {
	APIKeyEnv string `toml:"api_key_env"`
}

type GoogleProvider struct {
	baseURL   string
	apiKeyEnv string
	client    *http.Client
}

const googleAPIURL = "https://translation.googleapis.com/language/translate/v2"

// NewGoogleProvider creates a Google translator. proxy=false forces a direct
// connection (HTTP_PROXY/HTTPS_PROXY are ignored); proxy=true keeps the Go
// environment proxy mechanism.
func NewGoogleProvider(baseURL, apiKeyEnv string, timeoutSec int, proxy bool) *GoogleProvider {
	if baseURL == "" {
		baseURL = googleAPIURL
	}
	return &GoogleProvider{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKeyEnv: apiKeyEnv,
		client:    newHTTPClient(timeoutSec, proxy),
	}
}

type googleRequest struct {
	Q      string `json:"q"`
	Source string `json:"source,omitempty"`
	Target string `json:"target"`
	Format string `json:"format"`
}

type googleTranslation struct {
	TranslatedText         string `json:"translatedText"`
	DetectedSourceLanguage string `json:"detectedSourceLanguage,omitempty"`
}

type googleResponse struct {
	Data struct {
		Translations []googleTranslation `json:"translations"`
	} `json:"data"`
}

type googleErrorResponse struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (p *GoogleProvider) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	apiKey := os.Getenv(p.apiKeyEnv)
	if apiKey == "" {
		return TranslationResult{}, fmt.Errorf("API key not set: environment variable %s is empty or missing", p.apiKeyEnv)
	}

	sourceLang := req.SourceLang
	if sourceLang == "auto" {
		sourceLang = ""
	}

	params := url.Values{}
	params.Set("key", apiKey)

	body := googleRequest{
		Q:      req.Text,
		Target: req.TargetLang,
		Format: "text",
	}
	if sourceLang != "" {
		body.Source = sourceLang
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to marshal request: %w", err)
	}

	apiURL := p.baseURL + "?" + params.Encode()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to create request: %w", sanitizeURLError(err))
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return TranslationResult{}, ctx.Err()
		}
		return TranslationResult{}, fmt.Errorf("request failed: %w", sanitizeURLError(err))
	}
	defer resp.Body.Close()

	respBody, err := readBody(resp.Body)
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var errResp googleErrorResponse
		if json.Unmarshal(respBody, &errResp) == nil && errResp.Error.Message != "" {
			return TranslationResult{}, &HTTPStatusError{
				StatusCode: resp.StatusCode,
				Message:    fmt.Sprintf("Google API error (%d): %s", resp.StatusCode, errResp.Error.Message),
			}
		}
		return TranslationResult{}, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("Google API returned status %d: %s", resp.StatusCode, errorSnippet(respBody)),
		}
	}

	var googleResp googleResponse
	if err := json.Unmarshal(respBody, &googleResp); err != nil {
		return TranslationResult{}, fmt.Errorf("failed to decode response: %w", err)
	}

	if len(googleResp.Data.Translations) == 0 {
		return TranslationResult{}, fmt.Errorf("API returned no translations")
	}

	translated := strings.TrimSpace(googleResp.Data.Translations[0].TranslatedText)
	if translated == "" {
		return TranslationResult{}, fmt.Errorf("API returned empty translation")
	}

	res := TranslationResult{
		Translation: translated,
		Provider:    "google",
		TargetLang:  req.TargetLang,
	}
	if strings.TrimSpace(req.Instruction) != "" {
		res.DirectiveIgnored = true
		res.DirectiveNotice = "directive ignored: provider does not support instructions"
	}
	return res, nil
}

// sanitizeURLError strips the "key" query parameter from *url.Error URLs while
// preserving Op and Err so errors.Unwrap/Is/As keep working without leaking secrets.
func sanitizeURLError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	return &url.Error{
		Op:  ue.Op,
		URL: redactURLKey(ue.URL),
		Err: ue.Err,
	}
}

func redactURLKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		if idx := strings.IndexByte(rawURL, '?'); idx != -1 {
			return rawURL[:idx]
		}
		return rawURL
	}
	q := u.Query()
	if !q.Has("key") {
		return rawURL
	}
	q.Del("key")
	u.RawQuery = q.Encode()
	return u.String()
}
