package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

func themePillText(themeName string) string {
	name := strings.TrimSpace(themeName)
	if name == "" {
		name = theme.Default().Name
	}
	return " " + name + " "
}

func themePillWidth(themeName string) int {
	return lipgloss.Width(themePillText(themeName))
}

// renderStatusBar renders the 1-row bottom status bar containing the active
// mode pill, contextual key hints, and right-aligned clickable theme name.
func renderStatusBar(screen Screen, hints string, themeName string, width int, styles theme.Styles) string {
	return renderStatusBarWithToast(screen, hints, themeName, "", width, styles)
}

func renderStatusBarWithToast(screen Screen, hints string, themeName string, toast string, width int, styles theme.Styles) string {
	if width <= 0 {
		return ""
	}

	pill := styles.ModePill.Render(screen.PillLabel())
	themeLabel := styles.Accent.Render(themePillText(themeName))

	left := pill
	if trimmedToast := strings.TrimSpace(toast); trimmedToast != "" {
		toastPill := styles.Toast.Render(trimmedToast)
		if lipgloss.Width(left)+1+lipgloss.Width(toastPill)+1+lipgloss.Width(themeLabel) <= width {
			left += " " + toastPill
		}
	}

	leftW := lipgloss.Width(left)
	themeW := lipgloss.Width(themeLabel)

	if leftW+themeW >= width {
		combined := truncateCell(left+" "+themeLabel, width)
		return styles.StatusBar.Width(width).MaxWidth(width).MaxHeight(1).Render(combined)
	}

	availHints := width - leftW - themeW - 2
	if availHints > 0 && strings.TrimSpace(hints) != "" {
		left += " " + styles.KeyHint.Render(truncateCell(hints, availHints))
	}

	gap := max(1, width-lipgloss.Width(left)-themeW)
	line := left + strings.Repeat(" ", gap) + themeLabel

	return styles.StatusBar.
		Width(width).
		MaxWidth(width).
		MaxHeight(1).
		Render(line)
}
