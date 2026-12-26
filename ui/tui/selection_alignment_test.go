package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/y0n1d/trans-tui/internal/core"
)

// alignmentInputs covers the cases that historically broke the semantic map:
// hard newlines, empty lines, trailing newlines, auto-wrap, CJK, tabs, CRLF
// and provider rows.
var alignmentInputs = []struct {
	name string
	rec  core.TranslationRecord
}{
	{"no newline", core.TranslationRecord{SourceLang: "en", Source: "Hello World", TargetLang: "zh", Translation: "你好世界"}},
	{"hard newlines", core.TranslationRecord{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "zh", Translation: "A\nB\nC\nD"}},
	{"empty middle line", core.TranslationRecord{SourceLang: "en", Source: "a\n\nb", TargetLang: "zh", Translation: "x\ny"}},
	{"only newline", core.TranslationRecord{SourceLang: "en", Source: "\n", TargetLang: "zh", Translation: "A"}},
	{"double newline", core.TranslationRecord{SourceLang: "en", Source: "\n\n", TargetLang: "zh", Translation: "A"}},
	{"trailing newline", core.TranslationRecord{SourceLang: "en", Source: "line1\n", TargetLang: "zh", Translation: "A"}},
	{"leading newline", core.TranslationRecord{SourceLang: "en", Source: "\nline2", TargetLang: "zh", Translation: "A"}},
	{"newline and wrap", core.TranslationRecord{SourceLang: "en", Source: "very long line that wraps many times indeed yes\nsecond line", TargetLang: "zh", Translation: "first wrapped translation line that is also long"}},
	{"cjk newlines", core.TranslationRecord{SourceLang: "zh", Source: "中文第一行\n中文第二行\n中文第三行", TargetLang: "en", Translation: "first\nsecond\nthird"}},
	{"tabs", core.TranslationRecord{SourceLang: "en", Source: "tab\there and more\nnext\tline", TargetLang: "zh", Translation: "A\tB"}},
	{"crlf", core.TranslationRecord{SourceLang: "en", Source: "line1\r\nline2\r\nline3\r\nline4", TargetLang: "zh", Translation: "A\r\nB\r\nC\r\nD"}},
	{"provider", core.TranslationRecord{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "zh", Translation: "A\nB\nC\nD", Provider: "openai-compatible", Model: "deepseek-chat"}},
	{"error", core.TranslationRecord{SourceLang: "en", Source: "line1\nline2", Error: "network timeout while contacting the upstream provider"}},
	{"emoji zwj", core.TranslationRecord{SourceLang: "en", Source: "family 👨‍👩‍👧‍👦 here\nnext 🚀 line", TargetLang: "zh", Translation: "emoji 🎉 translation"}},
	{"flag", core.TranslationRecord{SourceLang: "en", Source: "flag 🇨🇳 test line\nnext flag 🇯🇵", TargetLang: "zh", Translation: "A\nB"}},
	{"combining", core.TranslationRecord{SourceLang: "en", Source: "cafe\u0301 line with accents\nnext", TargetLang: "zh", Translation: "A\nB"}},
	{"ansi sgr", core.TranslationRecord{SourceLang: "en", Source: "\x1b[31;1mred bold\x1b[0m plain\n\x1b[38;5;208morange\x1b[0m", TargetLang: "zh", Translation: "\x1b[32m你好\x1b[0m世界"}},
	{"ansi osc and controls", core.TranslationRecord{SourceLang: "en", Source: "\x1b]8;;https://example.com\x07click\x1b]8;;\x07\x00\x07\x08\x7f\u0085\u009b\tcol", TargetLang: "zh", Translation: "\x1b]52;c;aGVsbG8=\x07安全\x1b[2J文本"}},
	{"ansi error", core.TranslationRecord{SourceLang: "en", Source: "\x1b[33mquery\x1b[0m", Error: "\x1b[31mupstream\x1b[0m\x07 error\x00 detail"}},
}

var alignmentWidths = []int{8, 10, 12, 15, 20, 24, 30, 40, 60, 80}

