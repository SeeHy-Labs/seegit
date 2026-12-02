package tui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

// isNonEmptyDir reports whether dir exists on disk as a directory containing at
// least one entry.
func isNonEmptyDir(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		trimmed = "."
	}
	info, err := os.Stat(trimmed)
	if err != nil || !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(trimmed)
	if err != nil {
		return false
	}
	return len(entries) > 0
}

// modalCardStyle returns a ModalCard style adapted to the available viewport so
// short or narrow terminals never clip card contents.
func modalCardStyle(width, height int, maxCardW int, styles theme.Styles) (lipgloss.Style, int, int) {
	padV, padH := 1, 2
	if height <= 20 {
		padV = 0
	}
	if width < 40 {
		padH = 1
	}

	cardW := width
	if width > 4 {
		cardW = min(width-4, maxCardW)
	}
	frameW := 2 + padH*2
	frameH := 2 + padV*2
	innerW := max(1, cardW-frameW)
	maxInnerH := max(1, height-frameH)

	st := styles.ModalCard.
		Padding(padV, padH).
		Width(cardW).
		MaxWidth(width).
		MaxHeight(height)

	return st, innerW, maxInnerH
}

// renderReviewScreen renders the Review confirmation screen as a centered
// floating modal card with a segmented mode toggle before executing a fetch.
func renderReviewScreen(
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	editingOutDir bool,
	force bool,
	width, height int,
	styles theme.Styles,
) string {
	return renderReviewScreenFull(
		binName, url, ref, sel, mode, outDir, editingOutDir, force, false,
		width, height, styles,
	)
}

