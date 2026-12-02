package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

const localRepoGraphNote = "Run `seegit` inside a local Git repo to see the full commit graph, ahead/behind status, and worktrees."

type branchesViewState struct {
	overview     *engine.RepoOverview
	remoteRefs   []string
	localRepoDir string
	currentURL   string
	currentRef   string
	loading      bool
	err          error
	focusGraph   bool
	branchCursor int
	graphCursor  int
	spinnerView  string
}

func renderBranchesTab(st branchesViewState, width, height int, styles theme.Styles) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	if width >= BreakpointMediumMin {
		leftW := max(28, min(46, width*40/100))
		if width-leftW < 30 {
			leftW = max(20, width-30)
		}
		rightW := width - leftW
		leftPane := renderBranchesLeftPane(st, leftW, height, styles)
		rightPane := renderCommitGraphPane(st, rightW, height, styles)
		return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
	}

	// Narrow (< 80 cols): stacked view (or focused pane only when height is very small).
	if height < 8 {
		if st.focusGraph {
			return renderCommitGraphPane(st, width, height, styles)
		}
		return renderBranchesLeftPane(st, width, height, styles)
	}

	topH := max(4, height/2)
	bottomH := height - topH
	topPane := renderBranchesLeftPane(st, width, topH, styles)
	bottomPane := renderCommitGraphPane(st, width, bottomH, styles)
	return lipgloss.JoinVertical(lipgloss.Left, topPane, bottomPane)
}

func renderBranchesLeftPane(st branchesViewState, width, height int, styles theme.Styles) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	focused := !st.focusGraph
	paneStyle := styles.Pane
	titleStyle := styles.Title
	if focused {
		paneStyle = styles.PaneFocused
		titleStyle = styles.TitleFocused
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	lines := make([]string, 0, innerH)
	lines = append(lines, renderBranchesHeader(st, innerW, titleStyle, styles))

	bodyRows := max(0, innerH-1)
	if bodyRows > 0 {
		switch {
		case st.loading:
			loadingText := strings.TrimSpace(st.spinnerView)
			if loadingText != "" {
				loadingText += " "
			}
			loadingText += "Loading branches..."
			lines = append(lines, styles.Warning.Render(truncateCell(loadingText, innerW)))
		case st.err != nil:
			lines = append(lines, styles.Error.Render(truncateCell("Error: "+st.err.Error(), innerW)))
		case st.localRepoDir != "" && st.overview != nil && st.overview.IsLocal:
			lines = append(lines, renderLocalBranchesBody(st, innerW, bodyRows, focused, styles)...)
		default:
			lines = append(lines, renderRemoteRefsBody(st, innerW, bodyRows, focused, styles)...)
		}
	}

	return finishPane(paneStyle, lines, width, height, innerH)
}

func renderBranchesHeader(st branchesViewState, innerW int, titleStyle lipgloss.Style, styles theme.Styles) string {
	if st.localRepoDir != "" {
		rootLabel := filepath.Base(strings.TrimSpace(st.localRepoDir))
		if st.overview != nil && strings.TrimSpace(st.overview.RootPath) != "" {
			rootLabel = filepath.Base(strings.TrimSpace(st.overview.RootPath))
		}
		if rootLabel == "" || rootLabel == "." || rootLabel == string(filepath.Separator) {
			rootLabel = "local"
		}

		badge := ""
		if st.overview != nil && st.overview.IsLocal {
			if st.overview.DirtyCount > 0 {
				badge = styles.Warning.Render(fmt.Sprintf("%d modified", st.overview.DirtyCount))
			} else {
				badge = styles.Success.Render("clean")
			}
		}

		titlePrefix := "Branches · " + rootLabel
		if badge == "" {
			return titleStyle.Render(truncateCell(titlePrefix, innerW))
		}
		badgeW := lipgloss.Width(badge)
		if badgeW+2 >= innerW {
			return titleStyle.Render(truncateCell(titlePrefix, innerW))
		}
		titlePart := titleStyle.Render(truncateCell(titlePrefix, innerW-badgeW-1))
		gap := max(1, innerW-lipgloss.Width(titlePart)-badgeW)
		return titlePart + strings.Repeat(" ", gap) + badge
	}

	header := "Remote Refs"
	if strings.TrimSpace(st.currentURL) != "" {
		header += " · " + repoLabel(st.currentURL)
	}
	return titleStyle.Render(truncateCell(header, innerW))
}

