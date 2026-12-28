package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

const recordBorderPadding = 2

func (m Model) renderView() string {
	if !m.ready {
		return "Initializing..."
	}
	th := m.themeOr()

	var sections []string

	// Disabled sections are omitted entirely (not rendered as ""), so the
	// heights from headerHeight/statusBarHeight and the joined view can
	// never disagree: lipgloss.JoinVertical counts every section as a row.
	if th.HeaderEnabled {
		sections = append(sections, m.renderHeader())
	}
	if m.viewport.Height() > 0 {
		sections = append(sections, m.viewport.View())
	}

	if m.inputMode {
		sections = append(sections, m.renderInputPanel())
	}

	if m.Error != "" {
		sections = append(sections, m.renderErrorPanel(m.terminalWidth))
	}

	if th.StatusBarEnabled {
		sections = append(sections, m.renderStatusBar())
	}

	if m.Loading {
		sections = append(sections, m.renderLoading())
	}

	out := lipgloss.JoinVertical(lipgloss.Left, sections...)
	if !th.HeaderEnabled {
		if notice := m.renderCopyNotice(); notice != "" && m.terminalWidth > 0 {
			if idx := strings.IndexByte(out, '\n'); idx < 0 {
				out = overlayTopRight(out, notice, m.terminalWidth)
			} else {
				out = overlayTopRight(out[:idx], notice, m.terminalWidth) + out[idx:]
			}
		}
	}
	return out
}

func (m Model) renderCopyNotice() string {
	th := m.themeOr()
	if !m.copyNoticeVisible || !th.CopyNoticeEnabled || th.CopyNoticeText == "" {
		return ""
	}
	return th.CopyNotice.Render(th.CopyNoticeText)
}

func overlayTopRight(line, notice string, width int) string {
	if width <= 0 {
		return line
	}
	noticeW := xansi.StringWidth(notice)
	if noticeW >= width {
		return xansi.Truncate(notice, width, "")
	}
	keepW := width - noticeW
	left := xansi.Truncate(line, keepW, "")
	if leftW := xansi.StringWidth(left); leftW < keepW {
		left += strings.Repeat(" ", keepW-leftW)
	}
	return left + notice
}

func (m Model) renderHeader() string {
	th := m.themeOr()
	title := th.Header.Render(th.HeaderTitle)
	left := title
	if th.HeaderShowRecordCount {
		recordCount := th.HeaderRecordCount.Render(fmt.Sprintf("Records: %d", len(m.Records)))
		left = lipgloss.JoinHorizontal(lipgloss.Top, title, " ", recordCount)
	}

	notice := m.renderCopyNotice()
	if notice == "" || m.terminalWidth <= 0 {
		return left
	}

	leftW := xansi.StringWidth(left)
	noticeW := xansi.StringWidth(notice)
	if leftW+1+noticeW <= m.terminalWidth {
		return left + strings.Repeat(" ", m.terminalWidth-leftW-noticeW) + notice
	}
	if availLeft := m.terminalWidth - noticeW - 1; availLeft > 0 {
		truncLeft := xansi.Truncate(left, availLeft, "")
		gap := m.terminalWidth - xansi.StringWidth(truncLeft) - noticeW
		return truncLeft + strings.Repeat(" ", gap) + notice
	}
	if noticeW <= m.terminalWidth {
		return strings.Repeat(" ", m.terminalWidth-noticeW) + notice
	}
	return xansi.Truncate(notice, m.terminalWidth, "")
}

// renderStatusBar joins the enabled indicators with " | ". Every flag is
// checked, so a fully disabled bar renders an empty (one-row) line while
// headerHeight/statusBarHeight keep the layout arithmetic exact.
func (m Model) renderStatusBar() string {
	th := m.themeOr()

	var parts []string
	if th.ShowRecordCount {
		parts = append(parts, fmt.Sprintf("Records: %d", len(m.Records)))
	}
	if th.ShowScrollPosition {
		parts = append(parts, fmt.Sprintf("Scroll: %d (%.0f%%)", m.viewport.YOffset(), m.viewport.ScrollPercent()*100))
	}
	if m.inputMode {
		if th.ShowCancelHint {
			parts = append(parts, firstKey(m.keyMap.CancelInput)+": cancel")
		}
		if preview := m.directivePreview(); preview != "" {
			parts = append(parts, preview)
		}
	} else {
		if th.ShowInputHint {
			parts = append(parts, firstKey(m.keyMap.ManualInput)+": input")
		}
		if th.ShowQuitHint {
			parts = append(parts, firstKey(m.keyMap.Quit)+": quit")
		}
		if m.directiveNotice != "" {
			parts = append(parts, m.directiveNotice)
		}
	}
	if m.ttsNotice != "" {
		parts = append(parts, m.ttsNotice)
	} else if m.ttsSpeaking {
		parts = append(parts, "Speaking...")
	}
	return th.StatusBar.Render(strings.Join(parts, " | "))
}

func (m Model) renderErrorPanel(width int) string {
	if m.Error == "" {
		return ""
	}
	content := fmt.Sprintf("⚠ %s", sanitizeDisplay(m.Error))
	if width < 1 {
		width = 1
	}
	return m.themeOr().ErrorPanel.Width(width).Render(content)
}

func (m Model) renderLoading() string {
	th := m.themeOr()
	return th.Loading.Render(th.LoadingText)
}

func (m Model) renderInputPanel() string {
	// The textarea renders its own prompt internally.
	content := m.textArea.View()
	return m.themeOr().InputPanel.Width(m.inputPanelOuterWidth()).Render(content)
}