func renderReviewScreenFull(
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	editingOutDir bool,
	force bool,
	stripPrefix bool,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 84, styles)
	compact := maxInnerH < 19

	var lines []string
	lines = append(lines, styles.TitleFocused.Render(truncateCell("Review Fetch", innerW)))

	repoLine := fmt.Sprintf("Repository: %s", url)
	if strings.TrimSpace(ref) != "" {
		repoLine += fmt.Sprintf("  (ref: %s)", ref)
	}
	lines = append(lines, styles.Muted.Render(truncateCell(repoLine, innerW)))
	if !compact {
		lines = append(lines, "")
	}

	// Segmented mode toggle: [ Export ][ Sparse Clone ]
	var exportSeg, cloneSeg string
	if mode == engine.Export {
		exportSeg = styles.SegmentActive.Render("Export")
		cloneSeg = styles.SegmentInactive.Render("Sparse Clone")
	} else {
		exportSeg = styles.SegmentInactive.Render("Export")
		cloneSeg = styles.SegmentActive.Render("Sparse Clone")
	}
	lines = append(lines, fmt.Sprintf("Mode (m/Tab): %s%s", exportSeg, cloneSeg))
	if mode == engine.Export {
		lines = append(lines, styles.Muted.Render(truncateCell("  Plain files only (no .git directory).", innerW)))
	} else {
		lines = append(lines, styles.Muted.Render(truncateCell("  Self-contained sparse working copy with its own .git.", innerW)))
	}

	// Cone-mode root-files warning ONLY when SparseClone + sel.UseCone().
	if mode == engine.SparseClone && sel.UseCone() {
		lines = append(lines, styles.Warning.Render(truncateCell(
			"Note: Sparse clone uses cone mode — root-level repository files will also be included.",
			innerW,
		)))
	}

	if !compact {
		lines = append(lines, "")
	}

	// Target output directory.
	outDisplay := outDir
	if strings.TrimSpace(outDisplay) == "" {
		outDisplay = "."
	}
	if editingOutDir {
		lines = append(lines, fmt.Sprintf("Output (-o): %s", styles.Cursor.Render(outDisplay+"▌")))
	} else {
		lines = append(lines, fmt.Sprintf("Output (-o): %s  %s", styles.Accent.Render(outDisplay), styles.Muted.Render("(press o to edit)")))
	}

	// Live non-empty target directory warning.
	if !force && isNonEmptyDir(outDisplay) {
		lines = append(lines, styles.Warning.Render(truncateCell(
			"Target folder is not empty — press 'f' to enable --force or 'o' to change",
			innerW,
		)))
	}

	// Force toggle.
	forceMark := styles.Unselected.Render("[ ]")
	if force {
		forceMark = styles.Selected.Render("[x]")
	}
	lines = append(lines, fmt.Sprintf("Overwrite:   %s --force %s", forceMark, styles.Muted.Render("(press f to toggle)")))

	// Strip-prefix toggle (Export mode only).
	if mode == engine.Export {
		stripMark := styles.Unselected.Render("[ ]")
		if stripPrefix {
			stripMark = styles.Selected.Render("[x]")
		}
		lines = append(lines, fmt.Sprintf("Flatten:     %s --strip-prefix %s", stripMark, styles.Muted.Render("(press x to toggle)")))
		if stripPrefix {
			if prefix := engine.ComputeCommonPrefix(sel.Paths); prefix != "" {
				destDisplay := strings.TrimRight(outDisplay, "/") + "/"
				preview := fmt.Sprintf("  Stripping prefix %q → files land directly in %s", prefix, destDisplay)
				lines = append(lines, styles.Muted.Render(truncateCell(preview, innerW)))
			} else {
				lines = append(lines, styles.Muted.Render(truncateCell("  No common parent prefix to strip.", innerW)))
			}
		}
	}

	if !compact {
		lines = append(lines, "")
	}

	// Selected paths list.
	lines = append(lines, styles.Title.Render(fmt.Sprintf("Selected paths (%d):", len(sel.Paths))))
	reservedAfter := 6
	if !compact {
		reservedAfter = 8
	}
	availForPaths := max(1, maxInnerH-len(lines)-reservedAfter)
	maxPaths := min(len(sel.Paths), availForPaths)
	if len(sel.Paths) > maxPaths && maxPaths > 1 {
		maxPaths-- // leave 1 line for "... and N more"
	}
	for i := 0; i < maxPaths; i++ {
		lines = append(lines, "  "+styles.Selected.Render("•")+" "+truncateCell(sel.Paths[i], max(1, innerW-4)))
	}
	if len(sel.Paths) > maxPaths {
		lines = append(lines, styles.Muted.Render(fmt.Sprintf("  ... and %d more", len(sel.Paths)-maxPaths)))
	}

	if !compact {
		lines = append(lines, "")
	}
	lines = append(lines, styles.Title.Render("Equivalent command (y: copy):"))
	cmdStr := buildEquivalentCommandFull(binName, url, ref, sel, mode, outDir, force, stripPrefix)
	boxW := max(4, innerW)
	cmdBox := styles.CommandBox.Width(boxW).MaxWidth(boxW).Render(cmdStr)
	lines = append(lines, strings.Split(cmdBox, "\n")...)

	if !compact {
		lines = append(lines, "")
	}
	hintText := "Enter: start fetch · Esc: back · m/Tab: mode · o: output · f: --force · y: copy"
	if mode == engine.Export {
		hintText = "Enter: start fetch · Esc: back · m/Tab: mode · o: output · f: --force · x: --strip-prefix · y: copy"
	}
	lines = append(lines, styles.KeyHint.Render(truncateCell(hintText, innerW)))

	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

// renderFetchScreen renders the Fetch progress and completion summary screen.
func renderFetchScreen(
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force bool,
	fetching bool,
	events []engine.Event,
	result *engine.Result,
	fetchErr error,
	width, height int,
	styles theme.Styles,
) string {
	return renderFetchScreenWithSpinner(
		binName, url, ref, sel, mode, outDir, force,
		fetching, events, result, fetchErr,
		"", 0, width, height, styles,
	)
}

func renderFetchScreenWithSpinner(
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force bool,
	fetching bool,
	events []engine.Event,
	result *engine.Result,
	fetchErr error,
	spinnerView string,
	spinnerTick int,
	width, height int,
	styles theme.Styles,
) string {
	return renderFetchScreenFull(
		binName, url, ref, sel, mode, outDir, force, false,
		fetching, events, result, fetchErr,
		spinnerView, spinnerTick, width, height, styles,
	)
}

