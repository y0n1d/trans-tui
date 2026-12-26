package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
)

type fakeSpeaker struct {
	mu       sync.Mutex
	spoken   []string
	stops    int
	speakErr error
	onSpeak  func(ctx context.Context, text string) error
}

func (f *fakeSpeaker) Speak(ctx context.Context, text string) error {
	f.mu.Lock()
	f.spoken = append(f.spoken, text)
	fn := f.onSpeak
	err := f.speakErr
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, text)
	}
	return err
}

func (f *fakeSpeaker) Stop() error {
	f.mu.Lock()
	f.stops++
	f.mu.Unlock()
	return nil
}

func (f *fakeSpeaker) spokenTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.spoken))
	copy(out, f.spoken)
	return out
}

func (f *fakeSpeaker) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops
}

func newTTSTestModel(t *testing.T, sp Speaker, records []core.TranslationRecord) Model {
	t.Helper()
	m := newAppearanceModel(t, DefaultTheme(), 80, 24).WithSpeaker(sp)
	if len(records) > 0 {
		m.Records = append(m.Records, records...)
		m.selectedRecord = len(m.Records) - 1
		m = m.refreshHistory(false)
	}
	return m
}

// runNonTickCmds executes cmd (unwrapping tea.BatchMsg) while avoiding blocking
// on tea.Tick timers in unit tests by only invoking commands that complete
// immediately via a non-tick check or directly running stop/speak commands.
func runBatchExcludingTick(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	// In handleSpeakRecord's toggle-stop batch, stopCmd is first and noticeCmd
	// (tea.Tick) is second. Run only the first non-tick cmd when present.
	if len(batch) > 0 && batch[0] != nil {
		out = append(out, batch[0]())
	}
	return out
}

func TestSpeakRecordDefaultKeysAndCustomOverride(t *testing.T) {
	rec := core.TranslationRecord{
		SourceLang: "en", TargetLang: "zh",
		Source: "Hello world", Translation: "你好世界",
	}

	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"ascii period", tea.KeyPressMsg{Text: ".", Code: '.'}},
		{"fullwidth chinese period", tea.KeyPressMsg{Text: "。", Code: '。'}},
	} {
		t.Run("default "+tc.name, func(t *testing.T) {
			sp := &fakeSpeaker{}
			m := newTTSTestModel(t, sp, []core.TranslationRecord{rec})

			r, cmd := m.Update(tc.key)
			m = r.(Model)
			if !m.ttsSpeaking {
				t.Fatalf("expected ttsSpeaking=true after %s", tc.name)
			}
			if cmd == nil {
				t.Fatalf("expected non-nil speak cmd after %s", tc.name)
			}
			msg := cmd()
			fin, ok := msg.(ttsFinishedMsg)
			if !ok {
				t.Fatalf("cmd returned %T, want ttsFinishedMsg", msg)
			}
			if got := sp.spokenTexts(); len(got) != 1 || got[0] != "Hello world" {
				t.Fatalf("spoken = %q, want [Hello world]", got)
			}

			r, _ = m.Update(fin)
			m = r.(Model)
			if m.ttsSpeaking {
				t.Error("expected ttsSpeaking=false after ttsFinishedMsg")
			}
		})
	}

	t.Run("custom keybinding override", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{rec})
		kb := config.DefaultKeyBindings()
		kb.SpeakRecord = []string{"s"}
		m.keyMap = NewKeyMapFromBindings(kb)

		// Legacy defaults must be inert.
		for _, legacy := range []tea.KeyPressMsg{
			{Text: ".", Code: '.'},
			{Text: "。", Code: '。'},
		} {
			r, cmd := m.Update(legacy)
			m = r.(Model)
			if m.ttsSpeaking || cmd != nil {
				t.Fatalf("legacy key %q triggered TTS after remap", legacy.Text)
			}
		}

		// Custom key triggers TTS.
		r, cmd := m.Update(tea.KeyPressMsg{Text: "s", Code: 's'})
		m = r.(Model)
		if !m.ttsSpeaking || cmd == nil {
			t.Fatal("custom speak_record key did not start TTS")
		}
		_ = cmd()
		if got := sp.spokenTexts(); len(got) != 1 || got[0] != "Hello world" {
			t.Fatalf("spoken = %q, want [Hello world]", got)
		}

		// Custom key still types normally in input mode.
		in, _ := m.enterInputMode()
		in = pressKey(t, in, tea.KeyPressMsg{Text: "s", Code: 's'})
		if got := in.textArea.Value(); got != "s" {
			t.Errorf("input mode textarea = %q, want %q", got, "s")
		}
	})
}

