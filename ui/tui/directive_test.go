package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
)

func newDirectiveInputModel(t *testing.T, svc *core.Service, width, height int) Model {
	t.Helper()
	m := New(core.AppState{}, svc, "", "auto", core.LangAuto, true, false, DefaultKeyMap(), DefaultTheme())
	m, _ = mustUpdate(t, m, tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func TestInputModeDirectiveLivePreview(t *testing.T) {
	cases := []struct {
		name      string
		delim     string
		input     string
		wantSub   string
		dontWant  []string
	}{
		{
			name:    "target language only",
			input:   "你好 | ja",
			wantSub: "Target: ja (online)",
			dontWant: []string{"Directive:"},
		},
		{
			name:    "instruction only",
			input:   "你好 | 简写",
			wantSub: "Directive: 简写 (online LLM)",
			dontWant: []string{"Target:"},
		},
		{
			name:    "combined target and instruction",
			input:   "你好 | 日语 简写",
			wantSub: "Target: ja · Directive: 简写 (online)",
		},
		{
			name:    "unspaced ascii code and cjk instruction",
			input:   "你好 | ja扩写",
			wantSub: "Target: ja · Directive: 扩写 (online)",
		},
		{
			name:    "suffix chinese target language with cjk instruction",
			input:   "你好 | 加长中文",
			wantSub: "Target: zh · Directive: 加长 (online)",
		},
		{
			name:    "suffix ascii target language with cjk instruction",
			input:   "你好 | 加长ja",
			wantSub: "Target: ja · Directive: 加长 (online)",
		},
		{
			name:    "custom multi-char delimiter matches",
			delim:   "||",
			input:   "你好 || ja",
			wantSub: "Target: ja (online)",
		},
		{
			name:     "custom multi-char delimiter ignores single pipe",
			delim:    "||",
			input:    "你好 | ja",
			dontWant: []string{"Target:", "Directive:"},
		},
		{
			name:     "escaped delimiter produces no preview",
			input:    `你好 \| ja`,
			dontWant: []string{"Target:", "Directive:"},
		},
		{
			name:     "plain input produces no preview",
			input:    "你好世界",
			dontWant: []string{"Target:", "Directive:"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newDirectiveInputModel(t, nil, 100, 24)
			if tc.delim != "" {
				m = m.WithDirectiveDelimiter(tc.delim)
			}
			idleInputHeight := m.inputPanelHeight()
			idleCursor := m.View().Cursor

			m.textArea.SetValue(tc.input)
			bar := m.renderStatusBar()

			if lipgloss.Height(bar) != 1 {
				t.Fatalf("status bar height = %d, want 1: %q", lipgloss.Height(bar), bar)
			}
			if tc.wantSub != "" && !strings.Contains(bar, tc.wantSub) {
				t.Errorf("status bar = %q, want substring %q", bar, tc.wantSub)
			}
			for _, bad := range tc.dontWant {
				if strings.Contains(bar, bad) {
					t.Errorf("status bar = %q, must not contain %q", bar, bad)
				}
			}
			// Preview lives in the existing 1-row status bar and must not change
			// input panel height or cursor Y coordinate for single-line input.
			if got := m.inputPanelHeight(); got != idleInputHeight {
				t.Errorf("inputPanelHeight = %d, want %d", got, idleInputHeight)
			}
			if cur := m.View().Cursor; cur == nil || idleCursor == nil || cur.Position.Y != idleCursor.Position.Y {
				t.Errorf("cursor Y changed: got %+v, idle %+v", cur, idleCursor)
			}
			assertRenderHeight(t, m, "directive live preview")
		})
	}
}

func TestInputModeDirectivePreviewInheritsServiceDelimiterAndSanitizesMultiline(t *testing.T) {
	svc := core.NewService(&stubTranslator{})
	svc.SetDirectiveDelimiter(">>")
	m := newDirectiveInputModel(t, svc, 100, 24)

	m.textArea.SetValue("你好 >> 日语 更正式\n并且简短")
	bar := m.renderStatusBar()
	if lipgloss.Height(bar) != 1 {
		t.Fatalf("multiline directive preview broke status bar height: %d (%q)", lipgloss.Height(bar), bar)
	}
	if !strings.Contains(bar, "Target: ja · Directive: 更正式 并且简短 (online)") {
		t.Errorf("status bar = %q, want sanitized combined preview", bar)
	}
	if strings.ContainsAny(xansi.Strip(bar), "\r\n") {
		t.Errorf("stripped status bar contains newline: %q", xansi.Strip(bar))
	}

	// formatDirectivePreview also strips ANSI/control chars directly.
	preview := formatDirectivePreview(core.ParsedInput{
		HasDirective: true,
		TargetLang:   "ja",
		Instruction:  "\x1b[31m更正式\x1b[0m\r\n\t简短\x07",
	})
	if preview != "Target: ja · Directive: 更正式 简短 (online)" {
		t.Errorf("formatDirectivePreview = %q, want sanitized single-line preview", preview)
	}

	// Empty WithDirectiveDelimiter must keep existing delimiter.
	m = m.WithDirectiveDelimiter("")
	if got := m.activeDirectiveDelimiter(); got != ">>" {
		t.Errorf("activeDirectiveDelimiter after empty override = %q, want %q", got, ">>")
	}
}

func TestSubmitWithDirectiveStoresCleanedSourceBadgeAndSemanticMap(t *testing.T) {
	stub := &stubTranslator{result: translator.TranslationResult{
		Translation: "こんにちは",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
		TargetLang:  "ja",
	}}
	svc := core.NewService(stub)
	m := newDirectiveInputModel(t, svc, 80, 24)
	m.textArea.SetValue("你好 | 日语 简写")

	m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.inputMode {
		t.Fatal("Enter must exit input mode")
	}
	if !m.Loading {
		t.Fatal("Enter must enter loading state")
	}
	if cmd == nil {
		t.Fatal("Enter must return translation command")
	}

	msg := cmd()
	res, ok := msg.(core.TranslationResultMsg)
	if !ok {
		t.Fatalf("command returned %T, want core.TranslationResultMsg", msg)
	}

	// Verify the prepared request sent to the provider.
	reqs := stub.recorded()
	if len(reqs) != 1 {
		t.Fatalf("provider requests = %d, want 1", len(reqs))
	}
	if reqs[0].Text != "你好" {
		t.Errorf("req.Text = %q, want cleaned source %q", reqs[0].Text, "你好")
	}
	if reqs[0].TargetLang != "ja" {
		t.Errorf("req.TargetLang = %q, want %q", reqs[0].TargetLang, "ja")
	}
	if reqs[0].DefaultTargetLang != "en" {
		t.Errorf("req.DefaultTargetLang = %q, want %q", reqs[0].DefaultTargetLang, "en")
	}
	if reqs[0].Instruction != "简写" {
		t.Errorf("req.Instruction = %q, want %q", reqs[0].Instruction, "简写")
	}

	if res.Source != "你好" {
		t.Errorf("msg.Source = %q, want %q", res.Source, "你好")
	}
	if res.Directive != "日语 简写" {
		t.Errorf("msg.Directive = %q, want %q", res.Directive, "日语 简写")
	}

	m, followCmd := mustUpdate(t, m, res)
	if followCmd != nil {
		t.Fatalf("non-ignored result returned unexpected cmd: %T", followCmd())
	}
	if len(m.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(m.Records))
	}
	rec := m.Records[0]
	if rec.Source != "你好" || rec.Translation != "こんにちは" || rec.TargetLang != "ja" || rec.Directive != "日语 简写" {
		t.Fatalf("record = %+v, unexpected fields", rec)
	}

	// 2-line semantic body map must stay intact: line 0 = source, line 1 = translation.
	if len(m.semLines) != 2 {
		t.Fatalf("semLines = %d, want 2", len(m.semLines))
	}
	if got := string(m.semLines[0].text); got != "你好" {
		t.Errorf("semLines[0] = %q, want %q", got, "你好")
	}
	if got := string(m.semLines[1].text); got != "こんにちは" {
		t.Errorf("semLines[1] = %q, want %q", got, "こんにちは")
	}
	for _, row := range m.semRows {
		if !row.Selectable {
			continue
		}
		if strings.Contains(string(m.semLines[row.LineID].text), "日语 简写") {
			t.Errorf("directive badge leaked into selectable semantic row: %q", string(m.semLines[row.LineID].text))
		}
	}

	// Top border renders directive badge and preserves exact card width and row count.
	card := m.renderRecordHighlighted(rec, 80, 0)
	if got := lipgloss.Width(card); got != 80 {
		t.Errorf("card width = %d, want 80", got)
	}
	if got := lipgloss.Height(card); got != len(m.semRows) {
		t.Errorf("rendered rows = %d != semRows = %d", got, len(m.semRows))
	}
	topLine := xansi.Strip(strings.Split(card, "\n")[0])
	if !strings.Contains(topLine, "[auto] → [ja] · 简写") {
		t.Errorf("top border = %q, want deduplicated directive badge", topLine)
	}
	if strings.Contains(topLine, "日语 简写") {
		t.Errorf("top border = %q, must not duplicate target language alias", topLine)
	}
}

func TestTopBorderDirectiveDeduplication(t *testing.T) {
	cases := []struct {
		name     string
		rec      core.TranslationRecord
		wantSub  string
		dontWant []string
	}{
		{
			name: "target language only omits redundant badge",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは",
				Directive: "ja",
			},
			wantSub:  "[auto] → [ja]",
			dontWant: []string{"·", "(ignored)"},
		},
		{
			name: "unspaced ascii code and instruction deduplicates code",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは、お元気ですか",
				Directive: "ja扩写",
			},
			wantSub:  "[auto] → [ja] · 扩写",
			dontWant: []string{"ja扩写", "(ignored)"},
		},
		{
			name: "spaced chinese alias and instruction deduplicates alias",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは",
				Directive: "日语 简写",
			},
			wantSub:  "[auto] → [ja] · 简写",
			dontWant: []string{"日语", "(ignored)"},
		},
		{
			name: "instruction only keeps full directive",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "en",
				Source: "你好", Translation: "Hi",
				Directive: "简写",
			},
			wantSub:  "[auto] → [en] · 简写",
			dontWant: []string{"(ignored)"},
		},
		{
			name: "non-LLM online provider marks only remaining instruction ignored",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは",
				Directive:        "ja扩写",
				DirectiveIgnored: true,
			},
			wantSub:  "[auto] → [ja] · 扩写 (ignored)",
			dontWant: []string{"ja扩写"},
		},
		{
			name: "offline fallback target-only directive keeps whole directive ignored",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "en",
				Source: "你好", Translation: "Hello",
				Directive:        "ja",
				DirectiveIgnored: true,
			},
			wantSub: "[auto] → [en] · ja (ignored)",
		},
		{
			name: "offline fallback target+instruction keeps whole directive ignored",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "en",
				Source: "你好", Translation: "Hello",
				Directive:        "ja扩写",
				DirectiveIgnored: true,
			},
			wantSub: "[auto] → [en] · ja扩写 (ignored)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := 80
			m := Model{viewport: viewportForTest(w, 20)}
			m.Records = []core.TranslationRecord{tc.rec}
			m.buildSemanticMap(m.Records, w)

			card := m.renderRecordHighlighted(tc.rec, w, 0)
			topLine := xansi.Strip(strings.Split(card, "\n")[0])
			if !strings.Contains(topLine, tc.wantSub) {
				t.Errorf("top border = %q, want substring %q", topLine, tc.wantSub)
			}
			for _, bad := range tc.dontWant {
				if strings.Contains(topLine, bad) {
					t.Errorf("top border = %q, must not contain %q", topLine, bad)
				}
			}
		})
	}
}

