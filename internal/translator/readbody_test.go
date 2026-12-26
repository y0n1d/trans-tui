package translator

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestErrorSnippetPreservesUTF8Boundaries(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantLen int
	}{
		{
			name:    "3-byte Chinese aligned at offset 0 (512 % 3 == 2)",
			input:   strings.Repeat("你", 200),
			wantLen: 510,
		},
		{
			name:    "3-byte Chinese shifted by 1 byte (511 % 3 == 1)",
			input:   "a" + strings.Repeat("好", 200),
			wantLen: 511,
		},
		{
			name:    "3-byte Chinese ending exactly at 512",
			input:   "ab" + strings.Repeat("世", 200),
			wantLen: 512,
		},
		{
			name:    "2-byte UTF-8 straddling 512",
			input:   "a" + strings.Repeat("é", 300),
			wantLen: 511,
		},
		{
			name:    "4-byte emoji straddling 512 at +1/+2/+3",
			input:   "a" + strings.Repeat("🔥", 150),
			wantLen: 509,
		},
		{
			name:    "4-byte emoji straddling 512 at +2",
			input:   "ab" + strings.Repeat("🔥", 150),
			wantLen: 510,
		},
		{
			name:    "4-byte emoji straddling 512 at +3",
			input:   "abc" + strings.Repeat("🔥", 150),
			wantLen: 511,
		},
		{
			name:    "4-byte emoji ending cleanly at 512",
			input:   strings.Repeat("🔥", 150),
			wantLen: 512,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := errorSnippet([]byte(tc.input))
			if len(got) > maxErrorSnippet {
				t.Fatalf("len(got) = %d > maxErrorSnippet (%d)", len(got), maxErrorSnippet)
			}
			if len(got) != tc.wantLen {
				t.Errorf("len(got) = %d, want %d", len(got), tc.wantLen)
			}
			if !utf8.ValidString(got) {
				t.Errorf("errorSnippet produced invalid UTF-8")
			}
			if !strings.HasPrefix(tc.input, got) {
				t.Errorf("errorSnippet is not an exact prefix of input")
			}
		})
	}
}

func TestErrorSnippetNonUTF8BinaryStaysBounded(t *testing.T) {
	raw := bytes.Repeat([]byte{0x80}, maxErrorSnippet+100)
	got := errorSnippet(raw)
	if len(got) != maxErrorSnippet {
		t.Errorf("len(got) = %d, want %d", len(got), maxErrorSnippet)
	}
}
