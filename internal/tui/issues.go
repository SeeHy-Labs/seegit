package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

type issueFilter int

const (
	issueFilterAll issueFilter = iota
	issueFilterIssues
	issueFilterPRs
)

func (f issueFilter) Next() issueFilter {
	return (f + 1) % 3
}

func (f issueFilter) Label() string {
	switch f {
	case issueFilterIssues:
		return "Issues"
	case issueFilterPRs:
		return "PRs"
	default:
		return "All"
	}
}

type issueState int

const (
	issueStateOpen issueState = iota
	issueStateClosed
	issueStateAll
)

func (s issueState) Next() issueState {
	return (s + 1) % 3
}

func (s issueState) APIValue() string {
	switch s {
	case issueStateClosed:
		return "closed"
	case issueStateAll:
		return "all"
	default:
		return "open"
	}
}

func (s issueState) Label() string {
	switch s {
	case issueStateClosed:
		return "Closed"
	case issueStateAll:
		return "All"
	default:
		return "Open"
	}
}

type issuesViewState struct {
	items        []providers.IssueItem
	filter       issueFilter
	filterQuery  string
	filtering    bool
	state        issueState
	cursor       int
	detailScroll int
	loading      bool
	unsupported  bool
	err          error
	currentURL   string
	spinnerView  string
}

func filterIssues(items []providers.IssueItem, filter issueFilter, query string) []providers.IssueItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if (filter == issueFilterAll && q == "") || len(items) == 0 {
		return items
	}
	out := make([]providers.IssueItem, 0, len(items))
	for _, it := range items {
		switch filter {
		case issueFilterIssues:
			if it.IsPR {
				continue
			}
		case issueFilterPRs:
			if !it.IsPR {
				continue
			}
		}
		if q != "" && !matchesIssueQuery(it, q) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func matchesIssueQuery(it providers.IssueItem, lowerQuery string) bool {
	if strings.Contains(fmt.Sprintf("#%d", it.Number), lowerQuery) {
		return true
	}
	if strings.Contains(strings.ToLower(it.Title), lowerQuery) {
		return true
	}
	if it.Author != "" && strings.Contains("@"+strings.ToLower(it.Author), lowerQuery) {
		return true
	}
	for _, lbl := range it.Labels {
		if strings.Contains(strings.ToLower(lbl), lowerQuery) {
			return true
		}
	}
	return false
}

func issuesPaneWidths(width int) (listW, detailW int) {
	listW = max(36, width*48/100)
	if width-listW < 30 {
		listW = max(24, width-30)
	}
	detailW = width - listW
	return listW, detailW
}

func renderIssuesTab(st issuesViewState, width, height int, styles theme.Styles) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	filtered := filterIssues(st.items, st.filter, st.filterQuery)
	cursor := clampIndex(st.cursor, len(filtered))

	if width < BreakpointMediumMin {
		return renderIssuesListPane(st, filtered, cursor, width, height, styles)
	}

	listW, detailW := issuesPaneWidths(width)

	var selected *providers.IssueItem
	if len(filtered) > 0 && cursor >= 0 && cursor < len(filtered) {
		item := filtered[cursor]
		selected = &item
	}

	listPane := renderIssuesListPane(st, filtered, cursor, listW, height, styles)
	detailPane := renderIssueDetailPane(selected, st.detailScroll, st.loading, st.unsupported, st.err, detailW, height, styles)
	return lipgloss.JoinHorizontal(lipgloss.Top, listPane, detailPane)
}