func TestSubmitUnspacedASCIICodeCJKDirective(t *testing.T) {
	stub := &stubTranslator{result: translator.TranslationResult{
		Translation: "こんにちは、お元気ですか。",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
		TargetLang:  "ja",
	}}
	svc := core.NewService(stub)
	m := newDirectiveInputModel(t, svc, 80, 24)
	m.textArea.SetValue("你好 | ja扩写")

	m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter must return translation command")
	}

	res, ok := cmd().(core.TranslationResultMsg)
	if !ok {
		t.Fatalf("expected core.TranslationResultMsg")
	}
	reqs := stub.recorded()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	if reqs[0].Text != "你好" || reqs[0].TargetLang != "ja" || reqs[0].DefaultTargetLang != "en" || reqs[0].Instruction != "扩写" {
		t.Fatalf("req = %+v, want Text=你好 TargetLang=ja DefaultTargetLang=en Instruction=扩写", reqs[0])
	}

	m, _ = mustUpdate(t, m, res)
	if len(m.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(m.Records))
	}
	rec := m.Records[0]
	if rec.TargetLang != "ja" || rec.Directive != "ja扩写" || rec.DirectiveIgnored {
		t.Fatalf("record = %+v, unexpected directive fields", rec)
	}

	card := m.renderRecordHighlighted(rec, 80, 0)
	topLine := xansi.Strip(strings.Split(card, "\n")[0])
	if !strings.Contains(topLine, "[auto] → [ja] · 扩写") {
		t.Errorf("top border = %q, want %q", topLine, "[auto] → [ja] · 扩写")
	}
	if strings.Contains(topLine, "[en]") || strings.Contains(topLine, "ja扩写") {
		t.Errorf("top border = %q, must not show fallback [en] or duplicate ja扩写", topLine)
	}

	// English TTS must recognize TargetLang="ja" and refuse speaking Japanese output.
	if text, ok := m.selectSpeakText(); ok {
		t.Errorf("selectSpeakText() = (%q, true), want (_, false) for Japanese target", text)
	}
}

