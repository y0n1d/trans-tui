package tui

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/aymanbagabas/go-osc52/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/core"
)

type SelectionPoint struct {
	VisualRow int
	CellCol   int
}

type selection struct {
	selecting bool
	start     SelectionPoint
	end       SelectionPoint
}

type semanticLine struct {
	text        []rune
	recordIndex int
	selectable  bool
	// rowStart/rowEnd bound this logical line's visual rows inside the
	// model's semRows slice: rows[rowStart:rowEnd] all have LineID equal to
	// this line's index. Recording the range makes lookup by position exact
	// (two lines with identical text are still distinguishable) and turns
	// per-line rendering into a slice walk instead of a scan of every row.
	rowStart int
	rowEnd   int
}

type semanticRow struct {
	LineID     int
	StartChar  int
	EndChar    int
	ScreenX0   int
	ScreenX1   int
	Selectable bool
}

type charSpan struct {
	StartChar int
	EndChar   int
}

func (m Model) screenToSelectionPoint(x, y int) *SelectionPoint {
	if len(m.semRows) == 0 {
		return nil
	}
	vpLocalY := y - m.headerHeight()
	vpLocalX := x
	if vpLocalY < 0 || vpLocalY >= m.viewport.Height() {
		return nil
	}
	vr := vpLocalY + m.viewport.YOffset()
	if vr < 0 || vr >= len(m.semRows) {
		return nil
	}
	row := m.semRows[vr]
	if !row.Selectable {
		return nil
	}
	if vpLocalX < row.ScreenX0 || vpLocalX >= row.ScreenX1 {
		return nil
	}
	return &SelectionPoint{
		VisualRow: vr,
		CellCol:   vpLocalX - row.ScreenX0,
	}
}

func (m Model) clampDragPoint(x, y int) *SelectionPoint {
	if len(m.semRows) == 0 {
		return nil
	}
	vpLocalY := y - m.headerHeight()
	vpLocalX := x
	vr := vpLocalY + m.viewport.YOffset()
	if vr < 0 {
		vr = 0
	}
	if vr >= len(m.semRows) {
		vr = len(m.semRows) - 1
	}
	row := m.semRows[vr]
	cellCol := vpLocalX - row.ScreenX0
	if cellCol < 0 {
		cellCol = 0
	}
	maxCell := row.ScreenX1 - row.ScreenX0
	if cellCol > maxCell {
		cellCol = maxCell
	}
	return &SelectionPoint{
		VisualRow: vr,
		CellCol:   cellCol,
	}
}

// recordIndexAtScreen maps a terminal mouse coordinate inside the history
// viewport to the record spanning that visual row (border, body, or padding),
// or -1 if outside the history viewport or past all rows.
func (m Model) recordIndexAtScreen(x, y int) int {
	if len(m.Records) == 0 || len(m.semRows) == 0 {
		return -1
	}
	if x < 0 || x >= m.viewport.Width() {
		return -1
	}
	vpLocalY := y - m.headerHeight()
	if vpLocalY < 0 || vpLocalY >= m.viewport.Height() {
		return -1
	}
	vr := vpLocalY + m.viewport.YOffset()
	if vr < 0 || vr >= len(m.semRows) {
		return -1
	}
	starts := m.historyRecordStartRows()
	if len(starts) == 0 {
		return -1
	}
	return recordIndexForOffset(starts, vr)
}

