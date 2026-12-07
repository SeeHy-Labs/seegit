package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

func stripAllSGR(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = stripTestANSI(l)
	}
	return out
}

func assertMarkdownLinesValid(t *testing.T, lines []string, maxW int) {
	t.Helper()
	for idx, line := range lines {
		if gotW := lipgloss.Width(line); gotW > maxW {
			t.Fatalf("line %d lipgloss.Width = %d > %d: %q", idx, gotW, maxW, line)
		}
		assertValidANSIAndWidth(t, line, maxW)
		for j := 0; j < len(line); j++ {
			b := line[j]
			if b == '\x1b' {
				// Validated by assertValidANSIAndWidth to be SGR \x1b[...m.
				continue
			}
			if b < 0x20 || b == 0x7f {
				t.Fatalf("line %d contains raw C0/DEL byte 0x%02x in %q", idx, b, line)
			}
		}
		for _, r := range line {
			if r >= 0x80 && r <= 0x9f {
				t.Fatalf("line %d contains C1 rune U+%04X in %q", idx, r, line)
			}
		}
	}
}

func TestMarkdown_EmptyAndInvalidWidths(t *testing.T) {
	styles := theme.NewStyles(theme.Default(), false)

	for _, w := range []int{0, -1, -100} {
		if got := renderMarkdownLines("# Hello", w, styles); len(got) != 0 {
			t.Fatalf("width=%d: got %d lines, want 0", w, len(got))
		}
	}

	for _, src := range []string{"", "   ", "\n\n\t\n"} {
		if got := renderMarkdownLines(src, 80, styles); len(got) != 0 {
			t.Fatalf("src=%q: got %#v, want empty", src, got)
		}
	}
}

func TestMarkdown_HeadingsH1ToH6(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, tc := range []struct {
		name   string
		styles theme.Styles
	}{
		{name: "colored", styles: theme.NewStyles(theme.Default(), false)},
		{name: "no_color", styles: theme.NewStyles(theme.Default(), true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Join([]string{
				"# Heading One",
				"",
				"## Heading Two",
				"",
				"### Heading Three",
				"",
				"#### Heading Four",
				"",
				"##### Heading Five",
				"",
				"###### Heading Six ###",
			}, "\n")

			lines := renderMarkdownLines(src, 80, tc.styles)
			assertMarkdownLinesValid(t, lines, 80)

			plain := strings.Join(stripAllSGR(lines), "\n")
			for _, want := range []string{
				"Heading One",
				"═══════════",
				"Heading Two",
				"───────────",
				"Heading Three",
				"Heading Four",
				"Heading Five",
				"Heading Six",
			} {
				if !strings.Contains(plain, want) {
					t.Fatalf("plain output missing %q:\n%s", want, plain)
				}
			}
			if strings.Contains(plain, "###") {
				t.Fatalf("trailing closing hashes should be stripped, got:\n%s", plain)
			}

			// Verify all 6 heading lines have distinct rendered representations.
			seen := make(map[string]int)
			for lvl := 1; lvl <= 6; lvl++ {
				one := renderMarkdownLines(strings.Repeat("#", lvl)+" Same", 40, tc.styles)
				assertMarkdownLinesValid(t, one, 40)
				sig := strings.Join(one, "\n")
				if prev, dup := seen[sig]; dup {
					t.Fatalf("H%d and H%d produced identical styling: %q", prev, lvl, sig)
				}
				seen[sig] = lvl
			}
		})
	}

	// Setext headings.
	styles := theme.NewStyles(theme.Default(), false)
	setext := renderMarkdownLines("Setext H1\n===\n\nSetext H2\n---", 50, styles)
	assertMarkdownLinesValid(t, setext, 50)
	plainSetext := strings.Join(stripAllSGR(setext), "\n")
	if !strings.Contains(plainSetext, "Setext H1\n═════════") {
		t.Fatalf("missing Setext H1 underline:\n%s", plainSetext)
	}
	if !strings.Contains(plainSetext, "Setext H2\n─────────") {
		t.Fatalf("missing Setext H2 underline:\n%s", plainSetext)
	}
}

