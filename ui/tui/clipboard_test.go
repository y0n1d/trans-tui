package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
)

// clipboardRecorder is a fake clipboardWrite that records what was copied.
type clipboardRecorder struct {
	writes []string
	err    error
}

func (c *clipboardRecorder) write(text string) error {
	c.writes = append(c.writes, text)
	return c.err
}

func clipboardModel(rec *clipboardRecorder, records []core.TranslationRecord, width int) Model {
	model := Model{
		terminalWidth:  width,
		terminalHeight: 24,
		viewport:       viewportForTest(width, 20),
		ready:          true,
		clipboard:      rec.write,
	}
	model.Records = append(model.Records, records...)
	model.buildSemanticMap(model.Records, width)
	model.viewport.SetContent(model.renderRecordsWithHighlight())
	return model
}

// dragSelect performs press -> motion -> release and executes the command
// returned by the release, returning the resulting model and the message the
// command produced (nil on success).
func dragSelect(t *testing.T, model Model, x0, y0, x1, y1 int) (Model, tea.Msg) {
	t.Helper()
	r, _ := model.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x0, Y: y0})
	m := r.(Model)
	r, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: x1, Y: y1})
	m = r.(Model)
	r, cmd := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x1, Y: y1})
	m = r.(Model)
	if cmd == nil {
		return m, nil
	}
	return m, cmd()
}

func TestReleaseCopiesAndClearsSelection(t *testing.T) {
	rec := &clipboardRecorder{}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}, 80)

	screenY := firstSelectableRow(model) + 1
	before := model.viewport.View()

	m, _ := dragSelect(t, model, 2, screenY, 8, screenY) // cells 0..5 -> "Hello "

	if len(rec.writes) != 1 {
		t.Fatalf("expected exactly 1 clipboard write, got %d (%q)", len(rec.writes), rec.writes)
	}
	if rec.writes[0] != "Hello " {
		t.Errorf("copied %q, want %q", rec.writes[0], "Hello ")
	}
	if m.sel != (selection{}) {
		t.Errorf("selection should be cleared after release, got %+v", m.sel)
	}
	if m.viewport.View() != before {
		t.Error("viewport should return to the unselected state after release")
	}
}

func TestEmptySelectionDoesNotCopy(t *testing.T) {
	rec := &clipboardRecorder{}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello", TargetLang: "ja", Translation: "你好"},
	}, 80)

	screenY := firstSelectableRow(model) + 1

	// Plain click: press and release at the same point.
	r, _ := model.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 4, Y: screenY})
	m := r.(Model)
	r, cmd := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 4, Y: screenY})
	m = r.(Model)

	if cmd != nil {
		if msg := cmd(); msg != nil {
			t.Errorf("empty selection produced a message: %#v", msg)
		}
	}
	if len(rec.writes) != 0 {
		t.Errorf("empty selection must not write to clipboard, got %q", rec.writes)
	}
	if m.sel != (selection{}) {
		t.Errorf("selection should be cleared after click, got %+v", m.sel)
	}
}

func TestReverseSelectionAutoCopy(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}

	for _, tc := range []struct {
		name       string
		x0, x1     int
		wantCopied string
	}{
		{"forward", 2, 8, "Hello "},
		{"reverse", 8, 2, "Hello "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &clipboardRecorder{}
			model := clipboardModel(rec, records, 80)
			screenY := firstSelectableRow(model) + 1

			m, _ := dragSelect(t, model, tc.x0, screenY, tc.x1, screenY)

			if len(rec.writes) != 1 || rec.writes[0] != tc.wantCopied {
				t.Errorf("copied %q, want %q", rec.writes, tc.wantCopied)
			}
			if m.sel != (selection{}) {
				t.Errorf("selection should be cleared, got %+v", m.sel)
			}
		})
	}
}

