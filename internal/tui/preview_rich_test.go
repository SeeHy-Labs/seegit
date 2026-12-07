package tui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

func encodeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if y < h/2 {
				img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 40, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 110, B: 220, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func assertPaneValidANSIAndExactWidth(t *testing.T, rendered string, width, height int) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) != height {
		t.Fatalf("pane line count = %d, want %d\n%s", len(lines), height, rendered)
	}
	for i, line := range lines {
		assertValidANSIAndWidth(t, line, width)
		if gotW := lipgloss.Width(line); gotW != width {
			t.Errorf("pane line %d width = %d, want %d: %q", i, gotW, width, line)
		}
	}
}

func TestPreviewRich_MarkdownRenderedVsRawAndScrollBounds(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	row := &TreeRow{Path: "docs/GUIDE.md", Name: "GUIDE.md", Kind: engine.KindFile, Mode: "100644"}
	var mdSrc strings.Builder
	mdSrc.WriteString("# Guide Title\n\n")
	mdSrc.WriteString("## Setup\n\n")
	mdSrc.WriteString("- [x] Install **seegit** with `go install`\n")
	mdSrc.WriteString("- [ ] Configure [docs](https://example.com)\n\n")
	mdSrc.WriteString("```go\nfunc main() { return }\n```\n\n")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&mdSrc, "Paragraph item %02d for scroll verification.\n\n", i)
	}
	mdSrc.WriteString("Final markdown footer line.\n")

	peeked := &engine.PeekResult{
		Path:     "docs/GUIDE.md",
		Content:  []byte(mdSrc.String()),
		IsBinary: false,
	}

	const paneW, paneH = 52, 22

	// 1. Rendered Markdown mode (rawMode=false).
	avail, maxScroll := previewPeekScrollBoundsWithOptions(
		row, nil, peeked, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if avail <= 0 || maxScroll <= 0 {
		t.Fatalf("expected scrollable rendered markdown, got avail=%d maxScroll=%d", avail, maxScroll)
	}
	totalRendered := avail + maxScroll

	topPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, topPane, paneW, paneH)

	plainTop := stripTestANSI(topPane)
	wantRange := fmt.Sprintf("File Preview [md] (1-%d/%d)", avail, totalRendered)
	if !strings.Contains(plainTop, wantRange) {
		t.Fatalf("expected header range %q in rendered markdown preview:\n%s", wantRange, plainTop)
	}
	if !strings.Contains(plainTop, "(m: raw)") {
		t.Fatalf("expected (m: raw) hint in rendered markdown preview:\n%s", plainTop)
	}
	if !strings.Contains(plainTop, "Guide Title") || !strings.Contains(plainTop, "═══════════") {
		t.Fatalf("expected H1 underline rendering in markdown preview:\n%s", plainTop)
	}
	if strings.Contains(plainTop, "# Guide Title") {
		t.Fatalf("rendered markdown should strip ATX # prefix:\n%s", plainTop)
	}
	if !strings.Contains(topPane, "┃") && !strings.Contains(topPane, "│") {
		t.Fatalf("expected scrollbar in overflowing markdown preview:\n%s", topPane)
	}

	// Legacy renderPreviewWithPeek / previewPeekScrollBounds match rawMode=false.
	legacyAvail, legacyMax := previewPeekScrollBounds(
		row, nil, peeked,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if legacyAvail != avail || legacyMax != maxScroll {
		t.Fatalf("legacy bounds=(%d,%d), want=(%d,%d)", legacyAvail, legacyMax, avail, maxScroll)
	}
	legacyPane := renderPreviewWithPeek(
		row, nil, peeked, "", nil, 0,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if legacyPane != topPane {
		t.Fatal("legacy renderPreviewWithPeek diverged from renderPreviewWithPeekOptions(rawMode=false)")
	}

	// Scroll to bottom (and verify clamping past maxScroll).
	bottomPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, maxScroll+25, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, bottomPane, paneW, paneH)
	plainBottom := stripTestANSI(bottomPane)
	wantBottomRange := fmt.Sprintf("File Preview [md] (%d-%d/%d)", maxScroll+1, totalRendered, totalRendered)
	if !strings.Contains(plainBottom, wantBottomRange) {
		t.Fatalf("expected clamped bottom range %q:\n%s", wantBottomRange, plainBottom)
	}
	if !strings.Contains(plainBottom, "Final markdown footer line.") {
		t.Fatalf("expected bottom footer line visible at maxScroll:\n%s", plainBottom)
	}

	// 2. Raw Markdown mode (rawMode=true).
	rawAvail, rawMax := previewPeekScrollBoundsWithOptions(
		row, nil, peeked, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if rawAvail != avail || rawMax <= 0 {
		t.Fatalf("unexpected raw bounds: avail=%d (want %d) rawMax=%d", rawAvail, avail, rawMax)
	}
	rawTotal := rawAvail + rawMax

	rawPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, rawPane, paneW, paneH)
	plainRaw := stripTestANSI(rawPane)
	wantRawRange := fmt.Sprintf("File Preview [raw] (1-%d/%d)", rawAvail, rawTotal)
	if !strings.Contains(plainRaw, wantRawRange) {
		t.Fatalf("expected raw header range %q:\n%s", wantRawRange, plainRaw)
	}
	if !strings.Contains(plainRaw, "(m: md)") {
		t.Fatalf("expected (m: md) hint in raw markdown preview:\n%s", plainRaw)
	}
	if !strings.Contains(plainRaw, "# Guide Title") {
		t.Fatalf("expected raw ATX '# Guide Title' in raw mode:\n%s", plainRaw)
	}
	if !strings.Contains(rawPane, styles.TitleFocused.Render("# Guide Title")) && !strings.Contains(rawPane, styles.Title.Render("# Guide Title")) {
		t.Fatalf("expected syntax-highlighted markdown heading in raw mode:\n%s", rawPane)
	}

	// 3. NoColor option disables syntax colors in raw and rendered modes.
	noColorRaw := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, true, true,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		false, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, noColorRaw, paneW, paneH)
	if !strings.Contains(noColorRaw, "# Guide Title") {
		t.Fatalf("expected plain unstyled '# Guide Title' when noColor=true:\n%s", noColorRaw)
	}
}