func renderLocalBranchesBody(st branchesViewState, innerW, bodyRows int, focused bool, styles theme.Styles) []string {
	branches := st.overview.Branches
	if len(branches) == 0 {
		return []string{styles.Muted.Render(truncateCell("No branches found", innerW))}
	}

	// Reserve compact Worktrees footer when > 1 worktree exists and vertical space allows.
	var worktreeLines []string
	if len(st.overview.Worktrees) > 1 && bodyRows >= 4 {
		maxWT := min(len(st.overview.Worktrees), 3)
		for maxWT > 0 && bodyRows-(1+maxWT) < 2 {
			maxWT--
		}
		if maxWT > 0 {
			worktreeLines = append(worktreeLines, styles.Title.Render(truncateCell(fmt.Sprintf("Worktrees (%d)", len(st.overview.Worktrees)), innerW)))
			for i := 0; i < maxWT; i++ {
				wt := st.overview.Worktrees[i]
				label := filepath.Base(wt.Path)
				if label == "" {
					label = wt.Path
				}
				branchName := wt.Branch
				if branchName == "" {
					branchName = "detached"
				}
				row := fmt.Sprintf("  %s · %s", branchName, label)
				if wt.IsMain {
					row += " [main]"
				}
				worktreeLines = append(worktreeLines, styles.Muted.Render(truncateCell(row, innerW)))
			}
		}
	}

	listRows := max(1, bodyRows-len(worktreeLines))
	total := len(branches)
	cursor := clampIndex(st.branchCursor, total)
	start, end := scrollWindow(cursor, total, listRows)

	showScrollbar := total > listRows && innerW >= 6
	rowW := innerW
	if showScrollbar {
		rowW = innerW - 1
	}
	thumbTop, thumbH := scrollbarMetrics(start, total, listRows)

	lines := make([]string, 0, bodyRows)
	for i := start; i < end; i++ {
		visIdx := i - start
		line := formatBranchRow(branches[i], rowW, focused && i == cursor, styles)
		if showScrollbar {
			barGlyph := styles.ScrollbarTrack.Render("│")
			if visIdx >= thumbTop && visIdx < thumbTop+thumbH {
				barGlyph = styles.ScrollbarThumb.Render("┃")
			}
			line = padRightCell(line, rowW) + barGlyph
		}
		lines = append(lines, line)
	}

	if len(worktreeLines) > 0 {
		for len(lines) < listRows {
			lines = append(lines, "")
		}
		lines = append(lines, worktreeLines...)
	}

	return lines
}

func formatBranchRow(b engine.BranchInfo, maxW int, isCursor bool, styles theme.Styles) string {
	prefix := "  "
	if b.IsCurrent {
		prefix = "* "
	}

	var plainBadges []string
	if b.Ahead > 0 {
		plainBadges = append(plainBadges, fmt.Sprintf("↑%d", b.Ahead))
	}
	if b.Behind > 0 {
		plainBadges = append(plainBadges, fmt.Sprintf("↓%d", b.Behind))
	}
	if b.Merged && !b.IsCurrent {
		plainBadges = append(plainBadges, "[merged]")
	}
	if b.IsRemote {
		plainBadges = append(plainBadges, "[remote]")
	}

	if isCursor {
		plain := prefix + b.Name
		if len(plainBadges) > 0 {
			plain += " " + strings.Join(plainBadges, " ")
		}
		return styles.Cursor.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}

	var styledBadges []string
	if b.Ahead > 0 {
		styledBadges = append(styledBadges, styles.Accent.Render(fmt.Sprintf("↑%d", b.Ahead)))
	}
	if b.Behind > 0 {
		styledBadges = append(styledBadges, styles.Warning.Render(fmt.Sprintf("↓%d", b.Behind)))
	}
	if b.Merged && !b.IsCurrent {
		styledBadges = append(styledBadges, styles.Muted.Render("[merged]"))
	}
	if b.IsRemote {
		styledBadges = append(styledBadges, styles.Muted.Render("[remote]"))
	}

	badgesStr := strings.Join(styledBadges, " ")
	badgesW := lipgloss.Width(badgesStr)

	nameText := prefix + b.Name
	if badgesW > 0 && badgesW+4 < maxW {
		nameAvail := maxW - badgesW - 1
		truncated := truncateCell(nameText, nameAvail)
		styledName := styleBranchName(truncated, b, styles)
		return styledName + " " + badgesStr
	}

	return styleBranchName(truncateCell(nameText, maxW), b, styles)
}

func styleBranchName(text string, b engine.BranchInfo, styles theme.Styles) string {
	switch {
	case b.IsCurrent:
		return styles.Success.Render(text)
	case b.IsRemote:
		return styles.Muted.Render(text)
	default:
		return text
	}
}

