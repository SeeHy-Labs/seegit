package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

const maxInlineDepth = 8

type mdPalette struct {
	base        lipgloss.Style
	bold        lipgloss.Style
	italic      lipgloss.Style
	strike      lipgloss.Style
	code        lipgloss.Style
	linkLabel   lipgloss.Style
	linkURL     lipgloss.Style
	quoteBar    lipgloss.Style
	quoteText   lipgloss.Style
	bullet      lipgloss.Style
	ordered     lipgloss.Style
	checkDone   lipgloss.Style
	checkOpen   lipgloss.Style
	rule        lipgloss.Style
	tableHeader lipgloss.Style
	tableBorder lipgloss.Style
	fenceBorder lipgloss.Style
	fenceLang   lipgloss.Style
	headings    [6]lipgloss.Style
}

type styledSpan struct {
	text  string
	style lipgloss.Style
}

type tableAlign uint8

const (
	alignLeft tableAlign = iota
	alignCenter
	alignRight
)

type listItemKind uint8

const (
	listUnordered listItemKind = iota
	listOrdered
)

type parsedListItem struct {
	kind     listItemKind
	indent   int
	marker   string
	hasCheck bool
	checked  bool
	body     string
}

// renderMarkdownLines renders Markdown source into terminal-safe, ANSI-styled
// lines wrapped and clamped to at most width cells using styles from the
// active TUI theme. Untrusted C0/C1/ESC control sequences are stripped prior to
// parsing and styling, and every returned line satisfies lipgloss.Width <= width.
func renderMarkdownLines(src string, width int, styles theme.Styles) []string {
	if width <= 0 || src == "" {
		return nil
	}

	clean := sanitizeMarkdownInput(src)
	if strings.TrimSpace(clean) == "" {
		return nil
	}

	pal := newMarkdownPalette(styles)
	rawLines := strings.Split(clean, "\n")
	rendered := renderMarkdownBlockLines(rawLines, width, styles, pal, 0)

	// Trim leading and trailing blank lines.
	start := 0
	for start < len(rendered) && rendered[start] == "" {
		start++
	}
	end := len(rendered)
	for end > start && rendered[end-1] == "" {
		end--
	}
	if start >= end {
		return nil
	}

	out := rendered[start:end]
	for i, line := range out {
		if lipgloss.Width(line) > width {
			out[i] = truncateCell(stripControlAndANSI(line), width)
		}
	}
	return out
}

func newMarkdownPalette(styles theme.Styles) mdPalette {
	colored := hasColorStyles(styles)

	pal := mdPalette{
		base:        lipgloss.NewStyle(),
		bold:        lipgloss.NewStyle().Bold(true),
		italic:      lipgloss.NewStyle().Italic(true),
		strike:      lipgloss.NewStyle().Strikethrough(true),
		code:        lipgloss.NewStyle().Bold(true),
		linkLabel:   lipgloss.NewStyle().Underline(true),
		linkURL:     lipgloss.NewStyle().Faint(true),
		quoteBar:    lipgloss.NewStyle().Bold(true),
		quoteText:   lipgloss.NewStyle().Italic(true),
		bullet:      lipgloss.NewStyle().Bold(true),
		ordered:     lipgloss.NewStyle().Bold(true),
		checkDone:   lipgloss.NewStyle().Bold(true),
		checkOpen:   lipgloss.NewStyle().Faint(true),
		rule:        lipgloss.NewStyle().Faint(true),
		tableHeader: lipgloss.NewStyle().Bold(true),
		tableBorder: lipgloss.NewStyle().Faint(true),
		fenceBorder: lipgloss.NewStyle().Faint(true),
		fenceLang:   lipgloss.NewStyle().Bold(true),
		headings: [6]lipgloss.Style{
			lipgloss.NewStyle().Bold(true),
			lipgloss.NewStyle().Bold(true),
			lipgloss.NewStyle().Bold(true).Underline(true),
			lipgloss.NewStyle().Bold(true),
			lipgloss.NewStyle().Bold(true).Italic(true),
			lipgloss.NewStyle().Faint(true).Italic(true),
		},
	}

	if !colored {
		return pal
	}

	p := styles.Palette
	pal.strike = lipgloss.NewStyle().Strikethrough(true)
	if p.Overlay != nil {
		pal.strike = pal.strike.Foreground(p.Overlay)
	}
	if p.Yellow != nil {
		pal.code = lipgloss.NewStyle().Foreground(p.Yellow)
	} else {
		pal.code = styles.Warning
	}
	if p.Blue != nil {
		pal.linkLabel = lipgloss.NewStyle().Foreground(p.Blue).Underline(true)
	} else {
		pal.linkLabel = styles.TitleFocused.Underline(true)
	}
	pal.linkURL = lipgloss.NewStyle()
	if p.Overlay != nil {
		pal.linkURL = pal.linkURL.Foreground(p.Overlay)
	}
	pal.quoteBar = styles.Accent
	pal.quoteText = lipgloss.NewStyle().Italic(true)
	if p.Subtext != nil {
		pal.quoteText = pal.quoteText.Foreground(p.Subtext)
	}
	pal.bullet = styles.Accent
	pal.ordered = styles.TitleFocused
	pal.checkDone = styles.Success
	pal.checkOpen = styles.Muted
	if styleHasForeground(styles.TreeGuide) {
		pal.rule = styles.TreeGuide
		pal.tableBorder = styles.TreeGuide
		pal.fenceBorder = styles.TreeGuide
	} else {
		pal.rule = styles.Muted
		pal.tableBorder = styles.Muted
		pal.fenceBorder = styles.Muted
	}
	pal.tableHeader = styles.TitleFocused
	pal.fenceLang = styles.Accent

	h1 := styles.TitleFocused
	if !styleHasForeground(h1) {
		h1 = styles.Title
	}
	h2 := styles.Accent
	h3 := styles.Success.Underline(true)
	h4 := styles.Warning
	h5 := styles.Title.Italic(true)
	h6 := styles.Muted.Bold(true).Italic(true)
	pal.headings = [6]lipgloss.Style{h1, h2, h3, h4, h5, h6}

	return pal
}

