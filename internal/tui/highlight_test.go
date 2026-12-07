package tui

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

var (
	testANSISeqRe   = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	testUnclosedCSI = regexp.MustCompile(`\x1b\[[0-9;]*$`)
)

func stripTestANSI(s string) string {
	return testANSISeqRe.ReplaceAllString(s, "")
}

func assertValidANSIAndWidth(t *testing.T, rendered string, maxW int) {
	t.Helper()
	if got := lipgloss.Width(rendered); got > maxW {
		t.Fatalf("lipgloss.Width(%q) = %d, want <= %d", rendered, got, maxW)
	}
	if testUnclosedCSI.MatchString(rendered) {
		t.Fatalf("unclosed ANSI CSI sequence in %q", rendered)
	}
	// Every ESC '[' must be closed by 'm' before another ESC or end-of-string.
	for i := 0; i < len(rendered); i++ {
		if rendered[i] != '\x1b' {
			continue
		}
		if i+1 >= len(rendered) || rendered[i+1] != '[' {
			t.Fatalf("malformed ESC sequence at byte %d in %q", i, rendered)
		}
		j := i + 2
		for j < len(rendered) && ((rendered[j] >= '0' && rendered[j] <= '9') || rendered[j] == ';') {
			j++
		}
		if j >= len(rendered) || rendered[j] != 'm' {
			t.Fatalf("incomplete ANSI sequence at byte %d in %q", i, rendered)
		}
		i = j
	}
}

func TestHighlightPreviewLine_Languages(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	cases := []struct {
		name     string
		filePath string
		line     string
		wantText string
		styled   bool
	}{
		{
			name:     "go code",
			filePath: "internal/app/main.go",
			line:     `func main() { count := 42; msg := "hi" // comment`,
			wantText: `func main() { count := 42; msg := "hi" // comment`,
			styled:   true,
		},
		{
			name:     "typescript",
			filePath: "src/index.tsx",
			line:     `export const port: number = 3000; // dev`,
			wantText: `export const port: number = 3000; // dev`,
			styled:   true,
		},
		{
			name:     "javascript mjs",
			filePath: "scripts/build.mjs",
			line:     "const name = `seegit`;",
			wantText: "const name = `seegit`;",
			styled:   true,
		},
		{
			name:     "python",
			filePath: "tools/run.py",
			line:     `def greet(name): return "ok" # done`,
			wantText: `def greet(name): return "ok" # done`,
			styled:   true,
		},
		{
			name:     "rust with lifetime and char",
			filePath: "src/lib.rs",
			line:     `pub fn parse<'a>(c: char) -> usize { let ch = 'x'; 10 }`,
			wantText: `pub fn parse<'a>(c: char) -> usize { let ch = 'x'; 10 }`,
			styled:   true,
		},
		{
			name:     "shell with count expansion and comment",
			filePath: "scripts/ci.sh",
			line:     `if [ $# -gt 0 ]; then echo "ok"; fi # check args`,
			wantText: `if [ $# -gt 0 ]; then echo "ok"; fi # check args`,
			styled:   true,
		},
		{
			name:     "json key string number bool",
			filePath: "package.json",
			line:     `  "version": "1.2.3", "retries": 3, "private": true`,
			wantText: `  "version": "1.2.3", "retries": 3, "private": true`,
			styled:   true,
		},
		{
			name:     "toml section and kv",
			filePath: "Cargo.toml",
			line:     `[package]`,
			wantText: `[package]`,
			styled:   true,
		},
		{
			name:     "toml key value comment",
			filePath: "config.toml",
			line:     `timeout = 30 # seconds`,
			wantText: `timeout = 30 # seconds`,
			styled:   true,
		},
		{
			name:     "yaml key and value",
			filePath: ".github/workflows/ci.yml",
			line:     `  timeout-minutes: 15 # max`,
			wantText: `  timeout-minutes: 15 # max`,
			styled:   true,
		},
		{
			name:     "markdown heading",
			filePath: "README.md",
			line:     `# Heading One`,
			wantText: `# Heading One`,
			styled:   true,
		},
		{
			name:     "markdown code fence",
			filePath: "docs/guide.md",
			line:     "```go",
			wantText: "```go",
			styled:   true,
		},
		{
			name:     "markdown plain prose keeps text contiguous",
			filePath: "README.md",
			line:     `Preview line 01`,
			wantText: `Preview line 01`,
			styled:   false,
		},
		{
			name:     "css",
			filePath: "styles/main.css",
			line:     `  color: #1e1e2e; margin: 12px; /* theme */`,
			wantText: `  color: #1e1e2e; margin: 12px; /* theme */`,
			styled:   true,
		},
		{
			name:     "astro markup",
			filePath: "src/pages/index.astro",
			line:     `<Layout title="SeeGit"><!-- hero --></Layout>`,
			wantText: `<Layout title="SeeGit"><!-- hero --></Layout>`,
			styled:   true,
		},
		{
			name:     "dockerfile",
			filePath: "docker/Dockerfile",
			line:     `FROM golang:1.26-alpine AS builder # base`,
			wantText: `FROM golang:1.26-alpine AS builder # base`,
			styled:   true,
		},
		{
			name:     "makefile",
			filePath: "Makefile",
			line:     `test: fmt # run tests`,
			wantText: `test: fmt # run tests`,
			styled:   true,
		},
		{
			name:     "unknown extension plain",
			filePath: "notes.txt",
			line:     `func main() { "hello" } // not highlighted`,
			wantText: `func main() { "hello" } // not highlighted`,
			styled:   false,
		},
		{
			name:     "extensionless unknown plain",
			filePath: "LICENSE",
			line:     `MIT License 2026`,
			wantText: `MIT License 2026`,
			styled:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := highlightPreviewLine(tc.filePath, tc.line, 120, styles)
			assertValidANSIAndWidth(t, got, 120)
			if stripped := stripTestANSI(got); stripped != tc.wantText {
				t.Fatalf("stripped = %q, want %q", stripped, tc.wantText)
			}
			hasANSI := testANSISeqRe.MatchString(got)
			if hasANSI != tc.styled {
				t.Fatalf("hasANSI = %v, want %v (got=%q)", hasANSI, tc.styled, got)
			}
		})
	}
}