// TestSemanticRowsMatchRenderedRows asserts the fundamental invariant:
//
//	semantic row count == rendered visual row count
//
// for every input and viewport width. This is what guarantees that mouse Y
// maps to the same line the user sees.
func TestSemanticRowsMatchRenderedRows(t *testing.T) {
	for _, in := range alignmentInputs {
		for _, w := range alignmentWidths {
			model := Model{viewport: viewportForTest(w, 60)}
			model.Records = []core.TranslationRecord{in.rec}
			model.buildSemanticMap(model.Records, w)

			rendered := model.renderRecordHighlighted(in.rec, w, 0)
			if got := lipgloss.Height(rendered); got != len(model.semRows) {
				t.Errorf("%s w=%d: rendered rows=%d != semRows=%d", in.name, w, got, len(model.semRows))
			}
			full := model.renderRecordsWithHighlight()
			if got := lipgloss.Height(full); got != len(model.semRows) {
				t.Errorf("%s w=%d: full rendered rows=%d != semRows=%d", in.name, w, got, len(model.semRows))
			}
			for i, line := range strings.Split(full, "\n") {
				if lw := lipgloss.Width(line); lw > w {
					t.Errorf("%s w=%d: line %d width %d overflows viewport", in.name, w, i, lw)
				}
			}
		}
	}
}

// TestSemanticRowsMatchRenderedRowsMultiRecord guards the accumulating-offset
// failure: a mismatch in an earlier record (for example a wrapped provider
// row) must not shift the rows of later records.
func TestSemanticRowsMatchRenderedRowsMultiRecord(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "zh", Translation: "A\nB\nC\nD", Provider: "openai-compatible", Model: "deepseek-chat"},
		{SourceLang: "zh", Source: "中文第一行\n中文第二行\n中文第三行", TargetLang: "en", Translation: "first\nsecond\nthird", Provider: "openai-compatible", Model: "deepseek-chat"},
		{SourceLang: "en", Source: "a\n\nb", TargetLang: "zh", Translation: "x\ny", Provider: "p", Model: "m"},
	}
	for _, w := range alignmentWidths {
		model := Model{viewport: viewportForTest(w, 60)}
		model.Records = append([]core.TranslationRecord(nil), records...)
		model.buildSemanticMap(model.Records, w)
		rendered := model.renderRecordsWithHighlight()
		if got := lipgloss.Height(rendered); got != len(model.semRows) {
			t.Errorf("w=%d: rendered rows=%d != semRows=%d", w, got, len(model.semRows))
		}
	}
}

// TestSelectionHighlightLandsOnSamePhysicalRow verifies that selecting a
// semantic row highlights exactly that physical rendered line for every
// selectable row, including newline, wrap and multi-record layouts.
func TestSelectionHighlightLandsOnSamePhysicalRow(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "zh", Translation: "A\nB\nC\nD", Provider: "openai-compatible", Model: "deepseek-chat"},
		{SourceLang: "en", Source: "a\n\nb", TargetLang: "zh", Translation: "x\ny"},
	}
	for _, w := range []int{12, 20, 30, 40, 80} {
		model := Model{viewport: viewportForTest(w, 60)}
		model.Records = append([]core.TranslationRecord(nil), records...)
		model.buildSemanticMap(model.Records, w)

		base := strings.Split(model.renderRecordsWithHighlight(), "\n")
		for vi, row := range model.semRows {
			if !row.Selectable || row.ScreenX1 <= row.ScreenX0 {
				continue
			}
			selected := model
			selected.sel = selection{
				selecting: true,
				start:     SelectionPoint{VisualRow: vi, CellCol: 0},
				end:       SelectionPoint{VisualRow: vi, CellCol: 1},
			}
			changed := strings.Split(selected.renderRecordsWithHighlight(), "\n")
			hit := -1
			for i := range base {
				if i < len(changed) && base[i] != changed[i] {
					if hit >= 0 {
						hit = -2
						break
					}
					hit = i
				}
			}
			if hit != vi {
				t.Errorf("w=%d: selecting semRow %d highlighted physical row %d", w, vi, hit)
			}
		}
	}
}

