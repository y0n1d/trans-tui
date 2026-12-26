package ocr

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestErrorSnippetPreservesUTF8Boundaries(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantLen int
	}{
		{
			name:    "3-byte Chinese aligned at offset 0",
			input:   strings.Repeat("错", 200),
			wantLen: 510,
		},
		{
			name:    "3-byte Chinese shifted by 1 byte",
			input:   "x" + strings.Repeat("误", 200),
			wantLen: 511,
		},
		{
			name:    "3-byte Chinese ending at 512",
			input:   "xy" + strings.Repeat("页", 200),
			wantLen: 512,
		},
		{
			name:    "4-byte emoji straddling 512",
			input:   "a" + strings.Repeat("🚨", 150),
			wantLen: 509,
		},
		{
			name:    "2-byte UTF-8 straddling 512",
			input:   "a" + strings.Repeat("é", 300),
			wantLen: 511,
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
