package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
)

func (m Model) handleWindowSize(msg tea.WindowSizeMsg) Model {
	m.terminalWidth = msg.Width
	m.terminalHeight = msg.Height
	m.sel = selection{}
	m.clickPressed = false
	m.clickRecord = -1

	// Always update the input layout on resize — including the first resize.
	// syncInputLayout sets the width only after the prompt is configured and
	// recalculates the DynamicHeight cap from the new terminal height.
	if m.inputMode {
		m = m.syncInputLayout()
	}

	if !m.ready {
		m.viewport = newViewport(msg.Width, m.historyViewportHeight())
		m.ready = true
		return m
	}
	m.viewport.SetWidth(msg.Width)
	m.viewport.SetHeight(m.historyViewportHeight())
	return m
}

// handleKeyPress dispatches one normal-mode key through key.Matches. The
// check order is the documented precedence when the same key is bound to
// several actions: dismiss error > quit > manual input > scrolling >
// paging > record navigation > copy record > speak record > retry. Esc keeps its dual
// semantics: with an error visible it dismisses (if bound to dismiss_error),
// otherwise it quits only when the quit binding contains it.
func (m Model) handleKeyPress(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	if m.Error != "" && m.keyMap.Matches(msg, m.keyMap.DismissError) {
		return m.handleDismissError()
	}
	if m.keyMap.Matches(msg, m.keyMap.Quit) {
		m.cancelTTS()
		return m, tea.Quit
	}
	if m.keyMap.Matches(msg, m.keyMap.ManualInput) {
		return m.enterInputMode()
	}
	switch {
	case m.keyMap.Matches(msg, m.keyMap.ScrollUp):
		before := m.viewport.YOffset()
		m.viewport.ScrollUp(1)
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.ScrollDown):
		before := m.viewport.YOffset()
		m.viewport.ScrollDown(1)
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.PageUp):
		before := m.viewport.YOffset()
		m.viewport.HalfPageUp()
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.PageDown):
		before := m.viewport.YOffset()
		m.viewport.HalfPageDown()
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.GotoTop):
		before := m.viewport.YOffset()
		m.viewport.GotoTop()
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.GotoBottom):
		before := m.viewport.YOffset()
		m.viewport.GotoBottom()
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
	case m.keyMap.Matches(msg, m.keyMap.PreviousRecord):
		m = m.navigateHistory(-1)
	case m.keyMap.Matches(msg, m.keyMap.NextRecord):
		m = m.navigateHistory(1)
	case m.keyMap.Matches(msg, m.keyMap.CopyRecord):
		return m.handleCopyRecord()
	case m.keyMap.Matches(msg, m.keyMap.SpeakRecord):
		return m.handleSpeakRecord()
	case m.keyMap.Matches(msg, m.keyMap.Retry):
		return m.handleRetry()
	}
	return m, nil
}

// historyRecordStartRows returns, per history record, the visual row index of
// that record's top border inside the history viewport. It derives the
// boundaries from the existing semantic map (semRows/semLines) that
// refreshHistory rebuilt — never from re-splitting rendered text — so record
// heights follow the actual wrapped rows (CJK, emoji, long text) and no fixed
// card height is assumed. buildSemanticMap lays rows out as: top-border
// placeholder, the record's line rows, then bottom-border placeholder; one
// structural walk over that layout recovers every record start, including a
// record whose lines produced no visual rows at all.
func (m Model) historyRecordStartRows() []int {
	starts := make([]int, 0, len(m.Records))
	vi := 0
	for r := 0; r < len(m.Records) && vi < len(m.semRows); r++ {
		if m.semRows[vi].LineID >= 0 {
			// The map no longer lines up with Records; stop rather than
			// guess a record boundary.
			break
		}
		starts = append(starts, vi) // record top border
		vi++
		for vi < len(m.semRows) { // record line rows (source, translation/error)
			row := m.semRows[vi]
			if row.LineID < 0 || row.LineID >= len(m.semLines) ||
				m.semLines[row.LineID].recordIndex != r {
				break
			}
			vi++
		}
		if vi < len(m.semRows) && m.semRows[vi].LineID < 0 {
			vi++ // record bottom border
		}
	}
	return starts
}

