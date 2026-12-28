package ipc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func TestWriteReadRequestRoundTrip(t *testing.T) {
	original := Request{
		Version:    ProtocolVersion,
		Type:       "translate",
		RequestID:  "550e8400-e29b-41d4-a716-446655440000",
		Text:       "Hello world",
		SourceLang: "auto",
		TargetLang: "zh",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded != original {
		t.Errorf("round-trip mismatch:\n  got  %+v\n  want %+v", decoded, original)
	}
}

func TestWriteReadRequestAutoTargetRoundTrip(t *testing.T) {
	original := Request{
		Version:    ProtocolVersion,
		Type:       "translate",
		RequestID:  "auto-1",
		Text:       "你好世界",
		SourceLang: "auto",
		TargetLang: "auto",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded.TargetLang != "auto" {
		t.Errorf("TargetLang = %q, want %q", decoded.TargetLang, "auto")
	}
	if decoded != original {
		t.Errorf("round-trip mismatch:\n  got  %+v\n  want %+v", decoded, original)
	}
}

func TestWriteReadResponseRoundTrip(t *testing.T) {
	original := Response{
		Version:     ProtocolVersion,
		RequestID:   "550e8400-e29b-41d4-a716-446655440000",
		OK:          true,
		Translation: "你好，世界",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Response
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded.Version != original.Version {
		t.Errorf("version = %d, want %d", decoded.Version, original.Version)
	}
	if decoded.RequestID != original.RequestID {
		t.Errorf("request_id = %q, want %q", decoded.RequestID, original.RequestID)
	}
	if decoded.OK != original.OK {
		t.Errorf("ok = %v, want %v", decoded.OK, original.OK)
	}
	if decoded.Translation != original.Translation {
		t.Errorf("translation = %q, want %q", decoded.Translation, original.Translation)
	}
	if decoded.Provider != original.Provider {
		t.Errorf("provider = %q, want %q", decoded.Provider, original.Provider)
	}
	if decoded.Model != original.Model {
		t.Errorf("model = %q, want %q", decoded.Model, original.Model)
	}
}

func TestResponseWithError(t *testing.T) {
	original := Response{
		Version:   ProtocolVersion,
		RequestID: "abc-123",
		OK:        false,
		Error:     "missing API key",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Response
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded.OK != false {
		t.Error("expected OK=false")
	}
	if decoded.Error != "missing API key" {
		t.Errorf("error = %q, want %q", decoded.Error, "missing API key")
	}
}

func TestLengthPrefixEncoding(t *testing.T) {
	payload := []byte(`{"version":1}`)
	var buf bytes.Buffer

	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	buf.Write(lenBuf[:])
	buf.Write(payload)

	raw := buf.Bytes()
	gotLen := binary.BigEndian.Uint32(raw[:4])
	if gotLen != uint32(len(payload)) {
		t.Errorf("length prefix = %d, want %d", gotLen, len(payload))
	}
}

func TestReadMessageEmptyPayload(t *testing.T) {
	var buf bytes.Buffer
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], 0)
	buf.Write(lenBuf[:])

	var msg Request
	err := ReadMessage(&buf, &msg)
	if err == nil {
		t.Fatal("expected error for empty payload")
	}
}

// An announced length above the cap is rejected before any payload allocation:
// the length prefix is untrusted input, and without the check the receiver
// would allocate up to 4 GiB for a message that may never arrive.
func TestReadMessageRejectsOversizedLength(t *testing.T) {
	var buf bytes.Buffer
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], maxMessageSize+1)
	buf.Write(lenBuf[:])

	var msg Request
	err := ReadMessage(&buf, &msg)
	if err == nil {
		t.Fatal("expected error for oversized message length")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %q, want it to mention the size limit", err)
	}
}

// The writer and the reader agree on the same bound, so a message the writer
// refuses can never be one the reader would have accepted.
func TestWriteMessageRejectsOversizedMessage(t *testing.T) {
	req := Request{Version: 1, Type: "translate", Text: strings.Repeat("a", maxMessageSize)}
	var buf bytes.Buffer
	if err := WriteMessage(&buf, req); err == nil {
		t.Fatal("expected error writing a message above the limit")
	}
	if buf.Len() != 0 {
		t.Errorf("wrote %d bytes before rejecting the message, want 0", buf.Len())
	}
}

func TestWriteReadMultipleMessages(t *testing.T) {
	req1 := Request{Version: 1, Type: "translate", RequestID: "1", Text: "hello", SourceLang: "en", TargetLang: "fr"}
	req2 := Request{Version: 1, Type: "translate", RequestID: "2", Text: "world", SourceLang: "en", TargetLang: "de"}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, req1); err != nil {
		t.Fatalf("WriteMessage 1: %v", err)
	}
	if err := WriteMessage(&buf, req2); err != nil {
		t.Fatalf("WriteMessage 2: %v", err)
	}

	var decoded1, decoded2 Request
	if err := ReadMessage(&buf, &decoded1); err != nil {
		t.Fatalf("ReadMessage 1: %v", err)
	}
	if err := ReadMessage(&buf, &decoded2); err != nil {
		t.Fatalf("ReadMessage 2: %v", err)
	}

	if decoded1.RequestID != "1" {
		t.Errorf("decoded1.RequestID = %q, want %q", decoded1.RequestID, "1")
	}
	if decoded2.RequestID != "2" {
		t.Errorf("decoded2.RequestID = %q, want %q", decoded2.RequestID, "2")
	}
}

