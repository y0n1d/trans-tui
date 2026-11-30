package tui

import (
	"errors"
	"testing"

	"github.com/y0n1d/trans-tui/internal/core"
)

var errBoom = errors.New("provider exploded")

// A superseded translation is not a failure. It must arrive as
// TranslationSupersededMsg, never as TranslationErrorMsg — otherwise the
// error panel would show "translation superseded by a newer request" and
// clear Loading while the newer request is still running.
func TestTranslateTextReportsSupersededSeparately(t *testing.T) {
	stub := &stubTranslator{err: core.ErrSuperseded}
	m := New(core.AppState{}, core.NewService(stub), "", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme())
	m.ready = true

	cmd := m.translateText("hello", "auto", "zh")
	if cmd == nil {
		t.Fatal("translateText returned no command")
	}

	msg := cmd()
	if _, isErr := msg.(core.TranslationErrorMsg); isErr {
		t.Fatalf("superseded surfaced as TranslationErrorMsg: %+v", msg)
	}
	if _, ok := msg.(core.TranslationSupersededMsg); !ok {
		t.Fatalf("message = %T, want core.TranslationSupersededMsg", msg)
	}
}

// A real provider error keeps its existing path: it must still become an
// error message.
func TestTranslateTextKeepsRealErrors(t *testing.T) {
	stub := &stubTranslator{err: errBoom}
	m := New(core.AppState{}, core.NewService(stub), "", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme())
	m.ready = true

	msg := m.translateText("hello", "auto", "zh")()
	if _, ok := msg.(core.TranslationErrorMsg); !ok {
		t.Fatalf("message = %T, want core.TranslationErrorMsg", msg)
	}
}

// The no-op handler must leave Loading, Error and LastFailed exactly as the
// newer request set them.
func TestHandleTranslationSupersededTouchesNothing(t *testing.T) {
	m := New(core.AppState{}, nil, "", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme())
	m.Loading = true // the newer request owns this
	m.Error = ""
	failed := &core.TranslationRecord{Source: "older"}
	m.LastFailed = failed
	recordsBefore := len(m.Records)

	next, cmd := mustUpdate(t, m, core.TranslationSupersededMsg{RequestID: "req-old"})

	if cmd != nil {
		t.Errorf("superseded message produced a command: %T", cmd())
	}
	if !next.Loading {
		t.Error("superseded message cleared Loading; the newer request is still running")
	}
	if next.Error != "" {
		t.Errorf("superseded message set Error = %q", next.Error)
	}
	if next.LastFailed != failed {
		t.Errorf("superseded message replaced LastFailed with %+v", next.LastFailed)
	}
	if len(next.Records) != recordsBefore {
		t.Errorf("superseded message appended a record")
	}
}