// currentHistoryRecordIndex returns the index of the record containing the
// viewport's current top row, or -1 when there is no semantic history. Any
// visual row of a record counts as being inside it: top border, any wrapped
// body row, or bottom border.
func (m Model) currentHistoryRecordIndex() int {
	starts := m.historyRecordStartRows()
	if len(starts) == 0 {
		return -1
	}
	return recordIndexForOffset(starts, m.viewport.YOffset())
}

// recordIndexForOffset maps a visual row offset onto the record whose span
// [starts[i], starts[i+1]) contains it; the last record extends to the end
// of the content. starts must be non-empty, strictly increasing and start at
// 0 — exactly what historyRecordStartRows returns for a built semantic map.
func recordIndexForOffset(starts []int, offset int) int {
	idx := 0
	for i, s := range starts {
		if offset < s {
			break
		}
		idx = i
	}
	return idx
}

// navigateHistory updates the locked active record (-1 for previous, +1 for
// next) and aligns the viewport to the target record's top border.
//
// When follow_viewport is enabled and the user has manually scrolled away
// (scrollDetached), the first h/l re-anchors from the viewport's top row:
//   - If the viewport top is strictly inside record cur (its header is off-screen
//     above and the first visible header is cur+1), h selects cur and l selects
//     cur+1 (clamped to the last record).
//   - If the viewport top aligns with cur's header, h selects cur-1 (clamping
//     to 0 when none precedes it) and l selects cur unless already locked onto
//     cur, in which case it advances to cur+1.
//
// Subsequent h/l presses (or when follow_viewport is false) step directly from
// the active record so short single-screen cards and consecutive presses never
// stall.
func (m Model) navigateHistory(delta int) Model {
	if delta == 0 || len(m.Records) == 0 {
		return m
	}
	starts := m.historyRecordStartRows()
	if len(starts) == 0 {
		return m
	}

	active := m.activeRecordIndex()
	var target int
	if m.followViewport() && m.scrollDetached {
		top := m.viewport.YOffset()
		cur := recordIndexForOffset(starts, top)
		if top > starts[cur] {
			if delta < 0 {
				target = cur
			} else {
				target = cur + 1
			}
		} else {
			if delta < 0 {
				target = cur - 1
			} else if cur != active {
				target = cur
			} else {
				target = cur + 1
			}
		}
		if target < 0 {
			target = 0
		}
		if target >= len(starts) {
			target = len(starts) - 1
		}
	} else {
		target = active + delta
		if target < 0 {
			target = 0
		}
		if target >= len(starts) {
			target = len(starts) - 1
		}
		if target == active && !m.scrollDetached {
			return m
		}
	}

	changed := target != active || target != m.selectedRecord
	m.selectedRecord = target
	m.scrollDetached = false
	if changed {
		m.viewport.SetContent(m.renderRecordsWithHighlight())
	}
	m.viewport.SetYOffset(starts[target])
	return m
}

func (m Model) handleCopyRecord() (Model, tea.Cmd) {
	idx := m.activeRecordIndex()
	if idx < 0 || idx >= len(m.Records) {
		return m, nil
	}
	text := recordCopyText(m.Records[idx])
	if text == "" {
		return m, nil
	}
	return m, m.copyToClipboard(text)
}

func recordCopyText(rec core.TranslationRecord) string {
	if rec.Translation != "" {
		return rec.Translation
	}
	return rec.Source
}

func (m Model) handleClipboardCopied() (Model, tea.Cmd) {
	th := m.themeOr()
	if !th.CopyNoticeEnabled || th.CopyNoticeText == "" {
		return m, nil
	}
	m.copyNoticeID++
	m.copyNoticeVisible = true
	id := m.copyNoticeID
	dur := th.CopyNoticeDuration
	if dur <= 0 {
		dur = 1500 * time.Millisecond
	}
	return m, tea.Tick(dur, func(time.Time) tea.Msg {
		return copyNoticeExpiredMsg{id: id}
	})
}

