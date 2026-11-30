package tui

import (
	"testing"

	"charm.land/bubbles/v2/viewport"
	"github.com/y0n1d/trans-tui/internal/core"
)

func TestBuildVisualRows_Ascii(t *testing.T) {
	text := []rune("Hello World")
	rows := buildVisualRows(text, 20)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].StartChar != 0 || rows[0].EndChar != 11 {
		t.Errorf("expected [0,11), got [%d,%d)", rows[0].StartChar, rows[0].EndChar)
	}
}

func TestBuildVisualRows_WrapAtWord(t *testing.T) {
	text := []rune("Hello World Foo Bar")
	rows := buildVisualRows(text, 11)
	if len(rows) < 2 {
		t.Fatalf("expected >= 2 rows, got %d", len(rows))
	}
	extracted := ""
	for _, r := range rows {
		extracted += string(text[r.StartChar:r.EndChar])
	}
	if extracted != "Hello World Foo Bar" {
		t.Errorf("reassembly failed: %q", extracted)
	}
}

func TestBuildVisualRows_Cjk(t *testing.T) {
	text := []rune("こんにち")
	rows := buildVisualRows(text, 6)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	extracted := ""
	for _, r := range rows {
		extracted += string(text[r.StartChar:r.EndChar])
	}
	if extracted != "こんにち" {
		t.Errorf("reassembly failed: %q", extracted)
	}
}

func TestBuildVisualRows_HardWrap(t *testing.T) {
	text := []rune("abcdefghijkl")
	rows := buildVisualRows(text, 5)
	if len(rows) < 2 {
		t.Fatalf("expected >= 2 rows, got %d", len(rows))
	}
	extracted := ""
	for _, r := range rows {
		extracted += string(text[r.StartChar:r.EndChar])
	}
	if extracted != "abcdefghijkl" {
		t.Errorf("reassembly failed: %q", extracted)
	}
}

func TestBuildVisualRows_Empty(t *testing.T) {
	rows := buildVisualRows([]rune(""), 10)
	if len(rows) != 0 {
		t.Errorf("expected 0 rows, got %d", len(rows))
	}
}

func TestCellColToCharIndex(t *testing.T) {
	text := []rune("Hello World")
	type tc struct {
		startChar, endChar, targetCell, expected int
	}
	tests := []tc{
		{0, 11, 0, 0},
		{0, 11, 5, 5},
		{0, 11, 11, 11},
		{0, 11, 20, 11},
		{6, 11, 0, 6},
		{6, 11, 5, 11},
	}
	for _, tt := range tests {
		got := cellColToCharIndex(text, tt.startChar, tt.endChar, tt.targetCell)
		if got != tt.expected {
			t.Errorf("cellColToCharIndex(%d,%d,%d) = %d, want %d",
				tt.startChar, tt.endChar, tt.targetCell, got, tt.expected)
		}
	}
}

func TestCellColToCharIndex_Cjk(t *testing.T) {
	text := []rune("こんにち世界")
	got := cellColToCharIndex(text, 0, 7, 4)
	if got != 2 {
		t.Errorf("cellColToCharIndex for CJK: got %d, want 2", got)
	}
}

func TestExtractSelectedText_SingleLine(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}, 40)

	if len(model.semRows) == 0 {
		t.Fatal("no semantic rows")
	}

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: 5},
	}
	text := model.extractSelectedText()
	if text != "Hello" {
		t.Errorf("expected %q, got %q", "Hello", text)
	}
}

func TestExtractSelectedText_FullLine(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hi", TargetLang: "ja", Translation: "你好"},
	}, 40)

	if len(model.semRows) == 0 {
		t.Fatal("no semantic rows")
	}

	srcRow := firstSelectableRow(model)
	row := model.semRows[srcRow]
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: row.ScreenX1 - row.ScreenX0},
	}
	text := model.extractSelectedText()
	if text != "Hi" {
		t.Errorf("full line selection: expected %q, got %q", "Hi", text)
	}
}

func TestExtractSelectedText_MultiRecord(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "First", TargetLang: "ja", Translation: "一番目"},
		{SourceLang: "en", Source: "Second", TargetLang: "ja", Translation: "二番目"},
	}, 40)

	if len(model.semRows) < 4 {
		t.Fatalf("expected >= 4 semantic rows, got %d", len(model.semRows))
	}

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:   SelectionPoint{VisualRow: srcRow + 1, CellCol: 20},
	}
	text := model.extractSelectedText()
	if text == "" {
		t.Error("expected non-empty cross-line selection")
	}
}

