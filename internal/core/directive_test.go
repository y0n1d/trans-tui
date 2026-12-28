package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseDirective_DefaultDelimiter(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  ParsedInput
	}{
		{
			name:  "plain text without delimiter",
			input: "Hello world",
			want:  ParsedInput{Text: "Hello world"},
		},
		{
			name:  "plain text trimmed",
			input: "  你好世界  ",
			want:  ParsedInput{Text: "你好世界"},
		},
		{
			name:  "empty input",
			input: "   ",
			want:  ParsedInput{Text: ""},
		},
		{
			name:  "chinese to japanese code",
			input: "你好世界 | ja",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "chinese to japanese name",
			input: "你好世界 | 日语",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "日语",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "instruction only chinese",
			input: "Hello world | 简写",
			want: ParsedInput{
				Text:         "Hello world",
				RawDirective: "简写",
				Instruction:  "简写",
				HasDirective: true,
			},
		},
		{
			name:  "instruction only formal",
			input: "Please send me the file | 更正式",
			want: ParsedInput{
				Text:         "Please send me the file",
				RawDirective: "更正式",
				Instruction:  "更正式",
				HasDirective: true,
			},
		},
		{
			name:  "language plus instruction space separated",
			input: "你好世界 | 日语 简写",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "日语 简写",
				TargetLang:   "ja",
				Instruction:  "简写",
				HasDirective: true,
			},
		},
		{
			name:  "language plus instruction ascii comma",
			input: "你好世界 | ja, concise",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "ja, concise",
				TargetLang:   "ja",
				Instruction:  "concise",
				HasDirective: true,
			},
		},
		{
			name:  "language plus instruction chinese comma",
			input: "你好世界 | 法语，更正式",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "法语，更正式",
				TargetLang:   "fr",
				Instruction:  "更正式",
				HasDirective: true,
			},
		},
		{
			name:  "natural prefix with zh joiner",
			input: "你好世界 | 翻译成日语并简写",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "翻译成日语并简写",
				TargetLang:   "ja",
				Instruction:  "简写",
				HasDirective: true,
			},
		},
		{
			name:  "natural prefix with chinese comma",
			input: "你好世界 | 翻成日语，正式一点",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "翻成日语，正式一点",
				TargetLang:   "ja",
				Instruction:  "正式一点",
				HasDirective: true,
			},
		},
		{
			name:  "natural prefix 译成 with 并且",
			input: "你好 | 译成法语并且简洁",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "译成法语并且简洁",
				TargetLang:   "fr",
				Instruction:  "简洁",
				HasDirective: true,
			},
		},
		{
			name:  "natural prefix 转成 with 且",
			input: "hello | 转成繁体中文且更礼貌",
			want: ParsedInput{
				Text:         "hello",
				RawDirective: "转成繁体中文且更礼貌",
				TargetLang:   "zh-TW",
				Instruction:  "更礼貌",
				HasDirective: true,
			},
		},
		{
			name:  "english prefix translate to with and",
			input: "你好 | Translate to Japanese and keep it brief",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "Translate to Japanese and keep it brief",
				TargetLang:   "ja",
				Instruction:  "keep it brief",
				HasDirective: true,
			},
		},
		{
			name:  "english prefix to with comma and",
			input: "你好 | to FR, and make it formal",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "to FR, and make it formal",
				TargetLang:   "fr",
				Instruction:  "make it formal",
				HasDirective: true,
			},
		},
		{
			name:  "and prefix does not corrupt word starting with and",
			input: "你好 | ja, android style",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "ja, android style",
				TargetLang:   "ja",
				Instruction:  "android style",
				HasDirective: true,
			},
		},
		{
			name:  "natural prefix without known language falls back to instruction",
			input: "你好 | 翻译成口语",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "翻译成口语",
				Instruction:  "翻译成口语",
				HasDirective: true,
			},
		},
		{
			name:  "english to prefix without known language falls back to instruction",
			input: "你好 | to the point",
			want: ParsedInput{
				Text:         "你好",
				RawDirective: "to the point",
				Instruction:  "to the point",
				HasDirective: true,
			},
		},
		{
			name:  "splits on last unescaped delimiter",
			input: "a | b | ja",
			want: ParsedInput{
				Text:         "a | b",
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "escaped delimiter only produces no directive and unescapes",
			input: `a \| b`,
			want: ParsedInput{
				Text:         "a | b",
				HasDirective: false,
			},
		},
		{
			name:  "escaped delimiter before real delimiter",
			input: `a \| b | ja`,
			want: ParsedInput{
				Text:         "a | b",
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "double backslash before delimiter splits and unescapes backslash",
			input: `foo\\|ja`,
			want: ParsedInput{
				Text:         `foo\`,
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "triple backslash before delimiter escapes delimiter",
			input: `a \\\| b | ja`,
			want: ParsedInput{
				Text:         `a \| b`,
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "ordinary backslashes not before delimiter preserved verbatim",
			input: `C:\new\test | ja`,
			want: ParsedInput{
				Text:         `C:\new\test`,
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:  "escaped delimiter inside directive unescaped",
			input: `hello | use \| separator`,
			want: ParsedInput{
				Text:         "hello",
				RawDirective: "use | separator",
				Instruction:  "use | separator",
				HasDirective: true,
			},
		},
		{
			name:  "empty left side treated as no directive",
			input: "| ja",
			want: ParsedInput{
				Text:         "| ja",
				HasDirective: false,
			},
		},
		{
			name:  "empty right side treated as no directive",
			input: "hello |",
			want: ParsedInput{
				Text:         "hello |",
				HasDirective: false,
			},
		},
		{
			name:  "whitespace right side treated as no directive",
			input: "hello |   ",
			want: ParsedInput{
				Text:         "hello |",
				HasDirective: false,
			},
		},
		{
			name:  "markdown table row ending in pipe treated as no directive",
			input: "| col1 | col2 |",
			want: ParsedInput{
				Text:         "| col1 | col2 |",
				HasDirective: false,
			},
		},
		{
			name:  "escaped delimiter with trailing empty split unescapes cleanly",
			input: `a \| b |`,
			want: ParsedInput{
				Text:         "a | b |",
				HasDirective: false,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseDirective(tc.input, DefaultDirectiveDelimiter)
			if got != tc.want {
				t.Errorf("ParseDirective(%q, %q)\n got: %+v\nwant: %+v", tc.input, DefaultDirectiveDelimiter, got, tc.want)
			}
		})
	}
}

func TestParseDirective_MultiCharAndCustomDelimiters(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		delimiter string
		want      ParsedInput
	}{
		{
			name:      "empty delimiter disables parsing",
			input:     "hello | ja",
			delimiter: "",
			want:      ParsedInput{Text: "hello | ja", HasDirective: false},
		},
		{
			name:      "double pipe splits cleanly",
			input:     "a | b || ja",
			delimiter: "||",
			want: ParsedInput{
				Text:         "a | b",
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:      "double pipe escaped only",
			input:     `a \|| b`,
			delimiter: "||",
			want:      ParsedInput{Text: "a || b", HasDirective: false},
		},
		{
			name:      "double pipe escaped before split",
			input:     `a \|| b || fr, concise`,
			delimiter: "||",
			want: ParsedInput{
				Text:         "a || b",
				RawDirective: "fr, concise",
				TargetLang:   "fr",
				Instruction:  "concise",
				HasDirective: true,
			},
		},
		{
			name:      "double pipe escaped followed by single pipe is not a split",
			input:     `a \||| b`,
			delimiter: "||",
			want:      ParsedInput{Text: "a ||| b", HasDirective: false},
		},
		{
			name:      "double angle delimiter",
			input:     "你好世界 >> 法语，更正式",
			delimiter: ">>",
			want: ParsedInput{
				Text:         "你好世界",
				RawDirective: "法语，更正式",
				TargetLang:   "fr",
				Instruction:  "更正式",
				HasDirective: true,
			},
		},
		{
			name:      "double colon delimiter",
			input:     "std::vector :: 简写",
			delimiter: "::",
			want: ParsedInput{
				Text:         "std::vector",
				RawDirective: "简写",
				Instruction:  "简写",
				HasDirective: true,
			},
		},
		{
			name:      "space padded arrow delimiter",
			input:     "a->b -> 日语",
			delimiter: " -> ",
			want: ParsedInput{
				Text:         "a->b",
				RawDirective: "日语",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:      "space padded arrow escaped",
			input:     `a \ ->  b -> de`,
			delimiter: " -> ",
			want: ParsedInput{
				Text:         "a  ->  b",
				RawDirective: "de",
				TargetLang:   "de",
				HasDirective: true,
			},
		},
		{
			name:      "utf8 fullwidth pipe delimiter",
			input:     `你好\｜世界｜日语`,
			delimiter: "｜",
			want: ParsedInput{
				Text:         "你好｜世界",
				RawDirective: "日语",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
		{
			name:      "defensive backslash delimiter does not hang",
			input:     `hello \ ja`,
			delimiter: `\`,
			want: ParsedInput{
				Text:         "hello",
				RawDirective: "ja",
				TargetLang:   "ja",
				HasDirective: true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseDirective(tc.input, tc.delimiter)
			if got != tc.want {
				t.Errorf("ParseDirective(%q, %q)\n got: %+v\nwant: %+v", tc.input, tc.delimiter, got, tc.want)
			}
		})
	}
}

func TestParseDirective_AllLanguageAliases(t *testing.T) {
	cases := []struct {
		alias string
		want  string
	}{
		{"en", "en"}, {"EN", "en"}, {"english", "en"}, {"English", "en"}, {"英", "en"}, {"英语", "en"}, {"英文", "en"},
		{"zh", "zh"}, {"zh-cn", "zh"}, {"ZH-CN", "zh"}, {"zh-hans", "zh"}, {"chinese", "zh"}, {"中", "zh"}, {"中文", "zh"}, {"简体", "zh"}, {"简体中文", "zh"},
		{"zh-tw", "zh-TW"}, {"ZH-TW", "zh-TW"}, {"zh-hant", "zh-TW"}, {"繁体", "zh-TW"}, {"繁体中文", "zh-TW"},
		{"ja", "ja"}, {"jp", "ja"}, {"JP", "ja"}, {"japanese", "ja"}, {"日", "ja"}, {"日语", "ja"}, {"日文", "ja"},
		{"ko", "ko"}, {"kr", "ko"}, {"korean", "ko"}, {"韩", "ko"}, {"韩语", "ko"}, {"韩文", "ko"},
		{"fr", "fr"}, {"french", "fr"}, {"法", "fr"}, {"法语", "fr"}, {"法文", "fr"},
		{"de", "de"}, {"german", "de"}, {"德", "de"}, {"德语", "de"}, {"德文", "de"},
		{"es", "es"}, {"spanish", "es"}, {"西", "es"}, {"西班牙语", "es"}, {"西班牙文", "es"},
		{"ru", "ru"}, {"russian", "ru"}, {"俄", "ru"}, {"俄语", "ru"}, {"俄文", "ru"},
		{"pt", "pt"}, {"portuguese", "pt"}, {"葡", "pt"}, {"葡萄牙语", "pt"}, {"葡萄牙文", "pt"},
		{"it", "it"}, {"italian", "it"}, {"意", "it"}, {"意大利语", "it"}, {"意大利文", "it"},
		{"ar", "ar"}, {"arabic", "ar"}, {"阿", "ar"}, {"阿拉伯语", "ar"}, {"阿拉伯文", "ar"},
		{"th", "th"}, {"thai", "th"}, {"泰", "th"}, {"泰语", "th"}, {"泰文", "th"},
		{"vi", "vi"}, {"vietnamese", "vi"}, {"越", "vi"}, {"越南语", "vi"}, {"越南文", "vi"},
	}

	for _, tc := range cases {
		t.Run(tc.alias, func(t *testing.T) {
			got := ParseDirective("hello | "+tc.alias, "|")
			if !got.HasDirective || got.TargetLang != tc.want || got.Instruction != "" || got.Text != "hello" {
				t.Errorf("alias %q: got %+v, want TargetLang=%q Instruction=\"\"", tc.alias, got, tc.want)
			}
		})
	}
}

func TestParseDirective_FalsePositiveGuards(t *testing.T) {
	// Directives whose leading character(s) look like a short language alias
	// must NOT be misclassified as a target language when there is no clean
	// boundary after the alias.
	cases := []string{
		"中间加个空格",
		"意思更明确",
		"日常口语",
		"法律术语",
		"法式风格",
		"德国风味",
		"英文风格",
		"简单一点",
		"简化表达",
		"越简洁越好",
		"detail more",
		"essential points",
		"from casual to formal",
		"the shortest version",
		"via bullet points",
		"iterate cleanly",
		"encode nicely",
		"archive tone",
		"run-on fix",
		"today style",
		"中并简写", // single-char Chinese alias must NOT accept 并/且 without separator
		"日且简写",
		"IT术语",
		"it行业词汇",
		"AR眼镜",
		"vi编辑器",
		"java术语",
		"en_US",
		"english123",
		"from中文",
		"the中文",
	}

	for _, dir := range cases {
		t.Run(dir, func(t *testing.T) {
			got := ParseDirective("Hello world | "+dir, "|")
			if !got.HasDirective {
				t.Fatalf("expected HasDirective=true, got %+v", got)
			}
			if got.TargetLang != "" {
				t.Errorf("directive %q falsely matched TargetLang=%q (Instruction=%q)", dir, got.TargetLang, got.Instruction)
			}
			if got.Instruction != dir {
				t.Errorf("directive %q: Instruction=%q, want %q", dir, got.Instruction, dir)
			}
		})
	}

	// Single-char Chinese aliases DO match when followed by clean separator/space.
	validSingleChar := []struct {
		dir      string
		wantLang string
		wantInst string
	}{
		{"中", "zh", ""},
		{"中 简写", "zh", "简写"},
		{"日，更正式", "ja", "更正式"},
		{"英: concise", "en", "concise"},
		{"法/口语", "fr", "口语"},
		{"德; 简短", "de", "简短"},
	}
	for _, tc := range validSingleChar {
		t.Run("valid_"+tc.dir, func(t *testing.T) {
			got := ParseDirective("hello | "+tc.dir, "|")
			if got.TargetLang != tc.wantLang || got.Instruction != tc.wantInst {
				t.Errorf("directive %q: got (%q, %q), want (%q, %q)",
					tc.dir, got.TargetLang, got.Instruction, tc.wantLang, tc.wantInst)
			}
		})
	}
}

func TestParseDirective_ASCIICodeCJKBoundary(t *testing.T) {
	cases := []struct {
		dir      string
		wantLang string
		wantInst string
	}{
		{dir: "ja扩写", wantLang: "ja", wantInst: "扩写"},
		{dir: "JA扩写", wantLang: "ja", wantInst: "扩写"},
		{dir: "jp简写", wantLang: "ja", wantInst: "简写"},
		{dir: "fr正式一点", wantLang: "fr", wantInst: "正式一点"},
		{dir: "en口语化", wantLang: "en", wantInst: "口语化"},
		{dir: "zh-TW简写", wantLang: "zh-TW", wantInst: "简写"},
		{dir: "zh_cn更正式", wantLang: "zh", wantInst: "更正式"},
		{dir: "japanese扩写", wantLang: "ja", wantInst: "扩写"},
		{dir: "italian简写", wantLang: "it", wantInst: "简写"},
		{dir: "arabic简写", wantLang: "ar", wantInst: "简写"},
		{dir: "vietnamese简写", wantLang: "vi", wantInst: "简写"},
		{dir: "jaもっと短く", wantLang: "ja", wantInst: "もっと短く"},
		{dir: "jaカタカナ", wantLang: "ja", wantInst: "カタカナ"},
		{dir: "ko간단하게", wantLang: "ko", wantInst: "간단하게"},
		{dir: "翻译成ja扩写", wantLang: "ja", wantInst: "扩写"},
	}

	for _, tc := range cases {
		t.Run(tc.dir, func(t *testing.T) {
			got := ParseDirective("你好 | "+tc.dir, DefaultDirectiveDelimiter)
			if !got.HasDirective || got.Text != "你好" || got.RawDirective != tc.dir {
				t.Fatalf("ParseDirective(%q) unexpected envelope: %+v", tc.dir, got)
			}
			if got.TargetLang != tc.wantLang || got.Instruction != tc.wantInst {
				t.Errorf("ParseDirective(%q) = (%q, %q), want (%q, %q)",
					tc.dir, got.TargetLang, got.Instruction, tc.wantLang, tc.wantInst)
			}

			bodyLang, bodyInst := ParseDirectiveBody(tc.dir)
			if bodyLang != tc.wantLang || bodyInst != tc.wantInst {
				t.Errorf("ParseDirectiveBody(%q) = (%q, %q), want (%q, %q)",
					tc.dir, bodyLang, bodyInst, tc.wantLang, tc.wantInst)
			}
		})
	}
}

func TestParseDirective_SuffixTargetLanguage(t *testing.T) {
	cases := []struct {
		dir      string
		wantLang string
		wantInst string
	}{
		{dir: "加长中文", wantLang: "zh", wantInst: "加长"},
		{dir: "加长ja", wantLang: "ja", wantInst: "加长"},
		{dir: "加长JA", wantLang: "ja", wantInst: "加长"},
		{dir: "加长 日语", wantLang: "ja", wantInst: "加长"},
		{dir: "加长 中", wantLang: "zh", wantInst: "加长"},
		{dir: "简写fr", wantLang: "fr", wantInst: "简写"},
		{dir: "扩写zh-TW", wantLang: "zh-TW", wantInst: "扩写"},
		{dir: "加长并翻成日语", wantLang: "ja", wantInst: "加长"},
		{dir: "简写，转成中文", wantLang: "zh", wantInst: "简写"},
		{dir: "concise, ja", wantLang: "ja", wantInst: "concise"},
		{dir: "expand to fr", wantLang: "fr", wantInst: "expand"},
		{dir: "加长并用日语", wantLang: "ja", wantInst: "加长"},
		{dir: "简写, to fr", wantLang: "fr", wantInst: "简写"},
		{dir: "short, fr", wantLang: "fr", wantInst: "short"},
		{dir: "简写 it", wantLang: "it", wantInst: "简写"},
		{dir: "加长japanese", wantLang: "ja", wantInst: "加长"},
		{dir: "扩写简体中文", wantLang: "zh", wantInst: "扩写"},
		{dir: "用日语", wantLang: "ja", wantInst: ""},
		{dir: "用中文", wantLang: "zh", wantInst: ""},
		{dir: "expand and translate to fr", wantLang: "fr", wantInst: "expand"},
		{dir: "合并中文", wantLang: "zh", wantInst: "合并"},
		{dir: "常用中文", wantLang: "zh", wantInst: "常用"},
		{dir: "piano ja", wantLang: "ja", wantInst: "piano"},
		{dir: "不要太长，中文", wantLang: "zh", wantInst: "不要太长"},
		// Prefix matching keeps highest priority when both prefix and suffix contain aliases.
		{dir: "日语 简写 中文", wantLang: "ja", wantInst: "简写 中文"},
	}

	for _, tc := range cases {
		t.Run(tc.dir, func(t *testing.T) {
			got := ParseDirective("你好 | "+tc.dir, DefaultDirectiveDelimiter)
			if !got.HasDirective || got.Text != "你好" || got.RawDirective != tc.dir {
				t.Fatalf("ParseDirective(%q) unexpected envelope: %+v", tc.dir, got)
			}
			if got.TargetLang != tc.wantLang || got.Instruction != tc.wantInst {
				t.Errorf("ParseDirective(%q) = (%q, %q), want (%q, %q)",
					tc.dir, got.TargetLang, got.Instruction, tc.wantLang, tc.wantInst)
			}

			bodyLang, bodyInst := ParseDirectiveBody(tc.dir)
			if bodyLang != tc.wantLang || bodyInst != tc.wantInst {
				t.Errorf("ParseDirectiveBody(%q) = (%q, %q), want (%q, %q)",
					tc.dir, bodyLang, bodyInst, tc.wantLang, tc.wantInst)
			}
		})
	}
}

func TestParseDirective_SuffixFalsePositiveGuards(t *testing.T) {
	cases := []string{
		// English words ending in 2-letter ISO codes or short names.
		"shorten",
		"code",
		"notes",
		"smooth",
		"keep it short",
		"be brief",
		"keep it",

		// Single-char Chinese aliases without preceding whitespace/separator.
		"集中",
		"今日",
		"手法",
		"中美",
		"加长中",

		// Ambiguous 2-letter ASCII codes without whitespace/separator.
		"用it",
		"体验ar",
		"打开vi",

		// Negation, retention, and exclusion directives must not override TargetLang.
		"不要英文",
		"别用中文",
		"不用中文",
		"保留英文",
		"保留中文",
		"去掉英文",
		"去除中文",
		"删除英文",
		"忽略日语",
		"禁用中文",
		"避免英文",
		"排除日语",
		"不要简体中文",
		"保留繁体中文",
		"不要用中文",
		"不要翻成日语",
		"keep english",
		"no chinese",
		"without japanese",
		"avoid english",
		"except french",
		"not german",
		"do not translate to fr",
		"don't use english",
		"不要ja",
	}

	for _, dir := range cases {
		t.Run(dir, func(t *testing.T) {
			got := ParseDirective("你好 | "+dir, DefaultDirectiveDelimiter)
			if !got.HasDirective {
				t.Fatalf("expected HasDirective=true, got %+v", got)
			}
			if got.TargetLang != "" {
				t.Errorf("directive %q falsely matched TargetLang=%q (Instruction=%q)", dir, got.TargetLang, got.Instruction)
			}
			if got.Instruction != dir {
				t.Errorf("directive %q: Instruction=%q, want %q", dir, got.Instruction, dir)
			}
		})
	}
}

func TestLangAliasesLongestFirstInvariant(t *testing.T) {
	// Ensure no shorter alias appears before a longer alias that starts or ends with it.
	for i := 0; i < len(langAliases); i++ {
		for j := i + 1; j < len(langAliases); j++ {
			a := strings.ToLower(langAliases[i].alias)
			b := strings.ToLower(langAliases[j].alias)
			if (strings.HasPrefix(b, a) || strings.HasSuffix(b, a)) && len(b) > len(a) {
				t.Errorf("shorter alias %q (index %d) precedes longer alias %q (index %d)",
					langAliases[i].alias, i, langAliases[j].alias, j)
			}
		}
	}
}

func TestTranslationRecordJSONTags(t *testing.T) {
	rec := TranslationRecord{
		ID:                "req-1",
		Source:            "你好",
		Translation:       "Hello",
		SourceLang:        "auto",
		TargetLang:        "en",
		Provider:          "fallback",
		Directive:         "日语",
		DirectiveIgnored:  true,
		DirectiveNotice:   "offline fallback: directive ignored",
		DefaultTargetLang: "en",
		Instruction:       "简写",
	}

	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if m["directive"] != "日语" {
		t.Errorf("directive = %v, want %q", m["directive"], "日语")
	}
	if m["directive_ignored"] != true {
		t.Errorf("directive_ignored = %v, want true", m["directive_ignored"])
	}
	if m["directive_notice"] != "offline fallback: directive ignored" {
		t.Errorf("directive_notice = %v, want notice", m["directive_notice"])
	}
	if _, ok := m["DefaultTargetLang"]; ok {
		t.Error("DefaultTargetLang must be excluded from JSON")
	}
	if _, ok := m["default_target_lang"]; ok {
		t.Error("default_target_lang must be excluded from JSON")
	}
	if _, ok := m["Instruction"]; ok {
		t.Error("Instruction must be excluded from JSON")
	}
	if _, ok := m["instruction"]; ok {
		t.Error("instruction must be excluded from JSON")
	}

	// Verify omitempty on empty directive fields.
	empty := TranslationRecord{ID: "req-2", Source: "hi", SourceLang: "auto", TargetLang: "zh"}
	emptyData, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("json.Marshal(empty) failed: %v", err)
	}
	var em map[string]any
	if err := json.Unmarshal(emptyData, &em); err != nil {
		t.Fatalf("json.Unmarshal(empty) failed: %v", err)
	}
	for _, key := range []string{"directive", "directive_ignored", "directive_notice"} {
		if _, ok := em[key]; ok {
			t.Errorf("expected key %q to be omitted when empty, got %v", key, em[key])
		}
	}
}