func (m Model) handleDisplayText(msg core.DisplayTextMsg) (Model, tea.Cmd) {
	record := core.TranslationRecord{
		ID:         msg.RequestID,
		Source:     msg.Text,
		SourceLang: "OCR",
	}
	m.Records = append(m.Records, record)
	m.selectedRecord = len(m.Records) - 1
	m.scrollDetached = false
	m.Loading = false
	m.Error = ""
	m = m.syncInputLayout()

	return m.refreshHistory(true), nil
}

// handleTranslationStarted raises the existing Loading indicator for a
// translation initiated outside the model (the IPC handler pushing a TypeTranslate
// request into a running TUI). It mirrors the submit path in
// handleInputKeyPress: Loading is set first, then input and viewport heights are
// recalculated because fixedHeightWithoutInput counts the loading row. The
// matching TranslationResultMsg / TranslationErrorMsg clears Loading again.
func (m Model) handleTranslationStarted(msg core.TranslationStartedMsg) (Model, tea.Cmd) {
	if msg.Seq > 0 && msg.Seq <= m.activeSeq {
		return m, nil
	}
	if msg.Seq > m.activeSeq {
		m.activeSeq = msg.Seq
	}
	m.Loading = true
	m = m.syncInputLayout()
	m = m.recalcViewportHeight()
	return m, nil
}

// handleTranslationSuperseded is the no-op handler for an abandoned
// translation. Loading, Error and LastFailed belong to the newer request that
// superseded this one, so touching any of them here would corrupt its state.
func (m Model) handleTranslationSuperseded() (Model, tea.Cmd) {
	return m, nil
}

func (m Model) handleTranslationResult(msg core.TranslationResultMsg) (Model, tea.Cmd) {
	if msg.Seq > 0 && msg.Seq < m.activeSeq {
		return m, nil
	}
	if msg.Seq > m.activeSeq {
		m.activeSeq = msg.Seq
	}
	record := core.TranslationRecord{
		ID:               msg.RequestID,
		Source:           msg.Source,
		Translation:      msg.Translation,
		SourceLang:       msg.SourceLang,
		TargetLang:       msg.TargetLang,
		Provider:         msg.Provider,
		Model:            msg.Model,
		Directive:        msg.Directive,
		DirectiveIgnored: msg.DirectiveIgnored,
		DirectiveNotice:  msg.DirectiveNotice,
	}
	m.Records = append(m.Records, record)
	m.selectedRecord = len(m.Records) - 1
	m.scrollDetached = false
	m.Loading = false
	m.Error = ""
	m.LastFailed = nil
	m = m.syncInputLayout()

	m = m.refreshHistory(true)
	if msg.DirectiveIgnored {
		return m.setDirectiveNotice(msg.DirectiveNotice)
	}
	if m.directiveNotice != "" {
		m.directiveNotice = ""
		m.directiveNoticeID++
	}
	return m, nil
}

func (m Model) handleTranslationError(msg core.TranslationErrorMsg) (Model, tea.Cmd) {
	if msg.Seq > 0 && msg.Seq < m.activeSeq {
		return m, nil
	}
	if msg.Seq > m.activeSeq {
		m.activeSeq = msg.Seq
	}
	m.Loading = false
	m.Error = msg.Error
	m.LastFailed = &core.TranslationRecord{
		ID:                msg.RequestID,
		Source:            msg.Source,
		Error:             msg.Error,
		SourceLang:        msg.SourceLang,
		TargetLang:        msg.TargetLang,
		Directive:         msg.Directive,
		DefaultTargetLang: msg.DefaultTargetLang,
		Instruction:       msg.Instruction,
	}
	m = m.syncInputLayout()

	// No GotoBottom: an error does not append a record, so the current scroll
	// position stays where the user left it.
	return m.refreshHistory(false), nil
}