func TestHighlightPreviewLine_DistinguishesTokens(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	goLine := `return "hello", 42 // note`
	got := highlightPreviewLine("main.go", goLine, 80, styles)
	if !strings.Contains(got, styles.Accent.Render("return")) {
		t.Errorf("expected Accent style for Go keyword in %q", got)
	}
	if !strings.Contains(got, styles.Success.Render(`"hello"`)) {
		t.Errorf("expected Success style for Go string in %q", got)
	}
	if !strings.Contains(got, styles.Warning.Render("42")) {
		t.Errorf("expected Warning style for Go number in %q", got)
	}
	if !strings.Contains(got, styles.Muted.Render("// note")) {
		t.Errorf("expected Muted style for Go comment in %q", got)
	}

	jsonLine := `  "name": "seegit", "count": 7`
	gotJSON := highlightPreviewLine("data.json", jsonLine, 80, styles)
	if !strings.Contains(gotJSON, styles.TitleFocused.Render(`"name"`)) {
		t.Errorf("expected TitleFocused style for JSON key in %q", gotJSON)
	}
	if !strings.Contains(gotJSON, styles.Success.Render(`"seegit"`)) {
		t.Errorf("expected Success style for JSON string value in %q", gotJSON)
	}
	if !strings.Contains(gotJSON, styles.Warning.Render("7")) {
		t.Errorf("expected Warning style for JSON number in %q", gotJSON)
	}
}