// sanitizeMarkdownInput normalizes CRLF to LF, expands tabs to 2 spaces, and
// strictly strips C0, DEL, C1, and ESC/C1 ANSI escape sequences so untrusted
// Markdown cannot inject terminal control codes.
func sanitizeMarkdownInput(src string) string {
	fast := true
	for i := 0; i < len(src); i++ {
		b := src[i]
		if (b < 0x20 && b != '\n') || b >= 0x7f {
			fast = false
			break
		}
	}
	if fast {
		return src
	}

	var b strings.Builder
	b.Grow(len(src))
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == '\r' {
			if i+1 < n && src[i+1] == '\n' {
				b.WriteByte('\n')
				i += 2
			} else {
				i++
			}
			continue
		}
		if c == '\n' {
			b.WriteByte('\n')
			i++
			continue
		}
		if c == '\t' {
			b.WriteString("  ")
			i++
			continue
		}
		if c == 0x1b {
			i = skipESCSequence(src, i)
			continue
		}
		if c < 0x20 || c == 0x7f {
			i++
			continue
		}
		if c < utf8.RuneSelf {
			b.WriteByte(c)
			i++
			continue
		}

		r, size := utf8.DecodeRuneInString(src[i:])
		if size <= 1 && r == utf8.RuneError {
			i++
			continue
		}
		if r >= 0x80 && r <= 0x9f {
			i = skipC1Sequence(src, i+size, r)
			continue
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func skipESCSequence(s string, escIdx int) int {
	n := len(s)
	i := escIdx + 1
	if i >= n || s[i] == '\n' || s[i] == '\r' {
		return i
	}

	next := s[i]
	switch next {
	case '[': // CSI: ESC [ params intermediates final
		return skipCSIParams(s, i+1)
	case ']', 'P', 'X', '^', '_': // OSC, DCS, SOS, PM, APC
		return skipStringTerminated(s, i+1)
	default:
		// Standard ESC sequences: optional intermediate bytes 0x20..0x2f, then final byte 0x30..0x7e.
		j := i
		for j < n && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < n && s[j] >= 0x30 && s[j] <= 0x7e {
			return j + 1
		}
		if next >= 0x20 && next <= 0x7e {
			return i + 1
		}
		return i
	}
}

func skipC1Sequence(s string, afterIdx int, ctrl rune) int {
	switch ctrl {
	case 0x9b: // C1 CSI
		return skipCSIParams(s, afterIdx)
	case 0x90, 0x98, 0x9d, 0x9e, 0x9f: // C1 DCS, SOS, OSC, PM, APC
		return skipStringTerminated(s, afterIdx)
	default:
		return afterIdx
	}
}

func skipCSIParams(s string, i int) int {
	n := len(s)
	for i < n && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	for i < n && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < n && s[i] >= 0x40 && s[i] <= 0x7e {
		return i + 1
	}
	return i
}

func skipStringTerminated(s string, i int) int {
	n := len(s)
	for i < n {
		if s[i] == '\n' || s[i] == '\r' {
			return i
		}
		if s[i] == 0x07 { // BEL
			return i + 1
		}
		if s[i] == 0x1b && i+1 < n && s[i+1] == '\\' { // ST (ESC \)
			return i + 2
		}
		if s[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if size <= 0 {
			size = 1
		}
		if r == 0x9c { // C1 ST
			return i + size
		}
		i += size
	}
	return n
}

func stripControlAndANSI(s string) string {
	return sanitizeMarkdownInput(s)
}

func renderMarkdownBlockLines(lines []string, width int, styles theme.Styles, pal mdPalette, quoteDepth int) []string {
	if width <= 0 || len(lines) == 0 {
		return nil
	}

	var out []string
	pendingBlank := false

	emitBlankIfNeeded := func() {
		if pendingBlank && len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		pendingBlank = false
	}

	i := 0
	n := len(lines)
	for i < n {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			if len(out) > 0 {
				pendingBlank = true
			}
			i++
			continue
		}

		// 1. Fenced code block (``` or ~~~).
		if fenceChar, fenceLen, lang, ok := parseFenceOpen(line); ok {
			emitBlankIfNeeded()
			i++
			var codeLines []string
			for i < n {
				if isFenceClose(lines[i], fenceChar, fenceLen) {
					i++
					break
				}
				codeLines = append(codeLines, lines[i])
				i++
			}
			out = append(out, renderFencedCodeBlock(lang, codeLines, width, styles, pal)...)
			continue
		}

		// 2. ATX Heading (# .. ######).
		if level, headingText, ok := parseATXHeading(line); ok {
			emitBlankIfNeeded()
			out = append(out, renderHeading(level, headingText, width, pal)...)
			i++
			continue
		}

		// 3. Horizontal rule (---, ***, ___).
		if isHorizontalRule(line) {
			emitBlankIfNeeded()
			out = append(out, pal.rule.Render(strings.Repeat("─", width)))
			i++
			continue
		}

		// 4. Blockquote (> ...).
		if isBlockquoteLine(line) {
			emitBlankIfNeeded()
			var inner []string
			for i < n && isBlockquoteLine(lines[i]) {
				inner = append(inner, stripBlockquotePrefix(lines[i]))
				i++
			}
			out = append(out, renderBlockquote(inner, width, styles, pal, quoteDepth+1)...)
			continue
		}

		// 5. Basic pipe table (header row + separator row).
		if i+1 < n && looksLikeTableRow(line) {
			if aligns, ok := parseTableSeparator(lines[i+1]); ok {
				emitBlankIfNeeded()
				headerCells := splitTableRow(line)
				i += 2
				var bodyRows [][]string
				for i < n && looksLikeTableRow(lines[i]) && !isTableBreakLine(lines[i]) {
					bodyRows = append(bodyRows, splitTableRow(lines[i]))
					i++
				}
				out = append(out, renderPipeTable(headerCells, aligns, bodyRows, width, pal)...)
				continue
			}
		}

		// 6. List item (unordered, ordered, or task checkbox).
		if item, ok := parseListItem(line); ok {
			emitBlankIfNeeded()
			var bodyParts []string
			bodyParts = append(bodyParts, strings.TrimSpace(item.body))
			i++
			for i < n {
				next := lines[i]
				if strings.TrimSpace(next) == "" || isBlockStarter(next) || (i+1 < n && looksLikeTableRow(next) && isTableSeparatorLine(lines[i+1])) {
					break
				}
				bodyParts = append(bodyParts, strings.TrimSpace(next))
				i++
			}
			item.body = strings.Join(bodyParts, " ")
			baseSt := pal.base
			if quoteDepth > 0 {
				baseSt = pal.quoteText
			}
			out = append(out, renderListItem(item, width, baseSt, pal)...)
			continue
		}

		// 7. Paragraph (or Setext heading if followed by === or ---).
		emitBlankIfNeeded()
		var paraLines []string
		paraLines = append(paraLines, line)
		i++
		setextLevel := 0
		for i < n {
			next := lines[i]
			if strings.TrimSpace(next) == "" {
				break
			}
			if lvl, ok := parseSetextUnderline(next); ok {
				setextLevel = lvl
				i++
				break
			}
			if isBlockStarter(next) || (i+1 < n && looksLikeTableRow(next) && isTableSeparatorLine(lines[i+1])) {
				break
			}
			paraLines = append(paraLines, next)
			i++
		}

		if setextLevel > 0 {
			joined := joinParagraphSimple(paraLines)
			out = append(out, renderHeading(setextLevel, joined, width, pal)...)
			continue
		}

		baseSt := pal.base
		if quoteDepth > 0 {
			baseSt = pal.quoteText
		}
		out = append(out, renderParagraph(paraLines, width, baseSt, pal)...)
	}

	return out
}

func isBlockStarter(line string) bool {
	if _, _, _, ok := parseFenceOpen(line); ok {
		return true
	}
	if _, _, ok := parseATXHeading(line); ok {
		return true
	}
	if isHorizontalRule(line) || isBlockquoteLine(line) {
		return true
	}
	if _, ok := parseListItem(line); ok {
		return true
	}
	return false
}

func isTableBreakLine(line string) bool {
	if strings.TrimSpace(line) == "" {
		return true
	}
	return isBlockStarter(line)
}

func isTableSeparatorLine(line string) bool {
	_, ok := parseTableSeparator(line)
	return ok
}

func leadingSpaceCount(line string, maxLead int) (spaces int, rest string, ok bool) {
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
		if maxLead >= 0 && i > maxLead {
			return i, line[i:], false
		}
	}
	return i, line[i:], true
}

func parseFenceOpen(line string) (fenceChar byte, fenceLen int, lang string, ok bool) {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	if !leadOK || len(rest) < 3 {
		return 0, 0, "", false
	}
	ch := rest[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	count := 0
	for count < len(rest) && rest[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, "", false
	}
	info := strings.TrimSpace(rest[count:])
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	lang = ""
	if info != "" {
		fields := strings.Fields(info)
		if len(fields) > 0 {
			lang = fields[0]
		}
	}
	return ch, count, lang, true
}

func isFenceClose(line string, fenceChar byte, minLen int) bool {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	if !leadOK || len(rest) < minLen {
		return false
	}
	count := 0
	for count < len(rest) && rest[count] == fenceChar {
		count++
	}
	if count < minLen {
		return false
	}
	return strings.TrimSpace(rest[count:]) == ""
}

func markdownFenceSnippetPath(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "":
		return "snippet.txt"
	case "golang":
		l = "go"
	case "python", "python3":
		l = "py"
	case "javascript":
		l = "js"
	case "typescript":
		l = "ts"
	case "rust":
		l = "rs"
	case "shell", "shellscript":
		l = "sh"
	case "markdown":
		l = "md"
	case "dockerfile", "containerfile":
		return "Dockerfile"
	case "makefile", "make":
		return "Makefile"
	}
	return "snippet." + l
}

func renderFencedCodeBlock(lang string, codeLines []string, width int, styles theme.Styles, pal mdPalette) []string {
	snippetPath := markdownFenceSnippetPath(lang)

	if width <= 3 {
		if len(codeLines) == 0 {
			return []string{pal.fenceBorder.Render(strings.Repeat("─", width))}
		}
		out := make([]string, 0, len(codeLines))
		for _, cl := range codeLines {
			out = append(out, highlightPreviewLine(snippetPath, cl, width, styles))
		}
		return out
	}

	codeW := width - 2
	var out []string

	// Top border with optional language label.
	if lang != "" && width >= 6 {
		label := " " + lang + " "
		maxLabelW := width - 3
		if lipgloss.Width(label) > maxLabelW {
			label = truncateCell(label, maxLabelW)
		}
		labelW := lipgloss.Width(label)
		fillW := max(0, width-2-labelW)
		top := pal.fenceBorder.Render("┌─") + pal.fenceLang.Render(label) + pal.fenceBorder.Render(strings.Repeat("─", fillW))
		out = append(out, top)
	} else {
		out = append(out, pal.fenceBorder.Render("┌"+strings.Repeat("─", width-1)))
	}

	bar := pal.fenceBorder.Render("│") + " "
	for _, cl := range codeLines {
		hl := highlightPreviewLine(snippetPath, cl, codeW, styles)
		out = append(out, bar+hl)
	}

	out = append(out, pal.fenceBorder.Render("└"+strings.Repeat("─", width-1)))
	return out
}

func parseATXHeading(line string) (level int, text string, ok bool) {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	if !leadOK || !strings.HasPrefix(rest, "#") {
		return 0, "", false
	}
	hashes := 0
	for hashes < len(rest) && rest[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 {
		return 0, "", false
	}
	if hashes < len(rest) && rest[hashes] != ' ' {
		return 0, "", false
	}

	body := strings.TrimSpace(rest[hashes:])
	// Strip optional closing ATX hashes preceded by whitespace.
	trimmedRight := strings.TrimRight(body, "#")
	if trimmedRight != body && (trimmedRight == "" || strings.HasSuffix(trimmedRight, " ")) {
		body = strings.TrimSpace(trimmedRight)
	}
	return hashes, body, true
}

func parseSetextUnderline(line string) (int, bool) {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	if !leadOK {
		return 0, false
	}
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return 0, false
	}
	ch := trimmed[0]
	if ch != '=' && ch != '-' {
		return 0, false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return 0, false
		}
	}
	if ch == '=' {
		return 1, true
	}
	return 2, true
}