func TestWrappedSelectionAutoCopy(t *testing.T) {
	const width = 30
	text := "abcdefghijklmnopqrstuvwxyz0123456789"
	rec := &clipboardRecorder{}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "en", Source: text, TargetLang: "ja", Translation: "翻訳"},
	}, width)

	var srcRows []int
	for i, row := range model.semRows {
		if row.Selectable && row.LineID == 0 {
			srcRows = append(srcRows, i)
		}
	}
	if len(srcRows) < 2 {
		t.Fatalf("expected wrapped source rows, got %d", len(srcRows))
	}

	first := srcRows[0]
	last := srcRows[len(srcRows)-1]
	pressX := model.semRows[first].ScreenX0
	pressY := first + 1
	// Release past the end of the last row; clampDragPoint clamps to the row.
	releaseX := model.semRows[last].ScreenX1 + 5
	releaseY := last + 1

	m, _ := dragSelect(t, model, pressX, pressY, releaseX, releaseY)

	if len(rec.writes) != 1 {
		t.Fatalf("expected 1 clipboard write, got %d (%q)", len(rec.writes), rec.writes)
	}
	want := text
	if rec.writes[0] != want {
		t.Errorf("copied %q, want %q", rec.writes[0], want)
	}
	if m.sel != (selection{}) {
		t.Errorf("selection should be cleared, got %+v", m.sel)
	}
}

func TestCJKSelectionAutoCopy(t *testing.T) {
	rec := &clipboardRecorder{}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "zh", Source: "你好世界", TargetLang: "en", Translation: "Hello world"},
	}, 80)

	screenY := firstSelectableRow(model) + 1
	// Source is "你好世界": cells 0..3 are 你 and 好.
	m, _ := dragSelect(t, model, 2, screenY, 6, screenY)

	if len(rec.writes) != 1 {
		t.Fatalf("expected 1 clipboard write, got %d (%q)", len(rec.writes), rec.writes)
	}
	if rec.writes[0] != "你好" {
		t.Errorf("copied %q, want %q", rec.writes[0], "你好")
	}
	if m.sel != (selection{}) {
		t.Errorf("selection should be cleared, got %+v", m.sel)
	}
}

func TestCJKHalfCellDragAndClickHighlight(t *testing.T) {
	records := []core.TranslationRecord{
		{SourceLang: "zh", Source: "你好世界", TargetLang: "en", Translation: "Hello world"},
		{SourceLang: "zh", Source: "第二条", TargetLang: "en", Translation: "Second"},
	}

	t.Run("drag from right half of wide char to left half of next copies and does not misclassify as click", func(t *testing.T) {
		rec := &clipboardRecorder{}
		model := clipboardModel(rec, records, 80)
		model.selectedRecord = 1 // active on record 1; dragging inside record 0 must NOT switch active record

		srcRow := firstSelectableRow(model)
		row := model.semRows[srcRow]
		screenY := srcRow + 1 // +1 for header

		// "你好世界": '你' occupies cells [0, 1], '好' occupies [2, 3].
		// Drag from right half of '你' (cell 1) to left half of '好' (cell 2).
		m, _ := dragSelect(t, model, row.ScreenX0+1, screenY, row.ScreenX0+2, screenY)

		if len(rec.writes) != 1 || rec.writes[0] != "你" {
			t.Fatalf("copied = %q, want [你]", rec.writes)
		}
		if m.selectedRecord != 1 {
			t.Errorf("selectedRecord = %d, want 1 (drag must not be misclassified as click)", m.selectedRecord)
		}
	})

	t.Run("reverse drag from left half of next char to right half of previous copies wide char", func(t *testing.T) {
		rec := &clipboardRecorder{}
		model := clipboardModel(rec, records, 80)
		srcRow := firstSelectableRow(model)
		row := model.semRows[srcRow]
		screenY := srcRow + 1

		_, _ = dragSelect(t, model, row.ScreenX0+2, screenY, row.ScreenX0+1, screenY)
		if len(rec.writes) != 1 || rec.writes[0] != "你" {
			t.Fatalf("reverse half-cell copied = %q, want [你]", rec.writes)
		}
	})

	t.Run("drag from right half of first char to right half of second copies both", func(t *testing.T) {
		rec := &clipboardRecorder{}
		model := clipboardModel(rec, records, 80)
		srcRow := firstSelectableRow(model)
		row := model.semRows[srcRow]
		screenY := srcRow + 1

		_, _ = dragSelect(t, model, row.ScreenX0+1, screenY, row.ScreenX0+3, screenY)
		if len(rec.writes) != 1 || rec.writes[0] != "你好" {
			t.Fatalf("half-cell span copied = %q, want [你好]", rec.writes)
		}
	})

	t.Run("press on right half highlights wide char and plain release still selects card", func(t *testing.T) {
		rec := &clipboardRecorder{}
		model := clipboardModel(rec, records, 80)
		model.selectedRecord = 1
		before := model.viewport.View()

		srcRow := firstSelectableRow(model)
		row := model.semRows[srcRow]
		screenY := srcRow + 1

		r, _ := model.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: row.ScreenX0 + 1, Y: screenY})
		m := r.(Model)
		if m.viewport.View() == before {
			t.Error("pressing on right half of CJK char must render selection highlight")
		}

		r, cmd := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: row.ScreenX0 + 1, Y: screenY})
		m = r.(Model)
		if cmd != nil {
			t.Errorf("plain click on right half should not emit clipboard cmd")
		}
		if len(rec.writes) != 0 {
			t.Errorf("plain click copied %q, want nothing", rec.writes)
		}
		if m.selectedRecord != 0 {
			t.Errorf("plain click on record 0 should select record 0, got %d", m.selectedRecord)
		}
	})
}