func TestHighlightPreviewLine_NoColorAndPlainFallback(t *testing.T) {
	t.Run("explicit NoColor", func(t *testing.T) {
		t.Setenv("NO_COLOR", "")
		styles := theme.NewStyles(theme.Default(), true)
		line := `func main() { return "hi", 1 } // comment`
		got := highlightPreviewLine("main.go", line, 80, styles)
		if testANSISeqRe.MatchString(got) {
			t.Fatalf("expected no ANSI sequences in NoColor mode, got %q", got)
		}
		if got != line {
			t.Fatalf("got %q, want %q", got, line)
		}
	})

	t.Run("NO_COLOR env", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		styles := theme.NewStyles(theme.Default(), false)
		line := `{"key": "value"}`
		got := highlightPreviewLine("test.json", line, 80, styles)
		if testANSISeqRe.MatchString(got) {
			t.Fatalf("expected no ANSI sequences when NO_COLOR=1, got %q", got)
		}
	})

	t.Run("zero-value Styles fallback", func(t *testing.T) {
		var zeroStyles theme.Styles
		line := `const x = "abc";`
		got := highlightPreviewLine("index.ts", line, 80, zeroStyles)
		if testANSISeqRe.MatchString(got) {
			t.Fatalf("expected no ANSI sequences for zero Styles, got %q", got)
		}
		if got != line {
			t.Fatalf("got %q, want %q", got, line)
		}
	})
}

func TestHighlightPreviewLine_WidthSafetyAndTruncation(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	lines := []struct {
		path string
		line string
	}{
		{"main.go", "\tfunc veryLongFunctionName(ctx context.Context, msg string) string { return \"hello world from seegit\" } // trailing comment"},
		{"config.yaml", "  repository_url: \"https://github.com/SeeHy-Labs/seegit\" # very long yaml comment here"},
		{"wide.go", "// 你好世界 wide CJK characters inside a Go comment line with numbers 12345"},
		{"README.md", "# Very Long Markdown Heading That Exceeds Narrow Terminal Widths"},
		{"unknown.binlog", "plain long line without syntax highlighting that still truncates cleanly"},
	}

	widths := []int{0, 1, 2, 5, 10, 18, 35, 80}
	for _, tc := range lines {
		clean := strings.ReplaceAll(tc.line, "\t", "  ")
		for _, w := range widths {
			got := highlightPreviewLine(tc.path, tc.line, w, styles)
			assertValidANSIAndWidth(t, got, w)
			wantStripped := truncateCell(clean, w)
			if stripped := stripTestANSI(got); stripped != wantStripped {
				t.Fatalf("path=%s w=%d stripped=%q, want=%q (raw=%q)", tc.path, w, stripped, wantStripped, got)
			}
		}
	}
}

