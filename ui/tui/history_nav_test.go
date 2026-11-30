package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
)

// historyNavTestModel returns a normal-mode model with three history records
// of different heights plus a short viewport, so every record start is a
// reachable scroll offset. Layout comes exclusively from the production
// refreshHistory / semantic map path.
func historyNavTestModel(t *testing.T) Model {
	t.Helper()
	m := newTestModel(t)
	// Terminal height 8 => history viewport height 6, which keeps every
	// record start below inside the viewport's scroll range.
	m.terminalHeight = 8
	m.Records = []core.TranslationRecord{
		{
			ID: "r0", SourceLang: "en", TargetLang: "ja",
			Source:      "Hello world",
			Translation: "こんにちは世界",
		},
		{
			ID: "r1", SourceLang: "en", TargetLang: "ja",
			Source:      strings.Repeat("alpha ", 60),
			Translation: strings.Repeat("beta ", 60),
		},
		{
			ID: "r2", SourceLang: "en", TargetLang: "ja",
			Source:      strings.Repeat("gamma ", 40),
			Translation: strings.Repeat("delta ", 40),
		},
	}
	return m.refreshHistory(false)
}

// requireRecordStarts builds the fixture and verifies the structural
// invariants the navigation tests rely on: three record starts, the first one
// at row 0, strictly increasing, and each one being a non-selectable
// top-border placeholder directly above that record's own line row.
func requireRecordStarts(t *testing.T, m Model) []int {
	t.Helper()
	starts := m.historyRecordStartRows()
	if len(starts) != 3 {
		t.Fatalf("historyRecordStartRows() = %d starts, want 3", len(starts))
	}
	if starts[0] != 0 {
		t.Fatalf("first record start = %d, want 0", starts[0])
	}
	for i, s := range starts {
		if i > 0 && s <= starts[i-1] {
			t.Fatalf("record starts not strictly increasing: %v", starts)
		}
		if s >= len(m.semRows) {
			t.Fatalf("record start %d beyond semRows (%d rows)", s, len(m.semRows))
		}
		row := m.semRows[s]
		if row.LineID != -1 || row.Selectable {
			t.Errorf("record %d start row %d: LineID=%d Selectable=%v, want non-selectable top border",
				i, s, row.LineID, row.Selectable)
		}
		if s+1 >= len(m.semRows) {
			t.Fatalf("record %d has no line row after its top border", i)
		}
		next := m.semRows[s+1]
		if next.LineID < 0 || next.LineID >= len(m.semLines) ||
			m.semLines[next.LineID].recordIndex != i {
			t.Errorf("row after record %d start is not its own line row (LineID=%d)", i, next.LineID)
		}
	}
	return starts
}

// setHistoryOffset positions the viewport and fails if the fixture cannot
// reach the offset, so a later assertion can never pass by coincidence.
func setHistoryOffset(t *testing.T, m *Model, off int) {
	t.Helper()
	m.viewport.SetYOffset(off)
	if m.viewport.YOffset() != off {
		t.Fatalf("fixture cannot reach YOffset %d (got %d)", off, m.viewport.YOffset())
	}
}

