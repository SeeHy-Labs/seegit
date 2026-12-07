package tui

import (
	"path/filepath"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

type previewLang uint8

const (
	langPlain previewLang = iota
	langGo
	langJS
	langPython
	langRust
	langShell
	langJSON
	langTOML
	langYAML
	langMarkdown
	langCSS
	langMarkup
	langDockerfile
	langMakefile
)

type tokenKind uint8

const (
	tokenPlain tokenKind = iota
	tokenComment
	tokenString
	tokenKeyword
	tokenKey
	tokenNumber
	tokenHeading
	tokenFence
)

type highlightSpan struct {
	text string
	kind tokenKind
}

type codeLangSpec struct {
	lineComment              string
	hashCommentNeedsBoundary bool
	blockCommentStart        string
	blockCommentEnd          string
	singleQuoteStrings       bool
	rustCharLiterals         bool
	backtickStrings          bool
	backtickEscapes          bool
	caseInsensitiveKeywords  bool
	keywords                 map[string]struct{}
}

var (
	goKeywords = wordSet(
		"break", "case", "chan", "const", "continue", "default", "defer", "else",
		"fallthrough", "for", "func", "go", "goto", "if", "import", "interface",
		"map", "package", "range", "return", "select", "struct", "switch", "type",
		"var", "true", "false", "nil", "iota", "any", "bool", "byte", "complex64",
		"complex128", "error", "float32", "float64", "int", "int8", "int16", "int32",
		"int64", "rune", "string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
	)
	jsKeywords = wordSet(
		"async", "await", "break", "case", "catch", "class", "const", "continue",
		"debugger", "default", "delete", "do", "else", "enum", "export", "extends",
		"false", "finally", "for", "from", "function", "if", "implements", "import",
		"in", "instanceof", "interface", "let", "new", "null", "of", "package",
		"private", "protected", "public", "readonly", "return", "static", "super",
		"switch", "this", "throw", "true", "try", "type", "typeof", "undefined",
		"var", "void", "while", "with", "yield", "as", "satisfies", "keyof",
		"never", "unknown", "any", "string", "number", "boolean",
	)
	pythonKeywords = wordSet(
		"False", "None", "True", "and", "as", "assert", "async", "await", "break",
		"class", "continue", "def", "del", "elif", "else", "except", "finally",
		"for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal",
		"not", "or", "pass", "raise", "return", "try", "while", "with", "yield",
		"match", "case", "self",
	)
	rustKeywords = wordSet(
		"as", "async", "await", "break", "const", "continue", "crate", "dyn",
		"else", "enum", "extern", "false", "fn", "for", "if", "impl", "in",
		"let", "loop", "match", "mod", "move", "mut", "pub", "ref", "return",
		"self", "Self", "static", "struct", "super", "trait", "true", "type",
		"unsafe", "use", "where", "while", "bool", "char", "str", "usize",
		"isize", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64",
	)
	shellKeywords = wordSet(
		"if", "then", "else", "elif", "fi", "case", "esac", "for", "select",
		"while", "until", "do", "done", "in", "function", "time", "local",
		"export", "readonly", "declare", "typeset", "unset", "return", "exit",
		"break", "continue", "source", "true", "false", "eval", "exec", "set",
		"shift", "trap",
	)
	dockerfileKeywords = wordSet(
		"FROM", "AS", "RUN", "CMD", "LABEL", "MAINTAINER", "EXPOSE", "ENV",
		"ADD", "COPY", "ENTRYPOINT", "VOLUME", "USER", "WORKDIR", "ARG",
		"ONBUILD", "STOPSIGNAL", "HEALTHCHECK", "SHELL",
	)
	makefileKeywords = wordSet(
		"ifeq", "ifneq", "ifdef", "ifndef", "else", "endif", "include",
		"sinclude", "define", "endef", "export", "unexport", "override", "vpath",
	)

	goSpec = codeLangSpec{
		lineComment:        "//",
		blockCommentStart:  "/*",
		blockCommentEnd:    "*/",
		singleQuoteStrings: true,
		backtickStrings:    true,
		keywords:           goKeywords,
	}
	jsSpec = codeLangSpec{
		lineComment:        "//",
		blockCommentStart:  "/*",
		blockCommentEnd:    "*/",
		singleQuoteStrings: true,
		backtickStrings:    true,
		backtickEscapes:    true,
		keywords:           jsKeywords,
	}
	pythonSpec = codeLangSpec{
		lineComment:        "#",
		singleQuoteStrings: true,
		keywords:           pythonKeywords,
	}
	rustSpec = codeLangSpec{
		lineComment:        "//",
		blockCommentStart:  "/*",
		blockCommentEnd:    "*/",
		singleQuoteStrings: true,
		rustCharLiterals:   true,
		keywords:           rustKeywords,
	}
	shellSpec = codeLangSpec{
		lineComment:              "#",
		hashCommentNeedsBoundary: true,
		singleQuoteStrings:       true,
		backtickStrings:          true,
		backtickEscapes:          true,
		keywords:                 shellKeywords,
	}
	dockerfileSpec = codeLangSpec{
		lineComment:             "#",
		singleQuoteStrings:      true,
		caseInsensitiveKeywords: true,
		keywords:                dockerfileKeywords,
	}
	makefileSpec = codeLangSpec{
		lineComment:        "#",
		singleQuoteStrings: true,
		backtickStrings:    true,
		backtickEscapes:    true,
		keywords:           makefileKeywords,
	}
)

func wordSet(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

// highlightPreviewLine applies lightweight, theme-aware syntax highlighting to a
// single preview line for supported file extensions/basenames while enforcing maxW.
// Width truncation is applied to plain token spans before ANSI styling is rendered
// so escape sequences are never split and lipgloss.Width(result) <= maxW holds.
func highlightPreviewLine(filePath, line string, maxW int, styles theme.Styles) string {
	if maxW <= 0 {
		return ""
	}
	clean := sanitizePreviewLine(line)
	if clean == "" {
		return ""
	}
	lang := detectPreviewLang(filePath)
	if lang == langPlain || !hasColorStyles(styles) {
		return truncateCell(clean, maxW)
	}

	capped := capHighlightInput(clean, maxW)
	spans := tokenizePreviewLine(lang, capped, strings.ToLower(filepath.Ext(filePath)))
	if len(spans) == 0 {
		return truncateCell(clean, maxW)
	}

	out := renderHighlightedSpans(spans, maxW, styles)
	if lipgloss.Width(out) > maxW {
		return truncateCell(clean, maxW)
	}
	return out
}

// sanitizePreviewLine expands tabs to 2 spaces and strips C0/DEL control bytes
// so raw terminal escapes or carriage returns cannot corrupt preview width or layout.
func sanitizePreviewLine(line string) string {
	needsClean := false
	for i := 0; i < len(line); i++ {
		b := line[i]
		if b == '\t' || b < 0x20 || b == 0x7f {
			needsClean = true
			break
		}
	}
	if !needsClean {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\t' {
			b.WriteString("  ")
			continue
		}
		if c < 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// capHighlightInput trims extremely long lines (e.g. 64KB minified JS/JSON) at a
// rune boundary safely past maxW so tokenization remains O(maxW) while preserving
// identical truncation output.
func capHighlightInput(s string, maxW int) string {
	if len(s) <= 1024 && len(s) <= maxW*8 {
		return s
	}
	limitRunes := max(512, maxW*4)
	width := 0
	runes := 0
	i := 0
	for i < len(s) {
		if (width > maxW && runes >= 256) || runes >= limitRunes {
			return s[:i]
		}
		if s[i] < utf8.RuneSelf {
			width++
			runes++
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		if size <= 0 {
			size = 1
		}
		width += lipgloss.Width(s[i : i+size])
		runes++
		i += size
	}
	return s
}

func hasColorStyles(styles theme.Styles) bool {
	if styles.NoColor {
		return false
	}
	for _, st := range []lipgloss.Style{
		styles.Muted,
		styles.Success,
		styles.Accent,
		styles.Warning,
		styles.Title,
		styles.TitleFocused,
	} {
		if styleHasForeground(st) {
			return true
		}
	}
	return false
}

func styleHasForeground(st lipgloss.Style) bool {
	fg := st.GetForeground()
	if fg == nil {
		return false
	}
	_, isNoColor := fg.(lipgloss.NoColor)
	return !isNoColor
}

func detectPreviewLang(filePath string) previewLang {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(filePath)))
	switch base {
	case "dockerfile", "containerfile":
		return langDockerfile
	case "makefile", "gnumakefile":
		return langMakefile
	}
	if strings.HasPrefix(base, "dockerfile.") {
		return langDockerfile
	}

	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".go":
		return langGo
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return langJS
	case ".py", ".pyi":
		return langPython
	case ".rs":
		return langRust
	case ".sh", ".bash", ".zsh":
		return langShell
	case ".json", ".jsonc":
		return langJSON
	case ".toml":
		return langTOML
	case ".yaml", ".yml":
		return langYAML
	case ".md", ".markdown":
		return langMarkdown
	case ".css", ".scss":
		return langCSS
	case ".html", ".htm", ".astro", ".xml", ".svg":
		return langMarkup
	case ".mk":
		return langMakefile
	default:
		return langPlain
	}
}

func renderHighlightedSpans(spans []highlightSpan, maxW int, styles theme.Styles) string {
	totalW := 0
	for _, sp := range spans {
		totalW += lipgloss.Width(sp.text)
	}

	var b strings.Builder
	if totalW <= maxW {
		for _, sp := range spans {
			if sp.text == "" {
				continue
			}
			b.WriteString(renderSpan(sp.text, sp.kind, styles))
		}
		return b.String()
	}

	if maxW == 1 {
		return "…"
	}

	limit := maxW - 1
	used := 0
	for _, sp := range spans {
		if sp.text == "" {
			continue
		}
		if used >= limit {
			b.WriteRune('…')
			break
		}
		sw := lipgloss.Width(sp.text)
		if used+sw <= limit {
			b.WriteString(renderSpan(sp.text, sp.kind, styles))
			used += sw
			continue
		}

		var chunk strings.Builder
		for _, r := range sp.text {
			rw := lipgloss.Width(string(r))
			if used+rw > limit {
				break
			}
			chunk.WriteRune(r)
			used += rw
		}
		if chunk.Len() > 0 {
			b.WriteString(renderSpan(chunk.String(), sp.kind, styles))
		}
		b.WriteRune('…')
		break
	}
	return b.String()
}

func renderSpan(text string, kind tokenKind, styles theme.Styles) string {
	if text == "" {
		return ""
	}
	switch kind {
	case tokenComment:
		return styles.Muted.Render(text)
	case tokenString:
		return styles.Success.Render(text)
	case tokenKeyword, tokenFence:
		return styles.Accent.Render(text)
	case tokenKey, tokenHeading:
		if styleHasForeground(styles.TitleFocused) {
			return styles.TitleFocused.Render(text)
		}
		return styles.Title.Render(text)
	case tokenNumber:
		return styles.Warning.Render(text)
	default:
		return text
	}
}

func tokenizePreviewLine(lang previewLang, line, ext string) []highlightSpan {
	switch lang {
	case langGo:
		return tokenizeCodeLine(line, goSpec)
	case langJS:
		return tokenizeCodeLine(line, jsSpec)
	case langPython:
		return tokenizeCodeLine(line, pythonSpec)
	case langRust:
		return tokenizeCodeLine(line, rustSpec)
	case langShell:
		return tokenizeCodeLine(line, shellSpec)
	case langDockerfile:
		return tokenizeCodeLine(line, dockerfileSpec)
	case langMakefile:
		return tokenizeMakefileLine(line)
	case langJSON:
		return tokenizeJSONLine(line)
	case langTOML:
		return tokenizeTOMLLine(line)
	case langYAML:
		return tokenizeYAMLLine(line)
	case langMarkdown:
		return tokenizeMarkdownLine(line)
	case langCSS:
		return tokenizeCSSLine(line, ext == ".scss")
	case langMarkup:
		return tokenizeMarkupLine(line, ext == ".astro")
	default:
		return []highlightSpan{{text: line, kind: tokenPlain}}
	}
}

type spanBuilder struct {
	spans   []highlightSpan
	curKind tokenKind
	curText strings.Builder
	hasCur  bool
}

func (b *spanBuilder) add(text string, kind tokenKind) {
	if text == "" {
		return
	}
	if !b.hasCur {
		b.curKind = kind
		b.curText.WriteString(text)
		b.hasCur = true
		return
	}
	if b.curKind == kind {
		b.curText.WriteString(text)
		return
	}
	b.spans = append(b.spans, highlightSpan{text: b.curText.String(), kind: b.curKind})
	b.curText.Reset()
	b.curKind = kind
	b.curText.WriteString(text)
}

func (b *spanBuilder) addAll(spans []highlightSpan) {
	for _, sp := range spans {
		b.add(sp.text, sp.kind)
	}
}

func (b *spanBuilder) addPlainRune(s string, i int) int {
	_, size := utf8.DecodeRuneInString(s[i:])
	if size <= 0 {
		size = 1
	}
	b.add(s[i:i+size], tokenPlain)
	return i + size
}

func (b *spanBuilder) build() []highlightSpan {
	if b.hasCur {
		b.spans = append(b.spans, highlightSpan{text: b.curText.String(), kind: b.curKind})
		b.curText.Reset()
		b.hasCur = false
	}
	return b.spans
}

func tokenizeCodeLine(line string, spec codeLangSpec) []highlightSpan {
	var b spanBuilder
	i := 0
	n := len(line)
	for i < n {
		if spec.lineComment != "" && strings.HasPrefix(line[i:], spec.lineComment) {
			if !spec.hashCommentNeedsBoundary || spec.lineComment != "#" || i == 0 || isHashCommentBoundary(line[i-1]) {
				b.add(line[i:], tokenComment)
				return b.build()
			}
		}
		if spec.blockCommentStart != "" && strings.HasPrefix(line[i:], spec.blockCommentStart) {
			searchFrom := i + len(spec.blockCommentStart)
			if endOff := strings.Index(line[searchFrom:], spec.blockCommentEnd); endOff >= 0 {
				end := searchFrom + endOff + len(spec.blockCommentEnd)
				b.add(line[i:end], tokenComment)
				i = end
				continue
			}
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if line[i] == '"' {
			end := scanQuoted(line, i, '"', true)
			b.add(line[i:end], tokenString)
			i = end
			continue
		}
		if spec.backtickStrings && line[i] == '`' {
			end := scanQuoted(line, i, '`', spec.backtickEscapes)
			b.add(line[i:end], tokenString)
			i = end
			continue
		}
		if spec.singleQuoteStrings && line[i] == '\'' {
			if spec.rustCharLiterals {
				if end, ok := scanRustCharLiteral(line, i); ok {
					b.add(line[i:end], tokenString)
					i = end
					continue
				}
			} else {
				end := scanQuoted(line, i, '\'', true)
				b.add(line[i:end], tokenString)
				i = end
				continue
			}
		}
		if isASCIIDigit(line[i]) && (i == 0 || !isIdentContinue(line[i-1])) {
			end := scanNumber(line, i)
			b.add(line[i:end], tokenNumber)
			i = end
			continue
		}
		if isIdentStart(line[i]) {
			end := i + 1
			for end < n && isIdentContinue(line[end]) {
				end++
			}
			word := line[i:end]
			lookup := word
			if spec.caseInsensitiveKeywords {
				lookup = strings.ToUpper(word)
			}
			if _, ok := spec.keywords[lookup]; ok {
				b.add(word, tokenKeyword)
			} else {
				b.add(word, tokenPlain)
			}
			i = end
			continue
		}

		i = b.addPlainRune(line, i)
	}
	return b.build()
}

func tokenizeMakefileLine(line string) []highlightSpan {
	trimmed := strings.TrimLeft(line, " ")
	indent := len(line) - len(trimmed)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		if trimmed == "" {
			return []highlightSpan{{text: line, kind: tokenPlain}}
		}
		var b spanBuilder
		if indent > 0 {
			b.add(line[:indent], tokenPlain)
		}
		b.add(trimmed, tokenComment)
		return b.build()
	}

	if indent == 0 {
		// Variable assignment: NAME := value, NAME = value, NAME ?= value, NAME += value
		if eqIdx := indexMakeAssign(trimmed); eqIdx > 0 {
			lhs := strings.TrimRight(trimmed[:eqIdx], " ")
			if isMakeIdent(lhs) {
				var b spanBuilder
				b.add(lhs, tokenKey)
				b.add(trimmed[len(lhs):eqIdx], tokenPlain)
				b.addAll(tokenizeCodeLine(trimmed[eqIdx:], makefileSpec))
				return b.build()
			}
		}
		// Rule target: target: deps
		if colonIdx := strings.IndexByte(trimmed, ':'); colonIdx > 0 {
			target := trimmed[:colonIdx]
			if !strings.ContainsAny(target, "=\"'`#") {
				var b spanBuilder
				b.add(target, tokenKey)
				b.addAll(tokenizeCodeLine(trimmed[colonIdx:], makefileSpec))
				return b.build()
			}
		}
	}

	return tokenizeCodeLine(line, makefileSpec)
}

func indexMakeAssign(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '#':
			return -1
		case '=':
			return i
		case ':', '?', '+':
			if i+1 < len(s) && s[i+1] == '=' {
				return i
			}
		}
	}
	return -1
}

func isMakeIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isIdentContinue(c) && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func tokenizeJSONLine(line string) []highlightSpan {
	var b spanBuilder
	i := 0
	n := len(line)
	for i < n {
		if strings.HasPrefix(line[i:], "//") {
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if strings.HasPrefix(line[i:], "/*") {
			if endOff := strings.Index(line[i+2:], "*/"); endOff >= 0 {
				end := i + 2 + endOff + 2
				b.add(line[i:end], tokenComment)
				i = end
				continue
			}
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if line[i] == '"' {
			end := scanQuoted(line, i, '"', true)
			kind := tokenString
			j := end
			for j < n && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j < n && line[j] == ':' {
				kind = tokenKey
			}
			b.add(line[i:end], kind)
			i = end
			continue
		}
		if (line[i] == '-' && i+1 < n && isASCIIDigit(line[i+1]) || isASCIIDigit(line[i])) &&
			(i == 0 || !isIdentContinue(line[i-1])) {
			start := i
			if line[i] == '-' {
				i++
			}
			end := scanNumber(line, i)
			b.add(line[start:end], tokenNumber)
			i = end
			continue
		}
		if isIdentStart(line[i]) {
			end := i + 1
			for end < n && isIdentContinue(line[end]) {
				end++
			}
			word := line[i:end]
			switch word {
			case "true", "false", "null":
				b.add(word, tokenKeyword)
			default:
				b.add(word, tokenPlain)
			}
			i = end
			continue
		}
		i = b.addPlainRune(line, i)
	}
	return b.build()
}

func tokenizeTOMLLine(line string) []highlightSpan {
	trimmed := strings.TrimLeft(line, " ")
	indent := len(line) - len(trimmed)
	if trimmed == "" {
		return []highlightSpan{{text: line, kind: tokenPlain}}
	}

	var b spanBuilder
	if indent > 0 {
		b.add(line[:indent], tokenPlain)
	}

	if strings.HasPrefix(trimmed, "#") {
		b.add(trimmed, tokenComment)
		return b.build()
	}

	if strings.HasPrefix(trimmed, "[") {
		closeIdx := strings.IndexByte(trimmed, ']')
		if strings.HasPrefix(trimmed, "[[") {
			if dbl := strings.Index(trimmed, "]]"); dbl >= 0 {
				closeIdx = dbl + 1
			}
		}
		if closeIdx > 0 {
			b.add(trimmed[:closeIdx+1], tokenHeading)
			if closeIdx+1 < len(trimmed) {
				b.addAll(tokenizeTOMLValues(trimmed[closeIdx+1:]))
			}
			return b.build()
		}
	}

	if keyEnd, eqPos, ok := splitTOMLKeyValue(trimmed); ok {
		b.add(trimmed[:keyEnd], tokenKey)
		b.add(trimmed[keyEnd:eqPos+1], tokenPlain)
		b.addAll(tokenizeTOMLValues(trimmed[eqPos+1:]))
		return b.build()
	}

	b.addAll(tokenizeTOMLValues(trimmed))
	return b.build()
}

func splitTOMLKeyValue(s string) (keyEnd, eqPos int, ok bool) {
	if s == "" {
		return 0, 0, false
	}
	i := 0
	if s[0] == '"' || s[0] == '\'' {
		i = scanQuoted(s, 0, s[0], s[0] == '"')
	} else {
		for i < len(s) && (isIdentContinue(s[i]) || s[i] == '-' || s[i] == '.') {
			i++
		}
	}
	if i == 0 {
		return 0, 0, false
	}
	j := i
	for j < len(s) && s[j] == ' ' {
		j++
	}
	if j < len(s) && s[j] == '=' {
		return i, j, true
	}
	return 0, 0, false
}

func tokenizeTOMLValues(s string) []highlightSpan {
	var b spanBuilder
	i := 0
	n := len(s)
	for i < n {
		if s[i] == '#' {
			b.add(s[i:], tokenComment)
			return b.build()
		}
		if strings.HasPrefix(s[i:], `"""`) {
			end := scanTripleQuoted(s, i, `"""`, true)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if strings.HasPrefix(s[i:], `'''`) {
			end := scanTripleQuoted(s, i, `'''`, false)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if s[i] == '"' {
			end := scanQuoted(s, i, '"', true)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if s[i] == '\'' {
			end := scanQuoted(s, i, '\'', false)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if (s[i] == '-' || s[i] == '+') && i+1 < n && isASCIIDigit(s[i+1]) && (i == 0 || !isIdentContinue(s[i-1])) {
			end := scanNumber(s, i+1)
			b.add(s[i:end], tokenNumber)
			i = end
			continue
		}
		if isASCIIDigit(s[i]) && (i == 0 || !isIdentContinue(s[i-1])) {
			end := scanNumber(s, i)
			b.add(s[i:end], tokenNumber)
			i = end
			continue
		}
		if isIdentStart(s[i]) {
			end := i + 1
			for end < n && isIdentContinue(s[end]) {
				end++
			}
			word := s[i:end]
			if word == "true" || word == "false" {
				b.add(word, tokenKeyword)
			} else {
				b.add(word, tokenPlain)
			}
			i = end
			continue
		}
		i = b.addPlainRune(s, i)
	}
	return b.build()
}

func tokenizeYAMLLine(line string) []highlightSpan {
	trimmed := strings.TrimLeft(line, " ")
	indent := len(line) - len(trimmed)
	if trimmed == "" {
		return []highlightSpan{{text: line, kind: tokenPlain}}
	}

	var b spanBuilder
	if indent > 0 {
		b.add(line[:indent], tokenPlain)
	}
	if strings.HasPrefix(trimmed, "#") {
		b.add(trimmed, tokenComment)
		return b.build()
	}
	if trimmed == "---" || trimmed == "..." || strings.HasPrefix(trimmed, "--- ") || strings.HasPrefix(trimmed, "... ") {
		b.add(trimmed[:3], tokenFence)
		if len(trimmed) > 3 {
			b.addAll(tokenizeYAMLValues(trimmed[3:]))
		}
		return b.build()
	}

	rest := trimmed
	if strings.HasPrefix(rest, "- ") || rest == "-" {
		b.add(rest[:1], tokenPlain)
		rest = rest[1:]
		if strings.HasPrefix(rest, " ") {
			b.add(" ", tokenPlain)
			rest = rest[1:]
		}
	}

	if keyEnd, colonPos, ok := splitYAMLKeyValue(rest); ok {
		b.add(rest[:keyEnd], tokenKey)
		b.add(rest[keyEnd:colonPos+1], tokenPlain)
		b.addAll(tokenizeYAMLValues(rest[colonPos+1:]))
		return b.build()
	}

	b.addAll(tokenizeYAMLValues(rest))
	return b.build()
}

func splitYAMLKeyValue(s string) (keyEnd, colonPos int, ok bool) {
	if s == "" || s[0] == '#' || s[0] == '[' || s[0] == '{' {
		return 0, 0, false
	}
	if s[0] == '"' || s[0] == '\'' {
		end := scanQuoted(s, 0, s[0], s[0] == '"')
		j := end
		for j < len(s) && s[j] == ' ' {
			j++
		}
		if j < len(s) && s[j] == ':' && (j+1 == len(s) || s[j+1] == ' ') {
			return end, j, true
		}
		return 0, 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '#' {
			return 0, 0, false
		}
		if s[i] == ':' && (i+1 == len(s) || s[i+1] == ' ') {
			key := strings.TrimRight(s[:i], " ")
			if key == "" {
				return 0, 0, false
			}
			return len(key), i, true
		}
	}
	return 0, 0, false
}

func tokenizeYAMLValues(s string) []highlightSpan {
	var b spanBuilder
	i := 0
	n := len(s)
	for i < n {
		if s[i] == '#' && (i == 0 || isHashCommentBoundary(s[i-1])) {
			b.add(s[i:], tokenComment)
			return b.build()
		}
		if s[i] == '"' {
			end := scanQuoted(s, i, '"', true)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if s[i] == '\'' {
			end := scanQuoted(s, i, '\'', false)
			b.add(s[i:end], tokenString)
			i = end
			continue
		}
		if ((s[i] == '-' && i+1 < n && isASCIIDigit(s[i+1])) || isASCIIDigit(s[i])) &&
			(i == 0 || isYAMLTokenBoundary(s[i-1])) {
			start := i
			if s[i] == '-' {
				i++
			}
			end := scanNumber(s, i)
			if end == n || isYAMLTokenBoundary(s[end]) || s[end] == ',' || s[end] == ']' || s[end] == '}' {
				b.add(s[start:end], tokenNumber)
				i = end
				continue
			}
			i = start
		}
		if isIdentStart(s[i]) {
			end := i + 1
			for end < n && isIdentContinue(s[end]) {
				end++
			}
			word := s[i:end]
			switch strings.ToLower(word) {
			case "true", "false", "null", "yes", "no":
				if (i == 0 || isYAMLTokenBoundary(s[i-1])) &&
					(end == n || isYAMLTokenBoundary(s[end]) || s[end] == ',' || s[end] == ']' || s[end] == '}') {
					b.add(word, tokenKeyword)
				} else {
					b.add(word, tokenPlain)
				}
			default:
				b.add(word, tokenPlain)
			}
			i = end
			continue
		}
		i = b.addPlainRune(s, i)
	}
	return b.build()
}

func tokenizeMarkdownLine(line string) []highlightSpan {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return []highlightSpan{{text: line, kind: tokenPlain}}
	}
	if isMarkdownHeading(trimmed) {
		return []highlightSpan{{text: line, kind: tokenHeading}}
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		return []highlightSpan{{text: line, kind: tokenFence}}
	}
	if strings.HasPrefix(trimmed, ">") {
		return []highlightSpan{{text: line, kind: tokenComment}}
	}
	if strings.HasPrefix(trimmed, "<!--") && strings.HasSuffix(trimmed, "-->") {
		return []highlightSpan{{text: line, kind: tokenComment}}
	}

	// Inline code spans (`code`) without modifying plain prose numbers.
	var b spanBuilder
	i := 0
	n := len(line)
	for i < n {
		if line[i] == '`' {
			if closeOff := strings.IndexByte(line[i+1:], '`'); closeOff >= 0 {
				end := i + 1 + closeOff + 1
				b.add(line[i:end], tokenString)
				i = end
				continue
			}
		}
		i = b.addPlainRune(line, i)
	}
	return b.build()
}

func isMarkdownHeading(trimmed string) bool {
	hashes := 0
	for hashes < len(trimmed) && trimmed[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 {
		return false
	}
	return hashes == len(trimmed) || trimmed[hashes] == ' ' || trimmed[hashes] == '\t'
}

func tokenizeCSSLine(line string, allowSlashComment bool) []highlightSpan {
	var b spanBuilder
	i := 0
	n := len(line)
	for i < n {
		if allowSlashComment && strings.HasPrefix(line[i:], "//") {
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if strings.HasPrefix(line[i:], "/*") {
			if endOff := strings.Index(line[i+2:], "*/"); endOff >= 0 {
				end := i + 2 + endOff + 2
				b.add(line[i:end], tokenComment)
				i = end
				continue
			}
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if line[i] == '"' || line[i] == '\'' {
			end := scanQuoted(line, i, line[i], true)
			b.add(line[i:end], tokenString)
			i = end
			continue
		}
		if line[i] == '@' || line[i] == '!' {
			end := i + 1
			for end < n && (isIdentContinue(line[end]) || line[end] == '-') {
				end++
			}
			if end > i+1 {
				b.add(line[i:end], tokenKeyword)
				i = end
				continue
			}
		}
		if line[i] == '#' && i+1 < n && isHexDigit(line[i+1]) {
			end := i + 1
			for end < n && isHexDigit(line[end]) {
				end++
			}
			b.add(line[i:end], tokenNumber)
			i = end
			continue
		}
		if isASCIIDigit(line[i]) && (i == 0 || (!isIdentContinue(line[i-1]) && line[i-1] != '-')) {
			end := scanNumber(line, i)
			for end < n && (isASCIILetter(line[end]) || line[end] == '%') {
				end++
			}
			b.add(line[i:end], tokenNumber)
			i = end
			continue
		}
		if isCSSIdentStart(line[i]) && (i == 0 || (!isIdentContinue(line[i-1]) && line[i-1] != '-')) {
			end := i + 1
			for end < n && (isIdentContinue(line[end]) || line[end] == '-') {
				end++
			}
			j := end
			for j < n && line[j] == ' ' {
				j++
			}
			if j < n && line[j] == ':' && (j+1 == n || line[j+1] != ':') {
				b.add(line[i:end], tokenKey)
				i = end
				continue
			}
		}
		i = b.addPlainRune(line, i)
	}
	return b.build()
}

func tokenizeMarkupLine(line string, isAstro bool) []highlightSpan {
	if isAstro && strings.TrimSpace(line) == "---" {
		return []highlightSpan{{text: line, kind: tokenFence}}
	}
	var b spanBuilder
	i := 0
	n := len(line)
	for i < n {
		if strings.HasPrefix(line[i:], "<!--") {
			if endOff := strings.Index(line[i+4:], "-->"); endOff >= 0 {
				end := i + 4 + endOff + 3
				b.add(line[i:end], tokenComment)
				i = end
				continue
			}
			b.add(line[i:], tokenComment)
			return b.build()
		}
		if line[i] == '<' {
			end := i + 1
			if end < n && (line[end] == '/' || line[end] == '!') {
				end++
			}
			b.add(line[i:end], tokenPlain)
			i = end
			if i < n && isIdentStart(line[i]) {
				tagEnd := i + 1
				for tagEnd < n && (isIdentContinue(line[tagEnd]) || line[tagEnd] == '-' || line[tagEnd] == ':' || line[tagEnd] == '.') {
					tagEnd++
				}
				b.add(line[i:tagEnd], tokenKeyword)
				i = tagEnd
			}
			for i < n && line[i] != '>' {
				if line[i] == '"' || line[i] == '\'' {
					qEnd := scanQuoted(line, i, line[i], true)
					b.add(line[i:qEnd], tokenString)
					i = qEnd
					continue
				}
				if isIdentStart(line[i]) {
					attrEnd := i + 1
					for attrEnd < n && (isIdentContinue(line[attrEnd]) || line[attrEnd] == '-' || line[attrEnd] == ':') {
						attrEnd++
					}
					j := attrEnd
					for j < n && line[j] == ' ' {
						j++
					}
					if j < n && line[j] == '=' {
						b.add(line[i:attrEnd], tokenKey)
					} else {
						b.add(line[i:attrEnd], tokenPlain)
					}
					i = attrEnd
					continue
				}
				i = b.addPlainRune(line, i)
			}
			if i < n && line[i] == '>' {
				b.add(">", tokenPlain)
				i++
			}
			continue
		}
		i = b.addPlainRune(line, i)
	}
	return b.build()
}

func scanQuoted(s string, start int, quote byte, allowEscape bool) int {
	n := len(s)
	i := start + 1
	for i < n {
		if allowEscape && s[i] == '\\' {
			if i+1 < n {
				_, size := utf8.DecodeRuneInString(s[i+1:])
				if size <= 0 {
					size = 1
				}
				i += 1 + size
			} else {
				i++
			}
			continue
		}
		if s[i] == quote {
			return i + 1
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		if size <= 0 {
			size = 1
		}
		i += size
	}
	return n
}

func scanTripleQuoted(s string, start int, delim string, allowEscape bool) int {
	n := len(s)
	i := start + len(delim)
	for i < n {
		if allowEscape && s[i] == '\\' {
			if i+1 < n {
				_, size := utf8.DecodeRuneInString(s[i+1:])
				if size <= 0 {
					size = 1
				}
				i += 1 + size
			} else {
				i++
			}
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			return i + len(delim)
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		if size <= 0 {
			size = 1
		}
		i += size
	}
	return n
}

func scanRustCharLiteral(s string, start int) (int, bool) {
	n := len(s)
	if start+2 >= n {
		return 0, false
	}
	i := start + 1
	if s[i] == '\\' {
		i += 2
		for i < n && i-start <= 8 && s[i] != '\'' && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		if i < n && s[i] == '\'' {
			return i + 1, true
		}
		return 0, false
	}
	_, size := utf8.DecodeRuneInString(s[i:])
	if size <= 0 {
		return 0, false
	}
	if i+size < n && s[i+size] == '\'' {
		return i + size + 1, true
	}
	return 0, false
}

func scanNumber(s string, start int) int {
	n := len(s)
	i := start
	for i < n {
		c := s[i]
		if isASCIIDigit(c) || c == '_' ||
			(c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') ||
			c == 'x' || c == 'X' || c == 'b' || c == 'B' || c == 'o' || c == 'O' {
			i++
			continue
		}
		if c == '.' && i+1 < n && isASCIIDigit(s[i+1]) {
			i++
			continue
		}
		if (c == '+' || c == '-') && i > start && (s[i-1] == 'e' || s[i-1] == 'E') {
			i++
			continue
		}
		break
	}
	return i
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isHexDigit(c byte) bool {
	return isASCIIDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isIdentStart(c byte) bool {
	return isASCIILetter(c) || c == '_'
}

func isCSSIdentStart(c byte) bool {
	return isASCIILetter(c) || c == '_' || c == '-'
}

func isIdentContinue(c byte) bool {
	return isASCIILetter(c) || isASCIIDigit(c) || c == '_'
}

func isHashCommentBoundary(prev byte) bool {
	return prev == ' ' || prev == '\t' || prev == ';' || prev == '(' || prev == '[' || prev == '{' || prev == ','
}

func isYAMLTokenBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == ':' || b == '[' || b == '{'
}
