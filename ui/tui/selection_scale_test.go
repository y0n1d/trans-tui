package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/viewport"
	"github.com/y0n1d/trans-tui/internal/core"
)

// A one-line OCR result is routinely tens of kilobytes. Wrapping it must stay
// linear: the semantic map is rebuilt on every history change, and a per-cluster
// string(text[pos:]) copies the whole remaining suffix, which made a 40 KB line
// take ~12 s and left the TUI unresponsive to keys and signals.
//
// The bound is deliberately loose (a slow CI box is still fine) — the point is
// to fail on quadratic behaviour, not to police microseconds. Pre-fix this took
// 12.5 s; post-fix it is ~2 ms.
func TestBuildVisualRowsLongLineIsLinear(t *testing.T) {
	const size = 40_000
	text := []rune(strings.Repeat("a", size))

	start := time.Now()
	rows := buildVisualRows(text, 78)
	elapsed := time.Since(start)

	if want := size / 78; len(rows) < want || len(rows) > want+1 {
		t.Errorf("rows = %d, want about %d", len(rows), want)
	}
	// Reassembly must be unchanged: the row boundaries still cover every rune.
	covered := 0
	for _, r := range rows {
		covered += r.EndChar - r.StartChar
	}
	if covered != size {
		t.Errorf("rows cover %d runes, want %d", covered, size)
	}
	if elapsed > 500*time.Millisecond {
		t.Errorf("buildVisualRows on %d chars took %v; quadratic wrapping has regressed", size, elapsed)
	}
}

// The byte-offset rewrite must produce the same spans for non-ASCII text as
// the rune-based original did: CJK is 3 bytes/1 rune, and emoji clusters span
// several runes.
func TestBuildVisualRowsNonASCIISpans(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{"cjk wraps by cells", "こんにちは世界です", 6, []string{"こんに", "ちは世", "界です"}},
		{"ascii unaffected", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"newlines preserved", "あ\nい\nう", 80, []string{"あ", "い", "う"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runes := []rune(tc.text)
			rows := buildVisualRows(runes, tc.width)
			if len(rows) != len(tc.want) {
				t.Fatalf("got %d rows %v, want %d", len(rows), rowsToStrings(runes, rows), len(tc.want))
			}
			for i, r := range rows {
				if got := string(runes[r.StartChar:r.EndChar]); got != tc.want[i] {
					t.Errorf("row %d = %q, want %q", i, got, tc.want[i])
				}
			}
		})
	}
}

func rowsToStrings(text []rune, rows []charSpan) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = string(text[r.StartChar:r.EndChar])
	}
	return out
}

// The real user-visible symptom: a large display_text used to wedge the model.
// This is the model-level counterpart of the pty test that reproduced it.
func TestLargeDisplayTextStaysResponsive(t *testing.T) {
	m := Model{viewport: viewport.New(viewport.WithWidth(80), viewport.WithHeight(30))}

	start := time.Now()
	updated, _ := m.handleDisplayText(core.DisplayTextMsg{
		RequestID: "big",
		Text:      strings.Repeat("a", 40_000),
	})
	elapsed := time.Since(start)

	if len(updated.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(updated.Records))
	}
	if len(updated.semRows) < 400 {
		t.Errorf("semantic rows = %d, want several hundred for a 40 KB line", len(updated.semRows))
	}
	if elapsed > 2*time.Second {
		t.Errorf("handling a 40 KB display_text took %v; the model would be unresponsive", elapsed)
	}
}
