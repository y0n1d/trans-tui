package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/translator"
)

// ---------------------------------------------------------------------------
// TranslationStartedMsg: the IPC-initiated translation lifecycle raises and
// clears the existing Loading indicator — no second loading state.
// ---------------------------------------------------------------------------

// TestTranslationStartedMsgSetsLoading pins edge 1+2: the started message
// raises Loading, the view renders the configured loading text at the bottom,
// and the loading row is accounted for in the layout height.
func TestTranslationStartedMsgSetsLoading(t *testing.T) {
	m := newTestModel(t)

	r, _ := m.Update(core.TranslationStartedMsg{RequestID: "req-started-1"})
	next := r.(Model)

	if !next.Loading {
		t.Fatal("TranslationStartedMsg should set Loading")
	}
	view := next.renderView()
	if !strings.Contains(view, next.themeOr().LoadingText) {
		t.Errorf("loading text missing from view: %q", view)
	}
	assertRenderHeight(t, next, "after TranslationStartedMsg")
}

// TestTranslationResultMsgClearsLoadingAfterStarted pins edge 3: the outcome
// message emitted by the IPC handler after the translation finishes clears
// the indicator the started message raised.
func TestTranslationResultMsgClearsLoadingAfterStarted(t *testing.T) {
	m := newTestModel(t)
	r, _ := m.Update(core.TranslationStartedMsg{RequestID: "req-started-2"})
	m = r.(Model)
	if !m.Loading {
		t.Fatal("precondition: TranslationStartedMsg should set Loading")
	}

	r, _ = m.Update(core.TranslationResultMsg{
		RequestID:   "req-started-2",
		Source:      "Hello",
		Translation: "你好",
		SourceLang:  "en",
		TargetLang:  "zh",
	})
	next := r.(Model)

	if next.Loading {
		t.Error("TranslationResultMsg should clear Loading after started")
	}
	if len(next.Records) != 1 {
		t.Errorf("records = %d, want 1", len(next.Records))
	}
}

// TestTranslationErrorMsgClearsLoadingAfterStarted pins edge 4: a failed
// translation also clears the indicator instead of leaving it stuck on.
func TestTranslationErrorMsgClearsLoadingAfterStarted(t *testing.T) {
	m := newTestModel(t)
	r, _ := m.Update(core.TranslationStartedMsg{RequestID: "req-started-3"})
	m = r.(Model)
	if !m.Loading {
		t.Fatal("precondition: TranslationStartedMsg should set Loading")
	}

	r, _ = m.Update(core.TranslationErrorMsg{
		RequestID: "req-started-3",
		Source:    "Hello",
		Error:     "provider boom",
	})
	next := r.(Model)

	if next.Loading {
		t.Error("TranslationErrorMsg should clear Loading after started")
	}
	if next.Error == "" {
		t.Error("TranslationErrorMsg should surface the error")
	}
}

