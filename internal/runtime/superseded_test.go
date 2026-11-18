package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/y0n1d/trans-tui/internal/config"
	"github.com/y0n1d/trans-tui/internal/core"
	"github.com/y0n1d/trans-tui/internal/ipc"
	"github.com/y0n1d/trans-tui/internal/translator"
)

// A translate request that loses the latest-wins race must not push a
// TranslationErrorMsg into the TUI: the newer request owns Loading and the
// error panel. The still-waiting client does learn its request was abandoned.
func TestIPCHandlerSupersededDoesNotReachTUI(t *testing.T) {
	stub := &stubTranslator{err: core.ErrSuperseded}
	svc := core.NewService(stub)
	ch := make(chan tea.Msg, 4)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	resp := handler(context.Background(), ipc.Request{
		Version:    ipc.ProtocolVersion,
		Type:       ipc.TypeTranslate,
		RequestID:  "req-old",
		Text:       "hello",
		SourceLang: "auto",
		TargetLang: "auto",
	})

	if resp.OK {
		t.Error("superseded request reported OK=true")
	}
	if !errors.Is(errors.New(resp.Error), core.ErrSuperseded) &&
		resp.Error != core.ErrSuperseded.Error() {
		t.Errorf("response error = %q, want %q", resp.Error, core.ErrSuperseded.Error())
	}

	// Exactly one message: TranslationStartedMsg. No error message may follow.
	var msgs []tea.Msg
	for {
		select {
		case msg := <-ch:
			msgs = append(msgs, msg)
		default:
			goto drained
		}
	}
drained:
	if len(msgs) != 1 {
		t.Fatalf("handler sent %d messages, want 1 (started only): %T", len(msgs), msgs)
	}
	if _, ok := msgs[0].(core.TranslationStartedMsg); !ok {
		t.Errorf("message = %T, want core.TranslationStartedMsg", msgs[0])
	}
}

// A real provider error still reaches the TUI as an error, with the same
// response shape as before.
func TestIPCHandlerRealErrorReachesTUI(t *testing.T) {
	wantErr := errors.New("provider exploded")
	stub := &stubTranslator{err: wantErr}
	svc := core.NewService(stub)
	ch := make(chan tea.Msg, 4)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	resp := handler(context.Background(), ipc.Request{
		Version:   ipc.ProtocolVersion,
		Type:      ipc.TypeTranslate,
		RequestID: "req-bad",
		Text:      "hello",
	})

	if resp.OK || resp.Error != wantErr.Error() {
		t.Errorf("response = %+v, want OK=false error=%q", resp, wantErr)
	}

	var gotError bool
	for {
		select {
		case msg := <-ch:
			if em, ok := msg.(core.TranslationErrorMsg); ok {
				gotError = true
				if em.Error != wantErr.Error() {
					t.Errorf("TranslationErrorMsg.Error = %q, want %q", em.Error, wantErr)
				}
			}
		case <-time.After(50 * time.Millisecond):
			if !gotError {
				t.Fatal("real provider error did not reach the TUI")
			}
			return
		}
	}
}

// A successful translation must still emit exactly started + result.
func TestIPCHandlerSuccessStillEmitsStartedAndResult(t *testing.T) {
	stub := &stubTranslator{
		result: translator.TranslationResult{
			Translation: "你好",
			Provider:    "p",
			Model:       "m",
			TargetLang:  "zh",
		},
	}
	svc := core.NewService(stub)
	ch := make(chan tea.Msg, 4)
	handler := newIPCHandler(config.DefaultConfig(), svc, ch)

	resp := handler(context.Background(), ipc.Request{
		Version:   ipc.ProtocolVersion,
		Type:      ipc.TypeTranslate,
		RequestID: "req-ok",
		Text:      "hello",
	})
	if !resp.OK {
		t.Fatalf("response not OK: %+v", resp)
	}

	var msgs []tea.Msg
	for {
		select {
		case msg := <-ch:
			msgs = append(msgs, msg)
		default:
			goto done
		}
	}
done:
	if len(msgs) != 2 {
		t.Fatalf("handler sent %d messages, want 2", len(msgs))
	}
	if _, ok := msgs[0].(core.TranslationStartedMsg); !ok {
		t.Errorf("first message = %T, want TranslationStartedMsg", msgs[0])
	}
	if _, ok := msgs[1].(core.TranslationResultMsg); !ok {
		t.Errorf("second message = %T, want TranslationResultMsg", msgs[1])
	}
}
