package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

// RepoStatus represents the current operational state of a repository in the sidebar.
type RepoStatus int

const (
	StatusIdle RepoStatus = iota
	StatusBrowsing
	StatusFetching
	StatusDone
	StatusError
)

// String returns a human-readable label for RepoStatus.
func (s RepoStatus) String() string {
	switch s {
	case StatusBrowsing:
		return "browsing"
	case StatusFetching:
		return "fetching"
	case StatusDone:
		return "done"
	case StatusError:
		return "error"
	default:
		return "idle"
	}
}

// RepoItem represents a repository entry displayed in the sidebar.
type RepoItem struct {
	URL    string
	Ref    string
	Label  string
	Status RepoStatus
	Err    error
}

// DisplayLabel returns Label if set, otherwise a short label derived from URL.
func (r RepoItem) DisplayLabel() string {
	if strings.TrimSpace(r.Label) != "" {
		return r.Label
	}
	return repoLabel(r.URL)
}

func repoLabel(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "(empty)"
	}
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")

	// Strip scheme or SCP-style host prefix for readability.
	if idx := strings.Index(u, "://"); idx >= 0 {
		u = u[idx+3:]
		if slash := strings.Index(u, "/"); slash >= 0 {
			u = u[slash+1:]
		}
	} else if colon := strings.Index(u, ":"); colon >= 0 && strings.Contains(u[:colon], "@") {
		u = u[colon+1:]
	}

	u = strings.Trim(u, "/")
	parts := strings.Split(u, "/")
	if len(parts) >= 2 {
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	if len(parts) == 1 && parts[0] != "" {
		return parts[0]
	}
	return rawURL
}

func statusDot(status RepoStatus, styles theme.Styles) string {
	switch status {
	case StatusBrowsing:
		return styles.DotBrowsing.Render("●")
	case StatusFetching:
		return styles.DotFetching.Render("●")
	case StatusDone:
		return styles.DotDone.Render("●")
	case StatusError:
		return styles.Error.Render("●")
	default:
		return styles.DotIdle.Render("○")
	}
}

// renderSidebar renders either the expanded repository sidebar or the collapsed
// 5-column status-dot strip. Its header line aligns with Layout.SidebarToggle
// (Y = Sidebar.Y + 1) and its repo rows align with Layout.HitSidebarRow
// (starting at Y = Sidebar.Y + 2).
func renderSidebar(items []RepoItem, activeIdx int, collapsed bool, focused bool, width, height int, styles theme.Styles) string {
	return renderSidebarWithHover(items, activeIdx, -1, false, collapsed, focused, width, height, styles)
}

func renderSidebarWithHover(
	items []RepoItem,
	activeIdx int,
	hoverIdx int,
	hoverOpen bool,
	collapsed bool,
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

	lines := make([]string, 0, innerH)

	// Header row (aligns with SidebarToggle at Y = Sidebar.Y + 1).
	if collapsed {
		glyph := "»"
		if innerW >= 3 {
			glyph = " » "
		}
		lines = append(lines, titleStyle.Render(truncateCell(glyph, innerW)))
	} else {
		toggleGlyph := "«"
		title := titleStyle.Render("Repos")
		gap := max(1, innerW-lipgloss.Width(title)-lipgloss.Width(toggleGlyph))
		header := title + strings.Repeat(" ", gap) + styles.Muted.Render(toggleGlyph)
		lines = append(lines, header)
	}

	showOpenBtn := width >= 3 && innerH >= 2
	maxRows := max(0, innerH-1)
	if showOpenBtn {
		maxRows = max(0, innerH-2)
	}

	if len(items) == 0 {
		if !collapsed && maxRows > 0 {
			lines = append(lines, styles.Muted.Render(truncateCell("No repos yet", innerW)))
		}
	} else {
		for i := 0; i < len(items) && i < maxRows; i++ {
			item := items[i]
			dot := statusDot(item.Status, styles)
			if collapsed {
				cell := " " + dot
				if innerW < 2 {
					cell = dot
				}
				switch {
				case i == activeIdx:
					cell = styles.Cursor.Render(padRightCell(cell, innerW))
				case i == hoverIdx:
					cell = styles.RowHover.Render(padRightCell(cell, innerW))
				}
				lines = append(lines, cell)
				continue
			}

			labelMax := max(1, innerW-2)
			label := truncateCell(item.DisplayLabel(), labelMax)
			switch {
			case i == activeIdx:
				rowText := dot + " " + label
				lines = append(lines, styles.Cursor.Render(padRightCell(rowText, innerW)))
			case i == hoverIdx:
				rowText := dot + " " + label
				lines = append(lines, styles.RowHover.Render(padRightCell(rowText, innerW)))
			default:
				lines = append(lines, dot+" "+label)
			}
		}
	}

	targetLines := innerH
	if showOpenBtn {
		targetLines = innerH - 1
	}
	for len(lines) < targetLines {
		lines = append(lines, "")
	}
	if len(lines) > targetLines {
		lines = lines[:targetLines]
	}

	if showOpenBtn {
		btnText := "+ Open"
		if collapsed {
			btnText = "+"
		}
		btnStyle := styles.Badge
		if hoverOpen {
			btnStyle = styles.ActionButtonHover
		}
		// Render button cleanly within innerW without overflowing.
		btn := btnStyle.
			Padding(0, 0).
			Width(innerW).
			MaxWidth(innerW).
			Align(lipgloss.Center).
			Render(truncateCell(btnText, innerW))
		lines = append(lines, btn)
	}

	content := strings.Join(lines, "\n")
	return paneStyle.
		Width(width).
		Height(height).
		MaxWidth(width).
		MaxHeight(height).
		Render(content)
}

func truncateCell(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxW {
		return s
	}
	runes := []rune(s)
	if maxW == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range runes {
		rw := lipgloss.Width(string(r))
		if w+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

func padRightCell(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}
