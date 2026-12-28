package translator

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// The prompt assembled from the default base must stay byte-identical to the
// hard-coded prompt of the pre-configurable versions.
func TestBuildSystemPromptDefaultByteExact(t *testing.T) {
	const defaultBase = "You are a professional translator. Translate the user's text accurately and naturally."

	cases := []struct {
		name string
		req  TranslationRequest
		want string
	}{
		{
			name: "specific source and target",
			req:  TranslationRequest{Text: "Bonjour", SourceLang: "fr", TargetLang: "en"},
			want: defaultBase + " The source language is fr. Translate to en. Return ONLY the translated text, nothing else.",
		},
		{
			name: "auto source omits the source sentence",
			req:  TranslationRequest{Text: "Hello", SourceLang: "auto", TargetLang: "zh"},
			want: defaultBase + " Translate to zh. Return ONLY the translated text, nothing else.",
		},
		{
			name: "empty source omits the source sentence",
			req:  TranslationRequest{Text: "Hello", SourceLang: "", TargetLang: "ja"},
			want: defaultBase + " Translate to ja. Return ONLY the translated text, nothing else.",
		},
		{
			name: "auto target omits the target sentence",
			req:  TranslationRequest{Text: "Hello", SourceLang: "auto", TargetLang: "auto"},
			want: defaultBase + " Return ONLY the translated text, nothing else.",
		},
		{
			name: "overridden target without instruction stays byte-identical",
			req:  TranslationRequest{Text: "Hello", SourceLang: "auto", TargetLang: "ja", DefaultTargetLang: "en"},
			want: defaultBase + " Translate to ja. Return ONLY the translated text, nothing else.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Empty base prompt = provider fallback = default prompt.
			if got := buildSystemPrompt("", tc.req); got != tc.want {
				t.Errorf("buildSystemPrompt(\"\") =\n%q\nwant\n%q", got, tc.want)
			}
			// The configured default produces the same string.
			if got := buildSystemPrompt(defaultBase, tc.req); got != tc.want {
				t.Errorf("buildSystemPrompt(default) =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// A user-configured base prompt replaces only the base sentence; the
// language sentences and the output constraint keep their exact order,
// spacing and punctuation.
func TestBuildSystemPromptCustomBase(t *testing.T) {
	const customBase = "You are a concise bilingual subtitle translator.\nPreserve technical terms in English."

	got := buildSystemPrompt(customBase, TranslationRequest{
		Text:       "Hello",
		SourceLang: "fr",
		TargetLang: "en",
	})
	want := customBase + " The source language is fr. Translate to en. Return ONLY the translated text, nothing else."
	if got != want {
		t.Errorf("custom base prompt =\n%q\nwant\n%q", got, want)
	}

	// Auto source still omits its sentence with a custom base.
	got = buildSystemPrompt(customBase, TranslationRequest{
		Text:       "Hello",
		SourceLang: "auto",
		TargetLang: "zh",
	})
	want = customBase + " Translate to zh. Return ONLY the translated text, nothing else."
	if got != want {
		t.Errorf("custom base, auto source =\n%q\nwant\n%q", got, want)
	}
	if contains(got, "source language is auto") {
		t.Error("system prompt should not mention auto as source language")
	}
}

// End-to-end through Translate: the configured base prompt reaches the wire
// as the system message, the user message stays the raw text.
func TestTranslate_SystemPrompt_ConfiguredBase(t *testing.T) {
	const customBase = "You are a concise bilingual subtitle translator.\nPreserve technical terms in English."

	var receivedReq openaiRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&receivedReq)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(openaiResponse{
			Choices: []openaiChoice{
				{Message: openaiMessage{Role: "assistant", Content: "translated"}},
			},
		})
	}))
	defer server.Close()

	os.Setenv("CUSTOM_PROMPT_TEST_KEY", "test-key")
	defer os.Unsetenv("CUSTOM_PROMPT_TEST_KEY")

	provider := NewOpenAICompatibleProvider(OpenAICompatibleConfig{
		BaseURL:      server.URL,
		Model:        "gpt-4o-mini",
		APIKeyEnv:    "CUSTOM_PROMPT_TEST_KEY",
		TimeoutSec:   5,
		SystemPrompt: customBase,
	})

	if _, err := provider.Translate(context.Background(), TranslationRequest{
		Text:       "Hello",
		SourceLang: "fr",
		TargetLang: "en",
	}); err != nil {
		t.Fatalf("Translate: %v", err)
	}

	if len(receivedReq.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(receivedReq.Messages))
	}
	wantSystem := customBase + " The source language is fr. Translate to en. Return ONLY the translated text, nothing else."
	if receivedReq.Messages[0].Content != wantSystem {
		t.Errorf("system message =\n%q\nwant\n%q", receivedReq.Messages[0].Content, wantSystem)
	}
	if receivedReq.Messages[1].Role != "user" || receivedReq.Messages[1].Content != "Hello" {
		t.Errorf("user message = {%q %q}, want {\"user\" \"Hello\"}", receivedReq.Messages[1].Role, receivedReq.Messages[1].Content)
	}
}

