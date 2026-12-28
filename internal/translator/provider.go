package translator

import "context"

// TranslationRequest represents a request to translate text.
type TranslationRequest struct {
	Text              string
	SourceLang        string // "auto" for automatic detection
	TargetLang        string // target language code (may be overridden by directive)
	DefaultTargetLang string // fallback target language when TargetLang was overridden by an online-only directive (empty means use TargetLang)
	Instruction       string // optional free-form LLM directive (e.g. "简写", "更正式")
}

// TranslationResult represents the outcome of a translation attempt.
type TranslationResult struct {
	Translation      string // translated text (empty on error)
	Provider         string // provider name (e.g., "openai-compatible")
	Model            string // model name (e.g., "gpt-4o-mini")
	TargetLang       string // concrete target language used for this translation
	UsedFallback     bool   // true when fallback provider handled the request
	DirectiveIgnored bool   // true when an online-only directive/override was ignored
	DirectiveNotice  string // concise human-readable notice when DirectiveIgnored is true
}

// Translator is the contract for all translation providers.
// Implementations must not depend on TUI or UI frameworks.
type Translator interface {
	Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error)
}