func TestSpeakRecordDoesNotInterceptInputMode(t *testing.T) {
	sp := &fakeSpeaker{}
	m := newTTSTestModel(t, sp, []core.TranslationRecord{
		{SourceLang: "en", TargetLang: "zh", Source: "Hello", Translation: "你好"},
	})
	in, _ := m.enterInputMode()

	for _, k := range []tea.KeyPressMsg{
		{Text: "a", Code: 'a'},
		{Text: ".", Code: '.'},
		{Text: "b", Code: 'b'},
		{Text: "。", Code: '。'},
	} {
		r, _ := in.Update(k)
		in = r.(Model)
	}

	if got := in.textArea.Value(); got != "a.b。" {
		t.Errorf("textarea value = %q, want %q", got, "a.b。")
	}
	if in.ttsSpeaking {
		t.Error("input mode must not start TTS")
	}
	if got := sp.spokenTexts(); len(got) != 0 {
		t.Errorf("input mode called Speak with %q", got)
	}
}

func TestSpeakRecordMouseSelectionPriority(t *testing.T) {
	t.Run("english mouse highlight overrides active card", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Hello World", Translation: "你好世界"},
			{SourceLang: "zh", TargetLang: "en", Source: "第二条", Translation: "Second card"},
		})
		// Active record is card 1 ("Second card"), but user drags over "Hello" in card 0.
		srcRow := firstSelectableRow(m)
		screenY := srcRow + 1 // +1 for header
		r, _ := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: screenY})
		m = r.(Model)
		r, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 7, Y: screenY})
		m = r.(Model)

		r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if !m.ttsSpeaking || cmd == nil {
			t.Fatal("expected TTS to start for highlighted English text")
		}
		_ = cmd()
		if got := sp.spokenTexts(); len(got) != 1 || got[0] != "Hello" {
			t.Fatalf("spoken = %q, want [Hello]", got)
		}
	})

	t.Run("chinese mouse highlight is rejected without falling back to card", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Hello World", Translation: "你好世界"},
		})
		// Find translation row ("你好世界").
		transRow := -1
		for i, row := range m.semRows {
			if row.Selectable && row.LineID == 1 {
				transRow = i
				break
			}
		}
		if transRow < 0 {
			t.Fatal("expected selectable translation row")
		}
		m.sel = selection{
			selecting: true,
			start:     SelectionPoint{VisualRow: transRow, CellCol: 0},
			end:       SelectionPoint{VisualRow: transRow, CellCol: 4}, // "你好"
		}

		r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if m.ttsSpeaking {
			t.Fatal("Chinese mouse selection must not start TTS")
		}
		if cmd == nil {
			t.Fatal("expected status bar notice expiry tick cmd")
		}
		if len(sp.spokenTexts()) != 0 {
			t.Fatalf("expected no Speak calls, got %q", sp.spokenTexts())
		}
		if !strings.Contains(m.renderStatusBar(), "No English text to speak") {
			t.Errorf("status bar = %q, want notice", m.renderStatusBar())
		}
	})

	t.Run("whitespace-only selection falls back to active card", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Hello World", Translation: "你好世界"},
		})
		srcRow := firstSelectableRow(m)
		// Cell 5..6 is the space between "Hello" and "World".
		m.sel = selection{
			selecting: true,
			start:     SelectionPoint{VisualRow: srcRow, CellCol: 5},
			end:       SelectionPoint{VisualRow: srcRow, CellCol: 6},
		}

		r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if !m.ttsSpeaking || cmd == nil {
			t.Fatal("expected fallback to active card for whitespace-only selection")
		}
		_ = cmd()
		if got := sp.spokenTexts(); len(got) != 1 || got[0] != "Hello World" {
			t.Fatalf("spoken = %q, want [Hello World]", got)
		}
	})
}