func TestMarkdown_ParagraphsAndInlineFormatting(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	src := "Plain **bold** *italic* ~~strike~~ `code` ***both*** and snake_case_var plus \\*escaped\\*."
	lines := renderMarkdownLines(src, 120, styles)
	assertMarkdownLinesValid(t, lines, 120)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line at width 120, got %d: %#v", len(lines), lines)
	}

	plain := stripTestANSI(lines[0])
	wantPlain := "Plain bold italic strike code both and snake_case_var plus *escaped*."
	if plain != wantPlain {
		t.Fatalf("plain = %q, want %q", plain, wantPlain)
	}

	// Verify ANSI styling was applied to formatted tokens, while snake_case_var stays plain.
	if !strings.Contains(lines[0], "\x1b[") {
		t.Fatalf("expected ANSI styling in %q", lines[0])
	}
	if !strings.Contains(lines[0], "snake_case_var") {
		t.Fatalf("underscore word boundary violated in %q", lines[0])
	}

	// Wrapping keeps trailing punctuation attached to styled tokens.
	wrapped := renderMarkdownLines("Visit **SeeHy**, right now.", 13, styles)
	assertMarkdownLinesValid(t, wrapped, 13)
	plainWrapped := stripAllSGR(wrapped)
	if len(plainWrapped) < 2 || plainWrapped[0] != "Visit SeeHy," {
		t.Fatalf("expected punctuation attached to bold word on line 1, got %#v", plainWrapped)
	}

	// Hard line breaks (backslash and two trailing spaces).
	hard := renderMarkdownLines("Line one\\\nLine two  \nLine three", 80, styles)
	assertMarkdownLinesValid(t, hard, 80)
	if got := stripAllSGR(hard); len(got) != 3 || got[0] != "Line one" || got[1] != "Line two" || got[2] != "Line three" {
		t.Fatalf("hard line breaks = %#v", got)
	}

	// Double-backtick inline code containing single backtick.
	ticks := renderMarkdownLines("Use ``a ` b`` here.", 80, styles)
	assertMarkdownLinesValid(t, ticks, 80)
	if got := stripTestANSI(ticks[0]); got != "Use a ` b here." {
		t.Fatalf("double backtick inline code = %q", got)
	}
}

func TestMarkdown_LinksAndURLHintFitting(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	src := "Read [Docs](https://seehy.dev/docs_(v2)) now."

	// Wide: URL hint fits and should be included.
	wide := renderMarkdownLines(src, 80, styles)
	assertMarkdownLinesValid(t, wide, 80)
	widePlain := strings.Join(stripAllSGR(wide), " ")
	if !strings.Contains(widePlain, "Docs (https://seehy.dev/docs_(v2))") {
		t.Fatalf("expected URL hint when wide enough, got %q", widePlain)
	}

	// Narrow: URL hint does not fit, label should remain clean without long URL.
	narrow := renderMarkdownLines(src, 18, styles)
	assertMarkdownLinesValid(t, narrow, 18)
	narrowPlain := strings.Join(stripAllSGR(narrow), " ")
	if !strings.Contains(narrowPlain, "Docs") {
		t.Fatalf("expected clean link label in narrow view, got %q", narrowPlain)
	}
	if strings.Contains(narrowPlain, "https://seehy.dev") {
		t.Fatalf("did not expect overflowing URL hint in narrow view, got %q", narrowPlain)
	}

	// Identical label and URL should not duplicate URL hint.
	same := renderMarkdownLines("[https://seehy.dev](https://seehy.dev)", 80, styles)
	assertMarkdownLinesValid(t, same, 80)
	if got := stripTestANSI(same[0]); got != "https://seehy.dev" {
		t.Fatalf("same label/URL duplicated: %q", got)
	}
}

