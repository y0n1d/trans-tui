package translator

import (
	"strings"
	"testing"
)

// A body at or below the limit is returned intact.
func TestReadBodyPassesNormalResponseThrough(t *testing.T) {
	body := strings.Repeat("a", 1024)
	got, err := readBody(strings.NewReader(body))
	if err != nil {
		t.Fatalf("readBody: %v", err)
	}
	if string(got) != body {
		t.Errorf("readBody returned %d bytes, want %d", len(got), len(body))
	}
}

// A body above the limit is an error, not a truncated success: truncated JSON
// must never reach the decoder as if it were complete.
func TestReadBodyRejectsOversizedResponse(t *testing.T) {
	body := strings.NewReader(strings.Repeat("a", maxResponseBody+1))
	got, err := readBody(body)
	if err == nil {
		t.Fatal("readBody accepted an oversized body")
	}
	if got != nil {
		t.Errorf("readBody returned data alongside the error: %d bytes", len(got))
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %q, want it to mention the size limit", err)
	}
}

// Exactly at the limit is still accepted (the limit is inclusive).
func TestReadBodyAcceptsExactlyMaxSize(t *testing.T) {
	body := strings.Repeat("a", maxResponseBody)
	if _, err := readBody(strings.NewReader(body)); err != nil {
		t.Errorf("readBody rejected a body of exactly %d bytes: %v", maxResponseBody, err)
	}
}

// Error messages quote at most maxErrorSnippet bytes.
func TestErrorSnippetIsTruncated(t *testing.T) {
	long := strings.Repeat("x", maxErrorSnippet*4)
	got := errorSnippet([]byte(long))
	if len(got) != maxErrorSnippet {
		t.Errorf("errorSnippet length = %d, want %d", len(got), maxErrorSnippet)
	}
}

func TestErrorSnippetKeepsShortBodyVerbatim(t *testing.T) {
	const body = `{"error":"boom"}`
	if got := errorSnippet([]byte(body)); got != body {
		t.Errorf("errorSnippet = %q, want %q", got, body)
	}
}