func TestPreviewRich_PNGImageNoColorRawHexAndTruncated(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.ByName("Catppuccin Mocha"), false)
	pngData := encodeTestPNGBytes(t, 16, 12)

	row := &TreeRow{Path: "assets/logo.png", Name: "logo.png", Kind: engine.KindFile, Mode: "100644"}
	peeked := &engine.PeekResult{
		Path:     "assets/logo.png",
		Content:  pngData,
		IsBinary: true,
	}

	const paneW, paneH = 54, 24

	// 1. Rendered PNG half-block preview (rawMode=false, noColor=false).
	imgAvail, imgMaxScroll := previewPeekScrollBoundsWithOptions(
		row, nil, peeked, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if imgAvail <= 0 || imgMaxScroll != 0 {
		t.Fatalf("expected fitted image preview with maxScroll=0, got avail=%d maxScroll=%d", imgAvail, imgMaxScroll)
	}

	imgPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, imgPane, paneW, paneH)
	plainImg := stripTestANSI(imgPane)
	if !strings.Contains(plainImg, "File Preview (m: hex)") {
		t.Fatalf("expected File Preview (m: hex) header:\n%s", plainImg)
	}
	if !strings.Contains(plainImg, "PNG · 16×12 · ") {
		t.Fatalf("expected PNG metadata line below File Preview:\n%s", plainImg)
	}
	if !strings.Contains(imgPane, "▀") || !strings.Contains(imgPane, "\x1b[38;2;") {
		t.Fatalf("expected truecolor half-block glyphs in PNG preview:\n%s", imgPane)
	}

	// 2. NoColor ASCII luminance fallback (noColor=true and styles.NoColor=true).
	asciiPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, false, true,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, asciiPane, paneW, paneH)
	if strings.Contains(asciiPane, "▀") {
		t.Fatalf("expected ASCII luminance rendering without half-block glyphs when noColor=true:\n%s", asciiPane)
	}
	if !strings.Contains(asciiPane, "----") && !strings.Contains(asciiPane, "====") {
		t.Fatalf("expected ASCII luminance ramp characters in noColor=true PNG preview:\n%s", asciiPane)
	}
	if !strings.Contains(stripTestANSI(asciiPane), "PNG · 16×12 · ") {
		t.Fatalf("expected PNG metadata line in noColor preview:\n%s", stripTestANSI(asciiPane))
	}

	noColorStyles := theme.NewStyles(theme.Default(), true)
	asciiViaStyles := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, noColorStyles,
	)
	if strings.Contains(asciiViaStyles, "▀") || strings.Contains(asciiViaStyles, "\x1b[38;2;") {
		t.Fatalf("expected styles.NoColor=true to use ASCII luminance without truecolor:\n%s", asciiViaStyles)
	}

	// 3. Raw hex/metadata view (rawMode=true) with scrolling on compact pane height.
	const compactH = 18
	hexAvail, hexMaxScroll := previewPeekScrollBoundsWithOptions(
		row, nil, peeked, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, compactH, styles,
	)
	if hexAvail <= 0 || hexMaxScroll <= 0 {
		t.Fatalf("expected scrollable rawMetaLines at compact height, got avail=%d maxScroll=%d", hexAvail, hexMaxScroll)
	}

	hexTop := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, compactH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, hexTop, paneW, compactH)
	plainHexTop := stripTestANSI(hexTop)
	if !strings.Contains(plainHexTop, "File Preview [hex]") || !strings.Contains(plainHexTop, "(m: img)") {
		t.Fatalf("expected [hex] and (m: img) header:\n%s", plainHexTop)
	}
	if !strings.Contains(plainHexTop, "Format: PNG  Dimensions: 16×12") || !strings.Contains(plainHexTop, "89 50 4e 47") {
		t.Fatalf("expected PNG raw metadata and hex header:\n%s", plainHexTop)
	}

	hexBottom := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, hexMaxScroll, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, compactH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, hexBottom, paneW, compactH)
	if !strings.Contains(stripTestANSI(hexBottom), "0038:") {
		t.Fatalf("expected scrolled raw hex view to reveal final hex row 0038:\n%s", stripTestANSI(hexBottom))
	}

	// 4. Image magic bytes detected even when path has non-image extension.
	magicRow := &TreeRow{Path: "blob.dat", Name: "blob.dat", Kind: engine.KindFile}
	magicPeek := &engine.PeekResult{Path: "blob.dat", Content: pngData, IsBinary: true}
	magicPane := renderPreviewWithPeekOptions(
		magicRow, nil, magicPeek, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if !strings.Contains(stripTestANSI(magicPane), "PNG · 16×12 · ") || !strings.Contains(magicPane, "▀") {
		t.Fatalf("expected magic-sniffed binary file to render PNG preview:\n%s", magicPane)
	}

	// 5. Truncated oversized image warning (+ rawMode hex/meta).
	truncContent := append([]byte(nil), pngData[:32]...)
	truncPeek := &engine.PeekResult{
		Path:      "assets/huge.png",
		Content:   truncContent,
		IsBinary:  true,
		Truncated: true,
	}
	truncRow := &TreeRow{Path: "assets/huge.png", Name: "huge.png", Kind: engine.KindFile}

	truncPane := renderPreviewWithPeekOptions(
		truncRow, nil, truncPeek, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, truncPane, paneW, paneH)
	plainTrunc := stripTestANSI(truncPane)
	if !strings.Contains(plainTrunc, "Image exceeds 2 MiB preview cap") ||
		!strings.Contains(plainTrunc, "press y or export") ||
		!strings.Contains(plainTrunc, "to view full file") {
		t.Fatalf("expected 2 MiB cap warning for truncated oversized image:\n%s", plainTrunc)
	}

	truncRawPane := renderPreviewWithPeekOptions(
		truncRow, nil, truncPeek, "", nil, 0, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, truncRawPane, paneW, paneH)
	plainTruncRaw := stripTestANSI(truncRawPane)
	if !strings.Contains(plainTruncRaw, "Image exceeds 2 MiB preview cap") || !strings.Contains(plainTruncRaw, "89 50 4e 47") {
		t.Fatalf("expected 2 MiB warning + hex metadata in rawMode:\n%s", plainTruncRaw)
	}

	// 6. Corrupt non-truncated image shows errMsg + "Binary file" (+ rawMetaLines in rawMode).
	corruptPeek := &engine.PeekResult{
		Path:     "assets/logo.png",
		Content:  []byte{0x89, 0x50, 0x4e, 0x47, 0x00},
		IsBinary: true,
	}
	corruptRawPane := renderPreviewWithPeekOptions(
		row, nil, corruptPeek, "", nil, 0, true, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, corruptRawPane, paneW, paneH)
	plainCorrupt := stripTestANSI(corruptRawPane)
	if !strings.Contains(plainCorrupt, "Binary file") || !strings.Contains(plainCorrupt, "89 50 4e 47") {
		t.Fatalf("expected Binary file + hex dump for corrupt PNG in rawMode:\n%s", plainCorrupt)
	}
}