func TestWindowSizeClearsActiveSelection(t *testing.T) {
	rec := &clipboardRecorder{}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "zh", Translation: "你好世界"},
	}, 80)

	srcRow := firstSelectableRow(model)
	screenY := srcRow + 1

	// Begin dragging in history without releasing.
	r, _ := model.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: screenY})
	m := r.(Model)
	r, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 7, Y: screenY})
	m = r.(Model)
	if !m.sel.selecting || !m.clickPressed {
		t.Fatal("precondition: expected active drag selection and clickPressed")
	}

	// Resize mid-drag must clear stale selection anchors and click state.
	r, _ = m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	m = r.(Model)
	if m.sel != (selection{}) {
		t.Fatalf("WindowSizeMsg must clear m.sel, got %+v", m.sel)
	}
	if m.clickPressed || m.clickRecord != -1 {
		t.Fatalf("WindowSizeMsg must clear click tracking, got pressed=%v record=%d", m.clickPressed, m.clickRecord)
	}

	// Late motion/release after resize must not panic or copy stale selection.
	r, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 10, Y: screenY})
	m = r.(Model)
	r, cmd := m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 10, Y: screenY})
	_ = r.(Model)
	if cmd != nil {
		t.Fatal("late release after resize must not emit a copy command")
	}
	if len(rec.writes) != 0 {
		t.Fatalf("late release after resize copied %q, want nothing", rec.writes)
	}
}

func TestCopyFailureDoesNotBreakUI(t *testing.T) {
	rec := &clipboardRecorder{err: errors.New("stderr closed")}
	model := clipboardModel(rec, []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}, 80)

	screenY := firstSelectableRow(model) + 1

	m, msg := dragSelect(t, model, 2, screenY, 8, screenY)
	if len(rec.writes) != 1 {
		t.Fatalf("copy should be attempted once, got %d", len(rec.writes))
	}
	if msg == nil {
		t.Fatal("expected a clipboard error message")
	}
	errMsg, ok := msg.(clipboardErrorMsg)
	if !ok {
		t.Fatalf("expected clipboardErrorMsg, got %T", msg)
	}

	// The error must be handled without disturbing the cleared selection.
	r, _ := m.Update(errMsg)
	m = r.(Model)

	if m.sel != (selection{}) {
		t.Errorf("selection should stay cleared after copy failure, got %+v", m.sel)
	}
	if !strings.Contains(m.Error, "clipboard copy failed") {
		t.Errorf("expected a copy error in the error panel, got %q", m.Error)
	}
	if got := lipgloss.Height(m.renderView()); got != m.terminalHeight {
		t.Errorf("view height = %d, want %d (UI must stay consistent)", got, m.terminalHeight)
	}
}