func TestSubmitSuffixTargetLanguageDirective(t *testing.T) {
	t.Run("suffix chinese target language updates header and request fields", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{
			Translation: "你好，很高兴认识你，希望你今天过得愉快。",
			Provider:    "openai-compatible",
			Model:       "gpt-4o-mini",
			TargetLang:  "zh",
		}}
		svc := core.NewService(stub)
		m := newDirectiveInputModel(t, svc, 80, 24)
		m.textArea.SetValue("你好 | 加长中文")

		m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Enter must return translation command")
		}

		res, ok := cmd().(core.TranslationResultMsg)
		if !ok {
			t.Fatalf("expected core.TranslationResultMsg")
		}
		reqs := stub.recorded()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		if reqs[0].Text != "你好" || reqs[0].TargetLang != "zh" || reqs[0].DefaultTargetLang != "en" || reqs[0].Instruction != "加长" {
			t.Fatalf("req = %+v, want Text=你好 TargetLang=zh DefaultTargetLang=en Instruction=加长", reqs[0])
		}

		m, _ = mustUpdate(t, m, res)
		if len(m.Records) != 1 {
			t.Fatalf("records = %d, want 1", len(m.Records))
		}
		rec := m.Records[0]
		if rec.TargetLang != "zh" || rec.Directive != "加长中文" || rec.DirectiveIgnored {
			t.Fatalf("record = %+v, unexpected directive fields", rec)
		}

		card := m.renderRecordHighlighted(rec, 80, 0)
		topLine := xansi.Strip(strings.Split(card, "\n")[0])
		if !strings.Contains(topLine, "[auto] → [zh] · 加长") {
			t.Errorf("top border = %q, want %q", topLine, "[auto] → [zh] · 加长")
		}
		if strings.Contains(topLine, "[en]") || strings.Contains(topLine, "加长中文") {
			t.Errorf("top border = %q, must not show fallback [en] or duplicate 加长中文", topLine)
		}
	})

	t.Run("suffix ascii target language updates header and gates TTS", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{
			Translation: "こんにちは、お元気ですか。",
			Provider:    "openai-compatible",
			Model:       "gpt-4o-mini",
			TargetLang:  "ja",
		}}
		svc := core.NewService(stub)
		m := newDirectiveInputModel(t, svc, 80, 24)
		m.textArea.SetValue("你好 | 加长ja")

		m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Enter must return translation command")
		}

		res, ok := cmd().(core.TranslationResultMsg)
		if !ok {
			t.Fatalf("expected core.TranslationResultMsg")
		}
		reqs := stub.recorded()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		if reqs[0].Text != "你好" || reqs[0].TargetLang != "ja" || reqs[0].DefaultTargetLang != "en" || reqs[0].Instruction != "加长" {
			t.Fatalf("req = %+v, want Text=你好 TargetLang=ja DefaultTargetLang=en Instruction=加长", reqs[0])
		}

		m, _ = mustUpdate(t, m, res)
		if len(m.Records) != 1 {
			t.Fatalf("records = %d, want 1", len(m.Records))
		}
		rec := m.Records[0]
		if rec.TargetLang != "ja" || rec.Directive != "加长ja" || rec.DirectiveIgnored {
			t.Fatalf("record = %+v, unexpected directive fields", rec)
		}

		card := m.renderRecordHighlighted(rec, 80, 0)
		topLine := xansi.Strip(strings.Split(card, "\n")[0])
		if !strings.Contains(topLine, "[auto] → [ja] · 加长") {
			t.Errorf("top border = %q, want %q", topLine, "[auto] → [ja] · 加长")
		}
		if strings.Contains(topLine, "[en]") || strings.Contains(topLine, "加长ja") {
			t.Errorf("top border = %q, must not show fallback [en] or duplicate 加长ja", topLine)
		}

		// English TTS must recognize TargetLang="ja" and refuse speaking Japanese output.
		if text, ok := m.selectSpeakText(); ok {
			t.Errorf("selectSpeakText() = (%q, true), want (_, false) for Japanese target", text)
		}
	})

	t.Run("offline fallback on suffix directive keeps full directive ignored", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{
			Translation:      "Hello",
			Provider:         "command",
			Model:            "argos",
			TargetLang:       "en",
			UsedFallback:     true,
			DirectiveIgnored: true,
			DirectiveNotice:  "offline fallback: directive ignored",
		}}
		svc := core.NewService(stub)
		m := newDirectiveInputModel(t, svc, 80, 24)
		m.textArea.SetValue("你好 | 加长中文")

		m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("Enter must return translation command")
		}

		res, ok := cmd().(core.TranslationResultMsg)
		if !ok {
			t.Fatalf("expected core.TranslationResultMsg")
		}
		reqs := stub.recorded()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		if reqs[0].TargetLang != "zh" || reqs[0].DefaultTargetLang != "en" || reqs[0].Instruction != "加长" {
			t.Fatalf("req = %+v, want TargetLang=zh DefaultTargetLang=en Instruction=加长", reqs[0])
		}

		m, tickCmd := mustUpdate(t, m, res)
		if tickCmd == nil {
			t.Fatal("offline fallback with DirectiveIgnored must schedule expiry tick command")
		}
		if len(m.Records) != 1 {
			t.Fatalf("records = %d, want 1", len(m.Records))
		}
		rec := m.Records[0]
		if rec.TargetLang != "en" || rec.Directive != "加长中文" || !rec.DirectiveIgnored {
			t.Fatalf("record = %+v, unexpected fallback fields", rec)
		}

		card := m.renderRecordHighlighted(rec, 80, 0)
		topLine := xansi.Strip(strings.Split(card, "\n")[0])
		if !strings.Contains(topLine, "[auto] → [en] · 加长中文 (ignored)") {
			t.Errorf("top border = %q, want %q", topLine, "[auto] → [en] · 加长中文 (ignored)")
		}
		if !strings.Contains(m.renderStatusBar(), "offline fallback: directive ignored") {
			t.Errorf("status bar = %q, want offline fallback notice", m.renderStatusBar())
		}
	})
}