func TestPreviewRich_SVGBadgeAndXMLHighlight(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	row := &TreeRow{Path: "icons/badge.svg", Name: "badge.svg", Kind: engine.KindFile, Mode: "100644"}
	var svgSrc strings.Builder
	svgSrc.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + "\n")
	svgSrc.WriteString(`  <!-- vector comment -->` + "\n")
	for i := 1; i <= 18; i++ {
		fmt.Fprintf(&svgSrc, `  <rect x="%d" width="4" height="4" fill="#89b4fa"/>`+"\n", i)
	}
	svgSrc.WriteString("</svg>\n")

	peeked := &engine.PeekResult{
		Path:     "icons/badge.svg",
		Content:  []byte(svgSrc.String()),
		IsBinary: false,
	}

	const paneW, paneH = 54, 20
	avail, maxScroll := previewPeekScrollBoundsWithOptions(
		row, nil, peeked, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	if avail <= 0 || maxScroll <= 0 {
		t.Fatalf("expected scrollable SVG source preview, got avail=%d maxScroll=%d", avail, maxScroll)
	}

	svgPane := renderPreviewWithPeekOptions(
		row, nil, peeked, "", nil, 0, false, false,
		"seegit", "owner/repo", "main",
		selection.Selection{}, engine.Export, ".", false, false,
		true, paneW, paneH, styles,
	)
	assertPaneValidANSIAndExactWidth(t, svgPane, paneW, paneH)

	plainSVG := stripTestANSI(svgPane)
	if !strings.Contains(plainSVG, "File Preview [SVG]") {
		t.Fatalf("expected [SVG] badge in File Preview header:\n%s", plainSVG)
	}
	if !strings.Contains(svgPane, styles.Muted.Render("<!-- vector comment -->")) {
		t.Fatalf("expected XML comment highlighted in SVG preview:\n%s", svgPane)
	}
	if !strings.Contains(svgPane, styles.Success.Render(`"1"`)) || !strings.Contains(svgPane, styles.Success.Render(`"#89b4fa"`)) {
		t.Fatalf("expected XML string attributes highlighted in SVG preview:\n%s", svgPane)
	}
}

