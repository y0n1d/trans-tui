package tui

import (
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/core"
)

// selectionStyleEscape is the SGR sequence the default theme's Selection
// style produces. Detecting it in rendered output is how these tests assert
// "this row is highlighted" without reaching into lipgloss internals.
func selectionStyleEscape(t *testing.T) string {
	t.Helper()
	rendered := DefaultTheme().Selection.Render("X")
	idx := strings.Index(rendered, "X")
	if idx <= 0 {
		t.Fatalf("cannot locate selection style marker in %q", rendered)
	}
	return rendered[:idx]
}

// renderedLinesWithSelection returns the rendered lines (of the history view) that
// contain the selection style.
func renderedLinesWithSelection(t *testing.T, m Model) []string {
	t.Helper()
	marker := selectionStyleEscape(t)
	out := m.renderRecordsWithHighlight()
	var hits []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, marker) {
			hits = append(hits, xansi.Strip(line))
		}
	}
	return hits
}

// A record whose translation is byte-identical to its source (a number, a
// proper noun, an identifier, or a phrase the provider returns unchanged) used
// to make source and translation indistinguishable to the renderer: selecting
// the translation row highlighted nothing, and selecting the source row
// highlighted both. The semantic map now addresses lines by position.
func TestSelectionDistinguishesIdenticalSourceAndTranslation(t *testing.T) {
	const text = "GPT-4"
	m := Model{viewport: viewportForTest(40, 60)}
	m.Records = []core.TranslationRecord{{
		SourceLang: "en", Source: text, TargetLang: "zh", Translation: text,
	}}
	m.buildSemanticMap(m.Records, 40)

	if len(m.semLines) != 2 {
		t.Fatalf("semLines = %d, want 2 (source + translation)", len(m.semLines))
	}
	if string(m.semLines[0].text) != text || string(m.semLines[1].text) != text {
		t.Fatalf("unexpected semantic lines: %q / %q",
			string(m.semLines[0].text), string(m.semLines[1].text))
	}

	// The translation line is the second body line of record 0.
	transLine, ok := m.semanticLineIDAt(0, 1)
	if !ok || transLine != 1 {
		t.Fatalf("semanticLineIDAt(0, 1) = %d, %v; want 1, true", transLine, ok)
	}

	// Select the first character of the translation.
	transRow := m.semLines[transLine].rowStart
	selected := m
	selected.sel = selection{
		selecting: true,
		start:     SelectionPoint{VisualRow: transRow, CellCol: 0},
		end:       SelectionPoint{VisualRow: transRow, CellCol: 1},
	}

	hits := renderedLinesWithSelection(t, selected)
	if len(hits) != 1 {
		t.Fatalf("selection highlighted %d lines, want exactly 1 (the translation): %v", len(hits), hits)
	}
	if !strings.Contains(hits[0], text) {
		t.Errorf("highlighted line %q does not contain the translation text", hits[0])
	}

	// The highlighted physical row must be the translation's, not the
	// source's: source sits one row above it (rows: border, source,
	// translation, border).
	all := strings.Split(selected.renderRecordsWithHighlight(), "\n")
	marker := selectionStyleEscape(t)
	for i, line := range all {
		if strings.Contains(line, marker) && i != transRow {
			t.Errorf("highlight landed on row %d, want %d", i, transRow)
		}
	}
}

// Selecting the source must not highlight the identical translation.
func TestSelectionOnSourceDoesNotHighlightIdenticalTranslation(t *testing.T) {
	const text = "42"
	m := Model{viewport: viewportForTest(40, 60)}
	m.Records = []core.TranslationRecord{{
		SourceLang: "en", Source: text, TargetLang: "zh", Translation: text,
	}}
	m.buildSemanticMap(m.Records, 40)

	srcRow := m.semLines[0].rowStart
	selected := m
	selected.sel = selection{
		selecting: true,
		start:     SelectionPoint{VisualRow: srcRow, CellCol: 0},
		end:       SelectionPoint{VisualRow: srcRow, CellCol: 1},
	}

	hits := renderedLinesWithSelection(t, selected)
	if len(hits) != 1 {
		t.Fatalf("selection highlighted %d lines, want exactly 1 (the source): %v", len(hits), hits)
	}

	all := strings.Split(selected.renderRecordsWithHighlight(), "\n")
	marker := selectionStyleEscape(t)
	for i, line := range all {
		if strings.Contains(line, marker) && i != srcRow {
			t.Errorf("highlight landed on row %d, want %d", i, srcRow)
		}
	}
}