// TestHistoryNavigationBetweenRecords pins the exact h/l record transitions
// on three records: boundaries clamp (no-op with an unchanged offset), the
// interior moves by one record and lands on the target's top border row.
func TestHistoryNavigationBetweenRecords(t *testing.T) {
	tests := []struct {
		name string
		from int
		msg  tea.KeyPressMsg
		want int
		stay bool // boundary: offset must not move at all
	}{
		{"h on first record is no-op", 0, tea.KeyPressMsg{Text: "h", Code: 'h'}, 0, true},
		{"l from record 0 to record 1", 0, tea.KeyPressMsg{Text: "l", Code: 'l'}, 1, false},
		{"h from record 1 to record 0", 1, tea.KeyPressMsg{Text: "h", Code: 'h'}, 0, false},
		{"l from record 1 to record 2", 1, tea.KeyPressMsg{Text: "l", Code: 'l'}, 2, false},
		{"h from record 2 to record 1", 2, tea.KeyPressMsg{Text: "h", Code: 'h'}, 1, false},
		{"l on last record is no-op", 2, tea.KeyPressMsg{Text: "l", Code: 'l'}, 2, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := historyNavTestModel(t)
			starts := requireRecordStarts(t, m)

			// Start locked on tt.from and positioned inside that record without
			// scrollDetached, representing consecutive h/l navigation.
			m.selectedRecord = tt.from
			m.scrollDetached = false
			from := starts[tt.from] + 1
			setHistoryOffset(t, &m, from)
			if got := m.currentHistoryRecordIndex(); got != tt.from {
				t.Fatalf("currentHistoryRecordIndex() = %d at offset %d, want %d", got, from, tt.from)
			}

			m = pressKey(t, m, tt.msg)

			if tt.stay {
				if got := m.viewport.YOffset(); got != from {
					t.Errorf("YOffset = %d, want unchanged %d (boundary no-op)", got, from)
				}
			} else {
				if got := m.viewport.YOffset(); got != starts[tt.want] {
					t.Errorf("YOffset = %d, want record %d top border at row %d", got, tt.want, starts[tt.want])
				}
			}
			if got := m.activeRecordIndex(); got != tt.want {
				t.Errorf("activeRecordIndex() = %d, want %d", got, tt.want)
			}
			if got := m.currentHistoryRecordIndex(); got != tt.want {
				t.Errorf("currentHistoryRecordIndex() = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestHistoryNavigationFromInsideRecord covers an offset in the middle of a
// record after manual scrolling: with follow_viewport enabled, h snaps to that
// record's top border and l advances to the first visible header below (cur+1).
func TestHistoryNavigationFromInsideRecord(t *testing.T) {
	m := historyNavTestModel(t)
	starts := requireRecordStarts(t, m)

	mid := starts[1] + (starts[2]-starts[1])/2
	if mid <= starts[1] || mid >= starts[2] {
		t.Fatalf("fixture must place an offset strictly inside record 1: starts=%v", starts)
	}
	setHistoryOffset(t, &m, mid)
	m.scrollDetached = true
	if got := m.currentHistoryRecordIndex(); got != 1 {
		t.Fatalf("currentHistoryRecordIndex() = %d at mid of record 1, want 1", got)
	}

	// h -> record 1 (the record whose header is just above the viewport top).
	afterH := pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
	if got := afterH.viewport.YOffset(); got != starts[1] {
		t.Errorf("h: YOffset = %d, want record 1 start %d", got, starts[1])
	}
	if got := afterH.activeRecordIndex(); got != 1 {
		t.Errorf("h: activeRecordIndex() = %d, want 1", got)
	}
	if row := afterH.semRows[afterH.viewport.YOffset()]; row.LineID != -1 {
		t.Errorf("h: target row LineID = %d, want top-border placeholder (-1)", row.LineID)
	}

	// l -> record 2 (the first header visible below viewport top).
	afterL := pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
	if got := afterL.viewport.YOffset(); got != starts[2] {
		t.Errorf("l: YOffset = %d, want record 2 start %d", got, starts[2])
	}
	if got := afterL.activeRecordIndex(); got != 2 {
		t.Errorf("l: activeRecordIndex() = %d, want 2", got)
	}
	if row := afterL.semRows[afterL.viewport.YOffset()]; row.LineID != -1 {
		t.Errorf("l: target row LineID = %d, want top-border placeholder (-1)", row.LineID)
	}
}

// TestHistoryNavigationUsesSemanticRowHeights proves navigation follows the
// actual per-record semantic row counts (records differ in height, one is
// taller than the whole viewport) instead of any fixed record height.
func TestHistoryNavigationUsesSemanticRowHeights(t *testing.T) {
	m := historyNavTestModel(t)
	starts := requireRecordStarts(t, m)

	h0 := starts[1] - starts[0]
	h1 := starts[2] - starts[1]
	h2 := len(m.semRows) - starts[2]
	if h0 == h1 || h1 == h2 || h0 == h2 {
		t.Fatalf("fixture records must have distinct heights, got %d/%d/%d", h0, h1, h2)
	}
	if h1 <= h0 || h1 <= h2 {
		t.Fatalf("record 1 must be the tallest record, got %d vs %d and %d", h1, h0, h2)
	}
	if h1 <= m.viewport.Height() {
		t.Fatalf("record 1 (%d rows) must be taller than the viewport (%d rows) to exercise tall targets",
			h1, m.viewport.Height())
	}

	// From inside the short record 0 (locked on record 0), l puts the tall
	// record 1's top border at the viewport top — not a fixed-step scroll.
	m.selectedRecord = 0
	m.scrollDetached = false
	setHistoryOffset(t, &m, starts[0]+1)
	m = pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
	if got := m.viewport.YOffset(); got != starts[1] {
		t.Errorf("l: YOffset = %d, want tall record's start row %d", got, starts[1])
	}
	if row := m.semRows[m.viewport.YOffset()]; row.LineID != -1 || row.Selectable {
		t.Errorf("l: landed on LineID=%d Selectable=%v, want non-selectable top border", row.LineID, row.Selectable)
	}

	// From inside record 1 (locked on record 1), h returns to record 0's top
	// border regardless of how many rows record 1 spans.
	m.selectedRecord = 1
	m.scrollDetached = false
	setHistoryOffset(t, &m, starts[1]+1)
	m = pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
	if got := m.viewport.YOffset(); got != starts[0] {
		t.Errorf("h: YOffset = %d, want record 0 start %d", got, starts[0])
	}
}

// TestHistoryNavigationEmptyHistory pins h/l as no-ops on an empty history:
// offset, record index and command output are all untouched.
func TestHistoryNavigationEmptyHistory(t *testing.T) {
	m := newTestModel(t)
	if len(m.Records) != 0 {
		t.Fatalf("fixture must start with empty history, got %d records", len(m.Records))
	}
	if got := m.currentHistoryRecordIndex(); got != -1 {
		t.Fatalf("currentHistoryRecordIndex() = %d on empty history, want -1", got)
	}
	if got := len(m.historyRecordStartRows()); got != 0 {
		t.Fatalf("historyRecordStartRows() = %d starts on empty history, want 0", got)
	}

	for _, msg := range []tea.KeyPressMsg{
		{Text: "h", Code: 'h'},
		{Text: "l", Code: 'l'},
	} {
		r, cmd := m.Update(msg)
		next := r.(Model)
		if cmd != nil {
			t.Errorf("%q on empty history returned a command, want nil", msg.String())
		}
		if got := next.viewport.YOffset(); got != 0 {
			t.Errorf("%q on empty history: YOffset = %d, want 0", msg.String(), got)
		}
		if got := next.currentHistoryRecordIndex(); got != -1 {
			t.Errorf("%q on empty history: currentHistoryRecordIndex() = %d, want -1", msg.String(), got)
		}
		m = next
	}
}

// TestHistoryNavigationKeysTypeIntoTextareaInInputMode pins that h/l are not
// hijacked by history navigation while the textarea has focus: they insert
// their characters and the viewport does not move.
func TestHistoryNavigationKeysTypeIntoTextareaInInputMode(t *testing.T) {
	m := historyNavTestModel(t)
	m, _ = m.enterInputMode()
	if !m.inputMode {
		t.Fatal("fixture must be in input mode")
	}
	off := m.viewport.YOffset()

	m = pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
	m = pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})

	if !m.inputMode {
		t.Error("h/l must leave input mode active")
	}
	if got, want := m.textArea.Value(), "hl"; got != want {
		t.Errorf("textarea value = %q, want %q (h/l must type, not navigate)", got, want)
	}
	if got := m.viewport.YOffset(); got != off {
		t.Errorf("YOffset = %d, want unchanged %d (no history navigation in input mode)", got, off)
	}
	if got := m.currentHistoryRecordIndex(); got != 0 {
		t.Errorf("currentHistoryRecordIndex() = %d, want 0 (offset untouched)", got)
	}
}

func TestNewRecordsLockLatestRecord(t *testing.T) {
	m := newTestModel(t)
	r, _ := m.Update(core.TranslationResultMsg{
		RequestID: "1", Source: "hello", Translation: "你好", SourceLang: "en", TargetLang: "zh",
	})
	m = r.(Model)
	if got := m.activeRecordIndex(); got != 0 {
		t.Fatalf("after first translation: activeRecordIndex = %d, want 0", got)
	}

	r, _ = m.Update(core.DisplayTextMsg{RequestID: "2", Text: "ocr line"})
	m = r.(Model)
	if got := m.activeRecordIndex(); got != 1 {
		t.Fatalf("after OCR display text: activeRecordIndex = %d, want 1", got)
	}

	disp := New(core.AppState{}, nil, "initial ocr", "auto", "auto", false, true, DefaultKeyMap(), DefaultTheme())
	res, _ := disp.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	disp = res.(Model)
	res, _ = disp.Update(InitialTranslationMsg{})
	disp = res.(Model)
	if got := disp.activeRecordIndex(); got != 0 {
		t.Fatalf("after initial display mode: activeRecordIndex = %d, want 0", got)
	}
}

func TestScrollAndWheelDoNotChangeLockedRecord(t *testing.T) {
	m := historyNavTestModel(t)
	m.selectedRecord = 1
	m.viewport.SetContent(m.renderRecordsWithHighlight())

	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Text: "j", Code: 'j'},
		tea.KeyPressMsg{Text: "k", Code: 'k'},
		tea.KeyPressMsg{Text: "f", Code: 'f'},
		tea.KeyPressMsg{Text: "b", Code: 'b'},
		tea.KeyPressMsg{Text: "G", Code: 'G'},
		tea.KeyPressMsg{Text: "g", Code: 'g'},
		tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 10, Y: 2},
	} {
		r, _ := m.Update(msg)
		m = r.(Model)
		if got := m.activeRecordIndex(); got != 1 {
			t.Fatalf("%T changed activeRecordIndex to %d, want 1", msg, got)
		}
	}
}

