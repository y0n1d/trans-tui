package translator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
)

// FallbackTranslator wraps a primary Translator and transparently falls back to
// a secondary Translator when the primary fails with a transient reachability,
// timeout, or server error.
type FallbackTranslator struct {
	primary  Translator
	fallback Translator
}

// NewFallbackTranslator returns a Translator that attempts primary first and
// falls back to fallback on eligible transient/network errors.
func NewFallbackTranslator(primary, fallback Translator) *FallbackTranslator {
	return &FallbackTranslator{
		primary:  primary,
		fallback: fallback,
	}
}

// Translate executes primary.Translate first. If it fails with an eligible
// transient/network error and the caller context is still active, Translate
// delegates to fallback.Translate, stripping any online-only instruction and
// reverting any directive-overridden TargetLang to DefaultTargetLang before
// calling fallback. On fallback success, it labels the returned result's Model,
// sets UsedFallback, and records DirectiveIgnored/DirectiveNotice when a
// directive or target-language override was dropped.
func (f *FallbackTranslator) Translate(ctx context.Context, req TranslationRequest) (TranslationResult, error) {
	if f == nil || f.primary == nil {
		return TranslationResult{}, errors.New("fallback translator: primary translator is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	res, err := f.primary.Translate(ctx, req)
	if err == nil {
		return res, nil
	}

	// Never fall back on caller cancellation or supersession.
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return TranslationResult{}, err
	}
	if f.fallback == nil || !shouldFallback(err) {
		return TranslationResult{}, err
	}

	hadInstruction := strings.TrimSpace(req.Instruction) != ""
	hadTargetOverride := req.DefaultTargetLang != "" && req.DefaultTargetLang != req.TargetLang

	fallbackReq := req
	fallbackReq.Instruction = ""
	if hadTargetOverride {
		fallbackReq.TargetLang = req.DefaultTargetLang
	}
	fallbackReq.DefaultTargetLang = ""

	fallbackRes, fallbackErr := f.fallback.Translate(ctx, fallbackReq)
	if fallbackErr != nil {
		if ctx.Err() != nil {
			return TranslationResult{}, ctx.Err()
		}
		if errors.Is(fallbackErr, context.Canceled) {
			return TranslationResult{}, fallbackErr
		}
		return TranslationResult{}, fmt.Errorf("primary failed (%w); fallback failed (%w)", err, fallbackErr)
	}

	fallbackRes = labelFallbackResult(fallbackRes)
	fallbackRes.UsedFallback = true
	if fallbackRes.TargetLang == "" {
		fallbackRes.TargetLang = fallbackReq.TargetLang
	}
	if hadInstruction || hadTargetOverride {
		fallbackRes.DirectiveIgnored = true
		fallbackRes.DirectiveNotice = "offline fallback: directive ignored"
	}
	return fallbackRes, nil
}

func labelFallbackResult(res TranslationResult) TranslationResult {
	if res.Model == "" {
		if res.Provider != "" {
			res.Model = res.Provider + " (fallback)"
		} else {
			res.Model = "fallback"
		}
		return res
	}
	if !strings.Contains(strings.ToLower(res.Model), "fallback") {
		res.Model += " (fallback)"
	}
	return res
}

// shouldFallback reports whether err is a transient network, reachability,
// timeout, or server error eligible for fallback. Non-retryable client HTTP
// errors (4xx except 408/429), missing API key errors, request build/marshal
// errors, invalid JSON decode errors, and cancellations return false.
func shouldFallback(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}

	var httpErr *HTTPStatusError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= 500 ||
			httpErr.StatusCode == http.StatusRequestTimeout ||
			httpErr.StatusCode == http.StatusTooManyRequests
	}

	// Inspect *url.Error before net.Error because *url.Error always implements
	// net.Error even when wrapping non-network parse/scheme/request-build errors.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return true
		}
		if urlErr.Err == nil || urlErr.Err == err {
			return false
		}
		return shouldFallback(urlErr.Err)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}

	if errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}

	return false
}