func renderRemoteRefsBody(st branchesViewState, innerW, bodyRows int, focused bool, styles theme.Styles) []string {
	lines := make([]string, 0, bodyRows)
	if len(st.remoteRefs) == 0 {
		for _, wrapped := range wrapCellText(localRepoGraphNote, innerW) {
			lines = append(lines, styles.Muted.Render(wrapped))
		}
		if len(lines) < bodyRows {
			lines = append(lines, "")
		}
		if len(lines) < bodyRows {
			lines = append(lines, styles.Muted.Render(truncateCell("No remote refs loaded.", innerW)))
		}
		return lines
	}

	total := len(st.remoteRefs)
	cursor := clampIndex(st.branchCursor, total)
	start, end := scrollWindow(cursor, total, bodyRows)

	showScrollbar := total > bodyRows && innerW >= 6
	rowW := innerW
	if showScrollbar {
		rowW = innerW - 1
	}
	thumbTop, thumbH := scrollbarMetrics(start, total, bodyRows)

	for i := start; i < end; i++ {
		visIdx := i - start
		ref := st.remoteRefs[i]
		isCurrent := st.currentRef != "" && ref == st.currentRef
		prefix := "  "
		if isCurrent {
			prefix = "* "
		}
		var line string
		if focused && i == cursor {
			line = styles.Cursor.Render(padRightCell(truncateCell(prefix+ref, rowW), rowW))
		} else if isCurrent {
			line = styles.Success.Render(truncateCell(prefix+ref, rowW))
		} else {
			line = truncateCell(prefix+ref, rowW)
		}
		if showScrollbar {
			barGlyph := styles.ScrollbarTrack.Render("│")
			if visIdx >= thumbTop && visIdx < thumbTop+thumbH {
				barGlyph = styles.ScrollbarThumb.Render("┃")
			}
			line = padRightCell(line, rowW) + barGlyph
		}
		lines = append(lines, line)
	}

	return lines
}

func renderCommitGraphPane(st branchesViewState, width, height int, styles theme.Styles) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	focused := st.focusGraph
	paneStyle := styles.Pane
	titleStyle := styles.Title
	if focused {
		paneStyle = styles.PaneFocused
		titleStyle = styles.TitleFocused
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	header := "Commit Graph"
	if st.overview != nil && len(st.overview.Commits) > 0 {
		header = fmt.Sprintf("Commit Graph (%d)", len(st.overview.Commits))
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, titleStyle.Render(truncateCell(header, innerW)))

	bodyRows := max(0, innerH-1)
	if bodyRows > 0 {
		switch {
		case st.localRepoDir == "":
			for _, wrapped := range wrapCellText(localRepoGraphNote, innerW) {
				if len(lines) >= innerH {
					break
				}
				lines = append(lines, styles.Muted.Render(wrapped))
			}
		case st.loading:
			loadingText := strings.TrimSpace(st.spinnerView)
			if loadingText != "" {
				loadingText += " "
			}
			loadingText += "Loading commit graph..."
			lines = append(lines, styles.Warning.Render(truncateCell(loadingText, innerW)))
		case st.err != nil:
			lines = append(lines, styles.Error.Render(truncateCell("Error: "+st.err.Error(), innerW)))
		case st.overview == nil || len(st.overview.Commits) == 0:
			lines = append(lines, styles.Muted.Render(truncateCell("No commits to display", innerW)))
		default:
			commits := st.overview.Commits
			total := len(commits)
			cursor := clampIndex(st.graphCursor, total)
			start, end := scrollWindow(cursor, total, bodyRows)

			showScrollbar := total > bodyRows && innerW >= 6
			rowW := innerW
			if showScrollbar {
				rowW = innerW - 1
			}
			thumbTop, thumbH := scrollbarMetrics(start, total, bodyRows)

			for i := start; i < end; i++ {
				visIdx := i - start
				line := formatCommitRow(commits[i], rowW, focused && i == cursor, styles)
				if showScrollbar {
					barGlyph := styles.ScrollbarTrack.Render("│")
					if visIdx >= thumbTop && visIdx < thumbTop+thumbH {
						barGlyph = styles.ScrollbarThumb.Render("┃")
					}
					line = padRightCell(line, rowW) + barGlyph
				}
				lines = append(lines, line)
			}
		}
	}

	return finishPane(paneStyle, lines, width, height, innerH)
}