func TestCopySuccessEmitsCopiedMsgAndShowsTopRightNotice(t *testing.T) {
	rec := &clipboardRecorder{}
	records := []core.TranslationRecord{
		{SourceLang: "en", Source: "Hello World", TargetLang: "ja", Translation: "こんにちは世界"},
	}

	// 1. Mouse drag-copy emits clipboardCopiedMsg.
	dragModel := clipboardModel(rec, records, 80)
	screenY := firstSelectableRow(dragModel) + 1
	if _, msg := dragSelect(t, dragModel, 2, screenY, 8, screenY); msg != (clipboardCopiedMsg{}) {
		t.Fatalf("drag copy msg = %#v, want clipboardCopiedMsg{}", msg)
	}

	// 2. Normal-mode copy_record ("c") emits clipboardCopiedMsg.
	recModel := clipboardModel(rec, records, 80)
	recModel.keyMap = DefaultKeyMap()
	_, cmd := recModel.Update(tea.KeyPressMsg{Text: "c", Code: 'c'})
	if cmd == nil {
		t.Fatal("copy_record returned nil cmd")
	}
	if msg := cmd(); msg != (clipboardCopiedMsg{}) {
		t.Fatalf("copy_record msg = %#v, want clipboardCopiedMsg{}", msg)
	}

	// 3. Input-mode copy_selection emits clipboardCopiedMsg.
	inModel := New(core.AppState{}, &core.Service{}, "", "auto", "auto", true, false, DefaultKeyMap(), DefaultTheme())
	inModel.clipboard = rec.write
	inModel.textArea.SetValue("hello world")
	inModel.textArea.BeginSelection(0, 0)
	inModel.textArea.ExtendSelection(5, 0)
	inModel.textArea.EndSelection()
	_, cmd = inModel.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift})
	if cmd == nil {
		t.Fatal("input copy_selection returned nil cmd")
	}
	if msg := cmd(); msg != (clipboardCopiedMsg{}) {
		t.Fatalf("input copy_selection msg = %#v, want clipboardCopiedMsg{}", msg)
	}

	// 4. Feeding clipboardCopiedMsg shows top-right notice in both header modes
	// and narrow widths without altering total view height.
	for _, headerEnabled := range []bool{true, false} {
		for _, width := range []int{60, 20, 6} {
			m := newAppearanceModel(t, themeWith(func(a *config.AppearanceConfig) {
				a.Header.Enabled = headerEnabled
			}), width, 12)
			m.Records = append(m.Records, records...)
			m = m.refreshHistory(false)

			r, tickCmd := m.Update(clipboardCopiedMsg{})
			m = r.(Model)
			if !m.copyNoticeVisible {
				t.Fatalf("header=%v width=%d: copyNoticeVisible = false, want true", headerEnabled, width)
			}
			if tickCmd == nil {
				t.Fatalf("header=%v width=%d: expected non-nil expiry tick cmd", headerEnabled, width)
			}
			view := m.renderView()
			if got := lipgloss.Height(view); got != 12 {
				t.Fatalf("header=%v width=%d: view height = %d, want 12", headerEnabled, width, got)
			}
			if headerEnabled {
				if hdrW := xansi.StringWidth(m.renderHeader()); hdrW > width {
					t.Fatalf("header=%v width=%d: renderHeader width = %d > %d", headerEnabled, width, hdrW, width)
				}
			}
			surfaceRow0 := strings.Split(m.surfaceView(), "\n")[0]
			if gotW := xansi.StringWidth(surfaceRow0); gotW != width {
				t.Fatalf("header=%v width=%d: surface row 0 width = %d, want %d", headerEnabled, width, gotW, width)
			}
			if width >= 20 && !strings.Contains(surfaceRow0, "Copied") {
				t.Errorf("header=%v width=%d: row 0 missing notice: %q", headerEnabled, width, surfaceRow0)
			}
		}
	}

	// 5. Expiry timer versioning: stale timer id must not hide a newer notice.
	m := newAppearanceModel(t, DefaultTheme(), 60, 12)
	r, _ := m.Update(clipboardCopiedMsg{})
	m = r.(Model)
	firstID := m.copyNoticeID
	r, _ = m.Update(clipboardCopiedMsg{})
	m = r.(Model)
	secondID := m.copyNoticeID
	if secondID <= firstID {
		t.Fatalf("copyNoticeID did not increment: first=%d second=%d", firstID, secondID)
	}
	r, _ = m.Update(copyNoticeExpiredMsg{id: firstID})
	m = r.(Model)
	if !m.copyNoticeVisible {
		t.Error("stale copyNoticeExpiredMsg hid the active notice")
	}
	r, _ = m.Update(copyNoticeExpiredMsg{id: secondID})
	m = r.(Model)
	if m.copyNoticeVisible {
		t.Error("matching copyNoticeExpiredMsg did not hide the notice")
	}

	// 6. Disabled copy_notice suppresses notice and returns nil cmd.
	disabled := newAppearanceModel(t, themeWith(func(a *config.AppearanceConfig) {
		a.CopyNotice.Enabled = false
	}), 60, 12)
	r, cmd = disabled.Update(clipboardCopiedMsg{})
	disabled = r.(Model)
	if disabled.copyNoticeVisible || cmd != nil {
		t.Errorf("disabled copy_notice: visible=%v cmd=%v, want false/nil", disabled.copyNoticeVisible, cmd)
	}
}
