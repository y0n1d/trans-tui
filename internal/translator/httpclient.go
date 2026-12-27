package translator

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
	"unicode/utf8"
)

// HTTPStatusError represents a non-200 HTTP response from a translation
// provider. It preserves the HTTP status code so callers such as
// FallbackTranslator can distinguish retryable server/rate-limit errors from
// non-retryable client/authentication errors while keeping the exact
// user-facing error message.
type HTTPStatusError struct {
	StatusCode int
	Message    string
}

func (e *HTTPStatusError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// maxConnectTimeout caps TCP dial duration so unreachable hosts or proxy
// blackholes fail fast instead of stalling for the full request timeout.
const maxConnectTimeout = 5 * time.Second

// maxResponseBody bounds how much of a provider response is read. A
// translation is a few kilobytes; anything approaching this limit is a
// gateway error page or a misbehaving peer, and reading it unbounded lets a
// single request exhaust memory.
const maxResponseBody = 1 << 20 // 1 MiB

// maxErrorSnippet bounds how much of a non-200 body is quoted in an error.
// Provider error pages can be large HTML documents, and the message is shown
// in the TUI's error panel (and in the IPC response).
const maxErrorSnippet = 512

// readBody reads at most maxResponseBody bytes from r. It returns an error
// (rather than a silently truncated body) when the response is larger, so a
// truncated body is never parsed as if it were complete JSON.
func readBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBody {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxResponseBody)
	}
	return data, nil
}

// errorSnippet renders a response body for an error message: valid UTF-8 is
// preserved without splitting multi-byte runes, and the result is capped at
// maxErrorSnippet bytes so a large error page cannot flood the error panel.
func errorSnippet(body []byte) string {
	if len(body) <= maxErrorSnippet {
		return string(body)
	}
	cut := maxErrorSnippet
	if !utf8.RuneStart(body[cut]) {
		minCut := max(0, cut-(utf8.UTFMax-1))
		i := cut - 1
		for i > minCut && !utf8.RuneStart(body[i]) {
			i--
		}
		if utf8.RuneStart(body[i]) && !utf8.FullRune(body[i:cut]) {
			cut = i
		}
	}
	return string(body[:cut])
}

// newHTTPClient builds the HTTP client used by the translator providers.
//
// timeoutSec is the request timeout in seconds; 0 keeps the historical
// default of 30 seconds.
//
// proxy selects the network egress:
//
//	true  → the transport keeps http.DefaultTransport's Proxy func, i.e.
//	        http.ProxyFromEnvironment, so HTTP_PROXY / HTTPS_PROXY /
//	        NO_PROXY are honoured. With no environment proxy set, requests
//	        go direct — true does not mean "force traffic through a proxy".
//	false → the transport's Proxy func is cleared, so the standard library
//	        dials directly and never consults HTTP_PROXY / HTTPS_PROXY.
//
// The transport is a Clone of http.DefaultTransport: the globals
// http.DefaultTransport and http.DefaultClient are never modified. DialContext
// uses a bounded connect timeout (min(clientTimeout, 5s)) with 30s KeepAlive so
// unreachable hosts or proxy blackholes fail fast instead of stalling for the
// full request timeout. Loopback destinations stay direct regardless of proxy,
// which is standard library behaviour (NO_PROXY semantics for localhost/loopback).
func newHTTPClient(timeoutSec int, proxy bool) *http.Client {
	timeout := time.Duration(timeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	dialer := newDialer(timeout)

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = dialer.DialContext
	if !proxy {
		transport.Proxy = nil
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func newDialer(clientTimeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:   connectTimeoutFor(clientTimeout),
		KeepAlive: 30 * time.Second,
	}
}

func connectTimeoutFor(clientTimeout time.Duration) time.Duration {
	return min(clientTimeout, maxConnectTimeout)
}