func TestMarkdown_BlockquotesListsTasksAndRules(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	src := strings.Join([]string{
		"> Quoted paragraph that wraps cleanly across lines",
		">",
		"> > Nested quote",
		"",
		"- First bullet item with wrapping words",
		"  - Nested bullet",
		"",
		"1. Ordered item one",
		"2. Ordered item two",
		"",
		"- [x] Completed task",
		"- [ ] Pending task",
		"",
		"---",
	}, "\n")

	lines := renderMarkdownLines(src, 32, styles)
	assertMarkdownLinesValid(t, lines, 32)
	plain := stripAllSGR(lines)
	joined := strings.Join(plain, "\n")

	for _, want := range []string{
		"│ Quoted paragraph",
		"│ │ Nested quote",
		"• First bullet item",
		"  • Nested bullet",
		"1. Ordered item one",
		"2. Ordered item two",
		"[x] Completed task",
		"[ ] Pending task",
		strings.Repeat("─", 32),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}

	// Verify hanging indent on wrapped bullet continuation line.
	for i, l := range plain {
		if strings.HasPrefix(l, "• First bullet") {
			if i+1 >= len(plain) || !strings.HasPrefix(plain[i+1], "  ") {
				t.Fatalf("expected hanging indent after %q, next line was %q", l, plain[i+1])
			}
			break
		}
	}

	// Verify [x] and [ ] have distinct styles.
	var doneLine, openLine string
	for _, l := range lines {
		p := stripTestANSI(l)
		if strings.Contains(p, "[x] Completed") {
			doneLine = l
		}
		if strings.Contains(p, "[ ] Pending") {
			openLine = l
		}
	}
	if doneLine == "" || openLine == "" || doneLine == openLine {
		t.Fatalf("expected distinct task lines, got done=%q open=%q", doneLine, openLine)
	}
}

func TestMarkdown_PipeTables(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	src := strings.Join([]string{
		"| Name | Count | Notes |",
		"| :--- | :---: | ---: |",
		"| `alpha|beta` | 42 | **ok** |",
		"| gamma | 7 | escaped\\|pipe |",
	}, "\n")

	wide := renderMarkdownLines(src, 60, styles)
	assertMarkdownLinesValid(t, wide, 60)
	plainWide := stripAllSGR(wide)
	if len(plainWide) != 4 {
		t.Fatalf("expected 4 table lines (header, divider, 2 rows), got %d: %#v", len(plainWide), plainWide)
	}
	if !strings.Contains(plainWide[1], "┼") {
		t.Fatalf("expected table divider with ┼, got %q", plainWide[1])
	}
	if !strings.Contains(plainWide[2], "alpha|beta") {
		t.Fatalf("pipe inside inline code should stay in same cell: %q", plainWide[2])
	}
	if !strings.Contains(plainWide[3], "escaped|pipe") {
		t.Fatalf("escaped pipe should render as literal pipe: %q", plainWide[3])
	}

	// Narrow table shrinks columns proportionally and clamps within width.
	narrow := renderMarkdownLines(src, 22, styles)
	assertMarkdownLinesValid(t, narrow, 22)
	if len(narrow) != 4 {
		t.Fatalf("expected 4 clamped table lines, got %d", len(narrow))
	}

	// Ultra-narrow table (< cols width).
	tiny := renderMarkdownLines(src, 2, styles)
	assertMarkdownLinesValid(t, tiny, 2)
}

func TestMarkdown_FencedCodeHighlighting(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	codeLine := `func greet() string { return "hello" } // hi`
	src := "```go\n" + codeLine + "\n\nreturn\n```"

	width := 50
	lines := renderMarkdownLines(src, width, styles)
	assertMarkdownLinesValid(t, lines, width)

	expectedHL := highlightPreviewLine("snippet.go", codeLine, width-2, styles)
	foundHL := false
	for _, l := range lines {
		if strings.Contains(l, expectedHL) {
			foundHL = true
			break
		}
	}
	if !foundHL {
		t.Fatalf("expected fenced code block to include highlightPreviewLine output %q, got:\n%s", expectedHL, strings.Join(lines, "\n"))
	}

	// Tilde fence + python alias + unclosed fence.
	pySrc := "~~~python\ndef add(a, b): return 1\n~~~"
	pyLines := renderMarkdownLines(pySrc, 40, styles)
	assertMarkdownLinesValid(t, pyLines, 40)
	pyExpected := highlightPreviewLine("snippet.py", "def add(a, b): return 1", 38, styles)
	if !strings.Contains(strings.Join(pyLines, "\n"), pyExpected) {
		t.Fatalf("expected python highlighting %q in %#v", pyExpected, pyLines)
	}
}

