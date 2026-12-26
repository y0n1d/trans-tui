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
// call. Callbacks are optional and are invoked without holding Service's mutex,
// so blocking operations or re-entrant calls into Service cannot deadlock.
//
// OnStart runs immediately after releasing the lock once any superseded
// in-flight call has been cancelled and this call has been assigned its
// monotonic sequence number seq.
//
// OnFinish runs after the provider returns and the lock is released, with the
// same seq, the resolved result, the final error (already reclassified to
// ErrSuperseded when applicable), and current == true iff no newer translation
// took over before completion.
type TranslateHooks struct {
	OnStart  func(seq uint64)
	OnFinish func(seq uint64, result translator.TranslationResult, err error, current bool)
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
	s.mu.Lock()
	if s.cancel != nil {
		// Latest wins: cancel the in-flight call and tag the cause so that
		// call can tell this apart from an external cancellation.
		s.cancel(ErrSuperseded)
	}
	s.seq++
	mySeq = s.seq
	ctx, cancel = context.WithCancelCause(ctx)
	s.cancel = cancel
	s.mu.Unlock()

	defer cancel(nil)

	if hooks.OnStart != nil {
		hooks.OnStart(mySeq)
	}

	var result translator.TranslationResult
	err := ctx.Err()
	if err == nil {
		result, err = s.translator.Translate(ctx, req)
	}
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
		s.mu.Lock()
		current := s.seq == mySeq
		s.mu.Unlock()
		hooks.OnFinish(mySeq, result, err, current)
	}
	return result, err
}