func TestBuildSystemPromptWithInstruction(t *testing.T) {
	const defaultBase = "You are a professional translator. Translate the user's text accurately and naturally."
	const resultingSuffix = " Return ONLY the resulting text, nothing else."

	t.Run("whitespace-only instruction is byte-identical to empty", func(t *testing.T) {
		baseReq := TranslationRequest{Text: "你好", SourceLang: "zh", TargetLang: "en"}
		wsReq := TranslationRequest{Text: "你好", SourceLang: "zh", TargetLang: "en", Instruction: "   \t "}
		if got, want := buildSystemPrompt("", wsReq), buildSystemPrompt("", baseReq); got != want {
			t.Errorf("whitespace instruction prompt =\n%q\nwant\n%q", got, want)
		}
	})

	t.Run("default target when TargetLang equals DefaultTargetLang", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "en",
			DefaultTargetLang: "en",
			Instruction:       "用更客气的中文重写",
		})
		want := defaultBase +
			" Default target language: en, unless the user instruction specifies another target language or asks to rewrite/expand in the same language." +
			" Follow this user instruction strictly (it overrides the default target language, style, tone, and length): 用更客气的中文重写." +
			resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
		if contains(got, " Translate to en.") {
			t.Errorf("prompt must not emit rigid target instruction: %q", got)
		}
	})

	t.Run("default target comparison is case-insensitive", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "en",
			DefaultTargetLang: "EN",
			Instruction:       "用更客气的中文重写",
		})
		if !contains(got, " Default target language: en, unless") {
			t.Errorf("expected soft default target language for case-insensitive match, got: %q", got)
		}
	})

	t.Run("default target when DefaultTargetLang is empty", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:        "人工智能",
			SourceLang:  "auto",
			TargetLang:  "en",
			Instruction: " 简写 ",
		})
		want := defaultBase +
			" Default target language: en, unless the user instruction specifies another target language or asks to rewrite/expand in the same language." +
			" Follow this user instruction strictly (it overrides the default target language, style, tone, and length): 简写." +
			resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
		if contains(got, " Translate to en.") {
			t.Errorf("prompt must not emit rigid target instruction: %q", got)
		}
	})

	t.Run("explicitly overridden target zh allows same-language rewrite", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "zh",
			DefaultTargetLang: "en",
			Instruction:       "加长",
		})
		want := defaultBase +
			" Target language: zh (if the source text is already in zh, rewrite it in zh according to the user instruction)." +
			" Follow this user instruction strictly: 加长." +
			resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
		if contains(got, "Translate to en") || contains(got, "Default target language") {
			t.Errorf("prompt must use explicit target override wording: %q", got)
		}
	})

	t.Run("explicitly overridden target ja with source language and instruction", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:              "你好",
			SourceLang:        "zh",
			TargetLang:        "ja",
			DefaultTargetLang: "en",
			Instruction:       "加长",
		})
		want := defaultBase +
			" The source language is zh." +
			" Target language: ja (if the source text is already in ja, rewrite it in ja according to the user instruction)." +
			" Follow this user instruction strictly: 加长." +
			resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
		if contains(got, "Translate to en") || contains(got, "Default target language") {
			t.Errorf("prompt must use overridden target language, not DefaultTargetLang: %q", got)
		}
	})

	t.Run("auto target emits strict instruction without target sentence", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:        "Hello",
			SourceLang:  "auto",
			TargetLang:  "auto",
			Instruction: "summarize",
		})
		want := defaultBase + " Follow this user instruction strictly: summarize." + resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
		if contains(got, "auto") {
			t.Errorf("prompt should not mention auto target language: %q", got)
		}
	})

	t.Run("empty target emits strict instruction without target sentence", func(t *testing.T) {
		got := buildSystemPrompt("", TranslationRequest{
			Text:        "Hello",
			SourceLang:  "en",
			TargetLang:  "",
			Instruction: "summarize",
		})
		want := defaultBase + " The source language is en. Follow this user instruction strictly: summarize." + resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
	})

	t.Run("custom base prompt preserved with instruction", func(t *testing.T) {
		const customBase = "You are a concise bilingual subtitle translator."
		got := buildSystemPrompt(customBase, TranslationRequest{
			Text:              "你好",
			SourceLang:        "auto",
			TargetLang:        "zh",
			DefaultTargetLang: "en",
			Instruction:       "加长",
		})
		want := customBase +
			" Target language: zh (if the source text is already in zh, rewrite it in zh according to the user instruction)." +
			" Follow this user instruction strictly: 加长." +
			resultingSuffix
		if got != want {
			t.Errorf("prompt =\n%q\nwant\n%q", got, want)
		}
	})
}