func renderHeading(level int, text string, width int, pal mdPalette) []string {
	if level < 1 {
		level = 1
	}
	if level > 6 {
		level = 6
	}
	hStyle := pal.headings[level-1]
	if strings.TrimSpace(text) == "" {
		return nil
	}

	spans := parseInlineSpans(text, width, hStyle, pal, 0)
	wrapped := wrapStyledSpans(spans, width)
	if len(wrapped) == 0 {
		return nil
	}

	out := make([]string, 0, len(wrapped)+1)
	out = append(out, wrapped...)

	if level == 1 || level == 2 {
		maxLineW := 0
		for _, wLine := range wrapped {
			if lw := lipgloss.Width(wLine); lw > maxLineW {
				maxLineW = lw
			}
		}
		ulW := min(width, max(1, maxLineW))
		ulChar := "═"
		if level == 2 {
			ulChar = "─"
		}
		out = append(out, hStyle.Render(strings.Repeat(ulChar, ulW)))
	}
	return out
}

func isHorizontalRule(line string) bool {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	if !leadOK || len(rest) < 3 {
		return false
	}
	var marker byte
	count := 0
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == ' ' {
			continue
		}
		if c != '-' && c != '*' && c != '_' {
			return false
		}
		if marker == 0 {
			marker = c
		} else if c != marker {
			return false
		}
		count++
	}
	return count >= 3
}