func TestInitialTranslationDirectiveGating(t *testing.T) {
	t.Run("default disallows directives to protect stdin selection and OCR", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{Translation: "ok"}}
		svc := core.NewService(stub)
		m := New(core.AppState{}, svc, "hello | ja", "auto", core.LangAuto, false, false, DefaultKeyMap(), DefaultTheme())
		m, cmd := mustUpdate(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m, cmd = mustUpdate(t, m, cmd())
		msg := cmd().(core.TranslationResultMsg)

		reqs := stub.recorded()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		if reqs[0].Text != "hello | ja" {
			t.Errorf("req.Text = %q, want verbatim %q", reqs[0].Text, "hello | ja")
		}
		if reqs[0].TargetLang != "zh" {
			t.Errorf("req.TargetLang = %q, want default auto-resolved %q", reqs[0].TargetLang, "zh")
		}
		if reqs[0].Instruction != "" || msg.Directive != "" {
			t.Errorf("unexpected directive parsed: instruction=%q directive=%q", reqs[0].Instruction, msg.Directive)
		}
	})

	t.Run("WithInitialAllowDirective(true) parses CLI positional directive", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{Translation: "こんにちは", TargetLang: "ja"}}
		svc := core.NewService(stub)
		m := New(core.AppState{}, svc, "你好 | 日语 简写", "auto", core.LangAuto, false, false, DefaultKeyMap(), DefaultTheme()).
			WithInitialAllowDirective(true)
		m, cmd := mustUpdate(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m, cmd = mustUpdate(t, m, cmd())
		msg := cmd().(core.TranslationResultMsg)

		reqs := stub.recorded()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		if reqs[0].Text != "你好" || reqs[0].TargetLang != "ja" || reqs[0].DefaultTargetLang != "en" || reqs[0].Instruction != "简写" {
			t.Errorf("req = %+v, want parsed directive fields", reqs[0])
		}
		if msg.Source != "你好" || msg.Directive != "日语 简写" {
			t.Errorf("msg = %+v, want cleaned source and directive", msg)
		}
	})
}