func TestExtractSelectedText_Reverse(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}, 40)

	if len(model.semRows) == 0 {
		t.Fatal("no semantic rows")
	}

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 5},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: 0},
	}
	text := model.extractSelectedText()
	if text != "Hello" {
		t.Errorf("reverse selection: expected %q, got %q", "Hello", text)
	}
}

func TestExtractSelectedText_Empty(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: 0},
	}
	text := model.extractSelectedText()
	if text != "" {
		t.Errorf("empty selection: expected empty, got %q", text)
	}
}

func TestScreenToSelectionPoint_Border(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	_ = model.renderRecordsWithHighlight()

	pt := model.screenToSelectionPoint(0, 1)
	if pt != nil {
		t.Errorf("click on border should be nil, got %+v", pt)
	}
}

func TestScreenToSelectionPoint_Padding(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	_ = model.renderRecordsWithHighlight()

	pt := model.screenToSelectionPoint(1, 2)
	if pt != nil {
		t.Errorf("click on padding should be nil, got %+v", pt)
	}
}

func TestScreenToSelectionPoint_Content(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	_ = model.renderRecordsWithHighlight()

	pt := model.screenToSelectionPoint(2, 2)
	if pt == nil {
		t.Error("click on content should not be nil")
	}
}

func TestIsRowInSelection(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	_ = model.renderRecordsWithHighlight()

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: 5},
	}
	if !model.isRowInSelection(srcRow) {
		t.Errorf("row %d should be in selection", srcRow)
	}
	if model.isRowInSelection(srcRow + 1) {
		t.Errorf("row %d should not be in selection", srcRow+1)
	}
}

func TestRowSelectionCellRange(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	_ = model.renderRecordsWithHighlight()

	srcRow := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: srcRow, CellCol: 2},
		end:   SelectionPoint{VisualRow: srcRow, CellCol: 7},
	}
	startCell, endCell := model.rowSelectionCellRange(srcRow)
	if startCell != 2 || endCell != 7 {
		t.Errorf("expected (2,7), got (%d,%d)", startCell, endCell)
	}
}

// Tab stops are computed from display width, so the width model must match
// the renderer's: ASCII advances 1, CJK advances 2, and a ZWJ emoji advances
// as one cluster rather than as its individual code points.
func TestSanitizeDisplayTabStopsUseGraphemeWidth(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"ascii", "ab\tc", "ab      c"},
		{"cjk", "你\tc", "你      c"},
		{"zwj emoji counts as two cells", "👨‍👩‍👧‍👦\tc", "👨‍👩‍👧‍👦      c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeDisplay(tc.in); got != tc.want {
				t.Errorf("sanitizeDisplay(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildSemanticMap(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 40)

	if len(model.semLines) == 0 {
		t.Error("expected semantic lines")
	}
	if len(model.semRows) == 0 {
		t.Error("expected semantic rows")
	}
	for i, row := range model.semRows {
		if !row.Selectable {
			continue
		}
		if row.ScreenX0 >= row.ScreenX1 {
			t.Errorf("selectable row %d: ScreenX0 (%d) >= ScreenX1 (%d)", i, row.ScreenX0, row.ScreenX1)
		}
	}
}

func TestBuildVisualRows_Newline(t *testing.T) {
	text := []rune("line1\nline2\nline3\nline4")
	rows := buildVisualRows(text, 80)
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}
	for i, r := range rows {
		extracted := string(text[r.StartChar:r.EndChar])
		expected := []string{"line1", "line2", "line3", "line4"}[i]
		if extracted != expected {
			t.Errorf("row %d: expected %q, got %q", i, expected, extracted)
		}
	}
}

