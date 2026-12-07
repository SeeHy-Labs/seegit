package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

// renderTopBar renders the 1-row top action bar containing the brand badge,
// active repository label and branch pill on the left, and the selection badge
// plus clickable Export and Settings buttons on the right.
func renderTopBar(
	screen Screen,
	repoURL string,
	ref string,
	selectedCount int,
	selectedBytes int64,
	hasSizes bool,
	hoverAction bool,
	width int,
	styles theme.Styles,
) string {
	return renderTopBarFull(
		screen,
		TabFiles,
		repoURL,
		ref,
		selectedCount,
		selectedBytes,
		hasSizes,
		hoverAction,
		false,
		false,
		"",
		width,
		styles,
	)
}

func renderTopBarFull(
	screen Screen,
	activeTab BrowseTab,
	repoURL string,
	ref string,
	selectedCount int,
	selectedBytes int64,
	hasSizes bool,
	hoverAction bool,
	hoverSettings bool,
	settingsOpen bool,
	updateAvailableVer string,
	width int,
	styles theme.Styles,
) string {
	if width <= 0 {
		return ""
	}

	brand := styles.HeaderBrand.Render(" ◆ SeeGit ")
	brandW := lipgloss.Width(brand)

	settingsBtn := renderSettingsButton(hoverSettings, settingsOpen, width, styles)
	rightParts := []string{settingsBtn}
	rightW := lipgloss.Width(settingsBtn)

	if screen == ScreenBrowse {
		var actionBtn string
		switch {
		case selectedCount == 0:
			actionBtn = styles.ActionButtonDisabled.Render(actionButtonLabel)
		case hoverAction:
			actionBtn = styles.ActionButtonHover.Render(actionButtonLabel)
		default:
			actionBtn = styles.ActionButton.Render(actionButtonLabel)
		}
		actionW := lipgloss.Width(actionBtn)
		if actionW+1+rightW <= width {
			rightParts = append([]string{actionBtn}, rightParts...)
			rightW += actionW + 1
		}
	}

	if screen == ScreenBrowse && selectedCount > 0 {
		badgeText := fmt.Sprintf("%d selected", selectedCount)
		if hasSizes && selectedBytes > 0 {
			badgeText += " · " + formatBytes(selectedBytes)
		}
		selBadge := styles.SelectionBadge.Render(badgeText)
		badgeW := lipgloss.Width(selBadge)
		// Keep enough room for brand + at least 1 space + badge + space + right controls.
		if brandW+1+badgeW+1+rightW <= width {
			rightParts = append([]string{selBadge}, rightParts...)
			rightW += badgeW + 1
		} else if width < BreakpointMediumMin {
			// On narrow terminals try compact count without byte size.
			compactBadge := styles.SelectionBadge.Render(fmt.Sprintf("%d sel", selectedCount))
			cbW := lipgloss.Width(compactBadge)
			if brandW+1+cbW+1+rightW <= width {
				rightParts = append([]string{compactBadge}, rightParts...)
				rightW += cbW + 1
			}
		}
	}

	if ver := strings.TrimSpace(updateAvailableVer); ver != "" {
		updateBadge := styles.Warning.Render("↑ " + truncateCell(ver, 16))
		updateW := lipgloss.Width(updateBadge)
		if brandW+1+updateW+1+rightW <= width {
			rightParts = append([]string{updateBadge}, rightParts...)
			rightW += updateW + 1
		}
	}

	right := strings.Join(rightParts, " ")
	rightW = lipgloss.Width(right)

	// Build left side within remaining budget.
	availLeft := width - rightW
	if rightW > 0 {
		availLeft-- // at least 1 space gap between left and right
	}
	if availLeft <= 0 {
		if rightW > width {
			right = settingsBtn
		}
		return styles.HeaderBar.
			Width(width).
			MaxWidth(width).
			MaxHeight(1).
			Render(right)
	}

	left := brand
	if lipgloss.Width(left) > availLeft {
		left = truncateCell("◆ SeeGit", availLeft)
	} else {
		if screen == ScreenBrowse {
			remTabs := availLeft - lipgloss.Width(left)
			fullTabs := renderTopBarTabs(activeTab, false, styles)
			compactTabs := renderTopBarTabs(activeTab, true, styles)
			if width >= BreakpointMediumMin && remTabs >= lipgloss.Width(fullTabs)+1 {
				left += " " + fullTabs
			} else if remTabs >= lipgloss.Width(compactTabs)+1 {
				left += " " + compactTabs
			}
		}

		if screen != ScreenOpen && strings.TrimSpace(repoURL) != "" {
			rem := availLeft - lipgloss.Width(left)
			branchPill := ""
			branchW := 0
			if trimmedRef := strings.TrimSpace(ref); trimmedRef != "" {
				branchPill = styles.BranchPill.Render("⎇ " + truncateCell(trimmedRef, 18))
				branchW = lipgloss.Width(branchPill)
			}

			label := repoLabel(repoURL)
			// Fit both repo label and branch pill if possible.
			if branchW > 0 && rem >= branchW+6 {
				labelMax := rem - branchW - 2 // spaces before label and before pill
				left += " " + truncateCell(label, labelMax) + " " + branchPill
			} else if rem >= 4 {
				left += " " + truncateCell(label, rem-1)
			}
		}
	}

	var line string
	if right == "" {
		line = left
	} else {
		gap := max(1, width-lipgloss.Width(left)-rightW)
		line = left + strings.Repeat(" ", gap) + right
	}

	return styles.HeaderBar.
		Width(width).
		MaxWidth(width).
		MaxHeight(1).
		Render(line)
}

func renderSettingsButton(hoverSettings, settingsOpen bool, width int, styles theme.Styles) string {
	var st lipgloss.Style
	switch {
	case hoverSettings:
		st = styles.ActionButtonHover
	case settingsOpen:
		st = styles.ActionButton
	default:
		st = styles.BranchPill
	}

	glyph := settingsButtonGlyph
	if lipgloss.Width(glyph) > settingsButtonWidth {
		glyph = truncateCell(glyph, settingsButtonWidth)
	}
	if width < settingsButtonWidth {
		return st.Padding(0, 0).Render(truncateCell(glyph, width))
	}

	padTotal := settingsButtonWidth - lipgloss.Width(glyph)
	padLeft := padTotal / 2
	padRight := padTotal - padLeft
	return st.Padding(0, padRight, 0, padLeft).Render(glyph)
}

func renderTopBarTabs(active BrowseTab, compact bool, styles theme.Styles) string {
	type tabDef struct {
		tab   BrowseTab
		full  string
		short string
	}
	defs := []tabDef{
		{TabFiles, "1:Files", "1:F"},
		{TabBranches, "2:Branches", "2:B"},
		{TabIssues, "3:Issues", "3:I"},
		{TabCommits, "4:Commits", "4:C"},
	}

	parts := make([]string, 0, len(defs))
	for _, d := range defs {
		label := d.full
		if compact {
			label = d.short
		}
		if d.tab == active {
			parts = append(parts, styles.SegmentActive.Render(label))
		} else {
			parts = append(parts, styles.Muted.Render(label))
		}
	}
	return strings.Join(parts, " ")
}