func TestDirectiveIgnoredNoticeAndBadge(t *testing.T) {
	m := newAppearanceModel(t, DefaultTheme(), 80, 24)
	idleBar := m.renderStatusBar()

	msg := core.TranslationResultMsg{
		RequestID:        "req-1",
		Source:           "你好",
		Translation:      "Hello",
		SourceLang:       "auto",
		TargetLang:       "en",
		Provider:         "command",
		Model:            "argos",
		Directive:        "日语 简写",
		DirectiveIgnored: true,
		DirectiveNotice:  "offline fallback: directive ignored",
		UsedFallback:     true,
	}

	m, tickCmd := mustUpdate(t, m, msg)
	if tickCmd == nil {
		t.Fatal("DirectiveIgnored result must schedule expiry tick command")
	}
	if len(m.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(m.Records))
	}
	rec := m.Records[0]
	if !rec.DirectiveIgnored || rec.DirectiveNotice != "offline fallback: directive ignored" || rec.Directive != "日语 简写" {
		t.Fatalf("record directive fields = %+v", rec)
	}

	bar := m.renderStatusBar()
	if !strings.Contains(bar, "offline fallback: directive ignored") {
		t.Errorf("status bar = %q, want directive notice", bar)
	}
	if lipgloss.Height(bar) != 1 {
		t.Errorf("status bar height = %d, want 1", lipgloss.Height(bar))
	}
	assertRenderHeight(t, m, "directive ignored notice")

	// Top border shows (ignored) badge.
	card := m.renderRecordHighlighted(rec, 80, 0)
	topLine := xansi.Strip(strings.Split(card, "\n")[0])
	if !strings.Contains(topLine, "[auto] → [en] · 日语 简写 (ignored)") {
		t.Errorf("top border = %q, want ignored directive badge", topLine)
	}

	// Entering input mode hides normal-mode directiveNotice so preview space stays clean.
	in, _ := m.enterInputMode()
	if strings.Contains(in.renderStatusBar(), "offline fallback: directive ignored") {
		t.Errorf("input-mode status bar should not show normal-mode directiveNotice: %q", in.renderStatusBar())
	}

	// Stale expiry ID must NOT clear active notice.
	curID := m.directiveNoticeID
	m, _ = mustUpdate(t, m, directiveNoticeExpiredMsg{id: curID - 1})
	if m.directiveNotice == "" {
		t.Fatal("stale directiveNoticeExpiredMsg cleared active notice")
	}

	// Matching expiry ID clears notice and restores status bar cleanly.
	m, _ = mustUpdate(t, m, directiveNoticeExpiredMsg{id: curID})
	if m.directiveNotice != "" {
		t.Fatalf("matching directiveNoticeExpiredMsg did not clear notice: %q", m.directiveNotice)
	}
	if got := m.renderStatusBar(); strings.Contains(got, "offline fallback") {
		t.Errorf("status bar still contains expired notice: %q", got)
	}
	_ = idleBar

	// Empty DirectiveNotice falls back to "Directive ignored".
	m, tickCmd = mustUpdate(t, m, core.TranslationResultMsg{
		RequestID:        "req-2",
		Source:           "Hello",
		Translation:      "你好",
		SourceLang:       "auto",
		TargetLang:       "zh",
		Directive:        "简写",
		DirectiveIgnored: true,
		DirectiveNotice:  "",
	})
	if tickCmd == nil {
		t.Fatal("expected tick cmd for fallback directive notice")
	}
	if !strings.Contains(m.renderStatusBar(), "Directive ignored") {
		t.Errorf("status bar = %q, want fallback 'Directive ignored'", m.renderStatusBar())
	}

	// ANSI/control characters in DirectiveNotice are sanitized to one line.
	m, tickCmd = mustUpdate(t, m, core.TranslationResultMsg{
		RequestID:        "req-3",
		Source:           "Hello",
		Translation:      "你好",
		SourceLang:       "auto",
		TargetLang:       "zh",
		Directive:        "简写",
		DirectiveIgnored: true,
		DirectiveNotice:  "\x1b[31moffline fallback:\x1b[0m\r\n\tdirective ignored\x07",
	})
	if tickCmd == nil {
		t.Fatal("expected tick cmd for sanitized directive notice")
	}
	if strings.ContainsAny(m.directiveNotice, "\r\n\t\x1b\x07") {
		t.Errorf("directiveNotice contains raw control chars: %q", m.directiveNotice)
	}
	if m.directiveNotice != "offline fallback: directive ignored" {
		t.Errorf("directiveNotice = %q, want %q", m.directiveNotice, "offline fallback: directive ignored")
	}
	if lipgloss.Height(m.renderStatusBar()) != 1 {
		t.Errorf("status bar height = %d, want 1", lipgloss.Height(m.renderStatusBar()))
	}

	// Subsequent non-ignored translation clears stale directive notice.
	m, cmd := mustUpdate(t, m, core.TranslationResultMsg{
		RequestID:   "req-4",
		Source:      "Hi",
		Translation: "嗨",
		SourceLang:  "auto",
		TargetLang:  "zh",
	})
	if cmd != nil {
		t.Errorf("non-ignored translation returned unexpected cmd")
	}
	if m.directiveNotice != "" {
		t.Errorf("stale directiveNotice not cleared: %q", m.directiveNotice)
	}
}

