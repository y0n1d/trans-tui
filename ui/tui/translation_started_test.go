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

func TestStaleTranslationMessagesIgnoredBySeq(t *testing.T) {
	t.Run("newer Seq ignores stale result, error, and delayed started", func(t *testing.T) {
		m := newTestModel(t)

		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 1, RequestID: "req-1"})
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 2, RequestID: "req-2"})
		if !m.Loading || m.activeSeq != 2 {
			t.Fatalf("precondition: Loading=%v activeSeq=%d, want true / 2", m.Loading, m.activeSeq)
		}

		// Stale result from Seq 1 must be ignored completely.
		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			Seq:         1,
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
		if m.activeSeq != 2 {
			t.Errorf("activeSeq = %d, want 2", m.activeSeq)
		}

		// Stale error from Seq 1 must also be ignored completely.
		m, _ = mustUpdate(t, m, core.TranslationErrorMsg{
			Seq:       1,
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

		// Matching result from Seq 2 clears Loading and appends the record.
		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			Seq:         2,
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

		// Delayed TranslationStartedMsg for Seq 1 or Seq 2 arriving after Result(2)
		// must be ignored so Loading does not re-engage permanently.
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 1, RequestID: "req-1"})
		if m.Loading {
			t.Fatal("delayed TranslationStartedMsg{Seq:1} re-enabled Loading after Seq 2 finished")
		}
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 2, RequestID: "req-2"})
		if m.Loading {
			t.Fatal("out-of-order TranslationStartedMsg{Seq:2} re-enabled Loading after Seq 2 finished")
		}
	})

	t.Run("delayed IPC Started{Seq:1} does not drop winning TUI Result{Seq:2}", func(t *testing.T) {
		m := newTestModel(t)

		// Case A: delayed Started{Seq:1} arrives before TUI Result{Seq:2}.
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 1, RequestID: "ipc-1"})
		if !m.Loading || m.activeSeq != 1 {
			t.Fatalf("precondition: Loading=%v activeSeq=%d, want true / 1", m.Loading, m.activeSeq)
		}
		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			Seq:         2,
			RequestID:   "tui-1",
			Source:      "new",
			Translation: "胜出",
			SourceLang:  "en",
			TargetLang:  "zh",
		})
		if m.Loading {
			t.Fatal("winning TUI Result{Seq:2} must clear Loading")
		}
		if m.activeSeq != 2 {
			t.Errorf("activeSeq = %d, want 2", m.activeSeq)
		}
		if len(m.Records) != 1 || m.Records[0].Translation != "胜出" {
			t.Fatalf("records = %+v, want single winning record", m.Records)
		}

		// Case B: delayed Started{Seq:1} arrives after TUI Result{Seq:2}.
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 1, RequestID: "ipc-1"})
		if m.Loading {
			t.Fatal("delayed Started{Seq:1} after Result{Seq:2} must not re-enable Loading")
		}
	})

	t.Run("TUI-initiated request carries Service Seq and stale reply is dropped", func(t *testing.T) {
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

		// Execute the initial TUI command so it gets Service Seq=1.
		staleMsg := initCmd()
		resMsg, ok := staleMsg.(core.TranslationResultMsg)
		if !ok {
			t.Fatalf("initCmd produced %T, want TranslationResultMsg", staleMsg)
		}
		if resMsg.Seq != 1 || resMsg.RequestID == "" {
			t.Fatalf("TranslationResultMsg = %+v, want Seq=1 and non-empty RequestID", resMsg)
		}

		// A newer IPC translation (Seq=2) takes over before resMsg reaches Model.
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 2, RequestID: "ipc-newer"})
		if m.activeSeq != 2 {
			t.Fatalf("activeSeq = %d, want 2", m.activeSeq)
		}

		m, _ = mustUpdate(t, m, resMsg)
		if !m.Loading {
			t.Fatal("stale TUI-initiated TranslationResultMsg cleared Loading while Seq 2 was active")
		}
		if len(m.Records) != 0 {
			t.Fatalf("stale TUI-initiated TranslationResultMsg appended record: %+v", m.Records)
		}
	})

	t.Run("zero Seq remains compatible with legacy callers without downgrading activeSeq", func(t *testing.T) {
		m := newTestModel(t)
		m, _ = mustUpdate(t, m, core.TranslationStartedMsg{Seq: 5, RequestID: "req-active"})

		m, _ = mustUpdate(t, m, core.TranslationResultMsg{
			Seq:         0,
			RequestID:   "",
			Source:      "legacy",
			Translation: "兼容",
			SourceLang:  "en",
			TargetLang:  "zh",
		})
		if m.Loading {
			t.Error("zero Seq result should remain accepted for compatibility")
		}
		if m.activeSeq != 5 {
			t.Errorf("activeSeq = %d, want 5 (must not downgrade on Seq=0)", m.activeSeq)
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
			if errMsg.Seq != 1 || errMsg.RequestID == "" {
				t.Errorf("error msg = %+v, want Seq=1 and non-empty RequestID", errMsg)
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
			if errMsg.Seq != 1 || errMsg.RequestID == "" {
				t.Errorf("error msg = %+v, want Seq=1 and non-empty RequestID", errMsg)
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
		if errMsg.Error != "boom" || errMsg.RequestID == "" || errMsg.Seq != 1 {
			t.Fatalf("unexpected error message %+v", errMsg)
		}
	})
}
