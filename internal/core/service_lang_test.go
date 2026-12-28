package core

import (
	"context"
	"testing"

	"github.com/y0n1d/trans-tui/internal/translator"
)

// captureTranslator records the request it received so tests can assert what
// the provider is actually asked to translate.
type captureTranslator struct {
	got    translator.TranslationRequest
	result translator.TranslationResult
	err    error
}

func (c *captureTranslator) Translate(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
	c.got = req
	return c.result, c.err
}

func TestServiceResolvesAutoTargetForProvider(t *testing.T) {
	cases := []struct {
		name         string
		text         string
		configured   string
		wantTarget   string
		wantProvider string
	}{
		{"chinese to english", "你好世界", LangAuto, LangEnglish, "siliconflow"},
		{"english to chinese", "Hello world", LangAuto, LangChinese, "openai-compatible"},
		{"japanese to chinese", "こんにちは", LangAuto, LangChinese, "openai-compatible"},
		{"korean to chinese", "안녕하세요", LangAuto, LangChinese, "openai-compatible"},
		{"chinese punctuation to english", "你好，世界！", LangAuto, LangEnglish, "openai-compatible"},
		{"mixed dominant chinese to english", "这个 API 很好用", LangAuto, LangEnglish, "openai-compatible"},
		{"mixed dominant english to chinese", "Hello 世界", LangAuto, LangChinese, "openai-compatible"},
		{"explicit target preserved", "你好世界", "fr", "fr", "openai-compatible"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := &captureTranslator{
				result: translator.TranslationResult{
					Translation: "translated",
					Provider:    tc.wantProvider,
					Model:       "test-model",
				},
			}
			svc := NewService(cap)

			result, err := svc.Translate(context.Background(), translator.TranslationRequest{
				Text:       tc.text,
				SourceLang: LangAuto,
				TargetLang: tc.configured,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if cap.got.TargetLang != tc.wantTarget {
				t.Errorf("provider received TargetLang = %q, want %q", cap.got.TargetLang, tc.wantTarget)
			}
			if cap.got.SourceLang != LangAuto {
				t.Errorf("provider received SourceLang = %q, want %q", cap.got.SourceLang, LangAuto)
			}
			if cap.got.Text != tc.text {
				t.Errorf("provider received Text = %q, want %q", cap.got.Text, tc.text)
			}
			if result.TargetLang != tc.wantTarget {
				t.Errorf("result.TargetLang = %q, want %q", result.TargetLang, tc.wantTarget)
			}
			if result.Provider != tc.wantProvider {
				t.Errorf("result.Provider = %q, want %q", result.Provider, tc.wantProvider)
			}
			if result.Model != "test-model" {
				t.Errorf("result.Model = %q, want %q", result.Model, "test-model")
			}
		})
	}
}

func TestServiceAutoTargetPerRequest(t *testing.T) {
	cap := &captureTranslator{
		result: translator.TranslationResult{Translation: "x", Provider: "mock"},
	}
	svc := NewService(cap)

	// Two consecutive calls through the same service must resolve their own
	// target from their own text, so a single running server handles both
	// directions.
	if _, err := svc.Translate(context.Background(), translator.TranslationRequest{
		Text: "你好世界", SourceLang: LangAuto, TargetLang: LangAuto,
	}); err != nil {
		t.Fatal(err)
	}
	if cap.got.TargetLang != LangEnglish {
		t.Errorf("first call target = %q, want %q", cap.got.TargetLang, LangEnglish)
	}

	if _, err := svc.Translate(context.Background(), translator.TranslationRequest{
		Text: "Hello world", SourceLang: LangAuto, TargetLang: LangAuto,
	}); err != nil {
		t.Fatal(err)
	}
	if cap.got.TargetLang != LangChinese {
		t.Errorf("second call target = %q, want %q", cap.got.TargetLang, LangChinese)
	}
}

func TestServiceAutoTargetNotAppliedOnError(t *testing.T) {
	cap := &captureTranslator{
		result: translator.TranslationResult{},
		err:    context.DeadlineExceeded,
	}
	svc := NewService(cap)

	_, err := svc.Translate(context.Background(), translator.TranslationRequest{
		Text: "你好", SourceLang: LangAuto, TargetLang: LangAuto,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if cap.got.TargetLang != LangEnglish {
		t.Errorf("provider should still receive resolved target, got %q", cap.got.TargetLang)
	}
}

func TestServiceDirectiveDelimiter(t *testing.T) {
	svc := NewService(&captureTranslator{})
	if got := svc.DirectiveDelimiter(); got != DefaultDirectiveDelimiter {
		t.Fatalf("default DirectiveDelimiter() = %q, want %q", got, DefaultDirectiveDelimiter)
	}

	svc.SetDirectiveDelimiter("||")
	if got := svc.DirectiveDelimiter(); got != "||" {
		t.Fatalf("DirectiveDelimiter() = %q, want %q", got, "||")
	}

	svc.SetDirectiveDelimiter("")
	if got := svc.DirectiveDelimiter(); got != "" {
		t.Fatalf("DirectiveDelimiter() after empty set = %q, want empty", got)
	}
}

func TestServicePrepareRequest(t *testing.T) {
	t.Run("allowDirective true parses language override and preserves default target", func(t *testing.T) {
		svc := NewService(&captureTranslator{})
		req, parsed := svc.PrepareRequest("你好世界 | 日语 简写", LangAuto, LangAuto, true)

		if !parsed.HasDirective {
			t.Fatalf("expected HasDirective=true, got %+v", parsed)
		}
		if req.Text != "你好世界" {
			t.Errorf("req.Text = %q, want %q", req.Text, "你好世界")
		}
		if req.SourceLang != LangAuto {
			t.Errorf("req.SourceLang = %q, want %q", req.SourceLang, LangAuto)
		}
		if req.TargetLang != "ja" {
			t.Errorf("req.TargetLang = %q, want %q", req.TargetLang, "ja")
		}
		if req.DefaultTargetLang != LangEnglish {
			t.Errorf("req.DefaultTargetLang = %q, want %q", req.DefaultTargetLang, LangEnglish)
		}
		if req.Instruction != "简写" {
			t.Errorf("req.Instruction = %q, want %q", req.Instruction, "简写")
		}
	})

	t.Run("IsChinese evaluates cleaned text not Chinese directive on English input", func(t *testing.T) {
		svc := NewService(&captureTranslator{})
		// "Hello" is English (5 Latin letters), while the directive "请用更正式简洁的语气重写"
		// has 11 Han characters. ResolveTargetLang MUST run on "Hello" only -> "zh", NOT "en".
		req, parsed := svc.PrepareRequest("Hello | 请用更正式简洁的语气重写", LangAuto, LangAuto, true)

		if !parsed.HasDirective || parsed.TargetLang != "" {
			t.Fatalf("unexpected parsed: %+v", parsed)
		}
		if req.Text != "Hello" {
			t.Errorf("req.Text = %q, want %q", req.Text, "Hello")
		}
		if req.TargetLang != LangChinese {
			t.Errorf("req.TargetLang = %q, want %q (Chinese directive must not skew IsChinese)", req.TargetLang, LangChinese)
		}
		if req.DefaultTargetLang != LangChinese {
			t.Errorf("req.DefaultTargetLang = %q, want %q", req.DefaultTargetLang, LangChinese)
		}
		if req.Instruction != "请用更正式简洁的语气重写" {
			t.Errorf("req.Instruction = %q, want %q", req.Instruction, "请用更正式简洁的语气重写")
		}
	})

	t.Run("allowDirective false preserves raw text verbatim for selection and OCR", func(t *testing.T) {
		svc := NewService(&captureTranslator{})
		raw := "  echo foo | grep bar  "
		req, parsed := svc.PrepareRequest(raw, LangAuto, LangAuto, false)

		if parsed.HasDirective || parsed.RawDirective != "" || parsed.TargetLang != "" || parsed.Instruction != "" {
			t.Fatalf("expected no directive parsing, got %+v", parsed)
		}
		if parsed.Text != raw || req.Text != raw {
			t.Errorf("raw text not preserved verbatim: parsed.Text=%q req.Text=%q want=%q", parsed.Text, req.Text, raw)
		}
		if req.TargetLang != LangChinese || req.DefaultTargetLang != LangChinese {
			t.Errorf("targets = (%q, %q), want (%q, %q)", req.TargetLang, req.DefaultTargetLang, LangChinese, LangChinese)
		}
		if req.Instruction != "" {
			t.Errorf("req.Instruction = %q, want empty", req.Instruction)
		}
	})

	t.Run("custom delimiter respected by PrepareRequest", func(t *testing.T) {
		svc := NewService(&captureTranslator{})
		svc.SetDirectiveDelimiter(">>")

		req, parsed := svc.PrepareRequest("a | b >> fr", LangAuto, LangAuto, true)
		if !parsed.HasDirective || req.Text != "a | b" || req.TargetLang != "fr" || req.DefaultTargetLang != LangChinese {
			t.Errorf("unexpected result: req=%+v parsed=%+v", req, parsed)
		}
	})
}

func TestServiceTranslateWithHooksPreservesFallbackTargetLang(t *testing.T) {
	t.Run("preserves non-empty provider TargetLang when fallback reverts override", func(t *testing.T) {
		cap := &captureTranslator{
			result: translator.TranslationResult{
				Translation:      "Hello world",
				Provider:         "argos (fallback)",
				TargetLang:       LangEnglish, // fallback reverted ja -> en
				UsedFallback:     true,
				DirectiveIgnored: true,
				DirectiveNotice:  "offline fallback: directive ignored",
			},
		}
		svc := NewService(cap)

		req, _ := svc.PrepareRequest("你好世界 | 日语 简写", LangAuto, LangAuto, true)
		var hookResult translator.TranslationResult
		res, err := svc.TranslateWithHooks(context.Background(), req, TranslateHooks{
			OnFinish: func(_ uint64, r translator.TranslationResult, _ error, _ bool) {
				hookResult = r
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cap.got.TargetLang != "ja" || cap.got.DefaultTargetLang != LangEnglish || cap.got.Instruction != "简写" {
			t.Errorf("provider received unexpected req: %+v", cap.got)
		}
		if res.TargetLang != LangEnglish {
			t.Errorf("res.TargetLang = %q, want %q (must not overwrite fallback target)", res.TargetLang, LangEnglish)
		}
		if hookResult.TargetLang != LangEnglish || !hookResult.UsedFallback || !hookResult.DirectiveIgnored {
			t.Errorf("OnFinish received unexpected result: %+v", hookResult)
		}
	})

	t.Run("stamps req.TargetLang when provider returns empty TargetLang", func(t *testing.T) {
		cap := &captureTranslator{
			result: translator.TranslationResult{
				Translation: "こんにちは",
				Provider:    "mock",
				TargetLang:  "",
			},
		}
		svc := NewService(cap)

		res, err := svc.Translate(context.Background(), translator.TranslationRequest{
			Text:              "你好",
			SourceLang:        LangAuto,
			TargetLang:        "ja",
			DefaultTargetLang: LangAuto,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cap.got.DefaultTargetLang != LangEnglish {
			t.Errorf("DefaultTargetLang = %q, want %q (auto must be resolved)", cap.got.DefaultTargetLang, LangEnglish)
		}
		if res.TargetLang != "ja" {
			t.Errorf("res.TargetLang = %q, want %q", res.TargetLang, "ja")
		}
	})
}