func TestSpeakRecordCardLanguageMatrix(t *testing.T) {
	cases := []struct {
		name     string
		records  []core.TranslationRecord
		wantText string
		wantOK   bool
	}{
		{
			name: "EN to ZH speaks source",
			records: []core.TranslationRecord{
				{SourceLang: "en", TargetLang: "zh", Source: "Good morning", Translation: "早上好"},
			},
			wantText: "Good morning",
			wantOK:   true,
		},
		{
			name: "ZH to EN speaks translation",
			records: []core.TranslationRecord{
				{SourceLang: "zh", TargetLang: "en", Source: "早上好", Translation: "Good morning"},
			},
			wantText: "Good morning",
			wantOK:   true,
		},
		{
			name: "EN to EN prefers translation",
			records: []core.TranslationRecord{
				{SourceLang: "en", TargetLang: "en", Source: "Original phrasing", Translation: "Refined phrasing"},
			},
			wantText: "Refined phrasing",
			wantOK:   true,
		},
		{
			name: "display-only EN speaks source",
			records: []core.TranslationRecord{
				{SourceLang: "OCR", Source: "Displayed English text"},
			},
			wantText: "Displayed English text",
			wantOK:   true,
		},
		{
			name: "empty source with EN translation speaks translation",
			records: []core.TranslationRecord{
				{SourceLang: "auto", TargetLang: "en", Source: "   ", Translation: "Only target"},
			},
			wantText: "Only target",
			wantOK:   true,
		},
		{
			name: "ZH to ZH refused",
			records: []core.TranslationRecord{
				{SourceLang: "zh", TargetLang: "zh", Source: "中文原文", Translation: "中文译文"},
			},
			wantOK: false,
		},
		{
			name: "display-only ZH refused",
			records: []core.TranslationRecord{
				{SourceLang: "OCR", Source: "纯中文屏幕识别文本"},
			},
			wantOK: false,
		},
		{
			name: "empty card refused",
			records: []core.TranslationRecord{
				{Source: "   ", Translation: "\t\n"},
			},
			wantOK: false,
		},
		{
			name:    "no records refused",
			records: nil,
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := &fakeSpeaker{}
			m := newTTSTestModel(t, sp, tc.records)

			r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
			m = r.(Model)

			if tc.wantOK {
				if !m.ttsSpeaking || cmd == nil {
					t.Fatalf("expected TTS to start, speaking=%v cmd=%v", m.ttsSpeaking, cmd)
				}
				_ = cmd()
				if got := sp.spokenTexts(); len(got) != 1 || got[0] != tc.wantText {
					t.Fatalf("spoken = %q, want [%q]", got, tc.wantText)
				}
				if !strings.Contains(m.renderStatusBar(), "Speaking...") {
					t.Errorf("status bar = %q, want Speaking...", m.renderStatusBar())
				}
			} else {
				if m.ttsSpeaking {
					t.Fatal("expected TTS not to start")
				}
				if got := sp.spokenTexts(); len(got) != 0 {
					t.Fatalf("unexpected Speak calls: %q", got)
				}
				if m.Error != "" {
					t.Errorf("must not open blocking error panel, got m.Error=%q", m.Error)
				}
				if !strings.Contains(m.renderStatusBar(), "No English text to speak") {
					t.Errorf("status bar = %q, want notice", m.renderStatusBar())
				}
			}
		})
	}
}