func formatCommitRow(node engine.CommitNode, maxW int, isCursor bool, styles theme.Styles) string {
	if maxW <= 0 {
		return ""
	}

	if node.ShortHash == "" {
		if isCursor {
			return styles.Cursor.Render(padRightCell(truncateCell(node.Graph, maxW), maxW))
		}
		return styles.TitleFocused.Render(truncateCell(node.Graph, maxW))
	}

	if isCursor {
		var parts []string
		if node.Graph != "" {
			parts = append(parts, strings.TrimRight(node.Graph, " "))
		}
		parts = append(parts, node.ShortHash)
		if len(node.Refs) > 0 {
			parts = append(parts, "["+strings.Join(node.Refs, ", ")+"]")
		}
		if node.Subject != "" {
			parts = append(parts, node.Subject)
		}
		meta := formatCommitMeta(node.Author, node.Date)
		if meta != "" {
			parts = append(parts, "· "+meta)
		}
		plain := strings.Join(parts, " ")
		return styles.Cursor.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}

	var b strings.Builder
	used := 0

	appendStyled := func(styled string) bool {
		w := lipgloss.Width(styled)
		if used+w > maxW {
			return false
		}
		b.WriteString(styled)
		used += w
		return true
	}

	if node.Graph != "" {
		graphRaw := strings.TrimRight(node.Graph, " ") + " "
		if lipgloss.Width(graphRaw) > maxW {
			return styles.Accent.Render(truncateCell(graphRaw, maxW))
		}
		appendStyled(styleGraphPrefix(graphRaw, styles))
	}

	hashStyled := styles.Warning.Render(node.ShortHash)
	if !appendStyled(hashStyled) {
		return b.String()
	}

	for _, ref := range node.Refs {
		if used+3 >= maxW {
			break
		}
		refLabel := truncateCell(ref, max(4, maxW-used-3))
		pill := styles.Success.Render("[" + refLabel + "]")
		if strings.HasPrefix(ref, "origin/") {
			pill = styles.TitleFocused.Render("[" + refLabel + "]")
		}
		if used+1+lipgloss.Width(pill) > maxW {
			break
		}
		b.WriteByte(' ')
		used++
		appendStyled(pill)
	}

	meta := formatCommitMeta(node.Author, node.Date)
	metaStyled := ""
	metaW := 0
	if meta != "" {
		metaStyled = styles.Muted.Render(" · " + meta)
		metaW = lipgloss.Width(metaStyled)
	}

	rem := maxW - used
	if rem > 1 && node.Subject != "" {
		b.WriteByte(' ')
		used++
		rem--

		// Reserve space for author/date suffix when there is enough room for a readable subject.
		if metaW > 0 && rem-metaW >= 16 {
			subj := truncateCell(node.Subject, rem-metaW)
			b.WriteString(subj)
			b.WriteString(metaStyled)
		} else {
			b.WriteString(truncateCell(node.Subject, rem))
		}
	} else if metaW > 0 && rem >= metaW {
		b.WriteString(metaStyled)
	}

	return b.String()
}

func styleGraphPrefix(graph string, styles theme.Styles) string {
	var b strings.Builder
	for _, r := range graph {
		switch r {
		case '●':
			b.WriteString(styles.Accent.Render("●"))
		case '│', '╱', '╲':
			b.WriteString(styles.TitleFocused.Render(string(r)))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func formatCommitMeta(author, date string) string {
	a := strings.TrimSpace(author)
	d := strings.TrimSpace(date)
	switch {
	case a != "" && d != "":
		return a + ", " + d
	case a != "":
		return a
	case d != "":
		return d
	default:
		return ""
	}
}

func finishPane(paneStyle lipgloss.Style, lines []string, width, height, innerH int) string {
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return paneStyle.
		Width(width).
		Height(height).
		MaxWidth(width).
		MaxHeight(height).
		Render(strings.Join(lines, "\n"))
}

func clampIndex(idx, total int) int {
	if total <= 0 || idx < 0 {
		return 0
	}
	if idx >= total {
		return total - 1
	}
	return idx
}

func scrollWindow(cursor, total, visible int) (start, end int) {
	if total <= 0 || visible <= 0 {
		return 0, 0
	}
	if total <= visible {
		return 0, total
	}
	start = 0
	if cursor >= visible {
		start = cursor - visible + 1
	}
	if start+visible > total {
		start = total - visible
	}
	if start < 0 {
		start = 0
	}
	return start, min(total, start+visible)
}

func scrollbarMetrics(offset, total, visible int) (thumbTop, thumbH int) {
	if total <= visible || visible <= 0 {
		return 0, 0
	}
	thumbH = max(1, (visible*visible)/total)
	maxOffset := total - visible
	if maxOffset > 0 && visible > thumbH {
		thumbTop = (offset * (visible - thumbH)) / maxOffset
	}
	return thumbTop, thumbH
}

func wrapCellText(text string, maxW int) []string {
	if maxW <= 0 {
		return nil
	}
	var out []string
	for para := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(para)
		if trimmed == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(trimmed)
		cur := ""
		for _, w := range words {
			if cur == "" {
				if lipgloss.Width(w) > maxW {
					out = append(out, truncateCell(w, maxW))
				} else {
					cur = w
				}
				continue
			}
			candidate := cur + " " + w
			if lipgloss.Width(candidate) <= maxW {
				cur = candidate
			} else {
				out = append(out, cur)
				if lipgloss.Width(w) > maxW {
					out = append(out, truncateCell(w, maxW))
					cur = ""
				} else {
					cur = w
				}
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}