// handleMouse drives history selection and click-to-select. A selection or
// active-record change only moves the highlight, so it re-renders from the
// semantic map refreshHistory built; it deliberately does not rebuild the map
// or recalculate viewport height/scroll.
func (m Model) handleMouse(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		mouse := msg.Mouse()
		if mouse.Button == tea.MouseLeft {
			recIdx := m.recordIndexAtScreen(mouse.X, mouse.Y)
			pt := m.screenToSelectionPoint(mouse.X, mouse.Y)
			if recIdx < 0 && pt == nil {
				return m, nil
			}
			if recIdx >= 0 {
				m.clickPressed = true
				m.clickRecord = recIdx
			}
			if pt != nil {
				m.sel.selecting = true
				m.sel.start = *pt
				m.sel.end = *pt
				m.viewport.SetContent(m.renderRecordsWithHighlight())
			}
			return m, nil
		}
		return m, nil

	case tea.MouseWheelMsg:
		if !m.mouseInHistoryViewport(msg.Mouse()) {
			return m, nil
		}
		before := m.viewport.YOffset()
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		if m.viewport.YOffset() != before {
			m.scrollDetached = true
		}
		return m, cmd

	case tea.MouseMotionMsg:
		if m.sel.selecting {
			mouse := msg.Mouse()
			pt := m.clampDragPoint(mouse.X, mouse.Y)
			if pt != nil {
				m.sel.end = *pt
				m.viewport.SetContent(m.renderRecordsWithHighlight())
			}
		}
		return m, nil

	case tea.MouseReleaseMsg:
		mouse := msg.Mouse()
		if mouse.Button != tea.MouseLeft {
			return m, nil
		}
		pressed := m.clickPressed
		clickedRec := m.clickRecord
		m.clickPressed = false
		m.clickRecord = -1

		if m.sel.selecting {
			m.sel.selecting = false
			pt := m.clampDragPoint(mouse.X, mouse.Y)
			if pt != nil {
				m.sel.end = *pt
			}

			// Extract before clearing the selection, because
			// extractSelectedText reads m.sel.
			text := m.extractSelectedText()
			m.sel = selection{}

			if text != "" {
				m.viewport.SetContent(m.renderRecordsWithHighlight())
				return m, m.copyToClipboard(text)
			}

			// Empty selection (plain click without dragging) selects the
			// clicked record if press and release landed on the same card.
			if pressed && clickedRec >= 0 && m.recordIndexAtScreen(mouse.X, mouse.Y) == clickedRec {
				m.selectedRecord = clickedRec
				m.scrollDetached = false
			}
			m.viewport.SetContent(m.renderRecordsWithHighlight())
			return m, nil
		}

		if pressed && clickedRec >= 0 && m.recordIndexAtScreen(mouse.X, mouse.Y) == clickedRec {
			changed := m.activeRecordIndex() != clickedRec || m.selectedRecord != clickedRec
			m.selectedRecord = clickedRec
			m.scrollDetached = false
			if changed {
				m.viewport.SetContent(m.renderRecordsWithHighlight())
			}
		}
		return m, nil
	}
	return m, nil
}

func (m Model) extractSelectedText() string {
	if m.sel.start == m.sel.end {
		return ""
	}
	s, e := m.sel.start, m.sel.end
	if s.VisualRow > e.VisualRow || (s.VisualRow == e.VisualRow && s.CellCol > e.CellCol) {
		s, e = e, s
	}
	var result []rune
	prevLineID := -1
	prevEndChar := 0
	for vi := s.VisualRow; vi <= e.VisualRow; vi++ {
		if vi >= len(m.semRows) {
			break
		}
		row := m.semRows[vi]
		if !row.Selectable {
			continue
		}
		line := m.semLines[row.LineID]
		var startRune, endRune int
		if vi == s.VisualRow && vi == e.VisualRow {
			startRune = cellColToStartCharIndex(line.text, row.StartChar, row.EndChar, s.CellCol)
			endRune = cellColToCharIndex(line.text, row.StartChar, row.EndChar, e.CellCol)
		} else if vi == s.VisualRow {
			startRune = cellColToStartCharIndex(line.text, row.StartChar, row.EndChar, s.CellCol)
			endRune = row.EndChar
		} else if vi == e.VisualRow {
			startRune = row.StartChar
			endRune = cellColToCharIndex(line.text, row.StartChar, row.EndChar, e.CellCol)
		} else {
			startRune = row.StartChar
			endRune = row.EndChar
		}
		if prevLineID >= 0 {
			if row.LineID != prevLineID {
				result = append(result, '\n')
			} else if row.StartChar > prevEndChar {
				result = append(result, '\n')
			}
		}
		if startRune < endRune && startRune >= 0 && endRune <= len(line.text) {
			result = append(result, line.text[startRune:endRune]...)
		}
		prevLineID = row.LineID
		prevEndChar = row.EndChar
	}
	return string(result)
}