func (m Model) handleRetry() (Model, tea.Cmd) {
	if m.LastFailed == nil {
		return m, nil
	}
	m.Loading = true
	m.Error = ""
	m = m.recalcViewportHeight()
	last := *m.LastFailed
	return m.startPreparedTranslation(translator.TranslationRequest{
		Text:              last.Source,
		SourceLang:        last.SourceLang,
		TargetLang:        last.TargetLang,
		DefaultTargetLang: last.DefaultTargetLang,
		Instruction:       last.Instruction,
	}, last.Directive)
}

func (m Model) handleDismissError() (Model, tea.Cmd) {
	if m.Error == "" {
		return m, nil
	}
	m.Error = ""
	m = m.syncInputLayout()
	m = m.recalcViewportHeight()
	return m, nil
}

// handleClipboardError surfaces a failed clipboard write through the existing
// error panel. The selection remains owned by its component: history clears on
// release, while an input textarea keeps its Bubbles selection after copying.
func (m Model) handleClipboardError(msg clipboardErrorMsg) (Model, tea.Cmd) {
	m.Error = fmt.Sprintf("clipboard copy failed: %v", msg.err)
	m = m.syncInputLayout()
	return m.refreshHistory(false), nil
}

func (m Model) enterInputMode() (Model, tea.Cmd) {
	if m.inputMode {
		return m, nil
	}
	hadSelection := m.sel != (selection{})
	m.inputMode = true
	m.inputSelecting = false
	m.clickPressed = false
	m.clickRecord = -1
	m.sel = selection{}
	m.textArea.Reset()
	m.textArea.SetValue("")
	m.textArea.SetHeight(minInputTextAreaHeight)
	m = m.syncInputLayout()
	m.textArea.Focus()
	m = m.recalcViewportHeight()
	if hadSelection && m.ready {
		m.viewport.SetContent(m.renderRecordsWithHighlight())
	}
	return m, nil
}

func (m Model) exitInputMode() Model {
	m.inputMode = false
	m.inputSelecting = false
	m.textArea.Blur()
	m.textArea.SetValue("")
	m.textArea.SetHeight(minInputTextAreaHeight) // reset for next entry
	m = m.recalcViewportHeight()
	return m
}

// handleInputKeyPress dispatches input-mode keys with this precedence:
// copy_selection (textarea-owned binding, intercepted for OSC52) >
// cancel_input > submit_input > the textarea's own editing keys. Esc as
// cancel therefore wins over any other binding it may share; enter submits
// instead of inserting a newline while it remains bound to submit_input.
func (m Model) handleInputKeyPress(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	// textarea.CopySelection writes through atotto/clipboard. Intercept its
	// documented shortcut and use the application's OSC52-backed abstraction
	// instead, while retaining textarea's own selection state and rendering.
	if key.Matches(msg, m.textArea.KeyMap.CopySelection) {
		if !m.textArea.HasSelection() {
			return m, nil
		}
		return m, m.copyToClipboard(m.textArea.SelectedText())
	}

	if m.keyMap.Matches(msg, m.keyMap.CancelInput) {
		return m.exitInputMode(), nil
	}
	if m.keyMap.Matches(msg, m.keyMap.SubmitInput) {
		text := strings.TrimSpace(m.textArea.Value())
		if text == "" {
			return m, nil
		}
		m = m.exitInputMode()
		m.Error = ""
		m.Loading = true
		m = m.recalcViewportHeight()
		req, parsed := m.prepareTranslationRequest(text, m.sourceLang, m.targetLang, true)
		return m.startPreparedTranslation(req, parsed.RawDirective)
	}

	var cmd tea.Cmd
	m.textArea, cmd = m.textArea.Update(msg)
	// DynamicHeight may have changed textarea.Height() — recalculate
	// viewport height so the total TUI fits the terminal.
	m = m.recalcViewportHeight()
	return m, cmd
}

// handleInputPaste forwards bracketed paste supplied by the terminal (for
// example, foot's Ctrl+Shift+V) to Bubbles' textarea. The textarea owns text
// sanitization, rune-aware insertion, selection replacement, soft wrapping,
// and DynamicHeight recalculation; this path never reads the system clipboard.
func (m Model) handleInputPaste(msg tea.PasteMsg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	m.textArea, cmd = m.textArea.Update(msg)
	m = m.recalcViewportHeight()
	return m, cmd
}

