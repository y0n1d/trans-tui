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

func isDirectiveSep(r rune) bool {
	switch r {
	case ',', '，', ';', '；', ':', '：', '/', '|', '、':
		return true
	default:
		return false
	}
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
