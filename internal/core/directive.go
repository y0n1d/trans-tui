package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultDirectiveDelimiter separates source text from an inline directive.
const DefaultDirectiveDelimiter = "|"

// ParsedInput holds the result of splitting raw user input into source text
// and an optional inline directive.
type ParsedInput struct {
	Text         string // cleaned source text (with escaped delimiters unescaped)
	RawDirective string // trimmed directive text after last unescaped delimiter (empty if none)
	TargetLang   string // structured canonical target language code if directive starts with/specifies a known language (e.g. "ja", "fr", "zh-TW", "en", "zh"); empty otherwise
	Instruction  string // remaining free-form LLM instruction (empty if directive was target-language-only or no directive)
	HasDirective bool   // true iff a valid unescaped delimiter split produced non-empty Text and non-empty RawDirective
}

type langAlias struct {
	alias            string
	code             string
	allowZhJoiner    bool // true for 2+ rune Chinese language names (allows 并/且 directly after)
	allowCJKBoundary bool // true for ASCII language codes/names that allow CJK script directly after without whitespace
}

// langAliases is ordered longest-byte-length first so more specific tokens
// (e.g. "zh-tw", "繁体中文", "英语") always match before shorter prefixes
// ("zh", "繁体", "英").
var langAliases = []langAlias{
	// 4+ Chinese chars (12+ bytes)
	{alias: "西班牙语", code: "es", allowZhJoiner: true},
	{alias: "西班牙文", code: "es", allowZhJoiner: true},
	{alias: "葡萄牙语", code: "pt", allowZhJoiner: true},
	{alias: "葡萄牙文", code: "pt", allowZhJoiner: true},
	{alias: "意大利语", code: "it", allowZhJoiner: true},
	{alias: "意大利文", code: "it", allowZhJoiner: true},
	{alias: "阿拉伯语", code: "ar", allowZhJoiner: true},
	{alias: "阿拉伯文", code: "ar", allowZhJoiner: true},
	{alias: "简体中文", code: "zh", allowZhJoiner: true},
	{alias: "繁体中文", code: "zh-TW", allowZhJoiner: true},

	// 3 Chinese chars (9 bytes) & long ASCII names (10 bytes)
	{alias: "portuguese", code: "pt", allowCJKBoundary: true},
	{alias: "vietnamese", code: "vi", allowCJKBoundary: true},
	{alias: "越南语", code: "vi", allowZhJoiner: true},
	{alias: "越南文", code: "vi", allowZhJoiner: true},

	// 8 bytes
	{alias: "japanese", code: "ja", allowCJKBoundary: true},

	// 7 bytes
	{alias: "english", code: "en", allowCJKBoundary: true},
	{alias: "chinese", code: "zh", allowCJKBoundary: true},
	{alias: "spanish", code: "es", allowCJKBoundary: true},
	{alias: "russian", code: "ru", allowCJKBoundary: true},
	{alias: "italian", code: "it", allowCJKBoundary: true},
	{alias: "zh-hans", code: "zh", allowCJKBoundary: true},
	{alias: "zh_hans", code: "zh", allowCJKBoundary: true},
	{alias: "zh-hant", code: "zh-TW", allowCJKBoundary: true},
	{alias: "zh_hant", code: "zh-TW", allowCJKBoundary: true},

	// 2 Chinese chars (6 bytes) & 6-byte ASCII names
	{alias: "korean", code: "ko", allowCJKBoundary: true},
	{alias: "french", code: "fr", allowCJKBoundary: true},
	{alias: "german", code: "de", allowCJKBoundary: true},
	{alias: "arabic", code: "ar", allowCJKBoundary: true},
	{alias: "英语", code: "en", allowZhJoiner: true},
	{alias: "英文", code: "en", allowZhJoiner: true},
	{alias: "中文", code: "zh", allowZhJoiner: true},
	{alias: "简体", code: "zh", allowZhJoiner: true},
	{alias: "繁体", code: "zh-TW", allowZhJoiner: true},
	{alias: "日语", code: "ja", allowZhJoiner: true},
	{alias: "日文", code: "ja", allowZhJoiner: true},
	{alias: "韩语", code: "ko", allowZhJoiner: true},
	{alias: "韩文", code: "ko", allowZhJoiner: true},
	{alias: "法语", code: "fr", allowZhJoiner: true},
	{alias: "法文", code: "fr", allowZhJoiner: true},
	{alias: "德语", code: "de", allowZhJoiner: true},
	{alias: "德文", code: "de", allowZhJoiner: true},
	{alias: "俄语", code: "ru", allowZhJoiner: true},
	{alias: "俄文", code: "ru", allowZhJoiner: true},
	{alias: "泰语", code: "th", allowZhJoiner: true},
	{alias: "泰文", code: "th", allowZhJoiner: true},

	// 5 bytes
	{alias: "zh-cn", code: "zh", allowCJKBoundary: true},
	{alias: "zh_cn", code: "zh", allowCJKBoundary: true},
	{alias: "zh-tw", code: "zh-TW", allowCJKBoundary: true},
	{alias: "zh_tw", code: "zh-TW", allowCJKBoundary: true},

	// 4 bytes
	{alias: "thai", code: "th", allowCJKBoundary: true},

	// 1 Chinese char (3 bytes) — require strict boundary (no 并/且 without separator)
	{alias: "英", code: "en"},
	{alias: "中", code: "zh"},
	{alias: "日", code: "ja"},
	{alias: "韩", code: "ko"},
	{alias: "法", code: "fr"},
	{alias: "德", code: "de"},
	{alias: "西", code: "es"},
	{alias: "俄", code: "ru"},
	{alias: "葡", code: "pt"},
	{alias: "意", code: "it"},
	{alias: "阿", code: "ar"},
	{alias: "泰", code: "th"},
	{alias: "越", code: "vi"},

	// 2-byte ISO/short codes
	// Keep allowCJKBoundary false on it/ar/vi to avoid collisions with common
	// unspaced Chinese tech phrases such as IT术语, AR眼镜, and vi编辑器.
	{alias: "en", code: "en", allowCJKBoundary: true},
	{alias: "zh", code: "zh", allowCJKBoundary: true},
	{alias: "ja", code: "ja", allowCJKBoundary: true},
	{alias: "jp", code: "ja", allowCJKBoundary: true},
	{alias: "ko", code: "ko", allowCJKBoundary: true},
	{alias: "kr", code: "ko", allowCJKBoundary: true},
	{alias: "fr", code: "fr", allowCJKBoundary: true},
	{alias: "de", code: "de", allowCJKBoundary: true},
	{alias: "es", code: "es", allowCJKBoundary: true},
	{alias: "ru", code: "ru", allowCJKBoundary: true},
	{alias: "pt", code: "pt", allowCJKBoundary: true},
	{alias: "it", code: "it"},
	{alias: "ar", code: "ar"},
	{alias: "th", code: "th", allowCJKBoundary: true},
	{alias: "vi", code: "vi"},
}

