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
	if width <= 0 || height <= 0 || row == nil || row.IsDir || peeked == nil || peeked.Path != row.Path || peeked.IsBinary {
		return 0, 0
	}
	innerW := max(1, width-2)
	innerH := max(1, height-2)
	metaLines, willRunLines := buildPreviewMetaAndWillRun(
		row, repoMeta, binName, url, ref, sel, mode, outDir, force, stripPrefix, focused, innerW, styles,
	)
	// Reserve 2 lines for blank separator + "File Preview" header line.
	avail = innerH - len(metaLines) - len(willRunLines) - 2
	if avail <= 0 {
		return 0, 0
	}
	contentLines := previewContentLines(peeked)
	if len(contentLines) <= avail {
		return avail, 0
	}
	return avail, len(contentLines) - avail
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
			if peeked.IsBinary {
				peekTitle := "File Preview"
				if peeked.Truncated {
					peekTitle += " (truncated)"
				}
				lines = append(lines, titleStyle.Render(truncateCell(peekTitle, innerW)))
				lines = append(lines, styles.Warning.Render(truncateCell("Binary file", innerW)))
			} else {
				contentLines := previewContentLines(peeked)
				avail := innerH - len(lines) - 1 - len(willRunLines)
				if avail > 0 {
					maxScroll := max(0, len(contentLines)-avail)
					offset := min(max(0, previewScroll), maxScroll)
					end := min(len(contentLines), offset+avail)

					peekTitle := "File Preview"
					if len(contentLines) > avail {
						peekTitle = fmt.Sprintf("File Preview (%d-%d/%d)", offset+1, end, len(contentLines))
					}
					if peeked.Truncated {
						peekTitle += " (truncated)"
					}
					lines = append(lines, titleStyle.Render(truncateCell(peekTitle, innerW)))

					showScrollbar := len(contentLines) > avail && innerW >= 6
					rowW := innerW
					if showScrollbar {
						rowW = innerW - 1
					}
					thumbTop, thumbH := scrollbarMetrics(offset, len(contentLines), avail)

					for i := offset; i < end; i++ {
						visIdx := i - offset
						cleanLine := strings.ReplaceAll(contentLines[i], "\t", "  ")
						line := highlightPreviewLine(peeked.Path, cleanLine, rowW, styles)
						if showScrollbar {
							barGlyph := styles.ScrollbarTrack.Render("│")
							if visIdx >= thumbTop && visIdx < thumbTop+thumbH {
								barGlyph = styles.ScrollbarThumb.Render("┃")
							}
							line = padRightCell(line, rowW) + barGlyph
						}
						lines = append(lines, line)
					}
				} else {
					peekTitle := "File Preview"
					if peeked.Truncated {
						peekTitle += " (truncated)"
					}
					lines = append(lines, titleStyle.Render(truncateCell(peekTitle, innerW)))
				}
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