// cellColToStartCharIndex maps a selection start cell column to the rune index
// of the grapheme cluster covering targetCell (floor semantics). Using floor
// for the start and cellColToCharIndex (ceiling) for the end ensures dragging
// from the right half of a wide glyph (e.g. CJK/emoji) to the left half of the
// next glyph selects the starting glyph rather than collapsing to an empty
// range and being misclassified as a click.
func cellColToStartCharIndex(text []rune, startChar, endChar, targetCell int) int {
	if startChar < 0 {
		startChar = 0
	}
	if endChar > len(text) {
		endChar = len(text)
	}
	cell := 0
	i := startChar
	for i < endChar {
		if cell >= targetCell {
			return i
		}
		n, w := firstGraphemeWidthRunes(text[i:endChar])
		if n < 1 {
			break
		}
		if cell+w > targetCell {
			return i
		}
		i += n
		cell += w
	}
	return endChar
}

func cellColToCharIndex(text []rune, startChar, endChar, targetCell int) int {
	if startChar < 0 {
		startChar = 0
	}
	if endChar > len(text) {
		endChar = len(text)
	}
	cell := 0
	i := startChar
	for i < endChar {
		if cell >= targetCell {
			return i
		}
		n, w := firstGraphemeWidthRunes(text[i:endChar])
		if n < 1 {
			break
		}
		i += n
		cell += w
	}
	return endChar
}

// firstGraphemeWidth returns the number of bytes and the display width of the
// first grapheme cluster in text. It uses the same width model as lipgloss
// (charmbracelet/x/ansi grapheme widths) so the semantic map and the renderer
// never disagree about how wide a cell sequence is.
//
// It reports BYTES, not runes, and takes a string rather than a []rune slice:
// the caller advances through the text by the returned count, and converting a
// []rune to a string per call would copy the entire remaining suffix each time
// (quadratic in the length of a long line, which is what a one-line OCR
// result is).
func firstGraphemeWidth(text string) (byteCount, width int) {
	if text == "" {
		return 0, 0
	}
	cluster, w := xansi.FirstGraphemeCluster(text, xansi.GraphemeWidth)
	if cluster == "" {
		return 0, 0
	}
	return len(cluster), w
}

// firstGraphemeWidthRunes is the []rune form for callers that index runes.
// It is only used on short slices (a single wrapped row, one input line), so
// the string conversion here is not a hot path; buildVisualRows, which walks
// whole documents, uses the byte form above.
func firstGraphemeWidthRunes(text []rune) (runeCount, width int) {
	if len(text) == 0 {
		return 0, 0
	}
	s := string(text)
	cluster, w := xansi.FirstGraphemeCluster(s, xansi.GraphemeWidth)
	if cluster == "" {
		return 0, 0
	}
	return utf8.RuneCountInString(cluster), w
}

// displayWidth returns the terminal cell width of text using the same
// grapheme-aware width model as lipgloss.
func displayWidth(text []rune) int {
	if len(text) == 0 {
		return 0
	}
	return xansi.StringWidth(string(text))
}

func (m *Model) buildSemanticMap(records []core.TranslationRecord, viewportWidth int) {
	contentWidth := viewportWidth - recordBorderPadding
	if contentWidth < 1 {
		contentWidth = 1
	}
	wrapWidth := contentWidth - 2
	if wrapWidth < 1 {
		wrapWidth = 1
	}
	leftOffset := 2

	var lines []semanticLine
	var rows []semanticRow

	addPlaceholder := func() {
		rows = append(rows, semanticRow{LineID: -1, Selectable: false})
	}

	// addLine records one logical line. leftPad/rightPad describe the
	// horizontal padding the line's render style will add inside the record
	// content area (source/translation/error use none). The padding consumes
	// render width, so the text must wrap that much earlier; otherwise
	// lipgloss would wrap the padded line into an extra visual row the
	// semantic map does not know about, shifting every subsequent row.
	addLine := func(recordIndex int, text string, selectable bool, leftPad, rightPad int) {
		runes := []rune(sanitizeDisplay(text))
		lineID := len(lines)
		lineWrap := wrapWidth - leftPad - rightPad
		if lineWrap < 1 {
			lineWrap = 1
		}
		vrows := buildVisualRows(runes, lineWrap)
		if len(vrows) == 0 {
			// Lip Gloss still renders one empty body line inside the card for
			// an empty string, so keep one semantic row to preserve alignment.
			vrows = []charSpan{{StartChar: 0, EndChar: 0}}
		}
		rowStart := len(rows)
		for _, vr := range vrows {
			cellWidth := displayWidth(runes[vr.StartChar:vr.EndChar])
			rows = append(rows, semanticRow{
				LineID:     lineID,
				StartChar:  vr.StartChar,
				EndChar:    vr.EndChar,
				ScreenX0:   leftOffset + leftPad,
				ScreenX1:   leftOffset + leftPad + cellWidth,
				Selectable: selectable,
			})
		}
		lines = append(lines, semanticLine{
			text:        runes,
			recordIndex: recordIndex,
			selectable:  selectable,
			rowStart:    rowStart,
			rowEnd:      len(rows),
		})
	}

	lineStart := make([]int, len(records))
	for i, rec := range records {
		addPlaceholder() // record top border
		lineStart[i] = len(lines)
		addLine(i, rec.Source, true, 0, 0)
		if rec.Error != "" {
			addLine(i, fmt.Sprintf("Error: %s", rec.Error), true, 0, 0)
		} else if rec.Translation != "" {
			addLine(i, rec.Translation, true, 0, 0)
		}
		// Provider/model metadata is rendered in the bottom border, not
		// as a body line, so it is excluded from semantic selection.
		addPlaceholder() // record bottom border
	}

	m.semLines = lines
	m.semRows = rows
	m.semRecordLineStart = lineStart
}