func TestTopBorderDirectiveTruncationAndWidthInvariant(t *testing.T) {
	widths := []int{6, 10, 16, 20, 25, 30, 40, 60, 80, 120}
	records := []struct {
		name string
		rec  core.TranslationRecord
	}{
		{
			name: "short directive",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは",
				Directive: "简写",
			},
		},
		{
			name: "long directive",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "ja",
				Source: "你好", Translation: "こんにちは",
				Directive: "日语 请使用更正式的商务书面语风格并且尽量简洁",
			},
		},
		{
			name: "long ignored directive",
			rec: core.TranslationRecord{
				SourceLang: "auto", TargetLang: "en",
				Source: "你好", Translation: "Hello",
				Directive:        "日语 请使用更正式的商务书面语风格",
				DirectiveIgnored: true,
			},
		},
	}

	for _, tc := range records {
		for _, w := range widths {
			t.Run(fmt.Sprintf("%s/w=%d", tc.name, w), func(t *testing.T) {
				model := Model{viewport: viewportForTest(w, 20)}
				model.Records = []core.TranslationRecord{tc.rec}
				model.buildSemanticMap(model.Records, w)

				card := model.renderRecordHighlighted(tc.rec, w, 0)
				lines := strings.Split(card, "\n")
				topW := xansi.StringWidth(lines[0])
				botW := xansi.StringWidth(lines[len(lines)-1])
				if topW != botW {
					t.Errorf("top width %d != bottom width %d\ntop: %q\nbot: %q", topW, botW, lines[0], lines[len(lines)-1])
				}
				if w >= 20 {
					if topW != w {
						t.Errorf("top width = %d, want %d", topW, w)
					}
					// Language pair must remain visible whenever it fits on its own.
					plainTop := xansi.Strip(lines[0])
					wantPair := fmt.Sprintf("[%s] → [%s]", tc.rec.SourceLang, tc.rec.TargetLang)
					if !strings.Contains(plainTop, wantPair) {
						t.Errorf("top border lost language pair %q at width %d: %q", wantPair, w, plainTop)
					}
				}
				if len(lines) != len(model.semRows) {
					t.Errorf("rendered lines %d != semRows %d", len(lines), len(model.semRows))
				}
			})
		}
	}
}

