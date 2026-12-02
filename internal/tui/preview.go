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
		row, repoMeta, nil, "", nil,
		binName, url, ref, sel, mode, outDir, false, false,
		focused, width, height, styles,
	)
}

func renderPreviewWithPeek(
	row *TreeRow,
	repoMeta *providers.RepoMeta,
	peeked *engine.PeekResult,
	peekingPath string,
	peekErr error,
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

	var lines []string
	lines = append(lines, titleStyle.Render(truncateCell("Preview", innerW)))

	if repoMeta != nil {
		if desc := strings.TrimSpace(repoMeta.Description); desc != "" {
			lines = append(lines, styles.Muted.Render(truncateCell(desc, innerW)))
		}
		if defBranch := strings.TrimSpace(repoMeta.DefaultBranch); defBranch != "" {
			lines = append(lines, styles.Muted.Render(truncateCell("Default branch: "+defBranch, innerW)))
		}
	}

	if row == nil {
		lines = append(lines, styles.Muted.Render(truncateCell("No item focused", innerW)))
	} else {
		lines = append(lines, styles.Accent.Render(truncateCell(row.Path, innerW)))

		meta := fmt.Sprintf("Kind: %s", row.Kind.String())
		if row.Mode != "" {
			meta += fmt.Sprintf("  Mode: %s", row.Mode)
		}
		if repoMeta != nil && !row.IsDir && repoMeta.FileSizes != nil {
			if sz, ok := repoMeta.FileSizes[row.Path]; ok {
				meta += fmt.Sprintf("  Size: %s", formatBytes(sz))
			}
		}
		lines = append(lines, styles.Muted.Render(truncateCell(meta, innerW)))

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
			lines = append(lines, truncateCell(strings.Join(badges, " "), innerW))
		}
	}

	lines = append(lines, "")

	// Selection summary.
	if sel.IsEmpty() {
		lines = append(lines, styles.Muted.Render(truncateCell("Selection: none", innerW)))
	} else {
		coneLabel := "non-cone"
		if sel.UseCone() {
			coneLabel = "cone"
		}
		summary := fmt.Sprintf("Selected: %d rule(s) · %s (%s)", len(sel.Paths), mode.String(), coneLabel)
		lines = append(lines, styles.Success.Render(truncateCell(summary, innerW)))
	}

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
			peekTitle := "File Preview"
			if peeked.Truncated {
				peekTitle += " (truncated)"
			}
			lines = append(lines, titleStyle.Render(truncateCell(peekTitle, innerW)))
			if peeked.IsBinary {
				lines = append(lines, styles.Warning.Render(truncateCell("Binary file", innerW)))
			} else {
				// Reserve lines for the "Will run" section below.
				willRunReserve := 5
				avail := innerH - len(lines) - willRunReserve
				if avail > 0 {
					normalized := strings.ReplaceAll(string(peeked.Content), "\r\n", "\n")
					contentLines := strings.Split(normalized, "\n")
					// Drop trailing empty line caused by final newline.
					if len(contentLines) > 1 && contentLines[len(contentLines)-1] == "" {
						contentLines = contentLines[:len(contentLines)-1]
					}
					clipped := false
					maxLines := avail
					if len(contentLines) > maxLines {
						clipped = true
						if maxLines > 1 {
							maxLines--
						}
					}
					for i := 0; i < min(len(contentLines), maxLines); i++ {
						cleanLine := strings.ReplaceAll(contentLines[i], "\t", "  ")
						lines = append(lines, truncateCell(cleanLine, innerW))
					}
					if clipped && !peeked.Truncated {
						lines = append(lines, styles.Muted.Render(truncateCell("(truncated)", innerW)))
					}
				}
			}
		}
	}

	lines = append(lines, "")
	if sel.IsEmpty() {
		lines = append(lines, titleStyle.Render(truncateCell("Will run", innerW)))
		lines = append(lines, styles.Muted.Render(truncateCell("Press Space to select files or folders", innerW)))
	} else {
		willRunHeader := titleStyle.Render(truncateCell("Will run", innerW))
		if innerW >= 18 {
			willRunHeader += " " + styles.Muted.Render("(y: copy)")
		}
		lines = append(lines, willRunHeader)
		cmdStr := buildEquivalentCommandFull(binName, url, ref, sel, mode, outDir, force, stripPrefix)
		boxW := max(4, innerW)
		cmdBox := styles.CommandBox.Width(boxW).MaxWidth(boxW).Render(cmdStr)
		lines = append(lines, strings.Split(cmdBox, "\n")...)
	}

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