func renderFetchScreenFull(
	binName, url, ref string,
	sel selection.Selection,
	mode engine.Mode,
	outDir string,
	force bool,
	stripPrefix bool,
	fetching bool,
	events []engine.Event,
	result *engine.Result,
	fetchErr error,
	spinnerView string,
	spinnerTick int,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 84, styles)

	var lines []string
	switch {
	case fetching:
		title := "Fetching..."
		if strings.TrimSpace(spinnerView) != "" {
			title = spinnerView + " Fetching..."
		}
		lines = append(lines, styles.TitleFocused.Render(truncateCell(title, innerW)))
	case fetchErr != nil:
		lines = append(lines, styles.Error.Render(truncateCell("Fetch Failed", innerW)))
	default:
		lines = append(lines, styles.Success.Render(truncateCell("Fetch Complete", innerW)))
	}

	lines = append(lines, styles.Muted.Render(truncateCell(fmt.Sprintf("Repository: %s (%s)", url, mode.String()), innerW)))
	lines = append(lines, "")

	if fetching {
		latestPct := -1.0
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Percent >= 0 {
				latestPct = events[i].Percent
				break
			}
		}
		lines = append(lines, renderProgressBar(latestPct, latestPct < 0, spinnerTick, innerW, styles))
		lines = append(lines, "")

		if len(events) == 0 {
			lines = append(lines, styles.Warning.Render("Preparing fetch..."))
		} else {
			start := max(0, len(events)-8)
			for _, ev := range events[start:] {
				msg := fmt.Sprintf("[%s] %s", ev.Stage, ev.Message)
				if ev.Percent >= 0 {
					msg = fmt.Sprintf("[%s] %.0f%% %s", ev.Stage, ev.Percent, ev.Message)
				}
				lines = append(lines, truncateCell(msg, innerW))
			}
		}
	} else if fetchErr != nil {
		lines = append(lines, styles.Error.Render(truncateCell(fetchErr.Error(), innerW)))
		lines = append(lines, "")
		lines = append(lines, styles.KeyHint.Render(truncateCell("Press Esc to return to Browse or q to quit.", innerW)))
	} else if result != nil {
		resolvedOut := strings.TrimSpace(result.OutputDir)
		if resolvedOut == "" {
			resolvedOut = strings.TrimSpace(outDir)
		}
		if resolvedOut == "" {
			resolvedOut = "."
		}
		if absOut, err := filepath.Abs(resolvedOut); err == nil {
			resolvedOut = absOut
		}
		lines = append(lines, fmt.Sprintf("Output path:  %s", styles.Accent.Render(truncateCell(resolvedOut, max(1, innerW-14)))))
		lines = append(lines, fmt.Sprintf("Files copied: %d", result.FilesCopied))
		if result.LFSDetected {
			if result.LFSPulled {
				lines = append(lines, styles.Success.Render("Git LFS:      pulled"))
			} else {
				lines = append(lines, styles.Warning.Render("Git LFS:      pointers detected (git-lfs not pulled)"))
			}
		}
		if mode == engine.SparseClone && result.ConeMode {
			lines = append(lines, styles.Warning.Render(truncateCell(
				"Warning: sparse clone uses cone mode; root-level repository files are included.",
				innerW,
			)))
		}
		for _, w := range result.Warnings {
			lines = append(lines, styles.Warning.Render(truncateCell("Warning: "+w, innerW)))
		}

		lines = append(lines, "")
		lines = append(lines, styles.Title.Render("Equivalent command (y to copy):"))
		cmdStr := buildEquivalentCommandFull(binName, url, ref, sel, mode, result.OutputDir, force, stripPrefix)
		boxW := max(4, innerW)
		cmdBox := styles.CommandBox.Width(boxW).MaxWidth(boxW).Render(cmdStr)
		lines = append(lines, strings.Split(cmdBox, "\n")...)
		lines = append(lines, "")
		lines = append(lines, styles.KeyHint.Render(truncateCell("Press y to copy command · Esc to return to Browse · q to quit.", innerW)))
	}

	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

func renderProgressBar(pct float64, indeterminate bool, tick int, maxW int, styles theme.Styles) string {
	barW := min(40, max(8, maxW-8))
	if !indeterminate {
		clamped := max(0.0, min(100.0, pct))
		filled := int(math.Round(clamped / 100.0 * float64(barW)))
		filled = max(0, min(barW, filled))
		bar := styles.Selected.Render(strings.Repeat("█", filled)) +
			styles.Muted.Render(strings.Repeat("░", barW-filled))
		return fmt.Sprintf("[%s] %3.0f%%", bar, clamped)
	}

	segW := max(3, barW/5)
	pos := 0
	if barW > 0 {
		pos = tick % barW
	}
	var b strings.Builder
	for i := 0; i < barW; i++ {
		dist := (i - pos + barW) % barW
		if dist < segW {
			b.WriteString(styles.Accent.Render("█"))
		} else {
			b.WriteString(styles.Muted.Render("░"))
		}
	}
	return "[" + b.String() + "]"
}
