package core

import (
	"context"
	"errors"
	"github.com/y0n1d/trans-tui/internal/translator"
	"sync"
)

// ErrSuperseded reports that a translation was abandoned because a newer
// Translate call superseded it (latest-wins). It is a lifecycle outcome, not a
// translation failure, so callers must not surface it as a provider error.
// Cancellation coming from the caller's context (shutdown, deadline, ...) is
// still reported as context.Canceled.
var ErrSuperseded = errors.New("translation superseded by a newer request")

type Service struct {
	translator translator.Translator
	mu         sync.Mutex
	cancel     context.CancelCauseFunc
	seq        uint64
}

// TranslateHooks observes the start and completion edges of a single Translate
// call under Service's latest-wins serialization lock. Callbacks are optional
// and must not call back into Service.
//
// OnStart runs while the lock is held, immediately after cancelling any
// superseded in-flight call and installing this call as active.
//
// OnFinish runs while the lock is held after the provider returns, with the
// resolved result, the final error (already reclassified to ErrSuperseded when
// applicable), and current == true iff no newer translation took over in the
// meantime.
type TranslateHooks struct {
	OnStart  func()
	OnFinish func(result translator.TranslationResult, err error, current bool)
}

func NewService(t translator.Translator) *Service {
	return &Service{translator: t}
}

func (s *Service) Translate(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
	return s.TranslateWithHooks(ctx, req, TranslateHooks{})
}

func (s *Service) TranslateWithHooks(ctx context.Context, req translator.TranslationRequest, hooks TranslateHooks) (translator.TranslationResult, error) {
	req.TargetLang = ResolveTargetLang(req.TargetLang, req.Text)

	var mySeq uint64
	var cancel context.CancelCauseFunc
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.cancel != nil {
			// Latest wins: cancel the in-flight call and tag the cause so that
			// call can tell this apart from an external cancellation.
			s.cancel(ErrSuperseded)
		}
		s.seq++
		mySeq = s.seq
		ctx, cancel = context.WithCancelCause(ctx)
		s.cancel = cancel
		if hooks.OnStart != nil {
			hooks.OnStart()
		}
	}()

	defer cancel(nil)
	result, err := s.translator.Translate(ctx, req)
	if err != nil {
		// Only the cancellation caused by supersession is rewritten; a
		// caller/shutdown cancellation keeps context.Canceled, and a real
		// provider error passes through untouched.
		if errors.Is(err, context.Canceled) && errors.Is(context.Cause(ctx), ErrSuperseded) {
			err = ErrSuperseded
		}
	} else {
		result.TargetLang = req.TargetLang
	}

	if hooks.OnFinish != nil {
		func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			hooks.OnFinish(result, err, s.seq == mySeq)
		}()
	}
	return result, err
}