// needsSanitizeDisplay reports whether text contains any characters that
// sanitizeDisplay must transform or strip: ANSI escape prefixes (ESC or 8-bit
// C1 bytes), carriage returns, tabs, or non-printable C0/DEL/C1 control
// characters.
func needsSanitizeDisplay(text string) bool {
	for i := 0; i < len(text); i++ {
		b := text[i]
		if (b < 0x20 && b != '\n') || b == 0x7f {
			return true
		}
		if b >= 0x80 {
			r, size := utf8.DecodeRuneInString(text[i:])
			if (r == utf8.RuneError && size == 1) || (r >= 0x80 && r <= 0x9f) {
				return true
			}
			i += size - 1
		}
	}
	return false
}

func isNonPrintableControl(r rune) bool {
	return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// sanitizeDisplay normalizes text before it is measured, wrapped and rendered.
// buildSemanticMap and renderRecordHighlighted must both call this so the
// semantic row layout and the rendered layout stay in the same coordinate
// system. It:
//   - strips ANSI escape sequences (CSI/SGR/OSC/DCS/8-bit C1) so grapheme
//     wrapping and width measurement agree with Lip Gloss and the terminal,
//   - converts CRLF and lone CR to LF (a bare '\r' inside a bordered line
//     makes the terminal return to column 0 and overwrite the border),
//   - strips remaining non-printable C0/DEL/C1 control characters,
//   - expands tabs to spaces so the semantic map, lipgloss and the terminal
//     agree on tab width.
func sanitizeDisplay(text string) string {
	if !needsSanitizeDisplay(text) {
		return text
	}

	// Strip ANSI escape sequences before removing C0/C1 controls so sequence
	// parameters and terminators (such as ESC, BEL, or 8-bit CSI) are removed
	// as a whole rather than leaving literal parameter fragments behind.
	text = xansi.Strip(text)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	// Strip remaining non-printable C0/DEL/C1 control characters before tab
	// expansion so grapheme boundaries and tab stops match the rendered text.
	var cleaned strings.Builder
	cleaned.Grow(len(text))
	for _, r := range text {
		if isNonPrintableControl(r) {
			continue
		}
		cleaned.WriteRune(r)
	}
	text = cleaned.String()

	if !strings.ContainsRune(text, '\t') {
		return text
	}

	var b strings.Builder
	b.Grow(len(text))
	col := 0
	rest := text
	for len(rest) > 0 {
		switch rest[0] {
		case '\n':
			b.WriteByte('\n')
			rest = rest[1:]
			col = 0
		case '\t':
			n := 8 - (col % 8)
			b.WriteString(strings.Repeat(" ", n))
			rest = rest[1:]
			col += n
		default:
			// Advance by whole grapheme clusters and measure them with the
			// same width model as everything else here (and as lipgloss).
			// Per-rune widths would count a ZWJ emoji as its parts and shift
			// the tab stops, misaligning the semantic map against the render.
			cluster, w := xansi.FirstGraphemeCluster(rest, xansi.GraphemeWidth)
			b.WriteString(cluster)
			rest = rest[len(cluster):]
			col += w
		}
	}
	return b.String()
}

func buildVisualRows(text []rune, cellWidth int) []charSpan {
	if len(text) == 0 {
		return nil
	}
	// Convert once. Slicing text[pos:] per cluster and calling string() on it
	// copies the whole remaining suffix, making a long single line quadratic —
	// and a one-line OCR result thousands of cells long is the normal case.
	s := string(text)
	// UTF-8 byte offset -> rune index, only when the text is not pure ASCII.
	// For ASCII (the common case) byteOffset == runeIndex and the map stays nil.
	var byteToRune []int
	if len(s) != len(text) {
		byteToRune = make([]int, len(s)+1)
		ri := 0
		for bi := range s {
			byteToRune[bi] = ri
			ri++
		}
		byteToRune[len(s)] = len(text)
	}
	runeAt := func(byteOff int) int {
		if byteToRune == nil {
			return byteOff
		}
		return byteToRune[byteOff]
	}

	runes := len(text)
	var rows []charSpan
	pos := 0 // byte offset
	cell := 0
	lineStart := 0 // rune index

	for pos < len(s) {
		if s[pos] == '\n' {
			rows = append(rows, charSpan{lineStart, runeAt(pos)})
			pos++
			lineStart = runeAt(pos)
			cell = 0
			continue
		}

		// Advance by whole grapheme clusters, not runes. Splitting inside a
		// cluster (for example a regional-indicator flag) changes its measured
		// width and would let lipgloss wrap a row the semantic map thought fit.
		n, w := firstGraphemeWidth(s[pos:])
		if n < 1 {
			n = 1
		}
		end := pos + n
		if end > len(s) {
			end = len(s)
		}

		if cell+w > cellWidth && lineStart < runeAt(pos) {
			rows = append(rows, charSpan{lineStart, runeAt(pos)})
			lineStart = runeAt(pos)
			cell = 0
		}

		cell += w
		pos = end
	}

	if lineStart < runes {
		rows = append(rows, charSpan{lineStart, runes})
	} else if runes > 0 && text[runes-1] == '\n' {
		// A trailing newline denotes a final empty line; emit it so the
		// semantic map, the renderer and extraction agree on the row count.
		rows = append(rows, charSpan{runes, runes})
	}
	return rows
}

// clipboardWrite writes text to the system clipboard and reports whether the
// write succeeded. It is stored on Model so tests can inject a fake writer
// instead of touching the real clipboard.
type clipboardWrite func(text string) error

// clipboardErrorMsg is emitted when a clipboard write fails so the UI can
// surface it without blocking the selection lifecycle.
type clipboardErrorMsg struct{ err error }

// clipboardCopiedMsg is emitted when a clipboard write succeeds so the UI can
// show a brief copy-success notice.
type clipboardCopiedMsg struct{}

// copyNoticeExpiredMsg hides the copy notice when its timer fires if no newer
// copy has bumped copyNoticeID.
type copyNoticeExpiredMsg struct{ id int }

// osc52ClipboardWrite is the production clipboard writer. It emits an OSC 52
// sequence on stderr, which the terminal turns into a clipboard write.
func osc52ClipboardWrite(text string) error {
	_, err := fmt.Fprint(os.Stderr, osc52.New(text).String())
	return err
}

// copyToClipboard returns a command that writes text with the injected
// clipboard writer, falling back to OSC 52 when none is set.
func (m Model) copyToClipboard(text string) tea.Cmd {
	write := m.clipboard
	if write == nil {
		write = osc52ClipboardWrite
	}
	return func() tea.Msg {
		if err := write(text); err != nil {
			return clipboardErrorMsg{err: err}
		}
		return clipboardCopiedMsg{}
	}
}

func (m Model) isRowInSelection(vi int) bool {
	if m.sel.start == m.sel.end && !m.sel.selecting {
		return false
	}
	s, e := m.sel.start, m.sel.end
	if s.VisualRow > e.VisualRow || (s.VisualRow == e.VisualRow && s.CellCol > e.CellCol) {
		s, e = e, s
	}
	return vi >= s.VisualRow && vi <= e.VisualRow
}

func (m Model) rowSelectionCellRange(vi int) (startCell, endCell int) {
	s, e := m.sel.start, m.sel.end
	if s.VisualRow > e.VisualRow || (s.VisualRow == e.VisualRow && s.CellCol > e.CellCol) {
		s, e = e, s
	}
	if vi < 0 || vi >= len(m.semRows) {
		return 0, 0
	}
	row := m.semRows[vi]
	contentWidth := row.ScreenX1 - row.ScreenX0
	if vi == s.VisualRow && vi == e.VisualRow {
		if s.CellCol == e.CellCol {
			return s.CellCol, s.CellCol + 1
		}
		return s.CellCol, e.CellCol
	} else if vi == s.VisualRow {
		return s.CellCol, contentWidth
	} else if vi == e.VisualRow {
		return 0, e.CellCol
	}
	return 0, contentWidth
}

// renderRecordsWithHighlight renders the history cards with the current
// selection highlight. It is a pure render over the authoritative semantic
// map built by refreshHistory; it never builds a second map of its own, so
// selection and rendering always read the same rows.
func (m Model) renderRecordsWithHighlight() string {
	if len(m.Records) == 0 {
		return m.themeOr().StatusBar.Render("No translations yet. Type text to translate.")
	}
	w := m.historyContentWidth()

	var records []string
	for i, record := range m.Records {
		records = append(records, m.renderRecordHighlighted(record, w, i))
	}
	return lipgloss.JoinVertical(lipgloss.Left, records...)
}

func (m Model) renderRecordHighlighted(record core.TranslationRecord, viewportWidth, recordIndex int) string {
	if viewportWidth < 1 {
		viewportWidth = 1
	}
	th := m.themeOr()
	recStyle := th.Record
	srcStyle := th.Source
	transStyle := th.Translation
	errStyle := th.Error
	if recordIndex == m.activeRecordIndex() {
		recStyle = th.ActiveRecord
		srcStyle = th.ActiveSource
		transStyle = th.ActiveTranslation
		errStyle = th.ActiveError
	}
	style := recStyle.Width(viewportWidth)

	// Build the top border line with the language label embedded.
	// The top border must match the full outer card width (viewportWidth),
	// not contentWidth, because the border characters themselves occupy
	// the outer edge of the card.
	topBorder := m.renderTopBorderLine(record, viewportWidth, recStyle)

	// Body lines are addressed by position within the record, not by their
	// text: buildSemanticMap appends source first and then (at most) one of
	// error/translation, so the ordinal is authoritative. Matching on text
	// would confuse a record whose translation equals its source.
	var parts []string

	srcContent := sanitizeDisplay(record.Source)
	parts = append(parts, m.renderRecordLineAt(recordIndex, 0, srcContent, srcStyle))

	if record.Error != "" {
		errContent := sanitizeDisplay(fmt.Sprintf("Error: %s", record.Error))
		parts = append(parts, m.renderRecordLineAt(recordIndex, 1, errContent, errStyle))
	} else if record.Translation != "" {
		transContent := sanitizeDisplay(record.Translation)
		parts = append(parts, m.renderRecordLineAt(recordIndex, 1, transContent, transStyle))
	}

	// Join with "\n" instead of lipgloss.JoinVertical so shorter lines are not
	// padded with unstyled spaces before th.Record renders; th.Record.Width
	// then pads every row uniformly with Record's own background.
	content := strings.Join(parts, "\n")
	bordered := style.Render(content)

	// Replace the standard top and bottom borders with custom ones that
	// embed the language label (top) and model name (bottom-right).
	lines := strings.Split(bordered, "\n")
	if len(lines) > 0 {
		lines[0] = topBorder
	}
	if len(lines) > 1 {
		lines[len(lines)-1] = m.renderBottomBorderLine(record, viewportWidth, recStyle)
	}
	return strings.Join(lines, "\n")
}

// renderTopBorderLine builds the top border line of a card with the language
// label embedded in it. For example: ┌────[en] → [ja]────┐
// The label is placed after the top-left corner, with horizontal border
// characters filling the remaining space.
// outerWidth is the full display width of the card including border characters
// (i.e. viewportWidth, NOT contentWidth).
func (m Model) renderTopBorderLine(record core.TranslationRecord, outerWidth int, recStyle lipgloss.Style) string {
	borders := recStyle.GetBorderStyle()
	leftChar := borders.TopLeft
	rightChar := borders.TopRight
	horizChar := borders.Top

	var baseLabel string
	if record.TargetLang == "" && record.SourceLang != "" {
		baseLabel = fmt.Sprintf("[%s]", record.SourceLang)
	} else {
		baseLabel = fmt.Sprintf("[%s] → [%s]", record.SourceLang, record.TargetLang)
	}

	// Available space between the corner characters.
	avail := outerWidth
	if avail < 2 {
		avail = 2
	}
	dashCount := avail - 2 // subtract left and right corner chars
	if dashCount < 0 {
		dashCount = 0
	}

	displayDirective := record.Directive
	if displayDirective != "" {
		if parsedTarget, parsedInst := core.ParseDirectiveBody(displayDirective); parsedTarget != "" && strings.EqualFold(parsedTarget, record.TargetLang) {
			displayDirective = parsedInst
		}
	}
	label := buildTopBorderLabel(baseLabel, displayDirective, record.DirectiveIgnored, dashCount)
	labelWidth := xansi.StringWidth(label)

	borderTextStyle := recordBorderTextStyle(recStyle)

	if labelWidth+2 > avail {
		// Label doesn't fit even with minimum one dash on each side.
		return borderTextStyle.Render(string(leftChar) +
			strings.Repeat(string(horizChar), dashCount) +
			string(rightChar))
	}

	leftDashes := (dashCount - labelWidth) / 2
	rightDashes := dashCount - labelWidth - leftDashes
	if leftDashes < 0 {
		leftDashes = 0
	}
	if rightDashes < 0 {
		rightDashes = 0
	}

	return borderTextStyle.Render(string(leftChar) +
		strings.Repeat(string(horizChar), leftDashes) +
		label +
		strings.Repeat(string(horizChar), rightDashes) +
		string(rightChar))
}

// buildTopBorderLabel formats the card top-border label, preserving baseLabel
// byte-identically when directive is empty. When directive is non-empty, it
// appends " · <directive>" (and " (ignored)" if ignored), truncating the
// directive text cleanly to fit within maxWidth while keeping the language
// pair visible.
func buildTopBorderLabel(baseLabel, directive string, ignored bool, maxWidth int) string {
	if directive == "" {
		return baseLabel
	}
	dir := sanitizeSingleLine(directive)
	if dir == "" {
		return baseLabel
	}

	baseW := xansi.StringWidth(baseLabel)
	if baseW > maxWidth {
		return baseLabel
	}

	const sep = " · "
	sepW := xansi.StringWidth(sep)
	suffix := ""
	suffixW := 0
	if ignored {
		suffix = " (ignored)"
		suffixW = xansi.StringWidth(suffix)
	}

	full := baseLabel + sep + dir + suffix
	if xansi.StringWidth(full) <= maxWidth {
		return full
	}

	// Prefer leaving at least one horizontal border dash on each side when
	// truncating so the border frame stays visually balanced; fall back to
	// full maxWidth when tight.
	budget := maxWidth - 2
	availDir := budget - baseW - sepW - suffixW
	if availDir < 2 {
		budget = maxWidth
		availDir = budget - baseW - sepW - suffixW
	}

	if availDir >= 2 {
		truncDir := strings.TrimSpace(xansi.Truncate(dir, availDir, "…"))
		if truncDir != "" && truncDir != "…" {
			candidate := baseLabel + sep + truncDir + suffix
			if xansi.StringWidth(candidate) <= maxWidth {
				return candidate
			}
		}
	}

	if ignored && baseW+suffixW <= maxWidth {
		return baseLabel + suffix
	}
	return baseLabel
}

// renderBottomBorderLine builds the bottom border line of a card with the
// model name right-aligned. For example: └──────── Qwen2.5-7B-Instruct─┘
// If no model metadata is present, renders a plain bottom border.
func (m Model) renderBottomBorderLine(record core.TranslationRecord, outerWidth int, recStyle lipgloss.Style) string {
	borders := recStyle.GetBorderStyle()
	leftChar := borders.BottomLeft
	rightChar := borders.BottomRight
	horizChar := borders.Bottom

	label := modelDisplayName(record.Provider, record.Model)
	labelWidth := xansi.StringWidth(label)

	avail := outerWidth
	if avail < 2 {
		avail = 2
	}
	dashCount := avail - 2
	if dashCount < 0 {
		dashCount = 0
	}

	borderTextStyle := recordBorderTextStyle(recStyle)

	if label == "" || labelWidth+2 > avail {
		// No label or label doesn't fit: plain border.
		return borderTextStyle.Render(string(leftChar) +
			strings.Repeat(string(horizChar), dashCount) +
			string(rightChar))
	}

	leftDashes := dashCount - labelWidth
	if leftDashes < 0 {
		leftDashes = 0
	}

	borderText := string(leftChar) +
		strings.Repeat(string(horizChar), leftDashes) +
		label +
		string(rightChar)

	return borderTextStyle.Render(borderText)
}

// styleBackground returns s's explicit background color, or nil when unset
// (nil or lipgloss.NoColor).
func styleBackground(s lipgloss.Style) color.Color {
	bg := s.GetBackground()
	if bg == nil {
		return nil
	}
	if _, unset := bg.(lipgloss.NoColor); unset {
		return nil
	}
	return bg
}

// recordBorderTextStyle constructs the style for custom top/bottom borders,
// preserving the record's background when explicitly configured while avoiding
// emitting any background color in transparent mode.
func recordBorderTextStyle(recStyle lipgloss.Style) lipgloss.Style {
	style := lipgloss.NewStyle().Foreground(recStyle.GetBorderTopForeground())
	if bg := styleBackground(recStyle); bg != nil {
		style = style.Background(bg)
	}
	return style
}

// modelDisplayName extracts the display name from a model path by taking the
// last path segment. For example "openai-compatible/Qwen/Qwen2.5-7B-Instruct"
// becomes "Qwen2.5-7B-Instruct". If the model string is empty, returns "".
func modelDisplayName(provider, model string) string {
	if model == "" {
		return ""
	}
	if i := strings.LastIndex(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

// renderRecordLineAt renders the bodyLine-th logical line of a record, split
// into the visual rows recorded in the semantic map, applying the current
// selection highlight to each row.
//
// The line and its row range are looked up by position: the semantic map lays
// records out in a fixed order (source, then error or translation), so the
// ordinal identifies the line unambiguously. Rendering therefore touches only
// this line's own rows — rows[line.rowStart:line.rowEnd] — instead of scanning
// every visual row of every record on each mouse-move frame.
func (m Model) renderRecordLineAt(recordIndex, bodyLine int, content string, baseStyle lipgloss.Style) string {
	lineID, ok := m.semanticLineIDAt(recordIndex, bodyLine)
	if !ok {
		return baseStyle.Render(content)
	}
	line := m.semLines[lineID]
	var parts []string
	for vi := line.rowStart; vi < line.rowEnd; vi++ {
		row := m.semRows[vi]
		rowRunes := line.text[row.StartChar:row.EndChar]
		if !row.Selectable || !m.isRowInSelection(vi) {
			parts = append(parts, baseStyle.Render(string(rowRunes)))
			continue
		}
		startCell, endCell := m.rowSelectionCellRange(vi)
		startRune := cellColToStartCharIndex(line.text, row.StartChar, row.EndChar, startCell) - row.StartChar
		endRune := cellColToCharIndex(line.text, row.StartChar, row.EndChar, endCell) - row.StartChar
		if startRune < 0 {
			startRune = 0
		}
		if endRune > len(rowRunes) {
			endRune = len(rowRunes)
		}
		if startRune >= endRune {
			parts = append(parts, baseStyle.Render(string(rowRunes)))
			continue
		}
		parts = append(parts,
			baseStyle.Render(string(rowRunes[:startRune]))+
				m.themeOr().Selection.Render(string(rowRunes[startRune:endRune]))+
				baseStyle.Render(string(rowRunes[endRune:])))
	}
	return strings.Join(parts, "\n")
}

// semanticLineIDAt returns the semantic line for the bodyLine-th rendered line
// of a record. buildSemanticMap stores each record's body lines consecutively
// (semRecordLineStart holds the first one) and records their count, so the
// lookup is an index computation — no text comparison and no scan.
func (m Model) semanticLineIDAt(recordIndex, bodyLine int) (int, bool) {
	if recordIndex < 0 || recordIndex >= len(m.semRecordLineStart) || bodyLine < 0 {
		return 0, false
	}
	first := m.semRecordLineStart[recordIndex]
	// Body lines run until the next record's start (or the end of the map);
	// the source line always exists, so the count is at least one.
	next := len(m.semLines)
	if recordIndex+1 < len(m.semRecordLineStart) {
		next = m.semRecordLineStart[recordIndex+1]
	}
	if first+bodyLine >= next || first+bodyLine >= len(m.semLines) {
		return 0, false
	}
	return first + bodyLine, true
}
