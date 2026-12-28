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

// OpenAICompatibleConfig holds configuration for the OpenAI-compatible provider.
type OpenAICompatibleConfig struct {
	BaseURL    string // API base URL (e.g., "https://api.openai.com/v1")
	Model      string // Model name (e.g., "gpt-4o-mini")
	APIKeyEnv  string // Environment variable name containing the API key
	TimeoutSec int    // Request timeout in seconds (default: 30)
	// Proxy enables the Go environment proxy (HTTP_PROXY/HTTPS_PROXY/NO_PROXY)
	// for this provider's requests; false forces a direct connection.
	Proxy bool
	// SystemPrompt is the base translation strategy prompt (role, tone,
	// terminology, format rules). It is the configurable part only: the
	// language sentences and the output constraint are appended by
	// buildSystemPrompt. Empty means "use defaultSystemPrompt".
	SystemPrompt string
}

// OpenAICompatibleProvider implements Translator using an OpenAI-compatible API.
type OpenAICompatibleProvider struct {
	config OpenAICompatibleConfig
	client *http.Client
}

// NewOpenAICompatibleProvider creates a new OpenAI-compatible translator.
func NewOpenAICompatibleProvider(config OpenAICompatibleConfig) *OpenAICompatibleProvider {
	return &OpenAICompatibleProvider{
		config: config,
		client: newHTTPClient(config.TimeoutSec, config.Proxy),
	}
}

// openaiMessage represents a chat completion message.
type openaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openaiRequest represents the chat completion request body.
type openaiRequest struct {
	Model    string          `json:"model"`
	Messages []openaiMessage `json:"messages"`
}

// openaiChoice represents a single choice in the response.
type openaiChoice struct {
	Message openaiMessage `json:"message"`
}

// openaiResponse represents the chat completion response body.
type openaiResponse struct {
	Choices []openaiChoice `json:"choices"`
}

// defaultSystemPrompt is the built-in fallback base prompt, used when the
// provider is configured with an empty SystemPrompt. Kept byte-identical to
// the prompt that was hard-coded here before translation.system_prompt
// became configurable (config.DefaultSystemPrompt holds the same text for
// the configuration layer).
const defaultSystemPrompt = "You are a professional translator. Translate the user's text accurately and naturally."

// buildSystemPrompt creates the translation system prompt from the
// configurable base prompt plus the request parameters. The order, spacing
// and punctuation of the appended parts are fixed; an empty basePrompt falls
// back to the built-in default so the prompt is never missing.
func buildSystemPrompt(basePrompt string, req TranslationRequest) string {
	if basePrompt == "" {
		basePrompt = defaultSystemPrompt
	}
	var sb strings.Builder
	sb.WriteString(basePrompt)

	if req.SourceLang != "" && req.SourceLang != "auto" {
		fmt.Fprintf(&sb, " The source language is %s.", req.SourceLang)
	}

	instr := strings.TrimSpace(req.Instruction)
	if instr == "" {
		if req.TargetLang != "" && req.TargetLang != "auto" {
			fmt.Fprintf(&sb, " Translate to %s.", req.TargetLang)
		}
		sb.WriteString(" Return ONLY the translated text, nothing else.")
		return sb.String()
	}

	target := req.TargetLang
	if target != "" && target != "auto" {
		isTargetOverride := req.DefaultTargetLang != "" && !strings.EqualFold(target, req.DefaultTargetLang)
		if isTargetOverride {
			fmt.Fprintf(&sb, " Target language: %s (if the source text is already in %s, rewrite it in %s according to the user instruction). Follow this user instruction strictly: %s.", target, target, target, instr)
		} else {
			fmt.Fprintf(&sb, " Default target language: %s, unless the user instruction specifies another target language or asks to rewrite/expand in the same language. Follow this user instruction strictly (it overrides the default target language, style, tone, and length): %s.", target, instr)
		}
	} else {
		fmt.Fprintf(&sb, " Follow this user instruction strictly: %s.", instr)
	}

	sb.WriteString(" Return ONLY the resulting text, nothing else.")
	return sb.String()
}

// Translate sends a translation request to the OpenAI-compatible API.
func (p *OpenAICompatibleProvider) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	var apiKey string
	if p.config.APIKeyEnv != "" {
		apiKey = os.Getenv(p.config.APIKeyEnv)
		if apiKey == "" {
			return TranslationResult{}, fmt.Errorf("API key not set: environment variable %s is empty or missing", p.config.APIKeyEnv)
		}
	}

	requestBody := openaiRequest{
		Model: p.config.Model,
		Messages: []openaiMessage{
			{Role: "system", Content: buildSystemPrompt(p.config.SystemPrompt, req)},
			{Role: "user", Content: req.Text},
		},
	}

	bodyBytes, err := json.Marshal(requestBody)
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to marshal request: %w", err)
	}

	url := strings.TrimRight(p.config.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return TranslationResult{}, fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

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
		return TranslationResult{}, &HTTPStatusError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("API returned status %d: %s", resp.StatusCode, errorSnippet(respBody)),
		}
	}

	var openaiResp openaiResponse
	if err := json.Unmarshal(respBody, &openaiResp); err != nil {
		return TranslationResult{}, fmt.Errorf("failed to decode response: %w", err)
	}

	if len(openaiResp.Choices) == 0 {
		return TranslationResult{}, fmt.Errorf("API returned no choices")
	}

	translated := strings.TrimSpace(openaiResp.Choices[0].Message.Content)
	if translated == "" {
		return TranslationResult{}, fmt.Errorf("API returned empty translation")
	}

	return TranslationResult{
		Translation: translated,
		Provider:    "openai-compatible",
		Model:       p.config.Model,
		TargetLang:  req.TargetLang,
	}, nil
}