func TestSpeakRecordToggleStopAndSwitchIgnoresStaleCompletion(t *testing.T) {
	t.Run("same text toggles stop", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Alpha", Translation: "阿尔法"},
		})

		// First press starts speaking "Alpha".
		r, startCmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if !m.ttsSpeaking || m.ttsText != "Alpha" {
			t.Fatalf("after start: speaking=%v text=%q", m.ttsSpeaking, m.ttsText)
		}
		firstSeq := m.ttsSeq

		// Second press on same text toggles stop.
		r, stopBatch := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if m.ttsSpeaking || m.ttsText != "" {
			t.Fatalf("after toggle stop: speaking=%v text=%q", m.ttsSpeaking, m.ttsText)
		}
		if !strings.Contains(m.renderStatusBar(), "TTS stopped") {
			t.Errorf("status bar = %q, want TTS stopped", m.renderStatusBar())
		}
		if stopBatch == nil {
			t.Fatal("expected non-nil stop command batch")
		}
		runBatchExcludingTick(stopBatch)
		if got := sp.stopCount(); got != 1 {
			t.Fatalf("stopCount = %d, want 1", got)
		}

		// Late completion from the stopped first speak (even with non-cancel error)
		// must be ignored because ttsSeq moved on.
		r, cmd := m.Update(ttsFinishedMsg{seq: firstSeq, err: errors.New("stale error")})
		m = r.(Model)
		if cmd != nil {
			t.Errorf("stale ttsFinishedMsg returned unexpected cmd")
		}
		if strings.Contains(m.ttsNotice, "stale error") {
			t.Errorf("stale error leaked into notice: %q", m.ttsNotice)
		}
		_ = startCmd
	})

	t.Run("different card switches and ignores stale completion", func(t *testing.T) {
		sp := &fakeSpeaker{}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "First card", Translation: "第一张"},
			{SourceLang: "en", TargetLang: "zh", Source: "Second card", Translation: "第二张"},
		})
		m.selectedRecord = 0

		// Start card 0.
		r, cmd0 := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		seq0 := m.ttsSeq
		if !m.ttsSpeaking || m.ttsText != "First card" {
			t.Fatalf("after card 0: speaking=%v text=%q", m.ttsSpeaking, m.ttsText)
		}

		// Navigate to card 1 and press '.'.
		m.selectedRecord = 1
		r, cmd1 := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		seq1 := m.ttsSeq
		if seq1 <= seq0 {
			t.Fatalf("ttsSeq did not increment: seq0=%d seq1=%d", seq0, seq1)
		}
		if !m.ttsSpeaking || m.ttsText != "Second card" {
			t.Fatalf("after card 1: speaking=%v text=%q", m.ttsSpeaking, m.ttsText)
		}

		// Deliver stale completion for card 0 (both canceled and non-canceled).
		r, _ = m.Update(ttsFinishedMsg{seq: seq0, err: context.Canceled})
		m = r.(Model)
		if !m.ttsSpeaking || m.ttsText != "Second card" {
			t.Fatalf("stale completion cleared active playback: speaking=%v text=%q", m.ttsSpeaking, m.ttsText)
		}
		r, _ = m.Update(ttsFinishedMsg{seq: seq0, err: errors.New("old failure")})
		m = r.(Model)
		if !m.ttsSpeaking || m.ttsNotice != "" {
			t.Fatalf("stale error disturbed active playback: speaking=%v notice=%q", m.ttsSpeaking, m.ttsNotice)
		}

		// Execute both commands and verify spoken texts.
		_ = cmd0()
		fin1 := cmd1().(ttsFinishedMsg)
		r, _ = m.Update(fin1)
		m = r.(Model)
		if m.ttsSpeaking || m.ttsNotice != "" {
			t.Fatalf("after card 1 finish: speaking=%v notice=%q", m.ttsSpeaking, m.ttsNotice)
		}
		if got := sp.spokenTexts(); len(got) != 2 || got[0] != "First card" || got[1] != "Second card" {
			t.Fatalf("spoken = %q, want [First card Second card]", got)
		}
	})

	t.Run("context.Canceled does not show error notice", func(t *testing.T) {
		sp := &fakeSpeaker{speakErr: fmt.Errorf("interrupted: %w", context.Canceled)}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Cancel me", Translation: "取消"},
		})

		r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		msg := cmd()
		r, noticeCmd := m.Update(msg)
		m = r.(Model)

		if m.ttsSpeaking {
			t.Error("expected ttsSpeaking=false after canceled completion")
		}
		if m.ttsNotice != "" || noticeCmd != nil {
			t.Errorf("context.Canceled must not show error notice: notice=%q cmd=%v", m.ttsNotice, noticeCmd)
		}
		if m.Error != "" {
			t.Errorf("context.Canceled must not open error panel: %q", m.Error)
		}
	})
}