func renderIssuesListPane(
	st issuesViewState,
	filtered []providers.IssueItem,
	cursor int,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	header := "Issues & PRs"
	switch {
	case st.filtering:
		if !st.loading && st.err == nil && !st.unsupported {
			header = fmt.Sprintf("Filter: /%s▌ (%d/%d)", st.filterQuery, len(filtered), len(st.items))
		} else {
			header = fmt.Sprintf("Filter: /%s▌", st.filterQuery)
		}
	case !st.loading && st.err == nil && !st.unsupported:
		if q := strings.TrimSpace(st.filterQuery); q != "" {
			header = fmt.Sprintf("Issues & PRs (%d/%d) [/%s]", len(filtered), len(st.items), q)
		} else {
			header = fmt.Sprintf("Issues & PRs (%d)", len(filtered))
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, styles.TitleFocused.Render(truncateCell(header, innerW)))

	if innerH >= 2 {
		lines = append(lines, renderIssueFilterBar(st.filter, st.state, innerW, styles))
	}

	bodyRows := max(0, innerH-len(lines))
	if bodyRows > 0 {
		switch {
		case st.loading:
			loadingText := strings.TrimSpace(st.spinnerView)
			if loadingText != "" {
				loadingText += " "
			}
			loadingText += "Loading issues & pull requests..."
			lines = append(lines, styles.Warning.Render(truncateCell(loadingText, innerW)))
		case st.err != nil:
			lines = append(lines, styles.Error.Render(truncateCell("Error: "+st.err.Error(), innerW)))
		case st.unsupported:
			note := "Issues & PRs are supported for GitHub and GitLab repositories."
			for _, w := range wrapCellText(note, innerW) {
				if len(lines) >= innerH {
					break
				}
				lines = append(lines, styles.Muted.Render(w))
			}
		case len(filtered) == 0:
			emptyMsg := emptyIssuesMessage(st.filter, st.state, st.filterQuery)
			lines = append(lines, styles.Muted.Render(truncateCell(emptyMsg, innerW)))
		default:
			total := len(filtered)
			start, end := scrollWindow(cursor, total, bodyRows)

			showScrollbar := total > bodyRows && innerW >= 6
			rowW := innerW
			if showScrollbar {
				rowW = innerW - 1
			}
			thumbTop, thumbH := scrollbarMetrics(start, total, bodyRows)

			for i := start; i < end; i++ {
				visIdx := i - start
				line := formatIssueRow(filtered[i], rowW, i == cursor, styles)
				if showScrollbar {
					line = withScrollbar(line, visIdx, rowW, thumbTop, thumbH, styles)
				}
				lines = append(lines, line)
			}
		}
	}

	return finishPane(styles.PaneFocused, lines, width, height, innerH)
}

func emptyIssuesMessage(filter issueFilter, state issueState, query string) string {
	stateWord := ""
	switch state {
	case issueStateOpen:
		stateWord = "open "
	case issueStateClosed:
		stateWord = "closed "
	}
	q := strings.TrimSpace(query)
	switch filter {
	case issueFilterIssues:
		if q != "" {
			return fmt.Sprintf("No %sissues match %q.", stateWord, q)
		}
		return fmt.Sprintf("No %sissues match this filter.", stateWord)
	case issueFilterPRs:
		if q != "" {
			return fmt.Sprintf("No %spull requests match %q.", stateWord, q)
		}
		return fmt.Sprintf("No %spull requests match this filter.", stateWord)
	default:
		if q != "" {
			return fmt.Sprintf("No %sissues or pull requests match %q.", stateWord, q)
		}
		return fmt.Sprintf("No %sissues or pull requests.", stateWord)
	}
}

func renderIssueFilterBar(active issueFilter, state issueState, maxW int, styles theme.Styles) string {
	type seg struct {
		filter issueFilter
		text   string
	}
	segs := []seg{
		{issueFilterAll, "[All]"},
		{issueFilterIssues, "[Issues]"},
		{issueFilterPRs, "[PRs]"},
	}

	var parts []string
	for _, s := range segs {
		if s.filter == active {
			parts = append(parts, styles.SegmentActive.Render(s.text))
		} else {
			parts = append(parts, styles.Muted.Render(s.text))
		}
	}
	bar := strings.Join(parts, " ")

	var stateBadgeStyled string
	switch state {
	case issueStateClosed:
		stateBadgeStyled = styles.Warning.Render("[" + state.Label() + "]")
	case issueStateAll:
		stateBadgeStyled = styles.Accent.Render("[" + state.Label() + "]")
	default:
		stateBadgeStyled = styles.Success.Render("[" + state.Label() + "]")
	}
	stateFull := styles.Muted.Render("State:") + " " + stateBadgeStyled

	barW := lipgloss.Width(bar)
	stateFullW := lipgloss.Width(stateFull)
	if barW+2+stateFullW <= maxW {
		gap := maxW - barW - stateFullW
		return bar + strings.Repeat(" ", gap) + stateFull
	}
	stateShortW := lipgloss.Width(stateBadgeStyled)
	if barW+1+stateShortW <= maxW {
		gap := maxW - barW - stateShortW
		return bar + strings.Repeat(" ", gap) + stateBadgeStyled
	}
	if barW <= maxW {
		return bar
	}
	// Compact fallback for narrow panes.
	plain := fmt.Sprintf("Filter:%s · State:%s", active.Label(), state.Label())
	return styles.Accent.Render(truncateCell(plain, maxW))
}

func issueBadgeText(it providers.IssueItem) string {
	if it.IsPR {
		if it.Draft {
			return "[DRAFT]"
		}
		return "[PR]"
	}
	return "[ISSUE]"
}

func formatIssueRow(it providers.IssueItem, maxW int, isCursor bool, styles theme.Styles) string {
	if maxW <= 0 {
		return ""
	}

	numStr := fmt.Sprintf("#%d", it.Number)
	badgeText := issueBadgeText(it)

	var labelParts []string
	for i, lbl := range it.Labels {
		if i >= 2 {
			break
		}
		labelParts = append(labelParts, "["+lbl+"]")
	}
	commentPlain := ""
	if it.Comments > 0 {
		commentPlain = fmt.Sprintf("(%d)", it.Comments)
	}

	if isCursor {
		plain := numStr + " " + badgeText + " " + it.Title
		if len(labelParts) > 0 {
			plain += " " + strings.Join(labelParts, " ")
		}
		if commentPlain != "" {
			plain += " " + commentPlain
		}
		return styles.Cursor.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}

	var badgeStyled string
	switch badgeText {
	case "[DRAFT]":
		badgeStyled = styles.Warning.Render(badgeText)
	case "[PR]":
		badgeStyled = styles.Accent.Render(badgeText)
	default:
		badgeStyled = styles.Success.Render(badgeText)
	}

	prefix := styles.Muted.Render(numStr) + " " + badgeStyled + " "
	prefixW := lipgloss.Width(prefix)
	if prefixW >= maxW {
		return truncateCell(numStr+" "+badgeText, maxW)
	}

	// Build optional trailing metadata (labels + comment count) if there is enough room.
	var suffixParts []string
	for _, lp := range labelParts {
		suffixParts = append(suffixParts, styles.Muted.Render(lp))
	}
	if commentPlain != "" {
		suffixParts = append(suffixParts, styles.Muted.Render(commentPlain))
	}
	suffix := ""
	suffixW := 0
	if len(suffixParts) > 0 {
		suffix = " " + strings.Join(suffixParts, " ")
		suffixW = lipgloss.Width(suffix)
	}

	rem := maxW - prefixW
	if suffixW > 0 && rem-suffixW >= 12 {
		return prefix + truncateCell(it.Title, rem-suffixW) + suffix
	}
	return prefix + truncateCell(it.Title, rem)
}

func buildIssueDetailMetaLines(item providers.IssueItem, innerW, maxMetaLines int, styles theme.Styles) []string {
	var lines []string
	// Full title (up to 2 wrapped lines).
	titleWrapped := wrapCellText(item.Title, innerW)
	for i, tl := range titleWrapped {
		if i >= 2 || len(lines) >= maxMetaLines {
			break
		}
		lines = append(lines, styles.TitleFocused.Render(truncateCell(tl, innerW)))
	}

	// State, author, created date, comments.
	if len(lines) < maxMetaLines {
		lines = append(lines, formatIssueMetaLine(item, innerW, styles))
	}

	// Labels.
	if len(item.Labels) > 0 && len(lines) < maxMetaLines {
		var lbls []string
		for _, l := range item.Labels {
			lbls = append(lbls, "["+l+"]")
		}
		lines = append(lines, styles.Accent.Render(truncateCell("Labels: "+strings.Join(lbls, " "), innerW)))
	}

	// PR head branch badge.
	if item.IsPR && strings.TrimSpace(item.HeadBranch) != "" && len(lines) < maxMetaLines {
		branchBadge := styles.BranchPill.Render("⎇ " + truncateCell(item.HeadBranch, max(8, innerW-6)))
		hint := styles.Muted.Render(" Enter: browse")
		if lipgloss.Width(branchBadge)+lipgloss.Width(hint) <= innerW {
			lines = append(lines, branchBadge+hint)
		} else {
			lines = append(lines, branchBadge)
		}
	}

	// URL line.
	if strings.TrimSpace(item.URL) != "" && len(lines) < maxMetaLines {
		lines = append(lines, styles.Muted.Render(truncateCell(item.URL, innerW)))
	}

	// Divider before body.
	if len(lines) < maxMetaLines {
		lines = append(lines, "")
	}
	return lines
}

func renderIssueBodyLines(bodyText string, width int, styles theme.Styles) []string {
	lines := renderMarkdownLines(bodyText, width, styles)
	if len(lines) > 0 {
		return lines
	}
	clean := strings.TrimSpace(sanitizeMarkdownInput(bodyText))
	if clean == "" {
		return nil
	}
	return wrapCellText(clean, width)
}

func issueDetailBodyLayout(item providers.IssueItem, innerW, innerH int, styles theme.Styles) (metaLines []string, bodyLines []string, bodyAvail int, showScrollbar bool) {
	maxMeta := max(0, innerH-1)
	metaLines = buildIssueDetailMetaLines(item, innerW, maxMeta, styles)
	bodyAvail = max(0, innerH-1-len(metaLines))
	bodyText := strings.TrimSpace(item.Body)
	if bodyText == "" || bodyAvail <= 0 {
		return metaLines, nil, bodyAvail, false
	}
	bodyLines = renderIssueBodyLines(bodyText, innerW, styles)
	if len(bodyLines) > bodyAvail && innerW >= 6 {
		showScrollbar = true
		bodyLines = renderIssueBodyLines(bodyText, innerW-1, styles)
	}
	return metaLines, bodyLines, bodyAvail, showScrollbar
}

func issueDetailScrollBounds(item *providers.IssueItem, width, height int, styles theme.Styles) (bodyAvail, maxScroll int) {
	if item == nil || width < BreakpointMediumMin || height <= 0 {
		return 0, 0
	}
	_, detailW := issuesPaneWidths(width)
	innerW := max(1, detailW-2)
	innerH := max(1, height-2)
	if innerH <= 1 {
		return 0, 0
	}
	_, bodyLines, avail, _ := issueDetailBodyLayout(*item, innerW, innerH, styles)
	if avail <= 0 || len(bodyLines) <= avail {
		return max(1, avail), 0
	}
	return avail, len(bodyLines) - avail
}

func renderIssueDetailPane(
	item *providers.IssueItem,
	detailScroll int,
	loading bool,
	unsupported bool,
	err error,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	header := "Details"
	if item != nil {
		kind := "Issue"
		if item.IsPR {
			kind = "Pull Request"
		}
		header = fmt.Sprintf("#%d · %s", item.Number, kind)
	}

	var detailBody []string
	if innerH > 1 {
		switch {
		case loading:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Loading details...", innerW)))
		case err != nil:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Resolve the error to inspect items.", innerW)))
		case unsupported:
			for _, w := range wrapCellText("Connect a GitHub or GitLab repo URL to browse issues and PRs.", innerW) {
				if len(detailBody)+1 >= innerH {
					break
				}
				detailBody = append(detailBody, styles.Muted.Render(w))
			}
		case item == nil:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Select an issue or pull request to preview.", innerW)))
		default:
			metaLines, bodyLines, bodyAvail, showScrollbar := issueDetailBodyLayout(*item, innerW, innerH, styles)
			detailBody = append(detailBody, metaLines...)

			if bodyAvail > 0 {
				if strings.TrimSpace(item.Body) == "" {
					detailBody = append(detailBody, styles.Muted.Render(truncateCell("(no description)", innerW)))
				} else if len(bodyLines) > 0 {
					maxScroll := max(0, len(bodyLines)-bodyAvail)
					offset := min(max(0, detailScroll), maxScroll)
					end := min(len(bodyLines), offset+bodyAvail)
					if len(bodyLines) > bodyAvail {
						header = fmt.Sprintf("%s (%d-%d/%d)", header, offset+1, end, len(bodyLines))
					}

					rowW := innerW
					if showScrollbar {
						rowW = innerW - 1
					}
					thumbTop, thumbH := scrollbarMetrics(offset, len(bodyLines), bodyAvail)
					for i := offset; i < end; i++ {
						visIdx := i - offset
						line := truncateCell(bodyLines[i], rowW)
						if showScrollbar {
							line = withScrollbar(line, visIdx, rowW, thumbTop, thumbH, styles)
						}
						detailBody = append(detailBody, line)
					}
				}
			}
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, styles.Title.Render(truncateCell(header, innerW)))
	lines = append(lines, detailBody...)

	return finishPane(styles.Pane, lines, width, height, innerH)
}

func formatIssueMetaLine(it providers.IssueItem, maxW int, styles theme.Styles) string {
	stateStr := strings.ToUpper(strings.TrimSpace(it.State))
	if stateStr == "" {
		stateStr = "OPEN"
	}
	if it.IsPR && it.Draft {
		stateStr = "DRAFT"
	}

	var metaParts []string
	metaParts = append(metaParts, fmt.Sprintf("#%d", it.Number))
	if strings.TrimSpace(it.Author) != "" {
		metaParts = append(metaParts, "@"+it.Author)
	}
	if formattedDate := formatIssueDate(it.CreatedAt); formattedDate != "" {
		metaParts = append(metaParts, formattedDate)
	}
	if it.Comments > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d comments", it.Comments))
	}

	var stateStyled string
	switch stateStr {
	case "OPEN":
		stateStyled = styles.Success.Render(stateStr)
	case "MERGED":
		stateStyled = styles.Accent.Render(stateStr)
	case "DRAFT":
		stateStyled = styles.Warning.Render(stateStr)
	default:
		stateStyled = styles.Muted.Render(stateStr)
	}

	rest := " · " + strings.Join(metaParts, " · ")
	stateW := lipgloss.Width(stateStyled)
	if stateW >= maxW {
		return truncateCell(stateStr, maxW)
	}
	return stateStyled + styles.Muted.Render(truncateCell(rest, maxW-stateW))
}

func formatIssueDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format("2006-01-02")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format("2006-01-02")
	}
	return s
}