func TestRetryPreservesDirectiveWithoutReparsingSource(t *testing.T) {
	stub := &stubTranslator{err: errors.New("temporary network error")}
	svc := core.NewService(stub)
	m := newDirectiveInputModel(t, svc, 80, 24)

	// Source itself contains an escaped pipe ("a | b") plus a real directive ("| 日语 简写").
	m.textArea.SetValue(`a \| b | 日语 简写`)
	m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected translation cmd on submit")
	}

	errMsg, ok := cmd().(core.TranslationErrorMsg)
	if !ok {
		t.Fatalf("expected TranslationErrorMsg on first failure")
	}
	if errMsg.Source != "a | b" || errMsg.TargetLang != "ja" || errMsg.DefaultTargetLang != "zh" || errMsg.Instruction != "简写" || errMsg.Directive != "日语 简写" {
		t.Fatalf("errMsg = %+v, want preserved directive metadata", errMsg)
	}

	m, _ = mustUpdate(t, m, errMsg)
	if m.LastFailed == nil {
		t.Fatal("LastFailed must be populated after error")
	}
	if m.LastFailed.Source != "a | b" || m.LastFailed.TargetLang != "ja" || m.LastFailed.DefaultTargetLang != "zh" || m.LastFailed.Instruction != "简写" || m.LastFailed.Directive != "日语 简写" {
		t.Fatalf("LastFailed = %+v, want preserved directive metadata", *m.LastFailed)
	}

	// Switch stub to succeed and press 'r' to retry.
	stub.mu.Lock()
	stub.err = nil
	stub.result = translator.TranslationResult{
		Translation: "AまたはB",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
		TargetLang:  "ja",
	}
	stub.mu.Unlock()

	m, retryCmd := mustUpdate(t, m, tea.KeyPressMsg{Text: "r", Code: 'r'})
	if !m.Loading || retryCmd == nil {
		t.Fatal("retry must start loading and return translation cmd")
	}

	resMsg, ok := retryCmd().(core.TranslationResultMsg)
	if !ok {
		t.Fatalf("retry cmd returned non-result msg")
	}
	reqs := stub.recorded()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	// Retry MUST send exact cleaned source ("a | b") without re-parsing `| b` as a directive!
	if reqs[1] != reqs[0] {
		t.Errorf("retry request = %+v, want identical to original %+v", reqs[1], reqs[0])
	}
	if resMsg.Source != "a | b" || resMsg.Directive != "日语 简写" {
		t.Errorf("retry result = %+v, want source 'a | b' and directive '日语 简写'", resMsg)
	}

	m, _ = mustUpdate(t, m, resMsg)
	if len(m.Records) != 1 || m.Records[0].Directive != "日语 简写" || m.Records[0].Source != "a | b" {
		t.Fatalf("records after retry = %+v", m.Records)
	}
}