// TestExtractSelectedTextRoundTripsSource selects the whole source of a record
// and asserts it equals the (sanitized) "[lang] source" text, across hard
// newlines, empty lines and auto-wrap.
func TestExtractSelectedTextRoundTripsSource(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "en", Source: "line1\nline2\nline3\nline4"},
		{SourceLang: "en", Source: "a\n\nb"},
		{SourceLang: "en", Source: "very long line that wraps many times indeed yes\nsecond line"},
		{SourceLang: "zh", Source: "中文第一行\n中文第二行\n中文第三行"},
		{SourceLang: "en", Source: "line1\n"},
		{SourceLang: "en", Source: "\nline2"},
	}
	for _, rec := range records {
		for _, w := range alignmentWidths {
			rec.TargetLang = "zh"
			rec.Translation = "A\nB"
			model := Model{viewport: viewportForTest(w, 60)}
			model.Records = []core.TranslationRecord{rec}
			model.buildSemanticMap(model.Records, w)

			first, last := -1, -1
			for i, r := range model.semRows {
				if r.Selectable && r.LineID == 0 {
					if first < 0 {
						first = i
					}
					last = i
				}
			}
			if first < 0 {
				t.Fatalf("w=%d src=%q: no source rows", w, rec.Source)
			}
			lastRow := model.semRows[last]
			model.sel = selection{
				selecting: true,
				start:     SelectionPoint{VisualRow: first, CellCol: 0},
				end:       SelectionPoint{VisualRow: last, CellCol: lastRow.ScreenX1 - lastRow.ScreenX0},
			}
			got := model.extractSelectedText()
			want := sanitizeDisplay(rec.Source)
			if got != want {
				t.Errorf("w=%d src=%q: extract = %q, want %q", w, rec.Source, got, want)
			}
		}
	}
}

