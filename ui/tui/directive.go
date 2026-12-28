package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/core"
)

const (
	directiveNoticeDuration      = 3 * time.Second
	maxDirectiveNoticeWidth      = 72
	maxDirectivePreviewInstWidth = 40
)

// directiveNoticeExpiredMsg hides a temporary directive status bar notice when
// its timer fires if no newer notice has bumped directiveNoticeID.
type directiveNoticeExpiredMsg struct {
	id int
}

func (m Model) handleDirectiveNoticeExpired(msg directiveNoticeExpiredMsg) (Model, tea.Cmd) {
	if msg.id == m.directiveNoticeID {
		m.directiveNotice = ""
	}
	return m, nil
}

func (m Model) setDirectiveNotice(notice string) (Model, tea.Cmd) {
	cleaned := sanitizeSingleLine(notice)
	if cleaned == "" {
		cleaned = "Directive ignored"
	} else if xansi.StringWidth(cleaned) > maxDirectiveNoticeWidth {
		cleaned = xansi.Truncate(cleaned, maxDirectiveNoticeWidth, "…")
	}
	m.directiveNoticeID++
	id := m.directiveNoticeID
	m.directiveNotice = cleaned
	return m, tea.Tick(directiveNoticeDuration, func(time.Time) tea.Msg {
		return directiveNoticeExpiredMsg{id: id}
	})
}

func (m Model) directivePreview() string {
	parsed := core.ParseDirective(m.textArea.Value(), m.activeDirectiveDelimiter())
	return formatDirectivePreview(parsed)
}

func formatDirectivePreview(parsed core.ParsedInput) string {
	if !parsed.HasDirective {
		return ""
	}
	target := sanitizeSingleLine(parsed.TargetLang)
	inst := sanitizeSingleLine(parsed.Instruction)
	if inst != "" && xansi.StringWidth(inst) > maxDirectivePreviewInstWidth {
		inst = xansi.Truncate(inst, maxDirectivePreviewInstWidth, "…")
	}
	switch {
	case target != "" && inst != "":
		return fmt.Sprintf("Target: %s · Directive: %s (online)", target, inst)
	case target != "":
		return fmt.Sprintf("Target: %s (online)", target)
	case inst != "":
		return fmt.Sprintf("Directive: %s (online LLM)", inst)
	default:
		return ""
	}
}

func sanitizeSingleLine(s string) string {
	cleaned := sanitizeDisplay(s)
	return strings.Join(strings.Fields(cleaned), " ")
}