// handleInputMouse routes only the input-mode interactions that have a clear
// owner. History wheel events continue to drive the history viewport; textarea
// wheel events are delegated to Bubbles' own private textarea viewport. Click
// and drag selection remain entirely inside the textarea.
func (m Model) handleInputMouse(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		mouse := msg.Mouse()
		if m.mouseInInputTextArea(mouse) {
			var cmd tea.Cmd
			m.textArea, cmd = m.textArea.Update(msg)
			return m, cmd
		}
		if m.mouseInHistoryViewport(mouse) {
			before := m.viewport.YOffset()
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			if m.viewport.YOffset() != before {
				m.scrollDetached = true
			}
			return m, cmd
		}
		return m, nil

	case tea.MouseClickMsg:
		mouse := msg.Mouse()
		if mouse.Button != tea.MouseLeft || !m.mouseInInputTextArea(mouse) {
			return m, nil
		}
		x, y := m.inputTextAreaSelectionCoordinates(mouse)
		m.textArea.BeginSelection(x, y)
		m.inputSelecting = true
		return m, nil

	case tea.MouseMotionMsg:
		if !m.inputSelecting {
			return m, nil
		}
		x, y := m.inputTextAreaSelectionCoordinates(msg.Mouse())
		m.textArea.ExtendSelection(x, y)
		return m, nil

	case tea.MouseReleaseMsg:
		mouse := msg.Mouse()
		if mouse.Button != tea.MouseLeft || !m.inputSelecting {
			return m, nil
		}
		x, y := m.inputTextAreaSelectionCoordinates(mouse)
		m.textArea.ExtendSelection(x, y)
		m.textArea.EndSelection()
		m.inputSelecting = false
		return m, nil
	}
	return m, nil
}

// inputTextAreaSelectionCoordinates maps terminal cells to the coordinates
// expected by textarea.BeginSelection and ExtendSelection. PositionAt owns
// soft-wrap and viewport-offset handling. The small grapheme-boundary adapter
// only advances an endpoint when Bubbles' rune-index mapping lands inside a
// multi-rune grapheme (for example a ZWJ emoji); it never computes byte offsets
// or reimplements wrapping.
func (m Model) inputTextAreaSelectionCoordinates(mouse tea.Mouse) (x, y int) {
	x, y = m.inputTextAreaMousePosition(mouse)
	pos := m.textArea.PositionAt(x, y)
	lines := strings.Split(m.textArea.Value(), "\n")
	if pos.Row < 0 || pos.Row >= len(lines) {
		return x, y
	}

	end := graphemeEndContaining([]rune(lines[pos.Row]), pos.Col)
	if end == pos.Col {
		return x, y
	}

	// PositionAt clamps a far-right x to the end of this visual row, so once
	// the target boundary is in the row, monotonically increasing x reaches it.
	// Bound the probe to the visible textarea width: a pathological wrapped
	// segment must not turn a malformed terminal coordinate into an unbounded
	// loop.
	for adjustedX := x; adjustedX <= m.inputPanelContentWidth(); adjustedX++ {
		adjusted := m.textArea.PositionAt(adjustedX, y)
		if adjusted.Row != pos.Row || adjusted.Col >= end {
			return adjustedX, y
		}
	}
	return x, y
}

// graphemeEndContaining returns column unchanged when it is already a
// grapheme boundary, otherwise it returns the end of the containing cluster.
func graphemeEndContaining(line []rune, column int) int {
	if column <= 0 || column >= len(line) {
		return column
	}
	for start := 0; start < len(line); {
		runeCount, _ := firstGraphemeWidthRunes(line[start:])
		if runeCount < 1 {
			runeCount = 1
		}
		end := start + runeCount
		if column == start || column == end {
			return column
		}
		if column > start && column < end {
			return end
		}
		start = end
	}
	return column
}