func TestStaleTranslationMessagesIgnoredByRequestID(t *testing.T) {
	t.Run("IPC newer request ignores stale result and stale error", func(t *testing.T) {
		m := newTestModel(t)

		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{RequestID: "req-1"})
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{RequestID: "req-2"})
		if !m.Loading || m.activeRequestID != "req-2" {
			t.Fatalf("precondition: Loading=%v activeRequestID=%q, want true / req-2", m.Loading, m.activeRequestID)
		}

		// Stale result from req-1 must be ignored completely.
		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			RequestID:   "req-1",
			Source:      "old",
			Translation: "旧",
			SourceLang:  "en",
			TargetLang:  "zh",
		})
		if !m.Loading {
			t.Fatal("stale TranslationResultMsg must not clear Loading")
		}
		if len(m.Records) != 0 {
			t.Fatalf("stale TranslationResultMsg corrupted history: records = %d, want 0", len(m.Records))
		}
		if m.activeRequestID != "req-2" {
			t.Errorf("activeRequestID = %q, want req-2", m.activeRequestID)
		}

		// Stale error from req-1 must also be ignored completely.
		m, _ = mustUpdate(t, m, core.TranslationErrorMsg{
			RequestID: "req-1",
			Source:    "old",
			Error:     "stale network error",
		})
		if !m.Loading {
			t.Fatal("stale TranslationErrorMsg must not clear Loading")
		}
		if m.Error != "" {
			t.Fatalf("stale TranslationErrorMsg set Error = %q, want empty", m.Error)
		}
		if m.LastFailed != nil {
			t.Fatalf("stale TranslationErrorMsg overwrote LastFailed = %+v, want nil", m.LastFailed)
		}

		// Matching result from req-2 clears Loading and appends the record.
		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			RequestID:   "req-2",
			Source:      "new",
			Translation: "新",
			SourceLang:  "en",
			TargetLang:  "zh",
		})
		if m.Loading {
			t.Error("matching TranslationResultMsg must clear Loading")
		}
		if len(m.Records) != 1 || m.Records[0].ID != "req-2" || m.Records[0].Translation != "新" {
			t.Fatalf("unexpected records after matching result: %+v", m.Records)
		}
	})

	t.Run("TUI-initiated request carries unique RequestID and stale reply is dropped", func(t *testing.T) {
		stub := &stubTranslator{result: translator.TranslationResult{Translation: "旧译文"}}
		m := New(core.AppState{}, core.NewService(stub), "initial text", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme())
		m, schedCmd := mustUpdate(t, m, tea.WindowSizeMsg{Width: 60, Height: 16})
		if schedCmd == nil {
			t.Fatal("expected initial translation schedule cmd")
		}
		m, initCmd := mustUpdate(t, m, schedCmd())
		if initCmd == nil {
			t.Fatal("expected initial translation cmd")
		}
		initReqID := m.activeRequestID
		if initReqID == "" {
			t.Fatal("handleInitialTranslation must assign a non-empty activeRequestID")
		}

		// A newer IPC translation takes over before the initial translation finishes.
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{RequestID: "ipc-newer"})
		if m.activeRequestID != "ipc-newer" {
			t.Fatalf("activeRequestID = %q, want ipc-newer", m.activeRequestID)
		}

		// Execute the older TUI-initiated command; its message must carry initReqID
		// and be ignored by the model because ipc-newer is now active.
		staleMsg := initCmd()
		resMsg, ok := staleMsg.(core.TranslationResultMsg)
		if !ok {
			t.Fatalf("initCmd produced %T, want TranslationResultMsg", staleMsg)
		}
		if resMsg.RequestID != initReqID {
			t.Fatalf("TranslationResultMsg.RequestID = %q, want %q", resMsg.RequestID, initReqID)
		}

		m, _ = mustUpdate(t, m, resMsg)
		if !m.Loading {
			t.Fatal("stale TUI-initiated TranslationResultMsg cleared Loading while ipc-newer was active")
		}
		if len(m.Records) != 0 {
			t.Fatalf("stale TUI-initiated TranslationResultMsg appended record: %+v", m.Records)
		}
	})

	t.Run("empty RequestID remains compatible with legacy callers", func(t *testing.T) {
		m := newTestModel(t)
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{RequestID: "req-active"})

		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			RequestID:   "",
			Source:      "legacy",
			Translation: "兼容",
			SourceLang:  "en",
			TargetLang:  "zh",
		})
		if m.Loading {
			t.Error("empty RequestID result should remain accepted for compatibility")
		}
		if len(m.Records) != 1 || m.Records[0].Translation != "兼容" {
			t.Fatalf("unexpected records: %+v", m.Records)
		}
	})
}

type blockingTranslator struct {
	started chan struct{}
}

func (b *blockingTranslator) Translate(ctx context.Context, _ translator.TranslationRequest) (translator.TranslationResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return translator.TranslationResult{}, ctx.Err()
}

