package tui

import (
	"fmt"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

// BuildEquivalentCommand builds the shell-safe equivalent `<bin> get ...` CLI
// command for the given repository, ref, selection, mode, and output directory.
func BuildEquivalentCommand(binName, url, ref string, sel selection.Selection, mode engine.Mode, outDir string) string {
	return buildEquivalentCommandFull(binName, url, ref, sel, mode, outDir, false, false)
}

func buildEquivalentCommand(binName, url, ref string, sel selection.Selection, mode engine.Mode, outDir string, force bool) string {
	return buildEquivalentCommandFull(binName, url, ref, sel, mode, outDir, force, false)
}

func buildEquivalentCommandFull(binName, url, ref string, sel selection.Selection, mode engine.Mode, outDir string, force, stripPrefix bool) string {
	bin := strings.TrimSpace(binName)
	if bin == "" {
		bin = "seegit"
	}

	parts := []string{bin, "get"}

	trimmedURL := strings.TrimSpace(url)
	if trimmedURL != "" {
		parts = append(parts, shellQuote(trimmedURL))
	} else {
		parts = append(parts, "<url>")
	}

	if trimmedRef := strings.TrimSpace(ref); trimmedRef != "" {
		parts = append(parts, "--ref", shellQuote(trimmedRef))
	}

	if mode == engine.SparseClone {
		parts = append(parts, "--clone")
	}

	for _, p := range sel.Paths {
		parts = append(parts, shellQuote(p))
	}

	trimmedOut := strings.TrimSpace(outDir)
	if trimmedOut != "" && trimmedOut != "." {
		parts = append(parts, "-o", shellQuote(trimmedOut))
	}

	if stripPrefix && mode == engine.Export {
		parts = append(parts, "--strip-prefix")
	}

	if force {
		parts = append(parts, "--force")
	}

	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == ':' ||
			c == '@' || c == '%' || c == '+' || c == '=' ||
			c == ',' || c == '-') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// renderPreview renders the right-hand preview pane showing focused entry
// details, optional provider metadata, badges, selection summary, and the live
// "Will run" command box.
func renderPreview(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	focused bool,
	width, height int,
	styles theme.Styles,
) string {
	return renderPreviewWithPeek(
		row, repoMeta, nil, "", nil, 0,
		binName, url, ref, sel, mode, outDir, false, false,
		focused, width, height, styles,
	)
}

func previewContentLines(peeked *engine.PeekResult) []string {
	if peeked == nil || peeked.IsBinary {
		return nil
	}
	normalized := strings.ReplaceAll(string(peeked.Content), "\r\n", "\n")
	contentLines := strings.Split(normalized, "\n")
	// Drop trailing empty line caused by final newline.
	if len(contentLines) > 1 && contentLines[len(contentLines)-1] == "" {
		contentLines = contentLines[:len(contentLines)-1]
	}
	return contentLines
}

func buildPreviewMetaAndWillRun(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force, stripPrefix bool,
	focused bool,
	innerW int,
	styles theme.Styles,
) (metaLines []string, willRunLines []string) {
	titleStyle := styles.Title
	if focused {
		titleStyle = styles.TitleFocused
	}

	metaLines = append(metaLines, titleStyle.Render(truncateCell("Preview", innerW)))

	if repoMeta != nil {
		if desc := strings.TrimSpace(repoMeta.Description); desc != "" {
			metaLines = append(metaLines, styles.Muted.Render(truncateCell(desc, innerW)))
		}
		if defBranch := strings.TrimSpace(repoMeta.DefaultBranch); defBranch != "" {
			metaLines = append(metaLines, styles.Muted.Render(truncateCell("Default branch: "+defBranch, innerW)))
		}
	}

	if row == nil {
		metaLines = append(metaLines, styles.Muted.Render(truncateCell("No item focused", innerW)))
	} else {
		metaLines = append(metaLines, styles.Accent.Render(truncateCell(row.Path, innerW)))

		meta := fmt.Sprintf("Kind: %s", row.Kind.String())
		if row.Mode != "" {
			meta += fmt.Sprintf("  Mode: %s", row.Mode)
		}
		if repoMeta != nil && !row.IsDir && repoMeta.FileSizes != nil {
			if sz, ok := repoMeta.FileSizes[row.Path]; ok {
				meta += fmt.Sprintf("  Size: %s", formatBytes(sz))
			}
		}
		metaLines = append(metaLines, styles.Muted.Render(truncateCell(meta, innerW)))

		var badges []string
		if row.Executable {
			badges = append(badges, styles.Badge.Render("exec"))
		}
		if row.Kind == engine.KindSymlink {
			badges = append(badges, styles.Badge.Render("symlink"))
		}
		if row.Kind == engine.KindSubmodule {
			badges = append(badges, styles.Badge.Render("submodule (not fetched)"))
		}
		if row.IsDir {
			badges = append(badges, styles.Badge.Render(fmt.Sprintf("%d items · %d files", row.ChildCount, row.FileCount)))
		}
		if len(badges) > 0 {
			metaLines = append(metaLines, truncateCell(strings.Join(badges, " "), innerW))
		}
	}

	metaLines = append(metaLines, "")

	// Selection summary.
	if sel.IsEmpty() {
		metaLines = append(metaLines, styles.Muted.Render(truncateCell("Selection: none", innerW)))
	} else {
		coneLabel := "non-cone"
		if sel.UseCone() {
			coneLabel = "cone"
		}
		summary := fmt.Sprintf("Selected: %d rule(s) · %s (%s)", len(sel.Paths), mode.String(), coneLabel)
		metaLines = append(metaLines, styles.Success.Render(truncateCell(summary, innerW)))
	}

	willRunLines = append(willRunLines, "")
	if sel.IsEmpty() {
		willRunLines = append(willRunLines, titleStyle.Render(truncateCell("Will run", innerW)))
		willRunLines = append(willRunLines, styles.Muted.Render(truncateCell("Press Space to select files or folders", innerW)))
	} else {
		willRunHeader := titleStyle.Render(truncateCell("Will run", innerW))
		if innerW >= 18 {
			willRunHeader += " " + styles.Muted.Render("(y: copy)")
		}
		willRunLines = append(willRunLines, willRunHeader)
		cmdStr := buildEquivalentCommandFull(binName, url, ref, sel, mode, outDir, force, stripPrefix)
		boxW := max(4, innerW)
		cmdBox := styles.CommandBox.Width(boxW).MaxWidth(boxW).Render(cmdStr)
		willRunLines = append(willRunLines, strings.Split(cmdBox, "\n")...)
	}

	return metaLines, willRunLines
}

func previewPeekScrollBounds(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	peeked *engine.PeekResult,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force, stripPrefix bool,
	focused bool,
	width, height int,
	styles theme.Styles,
) (avail int, maxScroll int) {
	return previewPeekScrollBoundsWithOptions(
		row, repoMeta, peeked, false, styles.NoColor,
		binName, url, ref, sel, mode, outDir, force, stripPrefix,
		focused, width, height, styles,
	)
}

func previewPeekScrollBoundsWithOptions(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	peeked *engine.PeekResult,
	rawMode, noColor bool,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force, stripPrefix bool,
	focused bool,
	width, height int,
	styles theme.Styles,
) (avail int, maxScroll int) {
	if width <= 0 || height <= 0 || row == nil || row.IsDir || peeked == nil || peeked.Path != row.Path {
		return 0, 0
	}
	innerW := max(1, width-2)
	innerH := max(1, height-2)
	metaLines, willRunLines := buildPreviewMetaAndWillRun(
		row, repoMeta, binName, url, ref, sel, mode, outDir, force, stripPrefix, focused, innerW, styles,
	)
	// Reserve 2 lines for blank separator + "File Preview" header line.
	availTotal := innerH - len(metaLines) - len(willRunLines) - 2
	if availTotal <= 0 {
		return 0, 0
	}
	layout := buildPreviewBodyLayout(peeked, 0, rawMode, noColor, innerW, availTotal, false, styles)
	if layout.avail <= 0 {
		return 0, 0
	}
	if layout.totalLines <= layout.avail {
		return layout.avail, 0
	}
	return layout.avail, layout.totalLines - layout.avail
}

func renderPreviewWithPeek(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	peeked *engine.PeekResult,
	peekingPath string,
	peekErr error,
	previewScroll int,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force, stripPrefix bool,
	focused bool,
	width, height int,
	styles theme.Styles,
) string {
	return renderPreviewWithPeekOptions(
		row, repoMeta, peeked, peekingPath, peekErr, previewScroll,
		false, styles.NoColor,
		binName, url, ref, sel, mode, outDir, force, stripPrefix,
		focused, width, height, styles,
	)
}

func renderPreviewWithPeekOptions(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	peeked *engine.PeekResult,
	peekingPath string,
	peekErr error,
	previewScroll int,
	rawMode, noColor bool,
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force, stripPrefix bool,
	focused bool,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	paneStyle := styles.Pane
	titleStyle := styles.Title
	if focused {
		paneStyle = styles.PaneFocused
		titleStyle = styles.TitleFocused
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	lines, willRunLines := buildPreviewMetaAndWillRun(
		row, repoMeta, binName, url, ref, sel, mode, outDir, force, stripPrefix, focused, innerW, styles,
	)

	// On-demand file peek snippet above "Will run".
	if row != nil && !row.IsDir {
		if peekingPath != "" && peekingPath == row.Path {
			lines = append(lines, "")
			lines = append(lines, styles.Warning.Render(truncateCell("Loading file preview...", innerW)))
		} else if peekErr != nil {
			lines = append(lines, "")
			lines = append(lines, styles.Error.Render(truncateCell("Peek error: "+peekErr.Error(), innerW)))
		} else if peeked != nil && peeked.Path == row.Path {
			lines = append(lines, "")
			availTotal := innerH - len(lines) - 1 - len(willRunLines)
			layout := buildPreviewBodyLayout(peeked, previewScroll, rawMode, noColor, innerW, availTotal, true, styles)
			lines = append(lines, titleStyle.Render(truncateCell(layout.headerTitle, innerW)))
			if availTotal > 0 {
				if layout.subHeader != "" {
					lines = append(lines, layout.subHeader)
				}
				lines = append(lines, layout.visibleLines...)
			}
		}
	}

	lines = append(lines, willRunLines...)

	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	for len(lines) < innerH {
		lines = append(lines, "")
	}

	content := strings.Join(lines, "\n")
	return paneStyle.
		Width(width).
		Height(height).
		MaxWidth(width).
		MaxHeight(height).
		Render(content)
}

type previewBodyLayout struct {
	headerTitle  string
	subHeader    string
	visibleLines []string
	avail        int
	totalLines   int
}

func isRasterImagePeek(peeked *engine.PeekResult) bool {
	if peeked == nil {
		return false
	}
	if isSVGPath(peeked.Path) && !peeked.IsBinary {
		return false
	}
	if engine.IsImagePath(peeked.Path) {
		return true
	}
	return peeked.IsBinary && detectFormatHint("", peeked.Content) != ""
}

func buildPreviewBodyLayout(
	peeked *engine.PeekResult,
	previewScroll int,
	rawMode, noColor bool,
	innerW, availTotal int,
	wantLines bool,
	styles theme.Styles,
) previewBodyLayout {
	effStyles := styles
	if noColor {
		effStyles.NoColor = true
	}
	effNoColor := noColor || styles.NoColor

	switch {
	case isSVGPath(peeked.Path) && !peeked.IsBinary:
		rawLines := previewContentLines(peeked)
		return buildHighlightedBodyLayout(
			peeked.Path, "File Preview [SVG]", rawLines, previewScroll,
			peeked.Truncated, "", innerW, availTotal, wantLines, effStyles, styles,
		)

	case isRasterImagePeek(peeked):
		return buildImageBodyLayout(
			peeked, previewScroll, rawMode, effNoColor,
			innerW, availTotal, wantLines, effStyles, styles,
		)

	case detectPreviewLang(peeked.Path) == langMarkdown && !peeked.IsBinary:
		if rawMode {
			rawLines := previewContentLines(peeked)
			return buildHighlightedBodyLayout(
				peeked.Path, "File Preview [raw]", rawLines, previewScroll,
				peeked.Truncated, " (m: md)", innerW, availTotal, wantLines, effStyles, styles,
			)
		}
		return buildMarkdownBodyLayout(
			string(peeked.Content), previewScroll, peeked.Truncated,
			innerW, availTotal, wantLines, effStyles, styles,
		)

	case peeked.IsBinary:
		return buildBinaryBodyLayout(
			peeked, previewScroll, rawMode,
			innerW, availTotal, wantLines, styles,
		)

	default:
		rawLines := previewContentLines(peeked)
		return buildHighlightedBodyLayout(
			peeked.Path, "File Preview", rawLines, previewScroll,
			peeked.Truncated, "", innerW, availTotal, wantLines, effStyles, styles,
		)
	}
}

func buildHighlightedBodyLayout(
	filePath, baseTitle string,
	rawLines []string,
	previewScroll int,
	truncated bool,
	hint string,
	innerW, availTotal int,
	wantLines bool,
	effStyles, chromeStyles theme.Styles,
) previewBodyLayout {
	total := len(rawLines)
	if availTotal <= 0 {
		return previewBodyLayout{
			headerTitle: formatPreviewTitle(baseTitle, 0, 0, total, 0, truncated, hint, innerW),
			avail:       0,
			totalLines:  total,
		}
	}

	offset, end, showScrollbar, rowW, thumbTop, thumbH := previewSliceMetrics(previewScroll, total, availTotal, innerW)
	var vis []string
	if wantLines && end > offset {
		vis = make([]string, 0, end-offset)
		for i := offset; i < end; i++ {
			line := highlightPreviewLine(filePath, rawLines[i], rowW, effStyles)
			if showScrollbar {
				line = withScrollbar(line, i-offset, rowW, thumbTop, thumbH, chromeStyles)
			}
			vis = append(vis, line)
		}
	}
	return previewBodyLayout{
		headerTitle:  formatPreviewTitle(baseTitle, offset, end, total, availTotal, truncated, hint, innerW),
		visibleLines: vis,
		avail:        availTotal,
		totalLines:   total,
	}
}

func buildMarkdownBodyLayout(
	src string,
	previewScroll int,
	truncated bool,
	innerW, availTotal int,
	wantLines bool,
	effStyles, chromeStyles theme.Styles,
) previewBodyLayout {
	const baseTitle = "File Preview [md]"
	const hint = " (m: raw)"

	if availTotal <= 0 {
		return previewBodyLayout{
			headerTitle: formatPreviewTitle(baseTitle, 0, 0, 0, 0, truncated, hint, innerW),
			avail:       0,
			totalLines:  0,
		}
	}

	mdLines := renderMarkdownLines(src, innerW, effStyles)
	if len(mdLines) > availTotal && innerW >= 6 {
		mdLines = renderMarkdownLines(src, innerW-1, effStyles)
	}
	return slicePreRenderedBodyLayout(
		baseTitle, "", mdLines, previewScroll, truncated, hint, innerW, availTotal, wantLines, chromeStyles,
	)
}

func buildImageBodyLayout(
	peeked *engine.PeekResult,
	previewScroll int,
	rawMode, effNoColor bool,
	innerW, availTotal int,
	wantLines bool,
	effStyles, chromeStyles theme.Styles,
) previewBodyLayout {
	if availTotal <= 0 {
		baseTitle := "File Preview"
		if rawMode {
			baseTitle = "File Preview [hex]"
		}
		return previewBodyLayout{
			headerTitle: formatPreviewTitle(baseTitle, 0, 0, 0, 0, peeked.Truncated, "", innerW),
			avail:       0,
			totalLines:  0,
		}
	}

	imgMaxH := 0
	if wantLines && !rawMode {
		imgMaxH = max(0, availTotal-1)
	}
	metaLine, imgLines, rawMetaLines, ok, errMsg := renderImagePreview(
		peeked.Path, peeked.Content, innerW, imgMaxH, effNoColor, effStyles,
	)

	if ok {
		subHeader := chromeStyles.Muted.Render(truncateCell(metaLine, innerW))
		imgAvail := max(0, availTotal-1)
		if !rawMode {
			hint := " (m: hex)"
			var vis []string
			if wantLines && imgAvail > 0 && len(imgLines) > 0 {
				limit := min(len(imgLines), imgAvail)
				vis = make([]string, limit)
				copy(vis, imgLines[:limit])
			}
			return previewBodyLayout{
				headerTitle:  formatPreviewTitle("File Preview", 0, len(vis), len(imgLines), imgAvail, peeked.Truncated, hint, innerW),
				subHeader:    subHeader,
				visibleLines: vis,
				avail:        imgAvail,
				totalLines:   len(imgLines),
			}
		}

		// rawMode == true: scrollable rawMetaLines below metaLine.
		if imgAvail <= 0 {
			return previewBodyLayout{
				headerTitle: formatPreviewTitle("File Preview [hex]", 0, 0, len(rawMetaLines), 0, peeked.Truncated, " (m: img)", innerW),
				subHeader:   subHeader,
				avail:       0,
				totalLines:  len(rawMetaLines),
			}
		}
		layout := slicePlainLinesBodyLayout(
			"File Preview [hex]", subHeader, rawMetaLines, previewScroll,
			peeked.Truncated, " (m: img)", innerW, imgAvail, wantLines, chromeStyles,
		)
		return layout
	}

	// !ok: truncated oversized image or corrupt/unsupported image.
	buildFailureLines := func(w int) []string {
		var lines []string
		if peeked.Truncated {
			warnText := "Image exceeds 2 MiB preview cap — press y or export to view full file"
			for _, wl := range wrapCellText(warnText, w) {
				lines = append(lines, chromeStyles.Warning.Render(wl))
			}
		} else {
			if cleanErr := strings.TrimSpace(sanitizePreviewLine(errMsg)); cleanErr != "" {
				for _, wl := range wrapCellText(cleanErr, w) {
					lines = append(lines, chromeStyles.Muted.Render(wl))
				}
			}
			lines = append(lines, chromeStyles.Warning.Render(truncateCell("Binary file", w)))
		}
		if rawMode && len(rawMetaLines) > 0 {
			lines = append(lines, "")
			for _, rl := range rawMetaLines {
				lines = append(lines, truncateCell(rl, w))
			}
		}
		return lines
	}

	lines := buildFailureLines(innerW)
	if len(lines) > availTotal && innerW >= 6 {
		lines = buildFailureLines(innerW - 1)
	}

	baseTitle := "File Preview"
	hint := ""
	if len(rawMetaLines) > 0 {
		if rawMode {
			baseTitle = "File Preview [hex]"
			hint = " (m: img)"
		} else {
			hint = " (m: hex)"
		}
	}
	return slicePreRenderedBodyLayout(
		baseTitle, "", lines, previewScroll, peeked.Truncated, hint, innerW, availTotal, wantLines, chromeStyles,
	)
}

func buildBinaryBodyLayout(
	peeked *engine.PeekResult,
	previewScroll int,
	rawMode bool,
	innerW, availTotal int,
	wantLines bool,
	chromeStyles theme.Styles,
) previewBodyLayout {
	if availTotal <= 0 {
		baseTitle := "File Preview"
		if rawMode {
			baseTitle = "File Preview [hex]"
		}
		return previewBodyLayout{
			headerTitle: formatPreviewTitle(baseTitle, 0, 0, 0, 0, peeked.Truncated, "", innerW),
			avail:       0,
			totalLines:  0,
		}
	}

	var hexLines []string
	if len(peeked.Content) > 0 {
		hexLines = buildRawHexHeaderLines(peeked.Content, rawMetaHexLimit)
	}

	if !rawMode || len(hexLines) == 0 {
		lines := []string{chromeStyles.Warning.Render(truncateCell("Binary file", innerW))}
		return previewBodyLayout{
			headerTitle:  formatPreviewTitle("File Preview", 0, 1, 1, availTotal, peeked.Truncated, "", innerW),
			visibleLines: sliceVisibleIfWanted(lines, 0, 1, wantLines),
			avail:        availTotal,
			totalLines:   1,
		}
	}

	buildLines := func(w int) []string {
		out := []string{chromeStyles.Warning.Render(truncateCell("Binary file", w)), ""}
		for _, hl := range hexLines {
			out = append(out, truncateCell(hl, w))
		}
		return out
	}
	lines := buildLines(innerW)
	if len(lines) > availTotal && innerW >= 6 {
		lines = buildLines(innerW - 1)
	}
	return slicePreRenderedBodyLayout(
		"File Preview [hex]", "", lines, previewScroll, peeked.Truncated, " (m: bin)", innerW, availTotal, wantLines, chromeStyles,
	)
}

func slicePlainLinesBodyLayout(
	baseTitle, subHeader string,
	rawLines []string,
	previewScroll int,
	truncated bool,
	hint string,
	innerW, avail int,
	wantLines bool,
	chromeStyles theme.Styles,
) previewBodyLayout {
	total := len(rawLines)
	offset, end, showScrollbar, rowW, thumbTop, thumbH := previewSliceMetrics(previewScroll, total, avail, innerW)
	var vis []string
	if wantLines && end > offset {
		vis = make([]string, 0, end-offset)
		for i := offset; i < end; i++ {
			line := truncateCell(rawLines[i], rowW)
			if showScrollbar {
				line = withScrollbar(line, i-offset, rowW, thumbTop, thumbH, chromeStyles)
			}
			vis = append(vis, line)
		}
	}
	return previewBodyLayout{
		headerTitle:  formatPreviewTitle(baseTitle, offset, end, total, avail, truncated, hint, innerW),
		subHeader:    subHeader,
		visibleLines: vis,
		avail:        avail,
		totalLines:   total,
	}
}

func slicePreRenderedBodyLayout(
	baseTitle, subHeader string,
	renderedLines []string,
	previewScroll int,
	truncated bool,
	hint string,
	innerW, avail int,
	wantLines bool,
	chromeStyles theme.Styles,
) previewBodyLayout {
	total := len(renderedLines)
	offset, end, showScrollbar, rowW, thumbTop, thumbH := previewSliceMetrics(previewScroll, total, avail, innerW)
	var vis []string
	if wantLines && end > offset {
		vis = make([]string, 0, end-offset)
		for i := offset; i < end; i++ {
			line := renderedLines[i]
			if showScrollbar {
				line = withScrollbar(line, i-offset, rowW, thumbTop, thumbH, chromeStyles)
			}
			vis = append(vis, line)
		}
	}
	return previewBodyLayout{
		headerTitle:  formatPreviewTitle(baseTitle, offset, end, total, avail, truncated, hint, innerW),
		subHeader:    subHeader,
		visibleLines: vis,
		avail:        avail,
		totalLines:   total,
	}
}

func sliceVisibleIfWanted(lines []string, offset, end int, wantLines bool) []string {
	if !wantLines || end <= offset {
		return nil
	}
	out := make([]string, end-offset)
	copy(out, lines[offset:end])
	return out
}

func previewSliceMetrics(previewScroll, total, avail, innerW int) (offset, end int, showScrollbar bool, rowW, thumbTop, thumbH int) {
	maxScroll := max(0, total-avail)
	offset = min(max(0, previewScroll), maxScroll)
	end = min(total, offset+avail)
	showScrollbar = total > avail && innerW >= 6
	rowW = innerW
	if showScrollbar {
		rowW = innerW - 1
	}
	if showScrollbar {
		thumbTop, thumbH = scrollbarMetrics(offset, total, avail)
	}
	return offset, end, showScrollbar, rowW, thumbTop, thumbH
}

func formatPreviewTitle(base string, offset, end, total, avail int, truncated bool, hint string, maxW int) string {
	title := base
	if avail > 0 && total > avail {
		title = fmt.Sprintf("%s (%d-%d/%d)", title, offset+1, end, total)
	}
	if truncated {
		title += " (truncated)"
	}
	if hint != "" && len(title)+len(hint) <= maxW {
		title += hint
	}
	return title
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), suffixes[exp])
}