func TestIssues_MarkdownBodyRenderingAndScrollBounds(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	var body strings.Builder
	body.WriteString("# Issue Heading\n\n")
	body.WriteString("Summary with **bold** and `inline`.\n\n")
	body.WriteString("- [x] Completed check\n")
	body.WriteString("- [ ] Pending check\n\n")
	body.WriteString("```go\nfunc verify() {}\n```\n\n")
	body.WriteString("> Important context\n\n")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&body, "Detail paragraph %02d.\n\n", i)
	}
	body.WriteString("Trailing issue line.\n")
	// Include untrusted terminal escape payload to ensure sanitization.
	body.WriteString("\x1b[31mUNSAFE_ESC\x1b[0m\n")

	item := providers.IssueItem{
		Number:    77,
		Title:     "Render Markdown in issue details",
		State:     "open",
		Author:    "alice",
		Labels:    []string{"tui", "markdown"},
		URL:       "https://github.com/SeeHy-Labs/seegit/issues/77",
		Body:      body.String(),
		CreatedAt: "2026-12-01T12:00:00Z",
	}

	const totalW, bodyH = 110, 22
	_, detailW := issuesPaneWidths(totalW)

	avail, maxScroll := issueDetailScrollBounds(&item, totalW, bodyH, styles)
	if avail <= 0 || maxScroll <= 0 {
		t.Fatalf("expected scrollable issue markdown detail, got avail=%d maxScroll=%d", avail, maxScroll)
	}

	topDetail := renderIssueDetailPane(&item, 0, false, false, nil, detailW, bodyH, styles)
	assertPaneValidANSIAndExactWidth(t, topDetail, detailW, bodyH)

	plainTop := stripTestANSI(topDetail)
	if !strings.Contains(plainTop, "Issue Heading") || !strings.Contains(plainTop, "═════════════") {
		t.Fatalf("expected rendered Markdown H1 in issue detail:\n%s", plainTop)
	}
	if strings.Contains(plainTop, "# Issue Heading") {
		t.Fatalf("expected ATX # prefix stripped in rendered issue detail:\n%s", plainTop)
	}
	if !strings.Contains(plainTop, "[x] Completed check") || !strings.Contains(plainTop, "┌─ go") {
		t.Fatalf("expected task list and fenced code block in issue detail:\n%s", plainTop)
	}
	if !strings.Contains(topDetail, "┃") && !strings.Contains(topDetail, "│") {
		t.Fatalf("expected scrollbar in overflowing issue detail:\n%s", topDetail)
	}

	bottomDetail := renderIssueDetailPane(&item, maxScroll, false, false, nil, detailW, bodyH, styles)
	assertPaneValidANSIAndExactWidth(t, bottomDetail, detailW, bodyH)
	plainBottom := stripTestANSI(bottomDetail)
	if !strings.Contains(plainBottom, "Trailing issue line.") {
		t.Fatalf("expected bottom line visible at maxScroll:\n%s", plainBottom)
	}
	if strings.Contains(bottomDetail, "\x1b[31m") {
		t.Fatalf("untrusted ANSI red escape leaked into issue detail output:\n%s", bottomDetail)
	}
	if !strings.Contains(plainBottom, "UNSAFE_ESC") {
		t.Fatalf("expected visible text after stripped escape sequence:\n%s", plainBottom)
	}

	// Fallback when renderMarkdownLines returns empty (e.g. standalone "#").
	hashItem := providers.IssueItem{Number: 78, Title: "Fallback", State: "open", Body: "#"}
	hashPane := renderIssueDetailPane(&hashItem, 0, false, false, nil, detailW, bodyH, styles)
	assertPaneValidANSIAndExactWidth(t, hashPane, detailW, bodyH)
	if !strings.Contains(stripTestANSI(hashPane), "#") {
		t.Fatalf("expected wrapCellText fallback for '#':\n%s", stripTestANSI(hashPane))
	}
}