// The error line takes the translation's slot; an identical error/source pair
// must stay distinguishable for the same reason.
func TestSelectionDistinguishesIdenticalSourceAndError(t *testing.T) {
	const text = "timeout"
	m := Model{viewport: viewportForTest(40, 60)}
	m.Records = []core.TranslationRecord{{
		SourceLang: "en", Source: text, Error: text,
	}}
	m.buildSemanticMap(m.Records, 40)

	errLine, ok := m.semanticLineIDAt(0, 1)
	if !ok {
		t.Fatal("error line not found")
	}
	errRow := m.semLines[errLine].rowStart

	selected := m
	selected.sel = selection{
		selecting: true,
		start:     SelectionPoint{VisualRow: errRow, CellCol: 0},
		end:       SelectionPoint{VisualRow: errRow, CellCol: 1},
	}
	if hits := renderedLinesWithSelection(t, selected); len(hits) != 1 {
		t.Fatalf("selection highlighted %d lines, want exactly 1: %v", len(hits), hits)
	}
}

// semanticLineIDAt must work for every record, not just the first, and must
// report absence for a line the record does not have.
func TestSemanticLineIDAtAcrossRecords(t *testing.T) {
	m := Model{viewport: viewportForTest(40, 60)}
	m.Records = []core.TranslationRecord{
		{SourceLang: "en", Source: "one", TargetLang: "zh", Translation: "一"},
		{SourceLang: "en", Source: "two", TargetLang: "zh", Translation: "二"},
		{SourceLang: "en", Source: "three", TargetLang: "zh", Translation: "三"},
	}
	m.buildSemanticMap(m.Records, 40)

	for rec := range m.Records {
		for body := 0; body < 2; body++ {
			id, ok := m.semanticLineIDAt(rec, body)
			if !ok {
				t.Fatalf("record %d body line %d not found", rec, body)
			}
			if m.semLines[id].recordIndex != rec {
				t.Errorf("record %d body %d resolved to a line of record %d",
					rec, body, m.semLines[id].recordIndex)
			}
			if m.semLines[id].rowEnd <= m.semLines[id].rowStart {
				t.Errorf("record %d body %d has an empty row range", rec, body)
			}
		}
		if _, ok := m.semanticLineIDAt(rec, 2); ok {
			t.Errorf("record %d reported a third body line", rec)
		}
	}
}

// rowStart/rowEnd must cover exactly the rows that carry this line's LineID:
// rendering and selection depend on the two staying in sync.
func TestSemanticLineRowRangesMatchLineIDs(t *testing.T) {
	m := Model{viewport: viewportForTest(20, 60)}
	m.Records = []core.TranslationRecord{
		{SourceLang: "en", Source: "a long source line that wraps at this width", TargetLang: "zh", Translation: "短\n多行\n译文"},
		{SourceLang: "en", Source: "same", TargetLang: "zh", Translation: "same"},
	}
	m.buildSemanticMap(m.Records, 20)

	for id, line := range m.semLines {
		for vi := line.rowStart; vi < line.rowEnd; vi++ {
			if m.semRows[vi].LineID != id {
				t.Errorf("line %d row range includes row %d with LineID %d", id, vi, m.semRows[vi].LineID)
			}
		}
	}

	// Every row that belongs to a logical line must be inside exactly one
	// range; the only rows outside any range are the border placeholders
	// (LineID -1), which are not part of any line by construction.
	covered := 0
	for _, line := range m.semLines {
		covered += line.rowEnd - line.rowStart
	}
	placeholders := 0
	for _, row := range m.semRows {
		if row.LineID < 0 {
			placeholders++
		}
	}
	if covered+placeholders != len(m.semRows) {
		t.Errorf("row ranges cover %d rows + %d placeholders, want %d rows total",
			covered, placeholders, len(m.semRows))
	}
	if placeholders != 2*len(m.Records) {
		t.Errorf("placeholders = %d, want 2 per record (%d)", placeholders, 2*len(m.Records))
	}
}