func TestFollowViewportNavigationModes(t *testing.T) {
	t.Run("consecutive h/l advance across single-screen short records", func(t *testing.T) {
		m := newTestModel(t)
		m.terminalHeight = 24
		m = m.recalcViewportHeight()
		m.Records = []core.TranslationRecord{
			{ID: "0", SourceLang: "en", TargetLang: "zh", Source: "one", Translation: "一"},
			{ID: "1", SourceLang: "en", TargetLang: "zh", Source: "two", Translation: "二"},
			{ID: "2", SourceLang: "en", TargetLang: "zh", Source: "three", Translation: "三"},
		}
		m = m.refreshHistory(false)
		m.selectedRecord = 0

		m = pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if m.activeRecordIndex() != 1 {
			t.Fatalf("first l: active = %d, want 1", m.activeRecordIndex())
		}
		m = pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if m.activeRecordIndex() != 2 {
			t.Fatalf("second l: active = %d, want 2", m.activeRecordIndex())
		}
		m = pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
		if m.activeRecordIndex() != 1 {
			t.Fatalf("h: active = %d, want 1", m.activeRecordIndex())
		}
	})

	t.Run("follow_viewport=true header-aligned re-anchoring", func(t *testing.T) {
		m := historyNavTestModel(t).WithNavigation(config.NavigationConfig{FollowViewport: true})
		starts := requireRecordStarts(t, m)

		// Locked on 2, manually scrolled to record 0 header.
		m.selectedRecord = 2
		setHistoryOffset(t, &m, starts[0])
		m.scrollDetached = true

		// h on first header clamps to 0.
		afterH := pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
		if afterH.activeRecordIndex() != 0 {
			t.Errorf("h at first header: active = %d, want 0", afterH.activeRecordIndex())
		}

		// l when aligned to record 0 header locks record 0 (first visible header).
		afterL := pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if afterL.activeRecordIndex() != 0 {
			t.Errorf("l at un-locked first header: active = %d, want 0", afterL.activeRecordIndex())
		}
		// Second l advances cleanly to 1 (no deadlock).
		afterL2 := pressKey(t, afterL, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if afterL2.activeRecordIndex() != 1 {
			t.Errorf("second l: active = %d, want 1", afterL2.activeRecordIndex())
		}

		// Locked on 0, manually scrolled to record 1 header -> h goes to 0.
		m.selectedRecord = 0
		setHistoryOffset(t, &m, starts[1])
		m.scrollDetached = true
		afterH1 := pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
		if afterH1.activeRecordIndex() != 0 {
			t.Errorf("h at record 1 header: active = %d, want 0", afterH1.activeRecordIndex())
		}
	})

	t.Run("follow_viewport=true inside tall record with no visible header", func(t *testing.T) {
		m := historyNavTestModel(t).WithNavigation(config.NavigationConfig{FollowViewport: true})
		starts := requireRecordStarts(t, m)
		// Record 1 is taller than viewport (6 rows); scroll inside record 1
		// where no header is visible inside [YOffset, YOffset+height).
		setHistoryOffset(t, &m, starts[1]+2)
		m.selectedRecord = 0
		m.scrollDetached = true

		afterH := pressKey(t, m, tea.KeyPressMsg{Text: "h", Code: 'h'})
		if afterH.activeRecordIndex() != 1 || afterH.viewport.YOffset() != starts[1] {
			t.Errorf("h inside tall record: active=%d YOffset=%d, want active=1 YOffset=%d",
				afterH.activeRecordIndex(), afterH.viewport.YOffset(), starts[1])
		}

		afterL := pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if afterL.activeRecordIndex() != 2 || afterL.viewport.YOffset() != starts[2] {
			t.Errorf("l inside tall record: active=%d YOffset=%d, want active=2 YOffset=%d",
				afterL.activeRecordIndex(), afterL.viewport.YOffset(), starts[2])
		}
	})

	t.Run("follow_viewport=false steps from locked record regardless of scroll", func(t *testing.T) {
		m := historyNavTestModel(t).WithNavigation(config.NavigationConfig{FollowViewport: false})
		starts := requireRecordStarts(t, m)

		// Locked on 0, manually scrolled to record 2.
		m.selectedRecord = 0
		setHistoryOffset(t, &m, starts[2])
		m.scrollDetached = true

		m = pressKey(t, m, tea.KeyPressMsg{Text: "l", Code: 'l'})
		if m.activeRecordIndex() != 1 || m.viewport.YOffset() != starts[1] {
			t.Errorf("follow_viewport=false l: active=%d YOffset=%d, want active=1 YOffset=%d",
				m.activeRecordIndex(), m.viewport.YOffset(), starts[1])
		}
	})
}

func TestActiveRecordUsesActiveBorderColorWithoutChangingGeometry(t *testing.T) {
	m := newAppearanceModel(t, DefaultTheme(), 60, 20)
	m.Records = []core.TranslationRecord{
		{ID: "0", SourceLang: "en", TargetLang: "zh", Source: "one", Translation: "一"},
		{ID: "1", SourceLang: "en", TargetLang: "zh", Source: "two", Translation: "二"},
	}
	m.selectedRecord = 1
	m = m.refreshHistory(false)

	c0 := m.renderRecordHighlighted(m.Records[0], 60, 0)
	c1 := m.renderRecordHighlighted(m.Records[1], 60, 1)

	if !strings.Contains(c0, "38;5;62") {
		t.Errorf("inactive card should use default border foreground 62: %q", c0)
	}
	if strings.Contains(c0, "\x1b[38;5;86m╭") {
		t.Errorf("inactive card top border should not use active color 86: %q", c0)
	}
	if !strings.Contains(c1, "\x1b[38;5;86m╭") {
		t.Errorf("active card top border should use active border foreground 86: %q", c1)
	}
	if lipgloss.Width(c0) != 60 || lipgloss.Width(c1) != 60 {
		t.Errorf("card widths changed: c0=%d c1=%d, want 60", lipgloss.Width(c0), lipgloss.Width(c1))
	}
	if lipgloss.Height(c0) != lipgloss.Height(c1) {
		t.Errorf("card heights differ: c0=%d c1=%d", lipgloss.Height(c0), lipgloss.Height(c1))
	}
	if got := lipgloss.Height(m.renderRecordsWithHighlight()); got != len(m.semRows) {
		t.Errorf("rendered rows %d != semRows %d", got, len(m.semRows))
	}
}

func TestMouseClickSelectsRecordAndDragCopiesWithoutSwitchingRecord(t *testing.T) {
	rec := &clipboardRecorder{}
	m := clipboardModel(rec, []core.TranslationRecord{
		{ID: "0", SourceLang: "en", TargetLang: "zh", Source: "Alpha", Translation: "甲"},
		{ID: "1", SourceLang: "en", TargetLang: "zh", Source: "Bravo", Translation: "乙"},
	}, 60)
	m.selectedRecord = 0
	m.viewport.SetContent(m.renderRecordsWithHighlight())

	starts := m.historyRecordStartRows()
	headerOff := m.headerHeight()

	// Click on record 1's top border (outside selectable text).
	borderY := starts[1] + headerOff
	r, cmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 5, Y: borderY})
	m = r.(Model)
	if cmd != nil {
		t.Fatalf("border click returned cmd %v, want nil", cmd)
	}
	r, cmd = m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 5, Y: borderY})
	m = r.(Model)
	if cmd != nil {
		t.Fatalf("border release returned cmd %v, want nil", cmd)
	}
	if len(rec.writes) != 0 {
		t.Errorf("border click wrote clipboard: %v", rec.writes)
	}
	if m.activeRecordIndex() != 1 {
		t.Errorf("border click: activeRecordIndex = %d, want 1", m.activeRecordIndex())
	}

	// Click on record 0's body text without dragging -> selects record 0 without copying.
	bodyY := starts[0] + 1 + headerOff
	r, _ = m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: bodyY})
	m = r.(Model)
	r, cmd = m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 3, Y: bodyY})
	m = r.(Model)
	if cmd != nil {
		t.Errorf("plain body click returned cmd %v, want nil", cmd)
	}
	if len(rec.writes) != 0 {
		t.Errorf("plain body click wrote clipboard: %v", rec.writes)
	}
	if m.activeRecordIndex() != 0 {
		t.Errorf("body click: activeRecordIndex = %d, want 0", m.activeRecordIndex())
	}

	// Drag-select on record 1's body -> copies text and keeps activeRecordIndex at 0.
	dragY := starts[1] + 1 + headerOff
	m, msg := dragSelect(t, m, 2, dragY, 7, dragY)
	if msg != (clipboardCopiedMsg{}) {
		t.Errorf("drag select msg = %#v, want clipboardCopiedMsg{}", msg)
	}
	if len(rec.writes) != 1 || rec.writes[0] != "Bravo" {
		t.Errorf("drag select copied %q, want [Bravo]", rec.writes)
	}
	if m.activeRecordIndex() != 0 {
		t.Errorf("drag select changed activeRecordIndex to %d, want 0", m.activeRecordIndex())
	}
}