func isBlockquoteLine(line string) bool {
	_, rest, leadOK := leadingSpaceCount(line, 3)
	return leadOK && strings.HasPrefix(rest, ">")
}

func stripBlockquotePrefix(line string) string {
	_, rest, _ := leadingSpaceCount(line, 3)
	if !strings.HasPrefix(rest, ">") {
		return line
	}
	after := rest[1:]
	if strings.HasPrefix(after, " ") {
		after = after[1:]
	}
	return after
}

func renderBlockquote(inner []string, width int, styles theme.Styles, pal mdPalette, quoteDepth int) []string {
	if width < 3 {
		return renderMarkdownBlockLines(inner, width, styles, pal, quoteDepth)
	}

	innerW := width - 2
	rendered := renderMarkdownBlockLines(inner, innerW, styles, pal, quoteDepth)
	// Trim leading/trailing blanks inside blockquote.
	for len(rendered) > 0 && rendered[0] == "" {
		rendered = rendered[1:]
	}
	for len(rendered) > 0 && rendered[len(rendered)-1] == "" {
		rendered = rendered[:len(rendered)-1]
	}

	bar := pal.quoteBar.Render("│") + " "
	if len(rendered) == 0 {
		return []string{pal.quoteBar.Render("│")}
	}
	out := make([]string, 0, len(rendered))
	for _, rl := range rendered {
		if rl == "" {
			out = append(out, pal.quoteBar.Render("│"))
			continue
		}
		out = append(out, bar+rl)
	}
	return out
}

func parseListItem(line string) (parsedListItem, bool) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	rest := line[indent:]
	if rest == "" {
		return parsedListItem{}, false
	}

	// Unordered: '-', '*', '+' followed by a space.
	if (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && len(rest) >= 2 && rest[1] == ' ' {
		body := rest[2:]
		item := parsedListItem{
			kind:   listUnordered,
			indent: indent,
			marker: "•",
			body:   body,
		}
		parseTaskCheckbox(&item)
		return item, true
	}

	// Ordered: 1..9 digits followed by '.' or ')' and a space.
	digits := 0
	for digits < len(rest) && digits < 9 && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits+1 < len(rest) && (rest[digits] == '.' || rest[digits] == ')') && rest[digits+1] == ' ' {
		body := rest[digits+2:]
		item := parsedListItem{
			kind:   listOrdered,
			indent: indent,
			marker: rest[:digits+1],
			body:   body,
		}
		parseTaskCheckbox(&item)
		return item, true
	}

	return parsedListItem{}, false
}

func parseTaskCheckbox(item *parsedListItem) {
	trimmed := strings.TrimLeft(item.body, " ")
	if len(trimmed) < 3 || trimmed[0] != '[' || trimmed[2] != ']' {
		return
	}
	mark := trimmed[1]
	if mark != ' ' && mark != 'x' && mark != 'X' {
		return
	}
	if len(trimmed) > 3 && trimmed[3] != ' ' {
		return
	}
	item.hasCheck = true
	item.checked = mark == 'x' || mark == 'X'
	if len(trimmed) > 3 {
		item.body = trimmed[4:]
	} else {
		item.body = ""
	}
}