func TestTranslate_WithInstructionAndTargetLang(t *testing.T) {
	var receivedReq openaiRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&receivedReq)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(openaiResponse{
			Choices: []openaiChoice{
				{Message: openaiMessage{Role: "assistant", Content: "本日は晴天です"}},
			},
		})
	}))
	defer server.Close()

	t.Setenv("INSTR_PROMPT_TEST_KEY", "test-key")

	provider := NewOpenAICompatibleProvider(OpenAICompatibleConfig{
		BaseURL:    server.URL,
		Model:      "gpt-4o-mini",
		APIKeyEnv:  "INSTR_PROMPT_TEST_KEY",
		TimeoutSec: 5,
	})

	res, err := provider.Translate(context.Background(), TranslationRequest{
		Text:              "今天天气不错",
		SourceLang:        "auto",
		TargetLang:        "ja",
		DefaultTargetLang: "en",
		Instruction:       "更正式",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.TargetLang != "ja" {
		t.Errorf("TargetLang = %q, want %q", res.TargetLang, "ja")
	}
	if res.DirectiveIgnored {
		t.Errorf("DirectiveIgnored = true, want false for OpenAI-compatible LLM")
	}
	if res.DirectiveNotice != "" {
		t.Errorf("DirectiveNotice = %q, want empty", res.DirectiveNotice)
	}
	if len(receivedReq.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(receivedReq.Messages))
	}
	wantSystem := defaultSystemPrompt +
		" Target language: ja (if the source text is already in ja, rewrite it in ja according to the user instruction)." +
		" Follow this user instruction strictly: 更正式." +
		" Return ONLY the resulting text, nothing else."
	if receivedReq.Messages[0].Content != wantSystem {
		t.Errorf("system prompt =\n%q\nwant\n%q", receivedReq.Messages[0].Content, wantSystem)
	}
	if receivedReq.Messages[1].Content != "今天天气不错" {
		t.Errorf("user message = %q, want raw source text", receivedReq.Messages[1].Content)
	}
}