// directivePrefixes are optional phrasing prefixes that may precede a known
// target-language alias (ordered longest-first).
var directivePrefixes = []struct {
	prefix       string
	requireSpace bool
}{
	{prefix: "translate into", requireSpace: true},
	{prefix: "translate to", requireSpace: true},
	{prefix: "翻译成"},
	{prefix: "翻译为"},
	{prefix: "翻成"},
	{prefix: "译成"},
	{prefix: "译为"},
	{prefix: "转成"},
	{prefix: "转为"},
	{prefix: "to", requireSpace: true},
}

// directiveSuffixNegationsZh and directiveSuffixNegationsASCII guard suffix
// language matching against negation, retention, or exclusion phrases right
// before a language alias (e.g. "不要英文", "保留中文", "keep english", "no chinese").
var directiveSuffixNegationsZh = []string{
	"不要", "别用", "不用", "别", "不",
	"保留", "忽略", "去掉", "去除", "删除",
	"禁用", "禁", "避免", "排除",
}

var directiveSuffixNegationsASCII = []string{
	"without", "except", "avoid", "don't", "keep", "not", "no",
}

// directiveSuffixVerbsZh are Chinese phrasing verbs that may introduce a
// trailing target-language alias (ordered longest-first).
var directiveSuffixVerbsZh = []string{
	"翻译成", "翻译为", "翻成", "译成", "译为", "转成", "转为",
}