func renderListItem(item parsedListItem, width int, baseStyle lipgloss.Style, pal mdPalette) []string {
	// Cap indentation on narrow panes so content still has room.
	indentCols := min(item.indent, max(0, width/3))
	indentStr := strings.Repeat(" ", indentCols)

	var markerStyled string
	var markerPlain string
	switch {
	case item.hasCheck && item.checked:
		markerPlain = "[x] "
		markerStyled = pal.checkDone.Render("[x]") + " "
	case item.hasCheck && !item.checked:
		markerPlain = "[ ] "
		markerStyled = pal.checkOpen.Render("[ ]") + " "
	case item.kind == listOrdered:
		markerPlain = item.marker + " "
		markerStyled = pal.ordered.Render(item.marker) + " "
	default:
		markerPlain = "• "
		markerStyled = pal.bullet.Render("•") + " "
	}

	prefixW := indentCols + lipgloss.Width(markerPlain)
	if prefixW >= width {
		// Ultra-narrow fallback: render without hanging indent and clamp.
		plain := strings.TrimSpace(markerPlain + item.body)
		return wrapStyledSpans(parseInlineSpans(plain, width, baseStyle, pal, 0), width)
	}

	contentW := width - prefixW
	spans := parseInlineSpans(item.body, contentW, baseStyle, pal, 0)
	wrapped := wrapStyledSpans(spans, contentW)
	if len(wrapped) == 0 {
		return []string{indentStr + strings.TrimRight(markerStyled, " ")}
	}

	contPrefix := strings.Repeat(" ", prefixW)
	out := make([]string, 0, len(wrapped))
	for idx, wLine := range wrapped {
		if idx == 0 {
			out = append(out, indentStr+markerStyled+wLine)
		} else {
			out = append(out, contPrefix+wLine)
		}
	}
	return out
}