func TestBuildVisualRows_NewlineAndWrap(t *testing.T) {
	text := []rune("abc\ndefghij")
	rows := buildVisualRows(text, 5)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows (abc, defgh, ij), got %d", len(rows))
	}
	if string(text[rows[0].StartChar:rows[0].EndChar]) != "abc" {
		t.Errorf("row 0: expected %q, got %q", "abc", string(text[rows[0].StartChar:rows[0].EndChar]))
	}
	if string(text[rows[1].StartChar:rows[1].EndChar]) != "defgh" {
		t.Errorf("row 1: expected %q, got %q", "defgh", string(text[rows[1].StartChar:rows[1].EndChar]))
	}
	if string(text[rows[2].StartChar:rows[2].EndChar]) != "ij" {
		t.Errorf("row 2: expected %q, got %q", "ij", string(text[rows[2].StartChar:rows[2].EndChar]))
	}
}

func TestBuildVisualRows_ConsecutiveNewlines(t *testing.T) {
	text := []rune("a\n\nb")
	rows := buildVisualRows(text, 80)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if string(text[rows[0].StartChar:rows[0].EndChar]) != "a" {
		t.Errorf("row 0: expected %q, got %q", "a", string(text[rows[0].StartChar:rows[0].EndChar]))
	}
	if rows[1].StartChar != rows[1].EndChar {
		t.Errorf("row 1: expected empty span, got [%d,%d)", rows[1].StartChar, rows[1].EndChar)
	}
	if string(text[rows[2].StartChar:rows[2].EndChar]) != "b" {
		t.Errorf("row 2: expected %q, got %q", "b", string(text[rows[2].StartChar:rows[2].EndChar]))
	}
}

func TestExtractSelectedText_NewlineCrossRow(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "ja", Translation: "翻訳"},
	}, 80)

	if len(model.semRows) < 4 {
		t.Fatalf("expected >= 4 semantic rows for newline text, got %d", len(model.semRows))
	}

	firstSel := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: firstSel, CellCol: 0},
		end:   SelectionPoint{VisualRow: firstSel + 3, CellCol: 10},
	}
	text := model.extractSelectedText()
	if text != "line1\nline2\nline3\nline4" {
		t.Errorf("expected %q, got %q", "line1\nline2\nline3\nline4", text)
	}
}

func TestExtractSelectedText_NewlinePartial(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "line1\nline2\nline3\nline4", TargetLang: "ja", Translation: "翻訳"},
	}, 80)

	if len(model.semRows) < 4 {
		t.Fatalf("expected >= 4 semantic rows, got %d", len(model.semRows))
	}

	firstSel := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: firstSel, CellCol: 0},
		end:   SelectionPoint{VisualRow: firstSel + 1, CellCol: 3},
	}
	text := model.extractSelectedText()
	if text != "line1\nlin" {
		t.Errorf("expected %q, got %q", "line1\nlin", text)
	}
}

func TestExtractSelectedText_NewlineFull(t *testing.T) {
	model := setupModelWithRecords(t, []core.TranslationRecord{
		{SourceLang: "en", Source: "a\nb\nc", TargetLang: "ja", Translation: "翻訳"},
	}, 80)

	if len(model.semRows) < 3 {
		t.Fatalf("expected >= 3 semantic rows, got %d", len(model.semRows))
	}

	firstSel := firstSelectableRow(model)
	model.sel = selection{
		start: SelectionPoint{VisualRow: firstSel, CellCol: 0},
		end:   SelectionPoint{VisualRow: firstSel + 2, CellCol: 5},
	}
	text := model.extractSelectedText()
	if text != "a\nb\nc" {
		t.Errorf("expected %q, got %q", "a\nb\nc", text)
	}
}

func TestBuildVisualRows_WordBreak(t *testing.T) {
	text := []rune("aa bb cc dd")
	rows := buildVisualRows(text, 6)
	extracted := ""
	for _, r := range rows {
		extracted += string(text[r.StartChar:r.EndChar])
	}
	if extracted != "aa bb cc dd" {
		t.Errorf("word break reassembly: %q", extracted)
	}
}

func setupModelWithRecords(t *testing.T, records []core.TranslationRecord, vpWidth int) Model {
	t.Helper()
	model := Model{
		viewport: viewport.New(viewport.WithWidth(vpWidth), viewport.WithHeight(20)),
	}
	model.Records = append(model.Records, records...)
	model.buildSemanticMap(records, vpWidth)
	return model
}

func firstSelectableRow(m Model) int {
	for i, row := range m.semRows {
		if row.Selectable {
			return i
		}
	}
	return -1
}