func TestSpeakRecordUnconfiguredSpeakerShowsNotice(t *testing.T) {
	m := newTTSTestModel(t, nil, []core.TranslationRecord{
		{SourceLang: "en", TargetLang: "zh", Source: "Hello", Translation: "你好"},
	})

	r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
	m = r.(Model)

	if m.ttsSpeaking {
		t.Fatal("nil speaker must not set ttsSpeaking")
	}
	if m.Error != "" {
		t.Fatalf("nil speaker must not open blocking error panel, got %q", m.Error)
	}
	if cmd == nil {
		t.Fatal("expected notice expiry tick cmd")
	}
	bar := m.renderStatusBar()
	if !strings.Contains(bar, "TTS not configured") {
		t.Errorf("status bar = %q, want TTS not configured", bar)
	}
	if lipgloss.Height(bar) != 1 {
		t.Errorf("status bar height = %d, want 1", lipgloss.Height(bar))
	}
	assertRenderHeight(t, m, "unconfigured tts notice")
}

func TestSpeakRecordErrorSanitizesAndExpiresWithoutBreakingLayout(t *testing.T) {
	rawErr := "\x1b[31mexit status 1:\x1b[0m \x1b]52;c;AAAA\x07line1\r\n\tline2\x00\x07 " + strings.Repeat("x", 200)
	sp := &fakeSpeaker{speakErr: errors.New(rawErr)}
	m := newTTSTestModel(t, sp, []core.TranslationRecord{
		{SourceLang: "en", TargetLang: "zh", Source: "Hello", Translation: "你好"},
	})
	idleBar := m.renderStatusBar()

	r, cmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
	m = r.(Model)
	fin := cmd()

	r, tickCmd := m.Update(fin)
	m = r.(Model)
	if tickCmd == nil {
		t.Fatal("expected notice expiry tick cmd for TTS error")
	}
	if m.Error != "" {
		t.Fatalf("TTS error must not open blocking error panel, got %q", m.Error)
	}
	if strings.ContainsAny(m.ttsNotice, "\r\n\t\x1b\x00\x07") {
		t.Errorf("ttsNotice still contains raw control/escape chars: %q", m.ttsNotice)
	}
	if !strings.Contains(m.ttsNotice, "TTS error: exit status 1: line1 line2") {
		t.Errorf("ttsNotice = %q, want sanitized single-line summary", m.ttsNotice)
	}
	if w := xansi.StringWidth(m.ttsNotice); w > maxTTSNoticeWidth {
		t.Errorf("ttsNotice width = %d, want <= %d", w, maxTTSNoticeWidth)
	}

	bar := m.renderStatusBar()
	if lipgloss.Height(bar) != 1 {
		t.Errorf("status bar height = %d, want 1", lipgloss.Height(bar))
	}
	assertRenderHeight(t, m, "tts error notice")

	// Stale expiry id must not clear the current notice.
	currentID := m.ttsNoticeID
	r, _ = m.Update(ttsNoticeExpiredMsg{id: currentID - 1})
	m = r.(Model)
	if m.ttsNotice == "" {
		t.Fatal("stale ttsNoticeExpiredMsg cleared active notice")
	}

	// Matching expiry id clears notice and restores byte-identical status bar.
	r, _ = m.Update(ttsNoticeExpiredMsg{id: currentID})
	m = r.(Model)
	if m.ttsNotice != "" {
		t.Fatalf("matching ttsNoticeExpiredMsg did not clear notice: %q", m.ttsNotice)
	}
	if got := m.renderStatusBar(); got != idleBar {
		t.Errorf("idle status bar changed:\ngot:  %q\nwant: %q", got, idleBar)
	}
}