// ParseDirective splits input on the last unescaped occurrence of delimiter,
// unescapes backslash-escaped delimiters (e.g. `\|` or `\||`), and extracts
// any structured target language code and remaining free-form instruction from
// the directive suffix.
//
// If delimiter is empty, or if no unescaped delimiter produces both a non-empty
// source text and a non-empty directive after trimming, ParseDirective returns
// HasDirective: false with the cleaned source text.
func ParseDirective(input, delimiter string) ParsedInput {
	if delimiter == "" {
		return ParsedInput{Text: strings.TrimSpace(input)}
	}

	// Defensive fallback if a caller passes a delimiter containing backslash
	// directly (config validation rejects such delimiters).
	if strings.Contains(delimiter, `\`) {
		idx := strings.LastIndex(input, delimiter)
		if idx < 0 {
			return ParsedInput{Text: strings.TrimSpace(input)}
		}
		left := strings.TrimSpace(input[:idx])
		right := strings.TrimSpace(input[idx+len(delimiter):])
		if left == "" || right == "" {
			return ParsedInput{Text: strings.TrimSpace(input)}
		}
		targetLang, instruction := ParseDirectiveBody(right)
		return ParsedInput{
			Text:         left,
			RawDirective: right,
			TargetLang:   targetLang,
			Instruction:  instruction,
			HasDirective: true,
		}
	}

	// Single-pass left-to-right scan to resolve backslash escapes and find the
	// last unescaped delimiter position inside the unescaped buffer.
	var buf strings.Builder
	buf.Grow(len(input))
	lastSplitBufLen := -1

	for i := 0; i < len(input); {
		if input[i] == '\\' {
			j := i
			for j < len(input) && input[j] == '\\' {
				j++
			}
			n := j - i
			if strings.HasPrefix(input[j:], delimiter) {
				// Each pair of backslashes before delimiter becomes one literal
				// backslash; an odd trailing backslash escapes the delimiter.
				for k := 0; k < n/2; k++ {
					buf.WriteByte('\\')
				}
				if n%2 == 0 {
					lastSplitBufLen = buf.Len()
				}
				buf.WriteString(delimiter)
				i = j + len(delimiter)
				continue
			}
			// Backslashes not immediately preceding delimiter stay verbatim.
			buf.WriteString(input[i:j])
			i = j
			continue
		}

		if strings.HasPrefix(input[i:], delimiter) {
			lastSplitBufLen = buf.Len()
			buf.WriteString(delimiter)
			i += len(delimiter)
			continue
		}

		_, size := utf8.DecodeRuneInString(input[i:])
		buf.WriteString(input[i : i+size])
		i += size
	}

	unescaped := buf.String()
	if lastSplitBufLen < 0 {
		return ParsedInput{Text: strings.TrimSpace(unescaped)}
	}

	left := strings.TrimSpace(unescaped[:lastSplitBufLen])
	right := strings.TrimSpace(unescaped[lastSplitBufLen+len(delimiter):])
	if left == "" || right == "" {
		return ParsedInput{Text: strings.TrimSpace(unescaped)}
	}

	targetLang, instruction := ParseDirectiveBody(right)
	return ParsedInput{
		Text:         left,
		RawDirective: right,
		TargetLang:   targetLang,
		Instruction:  instruction,
		HasDirective: true,
	}
}

// ParseDirectiveBody parses raw directive text (the suffix after a directive
// delimiter) into an optional canonical target language code and remaining
// free-form instruction.
func ParseDirectiveBody(raw string) (targetLang, instruction string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}

	// First try matching a language alias directly at the start of raw.
	if code, rest, ok := matchLangAlias(raw); ok {
		return code, trimDirectiveConnector(rest)
	}

	// Otherwise try stripping an optional phrasing prefix ("翻译成", "to ", ...);
	// only commit if a known language alias follows immediately.
	if stripped, ok := stripDirectivePrefix(raw); ok {
		if code, rest, ok := matchLangAlias(stripped); ok {
			return code, trimDirectiveConnector(rest)
		}
	}

	// Finally try matching a known target-language alias at the suffix
	// (e.g. "加长中文", "加长ja", "加长 日语", "加长并翻成日语", "expand to fr").
	if code, head, ok := matchLangAliasSuffix(raw); ok {
		return code, trimTrailingDirectiveConnector(head)
	}

	return "", raw
}

func stripDirectivePrefix(s string) (string, bool) {
	for _, p := range directivePrefixes {
		if !hasPrefixFoldASCII(s, p.prefix) {
			continue
		}
		rest := s[len(p.prefix):]
		if p.requireSpace {
			r, _ := utf8.DecodeRuneInString(rest)
			if rest == "" || !unicode.IsSpace(r) {
				continue
			}
		}
		return strings.TrimLeftFunc(rest, unicode.IsSpace), true
	}
	return "", false
}

func matchLangAlias(s string) (code, rest string, ok bool) {
	for _, entry := range langAliases {
		if !hasPrefixFoldASCII(s, entry.alias) {
			continue
		}
		tail := s[len(entry.alias):]
		if hasCleanLangBoundary(tail, entry) {
			return entry.code, tail, true
		}
	}
	return "", "", false
}

func matchLangAliasSuffix(raw string) (code, head string, ok bool) {
	for _, entry := range langAliases {
		if !hasSuffixFoldASCII(raw, entry.alias) {
			continue
		}
		head := raw[:len(raw)-len(entry.alias)]
		if head == "" {
			continue
		}
		if !hasCleanLeadingLangBoundary(head, entry) {
			continue
		}
		if hasTrailingNegationOrRetention(head) {
			return "", "", false
		}
		return entry.code, head, true
	}
	return "", "", false
}

func hasCleanLeadingLangBoundary(head string, entry langAlias) bool {
	if head == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(head)
	if unicode.IsSpace(r) || isDirectiveSep(r) {
		return true
	}
	if entry.allowCJKBoundary && isCJKScriptRune(r) {
		return true
	}
	if entry.allowZhJoiner && isCJKScriptRune(r) {
		return true
	}
	return false
}

func hasTrailingNegationOrRetention(head string) bool {
	trimmed := trimTrailingSepAndSpace(head)
	if trimmed == "" {
		return false
	}
	if endsWithNegationOrRetention(trimmed) {
		return true
	}
	if beforeVerb, ok := stripTrailingVerbForNegationCheck(trimmed); ok {
		if endsWithNegationOrRetention(beforeVerb) {
			return true
		}
	}
	return false
}

func endsWithNegationOrRetention(s string) bool {
	s = trimTrailingSepAndSpace(s)
	if s == "" {
		return false
	}
	for _, phrase := range directiveSuffixNegationsZh {
		if strings.HasSuffix(s, phrase) {
			return true
		}
	}
	for _, word := range directiveSuffixNegationsASCII {
		if !hasSuffixFoldASCII(s, word) {
			continue
		}
		before := s[:len(s)-len(word)]
		if before == "" {
			return true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		if !isASCIIWordRune(r) {
			return true
		}
	}
	return false
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func hasCleanLangBoundary(rest string, entry langAlias) bool {
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	if unicode.IsSpace(r) {
		return true
	}
	if isDirectiveSep(r) {
		return true
	}
	if entry.allowZhJoiner && (r == '并' || r == '且') {
		return true
	}
	if entry.allowCJKBoundary && isCJKScriptRune(r) {
		return true
	}
	return false
}

func isCJKScriptRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func trimDirectiveConnector(rest string) string {
	s := trimLeadingSepAndSpace(rest)
	if s == "" {
		return ""
	}

	// Strip at most one leading logical joiner ("并且", "并", "且", "and ").
	switch {
	case strings.HasPrefix(s, "并且"):
		s = s[len("并且"):]
	case strings.HasPrefix(s, "并"):
		s = s[len("并"):]
	case strings.HasPrefix(s, "且"):
		s = s[len("且"):]
	case hasPrefixFoldASCII(s, "and"):
		after := s[len("and"):]
		if after == "" {
			s = ""
		} else {
			r, _ := utf8.DecodeRuneInString(after)
			if unicode.IsSpace(r) || isDirectiveSep(r) {
				s = after
			}
		}
	}

	return strings.TrimSpace(trimLeadingSepAndSpace(s))
}

func trimLeadingSepAndSpace(s string) string {
	return strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || isDirectiveSep(r)
	})
}

func trimTrailingSepAndSpace(s string) string {
	return strings.TrimRightFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || isDirectiveSep(r)
	})
}

func trimTrailingDirectiveConnector(head string) string {
	s := trimTrailingSepAndSpace(head)
	if s == "" {
		return ""
	}

	// Optionally strip at most one trailing phrasing verb that introduced the
	// target language (e.g. "翻译成", "翻成", "转成", "用", "translate to", "to").
	var verbStripped bool
	if rest, ok := stripTrailingDirectiveVerb(s); ok {
		s = trimTrailingSepAndSpace(rest)
		verbStripped = true
	}
	if s == "" {
		return ""
	}

	// Strip at most one trailing logical joiner ("并且", "and"; and single-char
	// "并"/"且" after a stripped phrasing verb so words like "合并" stay intact).
	switch {
	case strings.HasSuffix(s, "并且"):
		s = s[:len(s)-len("并且")]
	case verbStripped && strings.HasSuffix(s, "并"):
		s = s[:len(s)-len("并")]
	case verbStripped && strings.HasSuffix(s, "且"):
		s = s[:len(s)-len("且")]
	case hasSuffixFoldASCII(s, "and"):
		before := s[:len(s)-len("and")]
		if before == "" {
			s = ""
		} else {
			r, _ := utf8.DecodeLastRuneInString(before)
			if unicode.IsSpace(r) || isDirectiveSep(r) {
				s = before
			}
		}
	}

	return strings.TrimSpace(trimTrailingSepAndSpace(s))
}

func stripTrailingDirectiveVerb(s string) (string, bool) {
	for _, verb := range directiveSuffixVerbsZh {
		if strings.HasSuffix(s, verb) {
			return s[:len(s)-len(verb)], true
		}
	}
	for _, verb := range []string{"使用", "用"} {
		if !strings.HasSuffix(s, verb) {
			continue
		}
		before := s[:len(s)-len(verb)]
		if before == "" {
			return "", true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		if unicode.IsSpace(r) || isDirectiveSep(r) || r == '并' || r == '且' {
			return before, true
		}
	}
	for _, verb := range []string{"translate into", "translate to"} {
		if !hasSuffixFoldASCII(s, verb) {
			continue
		}
		before := s[:len(s)-len(verb)]
		if before == "" {
			return "", true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		if !isASCIIWordRune(r) {
			return before, true
		}
	}
	if hasSuffixFoldASCII(s, "to") {
		before := s[:len(s)-len("to")]
		if before == "" {
			return "", true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		if unicode.IsSpace(r) || isDirectiveSep(r) {
			return before, true
		}
	}
	return "", false
}

func stripTrailingVerbForNegationCheck(s string) (string, bool) {
	if before, ok := stripTrailingDirectiveVerb(s); ok {
		return before, true
	}
	for _, verb := range []string{"使用", "用"} {
		if strings.HasSuffix(s, verb) {
			return s[:len(s)-len(verb)], true
		}
	}
	if hasSuffixFoldASCII(s, "use") {
		before := s[:len(s)-len("use")]
		if before == "" {
			return "", true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		if !isASCIIWordRune(r) {
			return before, true
		}
	}
	return "", false
}

func isDirectiveSep(r rune) bool {
	switch r {
	case ',', '，', ';', '；', ':', '：', '/', '|', '、':
		return true
	default:
		return false
	}
}

// hasSuffixFoldASCII reports whether s ends with suffix using exact matching
// for non-ASCII bytes and ASCII case-insensitive matching for 'A'-'Z'/'a'-'z'.
// Because it compares byte-for-byte, s[:len(s)-len(suffix)] is always a valid
// slice boundary when true.
func hasSuffixFoldASCII(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	offset := len(s) - len(suffix)
	for i := 0; i < len(suffix); i++ {
		a := s[offset+i]
		b := suffix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

// hasPrefixFoldASCII reports whether s starts with prefix using exact matching
// for non-ASCII bytes and ASCII case-insensitive matching for 'A'-'Z'/'a'-'z'.
// Because it compares byte-for-byte, s[len(prefix):] is always a valid slice
// boundary when true.
func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a := s[i]
		b := prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}