func TestMarkdown_SanitizationPreventsEscapeInjection(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	malicious := strings.Join([]string{
		"# \x1b[31mRedTitle\x1b[0m",
		"",
		"Text \x1b[2J\x1b[Hcleared \x1b]8;;https://evil.invalid\x07Click\x1b]8;;\x07 \x1b]0;spoof\x1b\\ok",
		"",
		"C1 \u009b32mgreen\u009b0m and \u009d0;osc\u009c and CR spoof\roverwrite\x00\x07\x08\x7f!",
		"",
		"```go",
		"x := \"\x1b[31minject\x1b[0m\" // \x1b(B",
		"```",
	}, "\n")

	lines := renderMarkdownLines(malicious, 80, styles)
	assertMarkdownLinesValid(t, lines, 80)

	plain := strings.Join(stripAllSGR(lines), "\n")
	for _, forbidden := range []string{"\x1b", "\u009b", "\u009d", "\u009c", "\x00", "\x07", "\x08", "\x7f", "\r", "2J", "evil.invalid", "31m", "32m"} {
		if strings.Contains(plain, forbidden) {
			t.Fatalf("sanitization leaked %q in plain output:\n%s", forbidden, plain)
		}
	}
	for _, want := range []string{"RedTitle", "Text cleared Click ok", "C1 green and and CR spoofoverwrite!", `x := "inject"`} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected sanitized content %q in:\n%s", want, plain)
		}
	}
}

func TestMarkdown_NarrowWidthClampingAndThemes(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	doc := strings.Join([]string{
		"# VeryLongHeadingWithoutSpacesAndWideEmoji🔥🎉",
		"## Subheading 中文测试",
		"",
		"Paragraph with **supercalifragilisticexpialidocious** and [LongLabel](https://example.com/very/long/path) and 🔥.",
		"",
		"> Blockquote with `inline_code_token` and [x] info",
		"",
		"- [x] Task with longunbreakableword1234567890",
		"12. Ordered item with wrapping words",
		"",
		"| ColA | ColB | ColC |",
		"| :--- | ---: | :---: |",
		"| value1 | value2 | value3 |",
		"",
		"```go",
		`fmt.Println("hello world from seegit")`,
		"```",
		"",
		"---",
	}, "\n")

	styleSets := []struct {
		name   string
		styles theme.Styles
	}{
		{name: "zero", styles: theme.Styles{}},
		{name: "no_color", styles: theme.NewStyles(theme.Default(), true)},
	}
	for _, name := range theme.Names() {
		styleSets = append(styleSets, struct {
			name   string
			styles theme.Styles
		}{name: name, styles: theme.NewStyles(theme.ByName(name), false)})
	}

	widths := []int{1, 2, 3, 4, 5, 8, 12, 20, 40, 80}
	for _, ss := range styleSets {
		for _, w := range widths {
			t.Run(fmt.Sprintf("%s/w=%d", ss.name, w), func(t *testing.T) {
				lines := renderMarkdownLines(doc, w, ss.styles)
				if len(lines) == 0 {
					t.Fatalf("expected non-empty output for width %d", w)
				}
				assertMarkdownLinesValid(t, lines, w)
			})
		}
	}
}

func TestMarkdown_AdversarialDelimitersDoNotHang(t *testing.T) {
	styles := theme.NewStyles(theme.Default(), false)
	evil := strings.Repeat("*a_~`", 200) + strings.Repeat("*_", 100)
	lines := renderMarkdownLines(evil, 40, styles)
	assertMarkdownLinesValid(t, lines, 40)
	if len(lines) == 0 {
		t.Fatal("expected non-empty output")
	}
}
