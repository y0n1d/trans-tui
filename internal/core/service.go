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
	translator         translator.Translator
	mu                 sync.Mutex
	cancel             context.CancelCauseFunc
	seq                uint64
	directiveDelimiter string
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
	return &Service{
		translator:         t,
		directiveDelimiter: DefaultDirectiveDelimiter,
	}
}

// SetDirectiveDelimiter configures the delimiter used by PrepareRequest when
// inline directive parsing is enabled. An empty delimiter disables directive
// parsing.
func (s *Service) SetDirectiveDelimiter(delimiter string) {
	s.mu.Lock()
	s.directiveDelimiter = delimiter
	s.mu.Unlock()
}

// DirectiveDelimiter returns the currently configured inline directive
// delimiter.
func (s *Service) DirectiveDelimiter() string {
	s.mu.Lock()
	d := s.directiveDelimiter
	s.mu.Unlock()
	return d
}

// PrepareRequest builds a TranslationRequest from raw input text.
//
// When allowDirective is true, rawText is parsed via ParseDirective using the
// service's configured delimiter; otherwise rawText is preserved verbatim
// without directive parsing (protecting Wayland selection and OCR input).
//
// ResolveTargetLang is always evaluated against parsed.Text (never against the
// directive suffix), and DefaultTargetLang records that resolved default so an
// offline fallback provider can safely revert an online-only target language
// override.
func (s *Service) PrepareRequest(rawText, sourceLang, targetLang string, allowDirective bool) (translator.TranslationRequest, ParsedInput) {
	var parsed ParsedInput
	if allowDirective {
		parsed = ParseDirective(rawText, s.DirectiveDelimiter())
	} else {
		parsed = ParsedInput{Text: rawText}
	}

	defaultTarget := ResolveTargetLang(targetLang, parsed.Text)
	req := translator.TranslationRequest{
		Text:              parsed.Text,
		SourceLang:        sourceLang,
		TargetLang:        defaultTarget,
		DefaultTargetLang: defaultTarget,
		Instruction:       parsed.Instruction,
	}
	if parsed.TargetLang != "" {
		req.TargetLang = parsed.TargetLang
	}
	return req, parsed
}

func (s *Service) Translate(ctx context.Context, req translator.TranslationRequest) (translator.TranslationResult, error) {
	return s.TranslateWithHooks(ctx, req, TranslateHooks{})
}

func (s *Service) TranslateWithHooks(ctx context.Context, req translator.TranslationRequest, hooks TranslateHooks) (translator.TranslationResult, error) {
	req.TargetLang = ResolveTargetLang(req.TargetLang, req.Text)
	if req.DefaultTargetLang == LangAuto {
		req.DefaultTargetLang = ResolveTargetLang(LangAuto, req.Text)
	}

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
	} else if result.TargetLang == "" {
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