func TestRenderPreviewWithPeek_SyntaxHighlightingIntegration(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	row := &TreeRow{
		Path: "cmd/main.go",
		Name: "main.go",
		Kind: engine.KindFile,
		Mode: "100644",
	}

	var longContent strings.Builder
	longContent.WriteString("package main\n")
	longContent.WriteString("// extremely long comment line designed to exercise scrollbar and truncation safety across narrow preview panes\n")
	for i := 1; i <= 25; i++ {
		longContent.WriteString("const val = \"item\" // line\n")
	}

	peeked := &engine.PeekResult{
		Path:      "cmd/main.go",
		Content:   []byte(longContent.String()),
		IsBinary:  false,
		Truncated: true,
	}

	rendered := renderPreviewWithPeek(
		row, nil, peeked, "", nil, 0,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, 46, 22, styles,
	)

	if !strings.Contains(rendered, "File Preview (") || !strings.Contains(rendered, "(truncated)") {
		t.Fatalf("expected File Preview line-range header and truncated indicator:\n%s", rendered)
	}
	if !strings.Contains(rendered, styles.Accent.Render("package")) {
		t.Fatalf("expected highlighted Go keyword 'package' in preview:\n%s", rendered)
	}
	if !strings.Contains(rendered, "┃") && !strings.Contains(rendered, "│") {
		t.Fatalf("expected scrollbar glyph in scrollable preview:\n%s", rendered)
	}

	// Verify every rendered pane row respects the outer pane width and has valid ANSI.
	for i, line := range strings.Split(rendered, "\n") {
		assertValidANSIAndWidth(t, line, 46)
		if gotW := lipgloss.Width(line); gotW != 46 {
			t.Errorf("line %d width = %d, want 46: %q", i, gotW, line)
		}
	}

	// Binary peeked file must not be syntax-highlighted.
	binRow := &TreeRow{Path: "logo.png", Name: "logo.png", Kind: engine.KindFile}
	binPeek := &engine.PeekResult{
		Path:     "logo.png",
		Content:  []byte{0x89, 0x50, 0x4e, 0x47, 0x00},
		IsBinary: true,
	}
	binRendered := renderPreviewWithPeek(
		binRow, nil, binPeek, "", nil, 0,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		false, 46, 22, styles,
	)
	if !strings.Contains(binRendered, "Binary file") {
		t.Fatalf("expected Binary file notice:\n%s", binRendered)
	}

	// NoColor mode skips syntax highlighting on peeked content.
	noColorStyles := theme.NewStyles(theme.Default(), true)
	plainRendered := renderPreviewWithPeek(
		row, nil, peeked, "", nil, 0,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, 46, 22, noColorStyles,
	)
	if testANSISeqRe.MatchString(plainRendered) {
		// In NoColor mode, Title/Warning/etc. only emit bold (\x1b[1m) at most, never color SGR.
		// Check specifically that the peeked line itself has no color or styling wrappers.
		if !strings.Contains(plainRendered, "package main") {
			t.Fatalf("expected unhighlighted 'package main' in NoColor preview:\n%s", plainRendered)
		}
	}
}

func TestHighlightPreviewLine_LongMinifiedControlCharsAndEscapedUTF8(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	// 1. 64KB minified JSON line stays fast, valid ANSI, and exact width-truncated.
	longJSON := `{"key":"` + strings.Repeat("a1b2,", 13000) + `"}`
	gotLong := highlightPreviewLine("bundle.json", longJSON, 80, styles)
	assertValidANSIAndWidth(t, gotLong, 80)
	if stripped, want := stripTestANSI(gotLong), truncateCell(longJSON, 80); stripped != want {
		t.Fatalf("long minified line stripped=%q, want=%q", stripped, want)
	}

	// 2. Control characters (ESC, CR, BEL, DEL) are stripped before highlighting/truncation.
	dirtyLine := "const s = \"ok\"\x1b[31m;\r\x07\x7f // end"
	gotClean := highlightPreviewLine("main.js", dirtyLine, 80, styles)
	assertValidANSIAndWidth(t, gotClean, 80)
	strippedClean := stripTestANSI(gotClean)
	if strings.ContainsAny(strippedClean, "\x1b\r\x07\x7f") {
		t.Fatalf("control chars leaked into highlighted output: %q", strippedClean)
	}
	if strippedClean != `const s = "ok"[31m; // end` {
		t.Fatalf("unexpected sanitized text: %q", strippedClean)
	}

	// 3. Escaped non-ASCII UTF-8 rune inside string literal does not misalign closing quote.
	utf8EscLine := `msg := "hi\你" + 42 // ok`
	gotUTF8 := highlightPreviewLine("main.go", utf8EscLine, 80, styles)
	assertValidANSIAndWidth(t, gotUTF8, 80)
	if !strings.Contains(gotUTF8, styles.Warning.Render("42")) {
		t.Errorf("expected number 42 highlighted after escaped UTF-8 string in %q", gotUTF8)
	}
	if !strings.Contains(gotUTF8, styles.Muted.Render("// ok")) {
		t.Errorf("expected comment highlighted after escaped UTF-8 string in %q", gotUTF8)
	}
}