func TestWithContextCancelsInFlightTUITranslations(t *testing.T) {
	t.Run("SubmitInput respects WithContext cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		blocker := &blockingTranslator{started: make(chan struct{}, 1)}
		m := New(core.AppState{}, core.NewService(blocker), "", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme()).
			WithContext(ctx)
		m, _ = mustUpdate(t, m, tea.WindowSizeMsg{Width: 60, Height: 16})
		m, _ = mustUpdate(t, m, core.EnterInputModeMsg{})
		m.textArea.SetValue("cancel me")

		m, cmd := mustUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("SubmitInput must return translation command")
		}
		reqID := m.activeRequestID
		if reqID == "" {
			t.Fatal("SubmitInput must set activeRequestID")
		}

		msgCh := make(chan tea.Msg, 1)
		go func() {
			msgCh <- cmd()
		}()

		select {
		case <-blocker.started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for translation to start")
		}

		cancel()

		select {
		case msg := <-msgCh:
			errMsg, ok := msg.(core.TranslationErrorMsg)
			if !ok {
				t.Fatalf("cancelled translation produced %T, want TranslationErrorMsg", msg)
			}
			if errMsg.RequestID != reqID {
				t.Errorf("error RequestID = %q, want %q", errMsg.RequestID, reqID)
			}
			if !strings.Contains(errMsg.Error, context.Canceled.Error()) {
				t.Errorf("error = %q, want substring %q", errMsg.Error, context.Canceled.Error())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cancelling WithContext did not cancel in-flight SubmitInput translation")
		}
	})

	t.Run("handleInitialTranslation respects WithContext cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		blocker := &blockingTranslator{started: make(chan struct{}, 1)}
		m := New(core.AppState{}, core.NewService(blocker), "hello startup", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme()).
			WithContext(ctx)
		m, schedCmd := mustUpdate(t, m, tea.WindowSizeMsg{Width: 60, Height: 16})
		m, cmd := mustUpdate(t, m, schedCmd())
		if cmd == nil {
			t.Fatal("handleInitialTranslation must return translation command")
		}
		reqID := m.activeRequestID

		msgCh := make(chan tea.Msg, 1)
		go func() {
			msgCh <- cmd()
		}()

		select {
		case <-blocker.started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial translation to start")
		}

		cancel()

		select {
		case msg := <-msgCh:
			errMsg, ok := msg.(core.TranslationErrorMsg)
			if !ok {
				t.Fatalf("cancelled initial translation produced %T, want TranslationErrorMsg", msg)
			}
			if errMsg.RequestID != reqID {
				t.Errorf("error RequestID = %q, want %q", errMsg.RequestID, reqID)
			}
			if !strings.Contains(errMsg.Error, context.Canceled.Error()) {
				t.Errorf("error = %q, want substring %q", errMsg.Error, context.Canceled.Error())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cancelling WithContext did not cancel in-flight initial translation")
		}
	})

	t.Run("WithContext(nil) falls back to Background", func(t *testing.T) {
		stub := &stubTranslator{err: errors.New("boom")}
		m := New(core.AppState{}, core.NewService(stub), "hi", "auto", "zh", false, false, DefaultKeyMap(), DefaultTheme()).
			WithContext(nil)
		m, schedCmd := mustUpdate(t, m, tea.WindowSizeMsg{Width: 60, Height: 16})
		m, cmd := mustUpdate(t, m, schedCmd())
		msg := cmd()
		errMsg, ok := msg.(core.TranslationErrorMsg)
		if !ok {
			t.Fatalf("got %T, want TranslationErrorMsg", msg)
		}
		if errMsg.Error != "boom" || errMsg.RequestID == "" || errMsg.RequestID != m.activeRequestID {
			t.Fatalf("unexpected error message %+v (activeRequestID=%q)", errMsg, m.activeRequestID)
		}
	})
}