func TestInvalidJSON(t *testing.T) {
	var buf bytes.Buffer
	payload := []byte("not json")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	buf.Write(lenBuf[:])
	buf.Write(payload)

	var msg Request
	err := ReadMessage(&buf, &msg)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestResponseFieldJSONTags(t *testing.T) {
	resp := Response{
		Version:     1,
		RequestID:   "req-1",
		OK:          true,
		Translation: "translated",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
		Error:       "",
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	expected := map[string]any{
		"version":     float64(1),
		"request_id":  "req-1",
		"ok":          true,
		"translation": "translated",
		"provider":    "openai-compatible",
		"model":       "gpt-4o-mini",
	}

	for key, want := range expected {
		if m[key] != want {
			t.Errorf("field %q = %v, want %v", key, m[key], want)
		}
	}

	if _, exists := m["error"]; exists {
		t.Error("error field should be omitted when empty")
	}
}

func TestRequestFieldJSONTags(t *testing.T) {
	req := Request{
		Version:    1,
		Type:       "translate",
		RequestID:  "req-1",
		Text:       "hello",
		SourceLang: "en",
		TargetLang: "fr",
	}

	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	expected := map[string]any{
		"version":     float64(1),
		"type":        "translate",
		"request_id":  "req-1",
		"text":        "hello",
		"source_lang": "en",
		"target_lang": "fr",
	}

	for key, want := range expected {
		if m[key] != want {
			t.Errorf("field %q = %v, want %v", key, m[key], want)
		}
	}
}

func TestEnterInputModeRequestRoundTrip(t *testing.T) {
	original := Request{
		Version:   ProtocolVersion,
		Type:      "enter_input_mode",
		RequestID: "input-mode-001",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded != original {
		t.Errorf("round-trip mismatch:\n  got  %+v\n  want %+v", decoded, original)
	}
	if decoded.Type != "enter_input_mode" {
		t.Errorf("type = %q, want %q", decoded.Type, "enter_input_mode")
	}
}

func TestDisplayTextRequestRoundTrip(t *testing.T) {
	original := Request{
		Version:   ProtocolVersion,
		Type:      TypeDisplayText,
		RequestID: "display-001",
		Text:      "OCR recognized text\nLine 2\nLine 3",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded != original {
		t.Errorf("round-trip mismatch:\n  got  %+v\n  want %+v", decoded, original)
	}
	if decoded.Type != TypeDisplayText {
		t.Errorf("type = %q, want %q", decoded.Type, TypeDisplayText)
	}
	if decoded.Text != "OCR recognized text\nLine 2\nLine 3" {
		t.Errorf("text = %q, want multiline OCR text", decoded.Text)
	}
}

func TestDisplayTextRequestLongText(t *testing.T) {
	// Test with very long text (typical OCR result)
	longText := ""
	for i := 0; i < 1000; i++ {
		longText += "This is line number " + string(rune('0'+i%10)) + " of the OCR result. "
	}

	original := Request{
		Version:   ProtocolVersion,
		Type:      TypeDisplayText,
		RequestID: "display-long",
		Text:      longText,
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded.Text != longText {
		t.Errorf("decoded text length = %d, want %d", len(decoded.Text), len(longText))
	}
}

func TestDisplayTextRequestChinese(t *testing.T) {
	original := Request{
		Version:   ProtocolVersion,
		Type:      TypeDisplayText,
		RequestID: "display-zh",
		Text:      "你好世界\n这是OCR识别的中文文本",
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if decoded.Text != original.Text {
		t.Errorf("text = %q, want %q", decoded.Text, original.Text)
	}
}

func TestResponseWithCapabilities(t *testing.T) {
	original := Response{
		Version:      ProtocolVersion,
		RequestID:    "cap-001",
		OK:           true,
		Translation:  "fingerprint",
		Capabilities: []string{CapDisplayText},
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, original); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}

	var decoded Response
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}

	if len(decoded.Capabilities) != 1 {
		t.Fatalf("expected 1 capability, got %d", len(decoded.Capabilities))
	}
	if decoded.Capabilities[0] != CapDisplayText {
		t.Errorf("capability = %q, want %q", decoded.Capabilities[0], CapDisplayText)
	}
}

func TestResponseWithoutCapabilitiesOmitsField(t *testing.T) {
	original := Response{
		Version:     ProtocolVersion,
		RequestID:   "no-cap",
		OK:          true,
		Translation: "fp",
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	if _, exists := m["capabilities"]; exists {
		t.Error("capabilities field should be omitted when empty")
	}
}

func TestProtocolVersionUnchanged(t *testing.T) {
	if ProtocolVersion != 1 {
		t.Errorf("ProtocolVersion = %d, want 1", ProtocolVersion)
	}
}

func TestRequestAllowDirectiveRoundTripAndOmitEmpty(t *testing.T) {
	// With AllowDirective=true, field is serialized and survives round-trip.
	withDir := Request{
		Version:        ProtocolVersion,
		Type:           TypeTranslate,
		RequestID:      "dir-req-1",
		Text:           "你好 | ja",
		SourceLang:     "auto",
		TargetLang:     "auto",
		AllowDirective: true,
	}

	data, err := json.Marshal(withDir)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got, ok := m["allow_directive"].(bool); !ok || !got {
		t.Errorf("allow_directive JSON field = %v, want true", m["allow_directive"])
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, withDir); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	var decoded Request
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if decoded != withDir {
		t.Errorf("round-trip mismatch:\n  got  %+v\n  want %+v", decoded, withDir)
	}

	// With AllowDirective=false, field is omitted for backward compatibility.
	withoutDir := Request{
		Version:    ProtocolVersion,
		Type:       TypeTranslate,
		RequestID:  "dir-req-2",
		Text:       "hello",
		SourceLang: "auto",
		TargetLang: "auto",
	}
	data, err = json.Marshal(withoutDir)
	if err != nil {
		t.Fatalf("json.Marshal(withoutDir): %v", err)
	}
	m = nil
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal(withoutDir): %v", err)
	}
	if _, exists := m["allow_directive"]; exists {
		t.Error("allow_directive should be omitted when false")
	}

	// Legacy JSON payload without allow_directive decodes cleanly as false.
	legacyJSON := []byte(`{"version":1,"type":"translate","request_id":"legacy-1","text":"hi","source_lang":"auto","target_lang":"auto"}`)
	var legacyReq Request
	if err := json.Unmarshal(legacyJSON, &legacyReq); err != nil {
		t.Fatalf("json.Unmarshal(legacy): %v", err)
	}
	if legacyReq.AllowDirective {
		t.Error("legacy request without allow_directive should decode AllowDirective=false")
	}
}

func TestResponseDirectiveFieldsRoundTripAndOmitEmpty(t *testing.T) {
	// Populated directive metadata serializes with exact JSON tags and round-trips.
	withDir := Response{
		Version:          ProtocolVersion,
		RequestID:        "dir-resp-1",
		OK:               true,
		Translation:      "こんにちは",
		Provider:         "openai-compatible",
		Model:            "gpt-4o-mini",
		TargetLang:       "ja",
		Directive:        "日语 简写",
		DirectiveIgnored: true,
		DirectiveNotice:  "offline fallback ignored directive",
	}

	data, err := json.Marshal(withDir)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	expected := map[string]any{
		"target_lang":       "ja",
		"directive":         "日语 简写",
		"directive_ignored": true,
		"directive_notice":  "offline fallback ignored directive",
	}
	for k, want := range expected {
		if m[k] != want {
			t.Errorf("JSON field %q = %v, want %v", k, m[k], want)
		}
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, withDir); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	var decoded Response
	if err := ReadMessage(&buf, &decoded); err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if decoded.TargetLang != withDir.TargetLang ||
		decoded.Directive != withDir.Directive ||
		decoded.DirectiveIgnored != withDir.DirectiveIgnored ||
		decoded.DirectiveNotice != withDir.DirectiveNotice {
		t.Errorf("round-trip directive fields mismatch:\n  got  %+v\n  want %+v", decoded, withDir)
	}

	// Zero-value directive fields are omitted for backward compatibility.
	plain := Response{
		Version:     ProtocolVersion,
		RequestID:   "dir-resp-2",
		OK:          true,
		Translation: "hello",
		Provider:    "openai-compatible",
		Model:       "gpt-4o-mini",
	}
	data, err = json.Marshal(plain)
	if err != nil {
		t.Fatalf("json.Marshal(plain): %v", err)
	}
	m = nil
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal(plain): %v", err)
	}
	for _, field := range []string{"target_lang", "directive", "directive_ignored", "directive_notice"} {
		if _, exists := m[field]; exists {
			t.Errorf("%s should be omitted when zero", field)
		}
	}

	// Legacy JSON payload without directive fields decodes cleanly.
	legacyJSON := []byte(`{"version":1,"request_id":"legacy-resp","ok":true,"translation":"hi","provider":"deepl","model":"deepl"}`)
	var legacyResp Response
	if err := json.Unmarshal(legacyJSON, &legacyResp); err != nil {
		t.Fatalf("json.Unmarshal(legacy): %v", err)
	}
	if legacyResp.TargetLang != "" || legacyResp.Directive != "" || legacyResp.DirectiveIgnored || legacyResp.DirectiveNotice != "" {
		t.Errorf("legacy response decoded unexpected directive fields: %+v", legacyResp)
	}
}