func TestSpeakRecordPerPlaybackContextCancellation(t *testing.T) {
	t.Run("toggle stop cancels first command ctx before out-of-order execution", func(t *testing.T) {
		var observedErr error
		sp := &fakeSpeaker{
			onSpeak: func(ctx context.Context, _ string) error {
				observedErr = ctx.Err()
				return ctx.Err()
			},
		}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Alpha", Translation: "阿尔法"},
		})

		// Start playback, but do NOT run startCmd yet (simulates delayed goroutine).
		r, startCmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		if startCmd == nil {
			t.Fatal("expected non-nil startCmd")
		}

		// Rapid toggle-stop runs Stop() before startCmd executes.
		r, stopBatch := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)
		runBatchExcludingTick(stopBatch)
		if m.ttsCancel != nil {
			t.Error("expected ttsCancel cleared after toggle-stop")
		}

		// Now the delayed startCmd runs; its ctx must ALREADY be canceled.
		msg := startCmd()
		fin, ok := msg.(ttsFinishedMsg)
		if !ok {
			t.Fatalf("startCmd returned %T, want ttsFinishedMsg", msg)
		}
		if !errors.Is(observedErr, context.Canceled) {
			t.Fatalf("delayed startCmd ctx.Err() = %v, want context.Canceled", observedErr)
		}
		if !errors.Is(fin.err, context.Canceled) {
			t.Fatalf("delayed startCmd err = %v, want context.Canceled", fin.err)
		}
	})

	t.Run("card switch cancels prior command ctx while keeping new command ctx active", func(t *testing.T) {
		ctxErrByText := make(map[string]error)
		sp := &fakeSpeaker{
			onSpeak: func(ctx context.Context, text string) error {
				ctxErrByText[text] = ctx.Err()
				return ctx.Err()
			},
		}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "First card", Translation: "第一张"},
			{SourceLang: "en", TargetLang: "zh", Source: "Second card", Translation: "第二张"},
		})
		m.selectedRecord = 0

		// Start card 0, do not execute cmd0 yet.
		r, cmd0 := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)

		// Rapidly switch to card 1 and start playback.
		m.selectedRecord = 1
		r, cmd1 := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)

		// Execute cmd1 BEFORE cmd0 (out-of-order scheduling).
		fin1 := cmd1().(ttsFinishedMsg)
		fin0 := cmd0().(ttsFinishedMsg)

		if ctxErrByText["Second card"] != nil {
			t.Errorf("new command ctx.Err() = %v, want nil", ctxErrByText["Second card"])
		}
		if !errors.Is(ctxErrByText["First card"], context.Canceled) {
			t.Errorf("superseded command ctx.Err() = %v, want context.Canceled", ctxErrByText["First card"])
		}
		if !errors.Is(fin0.err, context.Canceled) {
			t.Errorf("superseded fin0.err = %v, want context.Canceled", fin0.err)
		}
		if fin1.err != nil {
			t.Errorf("new fin1.err = %v, want nil", fin1.err)
		}

		// Delivering fin1 cleans up ttsCancel.
		r, _ = m.Update(fin1)
		m = r.(Model)
		if m.ttsCancel != nil {
			t.Error("expected ttsCancel cleared after current ttsFinishedMsg")
		}
	})

	t.Run("quit cancels active playback ctx synchronously", func(t *testing.T) {
		var observedErr error
		sp := &fakeSpeaker{
			onSpeak: func(ctx context.Context, _ string) error {
				observedErr = ctx.Err()
				return ctx.Err()
			},
		}
		m := newTTSTestModel(t, sp, []core.TranslationRecord{
			{SourceLang: "en", TargetLang: "zh", Source: "Quit test", Translation: "退出测试"},
		})

		r, startCmd := m.Update(tea.KeyPressMsg{Text: ".", Code: '.'})
		m = r.(Model)

		r, quitCmd := m.Update(tea.KeyPressMsg{Text: "q", Code: 'q'})
		m = r.(Model)
		assertQuit(t, quitCmd)
		if m.ttsCancel != nil {
			t.Error("expected ttsCancel cleared on quit")
		}

		// Late startCmd executing after Quit must observe canceled context.
		_ = startCmd()
		if !errors.Is(observedErr, context.Canceled) {
			t.Fatalf("after quit, startCmd ctx.Err() = %v, want context.Canceled", observedErr)
		}
	})
}