func TestTTSSelectSpeakTextGatesNonEnglishTargetLang(t *testing.T) {
	cases := []struct {
		name     string
		rec      core.TranslationRecord
		wantText string
		wantOK   bool
	}{
		{
			name:   "ZH to JA refuses Japanese translation",
			rec:    core.TranslationRecord{SourceLang: "auto", TargetLang: "ja", Source: "你好", Translation: "こんにちは"},
			wantOK: false,
		},
		{
			name:   "ZH to FR refuses French translation",
			rec:    core.TranslationRecord{SourceLang: "auto", TargetLang: "fr", Source: "你好世界", Translation: "Bonjour le monde"},
			wantOK: false,
		},
		{
			name:   "ZH to DE refuses German translation",
			rec:    core.TranslationRecord{SourceLang: "auto", TargetLang: "de", Source: "早上好", Translation: "Guten Morgen"},
			wantOK: false,
		},
		{
			name:   "ZH to ES refuses Spanish translation",
			rec:    core.TranslationRecord{SourceLang: "auto", TargetLang: "es", Source: "谢谢", Translation: "Gracias"},
			wantOK: false,
		},
		{
			name:     "EN to FR speaks English source instead of French translation",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: "fr", Source: "Hello world", Translation: "Bonjour le monde"},
			wantText: "Hello world",
			wantOK:   true,
		},
		{
			name:     "EN to JA speaks English source instead of Japanese translation",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: "ja", Source: "Good morning", Translation: "おはようございます"},
			wantText: "Good morning",
			wantOK:   true,
		},
		{
			name:     "ZH to en speaks English translation",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: "en", Source: "你好", Translation: "Hello"},
			wantText: "Hello",
			wantOK:   true,
		},
		{
			name:     "ZH to en-US speaks English translation",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: "en-US", Source: "你好", Translation: "Hello there"},
			wantText: "Hello there",
			wantOK:   true,
		},
		{
			name:     "empty TargetLang keeps existing non-Chinese dst behavior",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: "", Source: "你好", Translation: "Hello"},
			wantText: "Hello",
			wantOK:   true,
		},
		{
			name:     "auto TargetLang keeps existing non-Chinese dst behavior",
			rec:      core.TranslationRecord{SourceLang: "auto", TargetLang: core.LangAuto, Source: "你好", Translation: "Hello"},
			wantText: "Hello",
			wantOK:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := &fakeSpeaker{}
			m := newTTSTestModel(t, sp, []core.TranslationRecord{tc.rec})

			gotText, gotOK := m.selectSpeakText()
			if gotOK != tc.wantOK || gotText != tc.wantText {
				t.Errorf("selectSpeakText() = (%q, %v), want (%q, %v)", gotText, gotOK, tc.wantText, tc.wantOK)
			}
		})
	}
}