func joinParagraphSimple(lines []string) string {
	parts := make([]string, 0, len(lines))
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func renderParagraph(paraLines []string, width int, baseStyle lipgloss.Style, pal mdPalette) []string {
	// Split on explicit Markdown hard line breaks (trailing "  " or "\").
	var segments []string
	var cur []string
	for _, raw := range paraLines {
		hardBreak := false
		line := raw
		if strings.HasSuffix(line, `\`) && !strings.HasSuffix(line, `\\`) {
			hardBreak = true
			line = strings.TrimRight(line[:len(line)-1], " ")
		} else if strings.HasSuffix(line, "  ") {
			hardBreak = true
		}
		if t := strings.TrimSpace(line); t != "" {
			cur = append(cur, t)
		}
		if hardBreak {
			segments = append(segments, strings.Join(cur, " "))
			cur = nil
		}
	}
	if len(cur) > 0 {
		segments = append(segments, strings.Join(cur, " "))
	}

	var out []string
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		spans := parseInlineSpans(seg, width, baseStyle, pal, 0)
		out = append(out, wrapStyledSpans(spans, width)...)
	}
	return out
}

func looksLikeTableRow(line string) bool {
	return strings.ContainsRune(line, '|')
}

func splitTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "|") {
		trimmed = trimmed[1:]
	}
	if strings.HasSuffix(trimmed, "|") && !isEscapedAt(trimmed, len(trimmed)-1) {
		trimmed = trimmed[:len(trimmed)-1]
	}

	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c == '\\' && i+1 < len(trimmed) && trimmed[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if c == '`' {
			inCode = !inCode
			cur.WriteByte(c)
			continue
		}
		if c == '|' && !inCode {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func isEscapedAt(s string, idx int) bool {
	slashes := 0
	for i := idx - 1; i >= 0 && s[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 1
}

func parseTableSeparator(line string) ([]tableAlign, bool) {
	if !strings.ContainsRune(line, '|') {
		return nil, false
	}
	cells := splitTableRow(line)
	if len(cells) == 0 {
		return nil, false
	}
	aligns := make([]tableAlign, 0, len(cells))
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		if c == "" {
			return nil, false
		}
		leftColon := strings.HasPrefix(c, ":")
		if leftColon {
			c = c[1:]
		}
		rightColon := strings.HasSuffix(c, ":")
		if rightColon {
			c = c[:len(c)-1]
		}
		if len(c) == 0 {
			return nil, false
		}
		for i := 0; i < len(c); i++ {
			if c[i] != '-' {
				return nil, false
			}
		}
		switch {
		case leftColon && rightColon:
			aligns = append(aligns, alignCenter)
		case rightColon:
			aligns = append(aligns, alignRight)
		default:
			aligns = append(aligns, alignLeft)
		}
	}
	return aligns, true
}

func renderPipeTable(header []string, aligns []tableAlign, body [][]string, width int, pal mdPalette) []string {
	cols := len(aligns)
	if cols == 0 || width <= 0 {
		return nil
	}

	normalizeRow := func(row []string) []string {
		out := make([]string, cols)
		for c := 0; c < cols && c < len(row); c++ {
			out[c] = row[c]
		}
		return out
	}

	normHeader := normalizeRow(header)
	normBody := make([][]string, len(body))
	for r, row := range body {
		normBody[r] = normalizeRow(row)
	}

	// Determine separator between columns based on available width.
	sep := " │ "
	cross := "─┼─"
	if cols > 1 {
		if width < cols+3*(cols-1) {
			sep = "│"
			cross = "┼"
		}
		if width < cols+(cols-1) {
			sep = ""
			cross = ""
		}
	}
	sepW := lipgloss.Width(sep)
	overhead := sepW * max(0, cols-1)

	headerSpans := make([][]styledSpan, cols)
	colW := make([]int, cols)
	for c := 0; c < cols; c++ {
		headerSpans[c] = parseInlineSpans(normHeader[c], width, pal.tableHeader, pal, 0)
		colW[c] = max(1, spansWidth(headerSpans[c]))
	}

	bodySpans := make([][][]styledSpan, len(normBody))
	for r, row := range normBody {
		bodySpans[r] = make([][]styledSpan, cols)
		for c := 0; c < cols; c++ {
			bodySpans[r][c] = parseInlineSpans(row[c], width, pal.base, pal, 0)
			if w := spansWidth(bodySpans[r][c]); w > colW[c] {
				colW[c] = w
			}
		}
	}

	// Ultra-narrow fallback when width is smaller than 1 cell per column.
	if width < cols {
		fallbackRow := func(row [][]styledSpan) string {
			var joined []styledSpan
			for c := 0; c < cols; c++ {
				if c > 0 {
					joined = append(joined, styledSpan{text: " ", style: pal.tableBorder})
				}
				joined = append(joined, row[c]...)
			}
			return renderStyledSpans(truncateStyledSpans(joined, width))
		}
		out := make([]string, 0, 2+len(bodySpans))
		out = append(out, fallbackRow(headerSpans))
		out = append(out, pal.tableBorder.Render(strings.Repeat("─", width)))
		for _, row := range bodySpans {
			out = append(out, fallbackRow(row))
		}
		return out
	}

	avail := max(cols, width-overhead)
	totalW := 0
	for _, w := range colW {
		totalW += w
	}
	for totalW > avail {
		widest := -1
		for c := 0; c < cols; c++ {
			if colW[c] > 1 && (widest == -1 || colW[c] > colW[widest]) {
				widest = c
			}
		}
		if widest == -1 {
			break
		}
		colW[widest]--
		totalW--
	}

	renderRow := func(row [][]styledSpan) string {
		var b strings.Builder
		for c := 0; c < cols; c++ {
			if c > 0 && sep != "" {
				b.WriteString(pal.tableBorder.Render(sep))
			}
			cellSpans := truncateStyledSpans(row[c], colW[c])
			b.WriteString(alignRenderedCell(cellSpans, colW[c], aligns[c]))
		}
		res := b.String()
		if lipgloss.Width(res) > width {
			return truncateCell(stripControlAndANSI(res), width)
		}
		return res
	}

	out := make([]string, 0, 2+len(bodySpans))
	out = append(out, renderRow(headerSpans))

	// Divider row under header.
	var div strings.Builder
	for c := 0; c < cols; c++ {
		if c > 0 && cross != "" {
			div.WriteString(cross)
		}
		div.WriteString(strings.Repeat("─", colW[c]))
	}
	divStr := div.String()
	if lipgloss.Width(divStr) > width {
		divStr = truncateCell(divStr, width)
	}
	out = append(out, pal.tableBorder.Render(divStr))

	for _, row := range bodySpans {
		out = append(out, renderRow(row))
	}
	return out
}

func alignRenderedCell(spans []styledSpan, colW int, align tableAlign) string {
	w := spansWidth(spans)
	rendered := renderStyledSpans(spans)
	if w >= colW {
		return rendered
	}
	pad := colW - w
	switch align {
	case alignRight:
		return strings.Repeat(" ", pad) + rendered
	case alignCenter:
		left := pad / 2
		right := pad - left
		return strings.Repeat(" ", left) + rendered + strings.Repeat(" ", right)
	default:
		return rendered + strings.Repeat(" ", pad)
	}
}

func parseInlineSpans(text string, availWidth int, baseStyle lipgloss.Style, pal mdPalette, depth int) []styledSpan {
	if text == "" {
		return nil
	}
	if depth >= maxInlineDepth {
		return []styledSpan{{text: text, style: baseStyle}}
	}

	var out []styledSpan
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			out = append(out, styledSpan{text: plain.String(), style: baseStyle})
			plain.Reset()
		}
	}

	i := 0
	n := len(text)
	for i < n {
		// 1. Backslash escape of ASCII punctuation.
		if text[i] == '\\' && i+1 < n && isASCIIPunct(text[i+1]) {
			plain.WriteByte(text[i+1])
			i += 2
			continue
		}

		// 2. Inline code (`...` or ``...``).
		if text[i] == '`' {
			tickLen := 0
			for i+tickLen < n && text[i+tickLen] == '`' {
				tickLen++
			}
			if closeStart, closeEnd, ok := findClosingBackticks(text, i+tickLen, tickLen); ok {
				flushPlain()
				codeText := text[i+tickLen : closeStart]
				if len(codeText) >= 2 && codeText[0] == ' ' && codeText[len(codeText)-1] == ' ' && strings.TrimSpace(codeText) != "" {
					codeText = codeText[1 : len(codeText)-1]
				}
				out = append(out, styledSpan{text: codeText, style: pal.code})
				i = closeEnd
				continue
			}
			plain.WriteString(text[i : i+tickLen])
			i += tickLen
			continue
		}

		// 3. Image ![alt](url) or Link [label](url).
		if text[i] == '!' && i+1 < n && text[i+1] == '[' {
			if label, url, nextIdx, ok := parseInlineLink(text, i+1); ok {
				flushPlain()
				if strings.TrimSpace(label) == "" {
					label = "image"
				}
				out = append(out, renderLinkSpans(label, url, availWidth, pal, depth+1)...)
				i = nextIdx
				continue
			}
		}
		if text[i] == '[' {
			if label, url, nextIdx, ok := parseInlineLink(text, i); ok {
				flushPlain()
				out = append(out, renderLinkSpans(label, url, availWidth, pal, depth+1)...)
				i = nextIdx
				continue
			}
		}

		// 4. Strikethrough ~~...~~.
		if strings.HasPrefix(text[i:], "~~") {
			if closeIdx, ok := findClosingDelim(text, i+2, "~~", false); ok {
				inner := text[i+2 : closeIdx]
				if inner != "" && !strings.HasPrefix(inner, " ") && !strings.HasSuffix(inner, " ") {
					flushPlain()
					st := baseStyle.Strikethrough(true)
					if pal.strike.GetForeground() != nil {
						if _, isNo := pal.strike.GetForeground().(lipgloss.NoColor); !isNo {
							st = st.Foreground(pal.strike.GetForeground())
						}
					}
					out = append(out, parseInlineSpans(inner, availWidth, st, pal, depth+1)...)
					i = closeIdx + 2
					continue
				}
			}
		}

		// 5. Bold+Italic ***...*** or ___...___.
		if strings.HasPrefix(text[i:], "***") || (strings.HasPrefix(text[i:], "___") && isWordStartBoundary(text, i)) {
			delim := text[i : i+3]
			needBoundary := delim == "___"
			if closeIdx, ok := findClosingDelim(text, i+3, delim, needBoundary); ok {
				inner := text[i+3 : closeIdx]
				if inner != "" && !strings.HasPrefix(inner, " ") && !strings.HasSuffix(inner, " ") {
					flushPlain()
					out = append(out, parseInlineSpans(inner, availWidth, baseStyle.Bold(true).Italic(true), pal, depth+1)...)
					i = closeIdx + 3
					continue
				}
			}
		}

		// 6. Bold **...** or __...__.
		if strings.HasPrefix(text[i:], "**") || (strings.HasPrefix(text[i:], "__") && isWordStartBoundary(text, i)) {
			delim := text[i : i+2]
			needBoundary := delim == "__"
			if closeIdx, ok := findClosingDelim(text, i+2, delim, needBoundary); ok {
				inner := text[i+2 : closeIdx]
				if inner != "" && !strings.HasPrefix(inner, " ") && !strings.HasSuffix(inner, " ") {
					flushPlain()
					out = append(out, parseInlineSpans(inner, availWidth, baseStyle.Bold(true), pal, depth+1)...)
					i = closeIdx + 2
					continue
				}
			}
		}

		// 7. Italic *...* or _..._.
		if text[i] == '*' || (text[i] == '_' && isWordStartBoundary(text, i)) {
			delim := text[i : i+1]
			needBoundary := delim == "_"
			if closeIdx, ok := findClosingDelim(text, i+1, delim, needBoundary); ok {
				inner := text[i+1 : closeIdx]
				if inner != "" && !strings.HasPrefix(inner, " ") && !strings.HasSuffix(inner, " ") {
					flushPlain()
					out = append(out, parseInlineSpans(inner, availWidth, baseStyle.Italic(true), pal, depth+1)...)
					i = closeIdx + 1
					continue
				}
			}
		}

		_, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		plain.WriteString(text[i : i+size])
		i += size
	}

	flushPlain()
	return out
}

func renderLinkSpans(label, url string, availWidth int, pal mdPalette, depth int) []styledSpan {
	labelSpans := parseInlineSpans(label, availWidth, pal.linkLabel, pal, depth)
	if len(labelSpans) == 0 && url != "" {
		labelSpans = []styledSpan{{text: url, style: pal.linkLabel}}
		return labelSpans
	}

	cleanURL := strings.TrimSpace(url)
	if cleanURL == "" || strings.HasPrefix(cleanURL, "#") || strings.EqualFold(strings.TrimSpace(spansPlainText(labelSpans)), cleanURL) {
		return labelSpans
	}

	hint := " (" + cleanURL + ")"
	if spansWidth(labelSpans)+lipgloss.Width(hint) <= availWidth {
		return append(labelSpans, styledSpan{text: hint, style: pal.linkURL})
	}
	return labelSpans
}

func parseInlineLink(s string, openBracket int) (label, url string, nextIdx int, ok bool) {
	n := len(s)
	if openBracket >= n || s[openBracket] != '[' {
		return "", "", 0, false
	}

	i := openBracket + 1
	bracketDepth := 1
	for i < n && bracketDepth > 0 {
		if s[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		if s[i] == '`' {
			tickLen := 0
			for i+tickLen < n && s[i+tickLen] == '`' {
				tickLen++
			}
			if _, closeEnd, found := findClosingBackticks(s, i+tickLen, tickLen); found {
				i = closeEnd
				continue
			}
			i += tickLen
			continue
		}
		switch s[i] {
		case '[':
			bracketDepth++
		case ']':
			bracketDepth--
			if bracketDepth == 0 {
				goto foundCloseBracket
			}
		}
		i++
	}
	return "", "", 0, false

foundCloseBracket:
	closeBracket := i
	if closeBracket+1 >= n || s[closeBracket+1] != '(' {
		return "", "", 0, false
	}

	j := closeBracket + 2
	parenDepth := 1
	for j < n && parenDepth > 0 {
		if s[j] == '\\' && j+1 < n {
			j += 2
			continue
		}
		switch s[j] {
		case '(':
			parenDepth++
		case ')':
			parenDepth--
			if parenDepth == 0 {
				goto foundCloseParen
			}
		}
		j++
	}
	return "", "", 0, false

foundCloseParen:
	rawTarget := strings.TrimSpace(s[closeBracket+2 : j])
	// Strip optional angle brackets <url> and optional title ("title" or 'title').
	if strings.HasPrefix(rawTarget, "<") {
		if endAngle := strings.IndexByte(rawTarget, '>'); endAngle > 0 {
			rawTarget = rawTarget[1:endAngle]
		}
	} else if sp := strings.IndexAny(rawTarget, " \t"); sp > 0 {
		rawTarget = rawTarget[:sp]
	}

	return s[openBracket+1 : closeBracket], rawTarget, j + 1, true
}

func findClosingBackticks(s string, from, tickLen int) (closeStart, closeEnd int, ok bool) {
	n := len(s)
	i := from
	for i < n {
		if s[i] == '`' {
			run := 0
			for i+run < n && s[i+run] == '`' {
				run++
			}
			if run == tickLen {
				return i, i + run, true
			}
			i += run
			continue
		}
		i++
	}
	return 0, 0, false
}

func findClosingDelim(s string, from int, delim string, needEndWordBoundary bool) (int, bool) {
	n := len(s)
	dLen := len(delim)
	i := from
	for i+dLen <= n {
		if s[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		if s[i] == '`' {
			tickLen := 0
			for i+tickLen < n && s[i+tickLen] == '`' {
				tickLen++
			}
			if _, closeEnd, found := findClosingBackticks(s, i+tickLen, tickLen); found {
				i = closeEnd
				continue
			}
			i += tickLen
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			if needEndWordBoundary && !isWordEndBoundary(s, i+dLen) {
				i++
				continue
			}
			// Do not match if immediately followed by the same delimiter char when delim is single (e.g. * vs **).
			if dLen == 1 && i+1 < n && s[i+1] == delim[0] {
				i += 2
				continue
			}
			return i, true
		}
		i++
	}
	return 0, false
}

func isWordStartBoundary(s string, idx int) bool {
	if idx == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func isWordEndBoundary(s string, afterIdx int) bool {
	if afterIdx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[afterIdx:])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func isASCIIPunct(c byte) bool {
	return (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~')
}

func spansWidth(spans []styledSpan) int {
	total := 0
	for _, sp := range spans {
		total += lipgloss.Width(sp.text)
	}
	return total
}

func spansPlainText(spans []styledSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.text)
	}
	return b.String()
}

func renderStyledSpans(spans []styledSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		if sp.text == "" {
			continue
		}
		b.WriteString(sp.style.Render(sp.text))
	}
	return b.String()
}

func truncateStyledSpans(spans []styledSpan, maxW int) []styledSpan {
	if maxW <= 0 {
		return nil
	}
	if spansWidth(spans) <= maxW {
		return spans
	}
	if maxW == 1 {
		st := lipgloss.NewStyle()
		if len(spans) > 0 {
			st = spans[0].style
		}
		return []styledSpan{{text: "…", style: st}}
	}

	limit := maxW - 1
	used := 0
	var out []styledSpan
	for _, sp := range spans {
		if sp.text == "" {
			continue
		}
		if used >= limit {
			out = append(out, styledSpan{text: "…", style: sp.style})
			return out
		}
		sw := lipgloss.Width(sp.text)
		if used+sw <= limit {
			out = append(out, sp)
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
			out = append(out, styledSpan{text: chunk.String(), style: sp.style})
		}
		out = append(out, styledSpan{text: "…", style: sp.style})
		return out
	}
	return out
}

type wrapToken struct {
	isSpace    bool
	spaceStyle lipgloss.Style
	word       []styledSpan
}

func tokenizeWrapAtoms(spans []styledSpan) []wrapToken {
	var tokens []wrapToken
	var curWord []styledSpan

	flushWord := func() {
		if len(curWord) > 0 {
			tokens = append(tokens, wrapToken{word: curWord})
			curWord = nil
		}
	}

	for _, sp := range spans {
		if sp.text == "" {
			continue
		}
		i := 0
		n := len(sp.text)
		for i < n {
			if sp.text[i] == ' ' {
				flushWord()
				j := i
				for j < n && sp.text[j] == ' ' {
					j++
				}
				tokens = append(tokens, wrapToken{isSpace: true, spaceStyle: sp.style})
				i = j
				continue
			}
			j := i
			for j < n && sp.text[j] != ' ' {
				j++
			}
			curWord = append(curWord, styledSpan{text: sp.text[i:j], style: sp.style})
			i = j
		}
	}
	flushWord()
	return tokens
}

func wrapStyledSpans(spans []styledSpan, maxW int) []string {
	if maxW <= 0 || len(spans) == 0 {
		return nil
	}

	tokens := tokenizeWrapAtoms(spans)
	if len(tokens) == 0 {
		return nil
	}

	var out []string
	var curLine []styledSpan
	curW := 0
	var pendingSpace *lipgloss.Style

	flushLine := func() {
		if len(curLine) > 0 {
			out = append(out, renderStyledSpans(curLine))
			curLine = nil
			curW = 0
		}
		pendingSpace = nil
	}

	for _, tok := range tokens {
		if tok.isSpace {
			if curW > 0 {
				st := tok.spaceStyle
				pendingSpace = &st
			}
			continue
		}

		ww := spansWidth(tok.word)
		spaceW := 0
		if pendingSpace != nil && curW > 0 {
			spaceW = 1
		}

		if curW > 0 && curW+spaceW+ww <= maxW {
			if pendingSpace != nil {
				curLine = append(curLine, styledSpan{text: " ", style: *pendingSpace})
				curW++
			}
			curLine = append(curLine, tok.word...)
			curW += ww
			pendingSpace = nil
			continue
		}

		if curW == 0 && ww <= maxW {
			curLine = append(curLine, tok.word...)
			curW = ww
			pendingSpace = nil
			continue
		}

		if curW > 0 {
			flushLine()
		}

		if ww <= maxW {
			curLine = append(curLine, tok.word...)
			curW = ww
			pendingSpace = nil
			continue
		}

		// Oversized single word: split cleanly on rune boundaries while keeping styles.
		for _, frag := range tok.word {
			var buf strings.Builder
			flushBuf := func() {
				if buf.Len() > 0 {
					curLine = append(curLine, styledSpan{text: buf.String(), style: frag.style})
					buf.Reset()
				}
			}
			for _, r := range frag.text {
				rw := lipgloss.Width(string(r))
				if rw > maxW {
					flushBuf()
					flushLine()
					if maxW == 1 {
						out = append(out, "…")
					}
					continue
				}
				if curW+rw > maxW {
					flushBuf()
					flushLine()
				}
				buf.WriteRune(r)
				curW += rw
			}
			flushBuf()
		}
		pendingSpace = nil
	}

	flushLine()
	return out
}