func TestSanitizeDisplay(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain", "plain"},
		{"a\r\nb", "a\nb"},
		{"a\rb", "a\nb"},
		{"a\tb", "a       b"},                // tab advances to column 8
		{"12345678\tx", "12345678        x"}, // full tab stop
		{"a\tb\nc\td", "a       b\nc       d"},
		{"中文\tx", "中文    x"}, // CJK counts as 2 cells
		{"\x1b[31mred\x1b[0m", "red"},
		{"\x1b[1;38;5;208mstyled\x1b[0m text", "styled text"},
		{"\x1b]8;;https://example.com\x07link\x1b]8;;\x07", "link"},
		{"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"\x1b]52;c;aGVsbG8=\x07safe", "safe"},
		{"\x9b31m8bit\x9b0m", "8bit"},
		{"a\x00\x07\x08\x0b\x0c\x1f\x7fb", "ab"},
		{"c1\u0080\u0085\u009b\u009fend", "c1end"},
		{"\x1b[32m中文\x1b[0m\t\x1b[33mx\x1b[0m\r\nnext", "中文    x\nnext"},
	}
	for _, tc := range cases {
		if got := sanitizeDisplay(tc.in); got != tc.want {
			t.Errorf("sanitizeDisplay(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestANSITextAlignedBordersAndMouseDragSelection(t *testing.T) {
	const width = 50
	rec := &clipboardRecorder{}
	records := []core.TranslationRecord{
		{
			SourceLang:  "en",
			Source:      "\x1b[31;1mHello\x1b[0m \x1b]8;;https://example.com\x07World\x1b]8;;\x07\x07",
			TargetLang:  "zh",
			Translation: "\x1b[32m你好\x1b[0m\x00\x7f\u0085世界",
		},
		{
			SourceLang: "en",
			Source:     "\x1b[33mRequest\x1b[0m",
			Error:      "\x1b[31mtimeout\x1b[0m\x08 failed",
		},
	}
	model := clipboardModel(rec, records, width)

	rendered := model.renderRecordsWithHighlight()
	lines := strings.Split(rendered, "\n")
	if len(lines) != len(model.semRows) {
		t.Fatalf("rendered rows (%d) != semRows (%d):\n%s", len(lines), len(model.semRows), rendered)
	}
	for i, line := range lines {
		if gotW := lipgloss.Width(line); gotW != width {
			t.Errorf("line %d width = %d, want %d (border misaligned): %q", i, gotW, width, line)
		}
	}

	// Select "World" from record 0's source line ("Hello World" after ANSI/C0 strip).
	srcLineID, ok := model.semanticLineIDAt(0, 0)
	if !ok {
		t.Fatal("missing source line")
	}
	srcRowIdx := model.semLines[srcLineID].rowStart
	srcRow := model.semRows[srcRowIdx]
	_, _ = dragSelect(t, model, srcRow.ScreenX0+6, srcRowIdx+1, srcRow.ScreenX0+11, srcRowIdx+1)
	if len(rec.writes) != 1 || rec.writes[0] != "World" {
		t.Fatalf("ANSI source drag copied = %q, want [World]", rec.writes)
	}

	// Select "你好" from record 0's translation line ("你好世界" after ANSI/control strip).
	transLineID, ok := model.semanticLineIDAt(0, 1)
	if !ok {
		t.Fatal("missing translation line")
	}
	transRowIdx := model.semLines[transLineID].rowStart
	transRow := model.semRows[transRowIdx]
	_, _ = dragSelect(t, model, transRow.ScreenX0, transRowIdx+1, transRow.ScreenX0+4, transRowIdx+1)
	if len(rec.writes) != 2 || rec.writes[1] != "你好" {
		t.Fatalf("ANSI translation drag copied = %q, want [你好]", rec.writes)
	}

	// Select "timeout" from record 1's error line ("Error: timeout failed" after strip).
	errLineID, ok := model.semanticLineIDAt(1, 1)
	if !ok {
		t.Fatal("missing error line")
	}
	errRowIdx := model.semLines[errLineID].rowStart
	errRow := model.semRows[errRowIdx]
	_, _ = dragSelect(t, model, errRow.ScreenX0+7, errRowIdx+1, errRow.ScreenX0+14, errRowIdx+1)
	if len(rec.writes) != 3 || rec.writes[2] != "timeout" {
		t.Fatalf("ANSI error drag copied = %q, want [timeout]", rec.writes)
	}
}

func TestBuildVisualRows_TrailingNewline(t *testing.T) {
	rows := buildVisualRows([]rune("line1\n"), 80)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows for trailing newline, got %d", len(rows))
	}
	if string([]rune("line1\n")[rows[0].StartChar:rows[0].EndChar]) != "line1" {
		t.Errorf("row 0 = %q, want %q", string([]rune("line1\n")[rows[0].StartChar:rows[0].EndChar]), "line1")
	}
	if rows[1].StartChar != rows[1].EndChar {
		t.Errorf("row 1 should be empty, got [%d,%d)", rows[1].StartChar, rows[1].EndChar)
	}
}

func TestEmptySourceSemanticRowAlignment(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "OCR", Source: ""},
		{SourceLang: "en", TargetLang: "ja", Source: "Second", Translation: "二番目"},
	}
	model := Model{
		viewport: viewportForTest(60, 20),
		Records:  records,
	}
	model.buildSemanticMap(model.Records, 60)

	rendered := model.renderRecordsWithHighlight()
	renderedLines := strings.Split(rendered, "\n")
	if len(renderedLines) != len(model.semRows) {
		t.Fatalf("rendered rows (%d) != semRows (%d):\n%s", len(renderedLines), len(model.semRows), rendered)
	}

	// Verify the second record's source row in semRows matches the rendered line.
	found := false
	for vi, row := range model.semRows {
		if !row.Selectable {
			continue
		}
		line := model.semLines[row.LineID]
		if string(line.text[row.StartChar:row.EndChar]) == "Second" {
			found = true
			if !strings.Contains(renderedLines[vi], "Second") {
				t.Errorf("semRows[%d] points to %q, expected \"Second\"", vi, renderedLines[vi])
			}
		}
	}
	if !found {
		t.Fatal("second record source row not found in semRows")
	}
}

func TestRenderErrorPanelSanitizesANSIAndControls(t *testing.T) {
	m := newTestModel(t)
	rawErr := "\x1b]52;c;aGVsbG8=\x07\x1b[2J\x1b[31mupstream boom\x1b[0m\r\x00\x07\u0085\x9b31mdetail\tcol"

	m, _ = mustUpdate(t, m, core.TranslationErrorMsg{
		Seq:    1,
		Source: "hello",
		Error:  rawErr,
	})

	panel := m.renderErrorPanel(m.terminalWidth)
	for _, forbidden := range []string{"\x1b]52", "\x1b[2J", "\x1b[31m", "\r", "\x00", "\x07", "\u0085", "\x9b"} {
		if strings.Contains(panel, forbidden) {
			t.Errorf("renderErrorPanel leaked unsanitized sequence %q: %q", forbidden, panel)
		}
	}
	if !strings.Contains(panel, "upstream boom") || !strings.Contains(panel, "detail") {
		t.Errorf("renderErrorPanel dropped readable error text: %q", panel)
	}
	assertRenderHeight(t, m, "after unsanitized TranslationErrorMsg")
}
