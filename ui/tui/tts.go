package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/core"
)

const (
	ttsNoticeDuration = 3 * time.Second
	maxTTSNoticeWidth = 72
)

// Speaker plays text aloud asynchronously and can interrupt active playback.
// Defined here so ui/tui depends only on this narrow interface rather than
// concrete process-management implementations in internal/tts.
type Speaker interface {
	Speak(ctx context.Context, text string) error
	Stop() error
}

// ttsFinishedMsg carries the completion of a Speaker.Speak invocation tagged
// with the sequence number that started it, so completions from interrupted or
// superseded playbacks are ignored.
type ttsFinishedMsg struct {
	seq uint64
	err error
}

// ttsNoticeExpiredMsg hides a temporary TTS status bar notice when its timer
// fires if no newer notice has bumped ttsNoticeID.
type ttsNoticeExpiredMsg struct {
	id int
}

func (m *Model) cancelTTS() {
	if m.ttsCancel != nil {
		m.ttsCancel()
		m.ttsCancel = nil
	}
}

// handleSpeakRecord toggles or switches local English TTS playback.
func (m Model) handleSpeakRecord() (Model, tea.Cmd) {
	if m.speaker == nil {
		return m.setTTSNotice("TTS not configured")
	}

	text, ok := m.selectSpeakText()
	if !ok {
		return m.setTTSNotice("No English text to speak")
	}

	// Pressing speak_record again for the same text stops active playback.
	if m.ttsSpeaking && m.ttsText == text {
		m.cancelTTS()
		m.ttsSeq++
		m.ttsSpeaking = false
		m.ttsText = ""
		m, noticeCmd := m.setTTSNotice("TTS stopped")
		speaker := m.speaker
		stopCmd := func() tea.Msg {
			_ = speaker.Stop()
			return nil
		}
		return m, tea.Batch(stopCmd, noticeCmd)
	}

	m.cancelTTS()
	m.ttsSeq++
	seq := m.ttsSeq
	playCtx, cancel := context.WithCancel(m.translationContext())
	m.ttsCancel = cancel
	m.ttsSpeaking = true
	m.ttsText = text
	m.ttsNotice = ""
	m.ttsNoticeID++

	speaker := m.speaker
	return m, func() tea.Msg {
		err := speaker.Speak(playCtx, text)
		return ttsFinishedMsg{seq: seq, err: err}
	}
}

// handleTTSFinished updates playback state when a Speak command exits.
func (m Model) handleTTSFinished(msg ttsFinishedMsg) (Model, tea.Cmd) {
	if msg.seq != m.ttsSeq {
		return m, nil
	}
	m.cancelTTS()
	m.ttsSpeaking = false
	m.ttsText = ""
	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		return m.setTTSNotice(formatTTSErrorNotice(msg.err))
	}
	return m, nil
}

func (m Model) handleTTSNoticeExpired(msg ttsNoticeExpiredMsg) (Model, tea.Cmd) {
	if msg.id == m.ttsNoticeID {
		m.ttsNotice = ""
	}
	return m, nil
}

func (m Model) setTTSNotice(notice string) (Model, tea.Cmd) {
	cleaned := sanitizeTTSNotice(notice)
	if cleaned == "" {
		return m, nil
	}
	m.ttsNoticeID++
	id := m.ttsNoticeID
	m.ttsNotice = cleaned
	return m, tea.Tick(ttsNoticeDuration, func(time.Time) tea.Msg {
		return ttsNoticeExpiredMsg{id: id}
	})
}

// selectSpeakText picks English text to speak with priority:
//  1. Active mouse-highlighted selection (rejected if predominantly Chinese).
//  2. Currently active history card: English side of EN<->ZH pairs, translation
//     when both sides are non-Chinese, or source in display-only mode.
func (m Model) selectSpeakText() (string, bool) {
	if selected := strings.TrimSpace(m.extractSelectedText()); selected != "" {
		if core.IsChinese(selected) {
			return "", false
		}
		return selected, true
	}

	idx := m.activeRecordIndex()
	if idx < 0 || idx >= len(m.Records) {
		return "", false
	}
	rec := m.Records[idx]
	src := strings.TrimSpace(rec.Source)
	dst := strings.TrimSpace(rec.Translation)

	targetLang := strings.ToLower(strings.TrimSpace(rec.TargetLang))
	dstLangOK := targetLang == "" || targetLang == core.LangAuto || core.IsEnglishTargetLang(targetLang)
	dstOK := dst != "" && dstLangOK && !core.IsChinese(dst)
	srcOK := src != "" && !core.IsChinese(src)
	if dstOK {
		return dst, true
	}
	if srcOK {
		return src, true
	}
	return "", false
}

func sanitizeTTSNotice(s string) string {
	cleaned := sanitizeDisplay(s)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return ""
	}
	if xansi.StringWidth(cleaned) > maxTTSNoticeWidth {
		cleaned = xansi.Truncate(cleaned, maxTTSNoticeWidth, "…")
	}
	return cleaned
}

func formatTTSErrorNotice(err error) string {
	if err == nil {
		return ""
	}
	summary := sanitizeTTSNotice(err.Error())
	if summary == "" {
		return "TTS failed"
	}
	const prefix = "TTS error: "
	out := prefix + summary
	if xansi.StringWidth(out) > maxTTSNoticeWidth {
		out = xansi.Truncate(out, maxTTSNoticeWidth, "…")
	}
	return out
}
