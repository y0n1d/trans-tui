package ocr

import (
	"strings"
	"testing"
)

// readBody must fail on an oversized response rather than hand a truncated
// body to the JSON decoder.
func TestReadBodyRejectsOversizedResponse(t *testing.T) {
	body := strings.NewReader(strings.Repeat("a", maxResponseBody+1))
	if data, err := readBody(body); err == nil {
		t.Fatalf("readBody accepted an oversized body (%d bytes)", len(data))
	}
}

func TestReadBodyAcceptsExactlyMaxSize(t *testing.T) {
	body := strings.Repeat("a", maxResponseBody)
	if _, err := readBody(strings.NewReader(body)); err != nil {
		t.Errorf("readBody rejected a body of exactly %d bytes: %v", maxResponseBody, err)
	}
}

func TestErrorSnippetIsCapped(t *testing.T) {
	got := errorSnippet([]byte(strings.Repeat("x", maxErrorSnippet*4)))
	if len(got) != maxErrorSnippet {
		t.Errorf("errorSnippet length = %d, want %d", len(got), maxErrorSnippet)
	}
}