func TestCopyRecordShortcutCopiesTranslationOrOCRFallback(t *testing.T) {
	rec := &clipboardRecorder{}
	m := newTestModel(t)
	m.clipboard = rec.write
	m.Records = []core.TranslationRecord{
		{ID: "0", SourceLang: "en", TargetLang: "zh", Source: "Hello", Translation: "你好"},
		{ID: "1", SourceLang: "OCR", Source: "Scanned text"},
	}
	m = m.refreshHistory(false)

	// Record 0: copies Translation.
	m.selectedRecord = 0
	r, cmd := m.Update(tea.KeyPressMsg{Text: "c", Code: 'c'})
	m = r.(Model)
	if cmd == nil {
		t.Fatal("c on translation record returned nil cmd")
	}
	if msg := cmd(); msg != (clipboardCopiedMsg{}) {
		t.Fatalf("c msg = %#v, want clipboardCopiedMsg{}", msg)
	}
	if len(rec.writes) != 1 || rec.writes[0] != "你好" {
		t.Fatalf("copied %v, want [你好]", rec.writes)
	}

	// Record 1 (OCR, empty Translation): falls back to Source.
	m.selectedRecord = 1
	r, cmd = m.Update(tea.KeyPressMsg{Text: "c", Code: 'c'})
	m = r.(Model)
	if cmd == nil {
		t.Fatal("c on OCR record returned nil cmd")
	}
	_ = cmd()
	if len(rec.writes) != 2 || rec.writes[1] != "Scanned text" {
		t.Fatalf("copied %v, want [你好, Scanned text]", rec.writes)
	}

	// Empty history: no-op.
	empty := newTestModel(t)
	empty.clipboard = rec.write
	_, cmd = empty.Update(tea.KeyPressMsg{Text: "c", Code: 'c'})
	if cmd != nil {
		t.Errorf("c on empty history returned cmd %v, want nil", cmd)
	}

	// Input mode: c inserts character into textarea.
	in, _ := m.enterInputMode()
	in = pressKey(t, in, tea.KeyPressMsg{Text: "c", Code: 'c'})
	if got := in.textArea.Value(); got != "c" {
		t.Errorf("c in input mode produced %q, want %q", got, "c")
	}
}
