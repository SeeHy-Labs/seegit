package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

type commitsViewState struct {
	localCommits     []engine.CommitSummary
	remoteCommits    []providers.RemoteCommitItem
	isLocal          bool
	localRepoDir     string
	currentURL       string
	currentRef       string
	dirtyCount       int
	allBranches      bool
	filterQuery      string
	filtering        bool
	narrowDetailOpen bool
	cursor           int
	detailScroll     int
	showDiff         bool
	loading          bool
	err              error
	localDetail      *engine.CommitDetail
	detailLoading    bool
	detailErr        error
	extras           *providers.CommitProviderExtras
	extrasLoading    bool
	extrasErr        error
	extrasBySHA      map[string]*providers.CommitProviderExtras
	spinnerView      string
}

type commitListEntry struct {
	Hash         string
	ShortHash    string
	Subject      string
	Author       string
	RelDate      string
	Refs         []string
	Additions    int
	Deletions    int
	FilesChanged int
	PushStatus   engine.PushState
	UpstreamRef  string
	CommitURL    string
}

type commitResolvedContext struct {
	entry       commitListEntry
	local       *engine.CommitSummary
	remote      *providers.RemoteCommitItem
	localDetail *engine.CommitDetail
	extras      *providers.CommitProviderExtras
}

func buildCommitListEntries(st commitsViewState) []commitListEntry {
	if st.isLocal {
		if len(st.localCommits) == 0 {
			return nil
		}
		entries := make([]commitListEntry, 0, len(st.localCommits))
		for _, c := range st.localCommits {
			shortHash := strings.TrimSpace(c.ShortHash)
			if shortHash == "" {
				shortHash = shortSHA(c.Hash)
			}
			author := strings.TrimSpace(c.AuthorName)
			if author == "" {
				author = strings.TrimSpace(c.AuthorEmail)
			}
			relDate := strings.TrimSpace(c.AuthorRel)
			if relDate == "" {
				relDate = formatCommitShortDate(c.AuthorDate)
			}
			var commitURL string
			if ex := lookupCommitExtras(st.extrasBySHA, c.Hash, shortHash); ex != nil {
				commitURL = ex.CommitURL
			}
			entries = append(entries, commitListEntry{
				Hash:         c.Hash,
				ShortHash:    shortHash,
				Subject:      c.Subject,
				Author:       author,
				RelDate:      relDate,
				Refs:         c.Refs,
				Additions:    c.Additions,
				Deletions:    c.Deletions,
				FilesChanged: c.FilesChanged,
				PushStatus:   c.PushStatus,
				UpstreamRef:  c.UpstreamRef,
				CommitURL:    commitURL,
			})
		}
		return entries
	}

	if len(st.remoteCommits) == 0 {
		return nil
	}
	entries := make([]commitListEntry, 0, len(st.remoteCommits))
	for _, c := range st.remoteCommits {
		shortHash := strings.TrimSpace(c.ShortHash)
		if shortHash == "" {
			shortHash = shortSHA(c.Hash)
		}
		author := strings.TrimSpace(c.AuthorName)
		if author == "" {
			author = strings.TrimSpace(c.AuthorLogin)
		}
		entries = append(entries, commitListEntry{
			Hash:         c.Hash,
			ShortHash:    shortHash,
			Subject:      c.Subject,
			Author:       author,
			RelDate:      formatCommitShortDate(c.AuthorDate),
			Additions:    c.Additions,
			Deletions:    c.Deletions,
			FilesChanged: c.FilesChanged,
			CommitURL:    c.CommitURL,
		})
	}
	return entries
}

func filterCommitEntries(entries []commitListEntry, query string) []commitListEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(entries) == 0 {
		return entries
	}
	out := make([]commitListEntry, 0, len(entries))
	for _, e := range entries {
		if matchesCommitEntry(e, q) {
			out = append(out, e)
		}
	}
	return out
}

func matchesCommitEntry(e commitListEntry, lowerQuery string) bool {
	if strings.Contains(strings.ToLower(e.Hash), lowerQuery) {
		return true
	}
	if strings.Contains(strings.ToLower(e.ShortHash), lowerQuery) {
		return true
	}
	if strings.Contains(strings.ToLower(e.Subject), lowerQuery) {
		return true
	}
	if strings.Contains(strings.ToLower(e.Author), lowerQuery) {
		return true
	}
	for _, ref := range e.Refs {
		if strings.Contains(strings.ToLower(ref), lowerQuery) {
			return true
		}
	}
	return false
}

func commitsPaneWidths(width int) (listW, detailW int) {
	if width <= 0 {
		return 0, 0
	}
	if width < 2 {
		return width, 0
	}
	listW = max(36, width*48/100)
	if width-listW < 30 {
		listW = max(24, width-30)
	}
	if listW >= width {
		listW = width / 2
	}
	detailW = width - listW
	return listW, detailW
}

func renderCommitsTab(st commitsViewState, width, height int, styles theme.Styles) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	allEntries := buildCommitListEntries(st)
	filtered := filterCommitEntries(allEntries, st.filterQuery)
	cursor := clampIndex(st.cursor, len(filtered))

	var selected *commitListEntry
	if len(filtered) > 0 && cursor >= 0 && cursor < len(filtered) {
		item := filtered[cursor]
		selected = &item
	}

	if width < BreakpointMediumMin {
		if st.narrowDetailOpen {
			return renderCommitDetailPane(st, selected, true, width, height, styles)
		}
		return renderCommitsListPane(st, allEntries, filtered, cursor, width, height, styles)
	}

	listW, detailW := commitsPaneWidths(width)
	listPane := renderCommitsListPane(st, allEntries, filtered, cursor, listW, height, styles)
	detailPane := renderCommitDetailPane(st, selected, false, detailW, height, styles)
	return lipgloss.JoinHorizontal(lipgloss.Top, listPane, detailPane)
}

func commitDetailScrollBounds(st commitsViewState, width, height int, styles theme.Styles) (bodyAvail, maxScroll int) {
	if width <= 0 || height <= 0 {
		return 0, 0
	}
	if width < BreakpointMediumMin && !st.narrowDetailOpen {
		return 0, 0
	}

	allEntries := buildCommitListEntries(st)
	filtered := filterCommitEntries(allEntries, st.filterQuery)
	if len(filtered) == 0 {
		return 0, 0
	}
	cursor := clampIndex(st.cursor, len(filtered))
	selected := filtered[cursor]

	detailW := width
	if width >= BreakpointMediumMin {
		_, detailW = commitsPaneWidths(width)
	}
	innerW := max(1, detailW-2)
	innerH := max(1, height-2)
	if innerH <= 1 {
		return 0, 0
	}

	ctx := resolveCommitContext(st, selected)
	_, bodyLines, avail, _ := commitDetailBodyLayout(st, ctx, innerW, innerH, styles)
	if avail <= 0 {
		return 0, 0
	}
	if len(bodyLines) <= avail {
		return avail, 0
	}
	return avail, len(bodyLines) - avail
}

func renderCommitsListPane(
	st commitsViewState,
	allEntries []commitListEntry,
	filtered []commitListEntry,
	cursor int,
	width, height int,
	styles theme.Styles,
) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	header := fmt.Sprintf("Recent Commits (%d/%d)", len(filtered), len(allEntries))
	switch {
	case st.filtering:
		cleanQuery := sanitizeSingleLine(st.filterQuery)
		if !st.loading && st.err == nil {
			header = fmt.Sprintf("Filter: /%s▌ (%d/%d)", cleanQuery, len(filtered), len(allEntries))
		} else if len(allEntries) > 0 {
			header = fmt.Sprintf("Filter: /%s▌ (%d/%d)", cleanQuery, len(filtered), len(allEntries))
		} else {
			header = fmt.Sprintf("Filter: /%s▌", cleanQuery)
		}
	case st.loading && len(allEntries) == 0:
		header = "Recent Commits"
	case st.err != nil && len(allEntries) == 0:
		header = "Recent Commits"
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, styles.TitleFocused.Render(truncateCell(header, innerW)))

	if innerH >= 2 {
		lines = append(lines, renderCommitsScopeBar(st, innerW, styles))
	}

	bodyRows := max(0, innerH-len(lines))
	if bodyRows > 0 {
		switch {
		case st.loading && len(allEntries) == 0:
			loadingText := strings.TrimSpace(sanitizeSingleLine(st.spinnerView))
			if loadingText != "" {
				loadingText += " "
			}
			loadingText += "Loading commits..."
			lines = append(lines, styles.Warning.Render(truncateCell(loadingText, innerW)))
		case st.err != nil && len(allEntries) == 0:
			errMsg := "Error: " + sanitizeSingleLine(st.err.Error())
			for _, w := range wrapCellText(errMsg, innerW) {
				if len(lines) >= innerH {
					break
				}
				lines = append(lines, styles.Error.Render(w))
			}
		case len(allEntries) == 0:
			emptyMsg := emptyCommitsMessage(st)
			for _, w := range wrapCellText(emptyMsg, innerW) {
				if len(lines) >= innerH {
					break
				}
				lines = append(lines, styles.Muted.Render(w))
			}
		case len(filtered) == 0:
			msg := fmt.Sprintf("No commits match %q.", sanitizeSingleLine(st.filterQuery))
			for _, w := range wrapCellText(msg, innerW) {
				if len(lines) >= innerH {
					break
				}
				lines = append(lines, styles.Muted.Render(w))
			}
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
				ex := lookupCommitExtras(st.extrasBySHA, filtered[i].Hash, filtered[i].ShortHash)
				line := formatCommitListRow(filtered[i], ex, st.isLocal, rowW, i == cursor, styles)
				if showScrollbar {
					line = withScrollbar(line, visIdx, rowW, thumbTop, thumbH, styles)
				}
				lines = append(lines, line)
			}
		}
	}

	return finishPane(styles.PaneFocused, lines, width, height, innerH)
}

func renderCommitsScopeBar(st commitsViewState, maxW int, styles theme.Styles) string {
	if maxW <= 0 {
		return ""
	}

	var leftParts []string
	if st.isLocal {
		scopeLabel := "[Branch]"
		if st.allBranches {
			scopeLabel = "[All]"
			leftParts = append(leftParts, styles.Accent.Render(scopeLabel))
		} else {
			leftParts = append(leftParts, styles.TitleFocused.Render(scopeLabel))
		}
		if ref := sanitizeSingleLine(strings.TrimSpace(st.currentRef)); !st.allBranches && ref != "" {
			leftParts = append(leftParts, styles.Muted.Render(truncateCell(ref, max(6, maxW/3))))
		}
	} else {
		ref := sanitizeSingleLine(strings.TrimSpace(st.currentRef))
		if ref != "" {
			leftParts = append(leftParts, styles.Accent.Render("["+truncateCell(ref, max(6, maxW/2))+"]"))
		} else {
			leftParts = append(leftParts, styles.Muted.Render("[Remote]"))
		}
	}

	if q := sanitizeSingleLine(strings.TrimSpace(st.filterQuery)); q != "" && !st.filtering {
		leftParts = append(leftParts, styles.Muted.Render("[/"+truncateCell(q, max(4, maxW/4))+"]"))
	}

	left := strings.Join(leftParts, " ")

	right := ""
	if st.isLocal {
		if st.dirtyCount > 0 {
			right = styles.Warning.Render(fmt.Sprintf("M:%d", st.dirtyCount))
		} else {
			right = styles.Success.Render("clean")
		}
	}

	if right == "" {
		if lipgloss.Width(left) <= maxW {
			return left
		}
		plain := scopeBarPlainFallback(st)
		return styles.Muted.Render(truncateCell(plain, maxW))
	}

	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	if leftW+1+rightW <= maxW {
		gap := maxW - leftW - rightW
		return left + strings.Repeat(" ", gap) + right
	}

	// Drop optional ref/filter parts before dropping the required scope pill + dirty indicator.
	var compactScope string
	if st.allBranches {
		compactScope = styles.Accent.Render("[All]")
	} else {
		compactScope = styles.TitleFocused.Render("[Branch]")
	}
	csW := lipgloss.Width(compactScope)
	if csW+1+rightW <= maxW {
		return compactScope + strings.Repeat(" ", maxW-csW-rightW) + right
	}
	if csW <= maxW {
		return compactScope
	}
	return styles.Muted.Render(truncateCell(scopeBarPlainFallback(st), maxW))
}

func scopeBarPlainFallback(st commitsViewState) string {
	if !st.isLocal {
		if ref := sanitizeSingleLine(strings.TrimSpace(st.currentRef)); ref != "" {
			return "[" + ref + "]"
		}
		return "[Remote]"
	}
	scope := "[Branch]"
	if st.allBranches {
		scope = "[All]"
	}
	dirty := "clean"
	if st.dirtyCount > 0 {
		dirty = fmt.Sprintf("M:%d", st.dirtyCount)
	}
	return scope + " " + dirty
}

func emptyCommitsMessage(st commitsViewState) string {
	if st.isLocal {
		return "No commits in repository yet."
	}
	if strings.TrimSpace(st.currentURL) == "" && strings.TrimSpace(st.localRepoDir) == "" {
		return "Open a local Git repository or connect a GitHub/GitLab repository URL to browse commits."
	}
	return "No remote commits found. Commit history is supported for local Git, GitHub, and GitLab repositories."
}

func formatCommitListRow(
	entry commitListEntry,
	extras *providers.CommitProviderExtras,
	isLocal bool,
	maxW int,
	isCursor bool,
	styles theme.Styles,
) string {
	if maxW <= 0 {
		return ""
	}

	ciIconPlain, ciStyled := ciStatusIcon(extras, styles)
	pushIconPlain, pushStyled := "", ""
	if isLocal {
		pushIconPlain, pushStyled = pushStatusIcon(entry.PushStatus, styles)
	}

	shortHash := sanitizeSingleLine(strings.TrimSpace(entry.ShortHash))
	if shortHash == "" {
		shortHash = shortSHA(entry.Hash)
	}
	if shortHash == "" {
		shortHash = "-------"
	}

	subject := sanitizeSingleLine(strings.TrimSpace(entry.Subject))
	if subject == "" {
		subject = "(no subject)"
	}

	hasDiffStat := entry.Additions > 0 || entry.Deletions > 0
	statPlain := ""
	statStyled := ""
	if hasDiffStat {
		statPlain = fmt.Sprintf("+%d/-%d", entry.Additions, entry.Deletions)
		statStyled = styles.Success.Render(fmt.Sprintf("+%d", entry.Additions)) +
			styles.Muted.Render("/") +
			styles.Error.Render(fmt.Sprintf("-%d", entry.Deletions))
	}

	metaPlain := formatCommitMeta(sanitizeSingleLine(entry.Author), sanitizeSingleLine(entry.RelDate))

	if isCursor {
		var parts []string
		parts = append(parts, ciIconPlain)
		if isLocal {
			parts = append(parts, pushIconPlain)
		}
		parts = append(parts, shortHash)
		parts = append(parts, subject)
		if statPlain != "" {
			parts = append(parts, statPlain)
		}
		if metaPlain != "" && maxW >= 54 {
			parts = append(parts, "· "+metaPlain)
		}
		plain := strings.Join(parts, " ")
		return styles.Cursor.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}

	var b strings.Builder
	used := 0

	prefix := ciStyled + " "
	if isLocal {
		prefix += pushStyled + " "
	}
	hashStyled := styles.Warning.Render(shortHash)
	fullPrefix := prefix + hashStyled
	fullPrefixW := lipgloss.Width(fullPrefix)
	if fullPrefixW > maxW {
		plainFallback := ciIconPlain
		if isLocal {
			plainFallback += " " + pushIconPlain
		}
		plainFallback += " " + shortHash
		return truncateCell(plainFallback, maxW)
	}
	b.WriteString(fullPrefix)
	used = fullPrefixW

	rem := maxW - used
	if rem <= 1 {
		return b.String()
	}

	b.WriteByte(' ')
	rem--

	// Reserve optional trailing diffstat badge and author/date suffix when room permits.
	statSuffix := ""
	statSuffixW := 0
	if statStyled != "" {
		statSuffix = " " + statStyled
		statSuffixW = lipgloss.Width(statSuffix)
	}

	metaSuffix := ""
	metaSuffixW := 0
	if metaPlain != "" {
		metaSuffix = styles.Muted.Render(" · " + metaPlain)
		metaSuffixW = lipgloss.Width(metaSuffix)
	}

	switch {
	case statSuffixW > 0 && metaSuffixW > 0 && rem-statSuffixW-metaSuffixW >= 18:
		b.WriteString(truncateCell(subject, rem-statSuffixW-metaSuffixW))
		b.WriteString(metaSuffix)
		b.WriteString(statSuffix)
	case statSuffixW > 0 && rem-statSuffixW >= 12:
		b.WriteString(truncateCell(subject, rem-statSuffixW))
		b.WriteString(statSuffix)
	case metaSuffixW > 0 && rem-metaSuffixW >= 18:
		b.WriteString(truncateCell(subject, rem-metaSuffixW))
		b.WriteString(metaSuffix)
	default:
		b.WriteString(truncateCell(subject, rem))
	}

	return b.String()
}

func ciStatusIcon(extras *providers.CommitProviderExtras, styles theme.Styles) (plain, styled string) {
	if extras == nil {
		return "·", styles.Muted.Render("·")
	}
	return checkStateIcon(extras.OverallCheck, styles)
}

func checkStateIcon(state providers.CheckState, styles theme.Styles) (plain, styled string) {
	switch state {
	case providers.CheckSuccess:
		return "✓", styles.Success.Render("✓")
	case providers.CheckFailure:
		return "✗", styles.Error.Render("✗")
	case providers.CheckPending:
		return "◔", styles.Warning.Render("◔")
	default:
		return "·", styles.Muted.Render("·")
	}
}

func pushStatusIcon(status engine.PushState, styles theme.Styles) (plain, styled string) {
	switch status {
	case engine.PushSynced:
		return "✓", styles.Success.Render("✓")
	case engine.PushUnpushed:
		return "↑", styles.Warning.Render("↑")
	case engine.PushLocalOnly:
		return "○", styles.Muted.Render("○")
	default:
		return "·", styles.Muted.Render("·")
	}
}

func renderCommitDetailPane(
	st commitsViewState,
	selected *commitListEntry,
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

	header := "Commit Inspector"
	if st.showDiff && selected != nil {
		header = "Commit Inspector [Diff]"
	}

	var detailBody []string
	if innerH > 1 {
		switch {
		case st.loading && selected == nil:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Loading commits...", innerW)))
		case st.err != nil && selected == nil:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Resolve the error to inspect commits.", innerW)))
		case selected == nil:
			detailBody = append(detailBody, styles.Muted.Render(truncateCell("Select a commit to inspect.", innerW)))
		default:
			ctx := resolveCommitContext(st, *selected)
			metaLines, bodyLines, bodyAvail, showScrollbar := commitDetailBodyLayout(st, ctx, innerW, innerH, styles)
			detailBody = append(detailBody, metaLines...)

			if bodyAvail > 0 && len(bodyLines) > 0 {
				maxScroll := max(0, len(bodyLines)-bodyAvail)
				offset := min(max(0, st.detailScroll), maxScroll)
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
					line := bodyLines[i]
					if lipgloss.Width(line) > rowW {
						line = truncateCell(stripControlAndANSI(line), rowW)
					}
					if showScrollbar {
						line = withScrollbar(line, visIdx, rowW, thumbTop, thumbH, styles)
					}
					detailBody = append(detailBody, line)
				}
			}
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, titleStyle.Render(truncateCell(header, innerW)))
	lines = append(lines, detailBody...)

	return finishPane(paneStyle, lines, width, height, innerH)
}

func resolveCommitContext(st commitsViewState, entry commitListEntry) commitResolvedContext {
	ctx := commitResolvedContext{entry: entry}

	for i := range st.localCommits {
		c := &st.localCommits[i]
		if (entry.Hash != "" && c.Hash == entry.Hash) || (entry.Hash == "" && c.ShortHash == entry.ShortHash) {
			ctx.local = c
			break
		}
	}

	for i := range st.remoteCommits {
		c := &st.remoteCommits[i]
		if (entry.Hash != "" && c.Hash == entry.Hash) || (entry.Hash == "" && c.ShortHash == entry.ShortHash) {
			ctx.remote = c
			break
		}
	}

	if st.localDetail != nil {
		dh := st.localDetail.Summary.Hash
		dsh := st.localDetail.Summary.ShortHash
		if (entry.Hash != "" && dh == entry.Hash) ||
			(entry.ShortHash != "" && dsh == entry.ShortHash) ||
			(dh != "" && entry.Hash != "" && strings.HasPrefix(dh, entry.Hash)) {
			ctx.localDetail = st.localDetail
		}
	}

	if st.extras != nil {
		ctx.extras = st.extras
	} else {
		ctx.extras = lookupCommitExtras(st.extrasBySHA, entry.Hash, entry.ShortHash)
	}

	return ctx
}

func lookupCommitExtras(m map[string]*providers.CommitProviderExtras, hash, shortHash string) *providers.CommitProviderExtras {
	if len(m) == 0 {
		return nil
	}
	if hash != "" {
		if ex := m[hash]; ex != nil {
			return ex
		}
	}
	if shortHash != "" {
		if ex := m[shortHash]; ex != nil {
			return ex
		}
	}
	return nil
}

func commitDetailBodyLayout(
	st commitsViewState,
	ctx commitResolvedContext,
	innerW, innerH int,
	styles theme.Styles,
) (metaLines []string, bodyLines []string, bodyAvail int, showScrollbar bool) {
	maxMeta := max(0, innerH-1)
	if innerH >= 5 {
		maxMeta = innerH - 2
	}
	metaLines = buildCommitDetailMetaLines(st, ctx, innerW, maxMeta, styles)
	bodyAvail = max(0, innerH-1-len(metaLines))
	if bodyAvail <= 0 {
		return metaLines, nil, bodyAvail, false
	}

	bodyLines = buildCommitInspectorBodyLines(st, ctx, innerW, styles)
	if len(bodyLines) > bodyAvail && innerW >= 6 {
		showScrollbar = true
		bodyLines = buildCommitInspectorBodyLines(st, ctx, innerW-1, styles)
	}
	return metaLines, bodyLines, bodyAvail, showScrollbar
}

func buildCommitDetailMetaLines(
	st commitsViewState,
	ctx commitResolvedContext,
	innerW, maxMetaLines int,
	styles theme.Styles,
) []string {
	if maxMetaLines <= 0 || innerW <= 0 {
		return nil
	}

	var lines []string
	entry := ctx.entry

	// 1. Full SHA + Ref pills + linked PR badges (#123).
	sha := sanitizeSingleLine(strings.TrimSpace(entry.Hash))
	if sha == "" {
		sha = sanitizeSingleLine(strings.TrimSpace(entry.ShortHash))
	}
	refs := entry.Refs
	if len(refs) == 0 && ctx.localDetail != nil {
		refs = ctx.localDetail.Summary.Refs
	}
	var linkedPRs []providers.CommitLinkedPR
	if ctx.extras != nil {
		linkedPRs = ctx.extras.LinkedPRs
	}

	var badgeStrs []string
	for _, r := range refs {
		cleanRef := sanitizeSingleLine(strings.TrimSpace(r))
		if cleanRef == "" {
			continue
		}
		pillText := "[" + truncateCell(cleanRef, max(6, innerW-2)) + "]"
		if strings.HasPrefix(cleanRef, "origin/") || strings.Contains(cleanRef, "remotes/") {
			badgeStrs = append(badgeStrs, styles.TitleFocused.Render(pillText))
		} else {
			badgeStrs = append(badgeStrs, styles.Success.Render(pillText))
		}
	}
	for _, pr := range linkedPRs {
		if pr.Number <= 0 {
			continue
		}
		prText := fmt.Sprintf("#%d", pr.Number)
		if state := sanitizeSingleLine(strings.TrimSpace(pr.State)); state != "" {
			prText = fmt.Sprintf("#%d (%s)", pr.Number, state)
		}
		badgeStrs = append(badgeStrs, styles.Accent.Render(truncateCell(prText, max(4, innerW))))
	}

	if sha != "" {
		shaStyled := styles.Warning.Render(truncateCell(sha, innerW))
		if len(badgeStrs) > 0 {
			joinedBadges := joinBadgesToWidth(badgeStrs, innerW)
			shaW := lipgloss.Width(shaStyled)
			badgesW := lipgloss.Width(joinedBadges)
			if shaW+1+badgesW <= innerW {
				lines = append(lines, shaStyled+" "+joinedBadges)
			} else {
				lines = append(lines, shaStyled)
				if len(lines) < maxMetaLines {
					lines = append(lines, joinedBadges)
				}
			}
		} else {
			lines = append(lines, shaStyled)
		}
	}

	// 2. Push & Upstream line.
	if len(lines) < maxMetaLines {
		pushLine := formatCommitPushMetaLine(st, ctx, innerW, styles)
		if pushLine != "" {
			lines = append(lines, pushLine)
		}
	}

	// 3. Author + Committer timestamps.
	if len(lines) < maxMetaLines {
		for _, authLine := range formatCommitActorMetaLines(ctx, innerW, styles) {
			if len(lines) >= maxMetaLines {
				break
			}
			lines = append(lines, authLine)
		}
	}

	// 4. Total diffstat (N files · +X -Y).
	if len(lines) < maxMetaLines {
		lines = append(lines, formatCommitDiffstatLine(st, ctx, innerW, styles))
	}

	// 5. Divider blank line before scrollable body.
	if len(lines) < maxMetaLines {
		lines = append(lines, "")
	}
	return lines
}

func joinBadgesToWidth(badges []string, maxW int) string {
	var b strings.Builder
	used := 0
	for _, badge := range badges {
		bw := lipgloss.Width(badge)
		if bw == 0 || bw > maxW {
			continue
		}
		if used == 0 {
			b.WriteString(badge)
			used = bw
			continue
		}
		if used+1+bw > maxW {
			break
		}
		b.WriteByte(' ')
		b.WriteString(badge)
		used += 1 + bw
	}
	return b.String()
}

func formatCommitPushMetaLine(st commitsViewState, ctx commitResolvedContext, maxW int, styles theme.Styles) string {
	pushStatus := ctx.entry.PushStatus
	upstreamRef := sanitizeSingleLine(strings.TrimSpace(ctx.entry.UpstreamRef))
	if ctx.localDetail != nil {
		if ctx.localDetail.Summary.PushStatus != "" {
			pushStatus = ctx.localDetail.Summary.PushStatus
		}
		if u := sanitizeSingleLine(strings.TrimSpace(ctx.localDetail.Summary.UpstreamRef)); u != "" {
			upstreamRef = u
		}
	}

	if st.isLocal || pushStatus != "" {
		switch pushStatus {
		case engine.PushSynced:
			text := "✓ pushed"
			if upstreamRef != "" {
				text += " · " + upstreamRef
			}
			return styles.Success.Render(truncateCell(text, maxW))
		case engine.PushUnpushed:
			text := "↑ unpushed (local only)"
			if upstreamRef != "" {
				text = "↑ unpushed · " + upstreamRef
			}
			return styles.Warning.Render(truncateCell(text, maxW))
		case engine.PushLocalOnly:
			text := "○ unpushed (local only) · no upstream"
			if upstreamRef != "" {
				text = "○ local-only · " + upstreamRef
			}
			return styles.Muted.Render(truncateCell(text, maxW))
		default:
			if upstreamRef != "" {
				return styles.Muted.Render(truncateCell("upstream · "+upstreamRef, maxW))
			}
			return styles.Muted.Render(truncateCell("no upstream", maxW))
		}
	}

	if urlStr := sanitizeSingleLine(strings.TrimSpace(ctx.entry.CommitURL)); urlStr != "" {
		return styles.Muted.Render(truncateCell("remote · "+urlStr, maxW))
	}
	if ref := sanitizeSingleLine(strings.TrimSpace(st.currentRef)); ref != "" {
		return styles.Muted.Render(truncateCell("remote · "+ref, maxW))
	}
	return ""
}

func formatCommitActorMetaLines(ctx commitResolvedContext, maxW int, styles theme.Styles) []string {
	var authorName, authorEmail, authorLogin, authorDate, authorRel string
	var committerName, committerRel string

	if ctx.localDetail != nil {
		s := ctx.localDetail.Summary
		authorName = s.AuthorName
		authorEmail = s.AuthorEmail
		authorDate = s.AuthorDate
		authorRel = s.AuthorRel
		committerName = s.CommitterName
		committerRel = s.CommitterRel
	} else if ctx.local != nil {
		s := *ctx.local
		authorName = s.AuthorName
		authorEmail = s.AuthorEmail
		authorDate = s.AuthorDate
		authorRel = s.AuthorRel
		committerName = s.CommitterName
		committerRel = s.CommitterRel
	} else if ctx.remote != nil {
		r := *ctx.remote
		authorName = r.AuthorName
		authorLogin = r.AuthorLogin
		authorDate = r.AuthorDate
	} else {
		authorName = ctx.entry.Author
		authorRel = ctx.entry.RelDate
	}

	authorName = sanitizeSingleLine(strings.TrimSpace(authorName))
	authorEmail = sanitizeSingleLine(strings.TrimSpace(authorEmail))
	authorLogin = sanitizeSingleLine(strings.TrimSpace(authorLogin))
	authorDate = sanitizeSingleLine(strings.TrimSpace(authorDate))
	authorRel = sanitizeSingleLine(strings.TrimSpace(authorRel))
	committerName = sanitizeSingleLine(strings.TrimSpace(committerName))
	committerRel = sanitizeSingleLine(strings.TrimSpace(committerRel))

	authorLabel := authorName
	if authorLabel == "" && authorLogin != "" {
		authorLabel = "@" + authorLogin
	} else if authorLabel != "" && authorLogin != "" {
		authorLabel += " (@" + authorLogin + ")"
	} else if authorLabel == "" && authorEmail != "" {
		authorLabel = authorEmail
	}
	if authorLabel == "" {
		authorLabel = "unknown"
	}

	authorTime := formatActorTimestamp(authorDate, authorRel)
	authorText := "Author: " + authorLabel
	if authorTime != "" {
		authorText += " · " + authorTime
	}

	var committerText string
	if committerName != "" || committerRel != "" {
		cName := committerName
		if cName == "" {
			cName = "unknown"
		}
		committerText = "Committer: " + cName
		if committerRel != "" {
			committerText += " · " + committerRel
		}
	}

	if committerText != "" {
		combined := authorText + " | " + committerText
		if lipgloss.Width(combined) <= maxW {
			return []string{styles.Muted.Render(combined)}
		}
		return []string{
			styles.Muted.Render(truncateCell(authorText, maxW)),
			styles.Muted.Render(truncateCell(committerText, maxW)),
		}
	}

	return []string{styles.Muted.Render(truncateCell(authorText, maxW))}
}

func formatActorTimestamp(isoDate, rel string) string {
	shortDate := formatCommitShortDate(isoDate)
	switch {
	case shortDate != "" && rel != "" && shortDate != rel:
		return shortDate + " (" + rel + ")"
	case rel != "":
		return rel
	default:
		return shortDate
	}
}

func formatCommitDiffstatLine(st commitsViewState, ctx commitResolvedContext, maxW int, styles theme.Styles) string {
	filesN := ctx.entry.FilesChanged
	addN := ctx.entry.Additions
	delN := ctx.entry.Deletions

	if ctx.localDetail != nil {
		filesN = ctx.localDetail.TotalFiles
		if filesN == 0 && len(ctx.localDetail.Files) > 0 {
			filesN = len(ctx.localDetail.Files)
		}
		addN = ctx.localDetail.TotalAdd
		delN = ctx.localDetail.TotalDel
	} else if ctx.extras != nil && (len(ctx.extras.Files) > 0 || ctx.extras.TotalAdd > 0 || ctx.extras.TotalDel > 0) {
		if len(ctx.extras.Files) > 0 {
			filesN = len(ctx.extras.Files)
		}
		addN = ctx.extras.TotalAdd
		delN = ctx.extras.TotalDel
	}

	fileWord := "files"
	if filesN == 1 {
		fileWord = "file"
	}

	plain := fmt.Sprintf("%d %s · +%d -%d", filesN, fileWord, addN, delN)
	if st.detailLoading {
		plain += " · loading..."
	}

	prefix := styles.Muted.Render(fmt.Sprintf("%d %s · ", filesN, fileWord))
	plus := styles.Success.Render(fmt.Sprintf("+%d", addN))
	minus := styles.Error.Render(fmt.Sprintf("-%d", delN))
	styled := prefix + plus + " " + minus
	if st.detailLoading {
		loadingPart := styles.Warning.Render(" · loading...")
		if lipgloss.Width(styled)+lipgloss.Width(loadingPart) <= maxW {
			styled += loadingPart
		}
	}
	if lipgloss.Width(styled) <= maxW {
		return styled
	}
	return styles.Muted.Render(truncateCell(plain, maxW))
}

func buildCommitInspectorBodyLines(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	if wrapW <= 0 {
		return nil
	}

	var lines []string

	// Section 1: Description & Trailers.
	lines = append(lines, renderDescriptionAndTrailersSection(st, ctx, wrapW, styles)...)
	lines = append(lines, "")

	// Section 2: CI/CD Status.
	lines = append(lines, renderCIStatusSection(st, ctx, wrapW, styles)...)
	lines = append(lines, "")

	// Section 3: Changed Files OR Patch Diff.
	if st.showDiff {
		lines = append(lines, renderPatchDiffSection(st, ctx, wrapW, styles)...)
	} else {
		lines = append(lines, renderChangedFilesSection(st, ctx, wrapW, styles)...)
	}
	lines = append(lines, "")

	// Section 4: Comments.
	lines = append(lines, renderCommitCommentsSection(st, ctx, wrapW, styles)...)

	return lines
}

func renderDescriptionAndTrailersSection(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	var lines []string
	lines = append(lines, styles.TitleFocused.Render(truncateCell("Description & Trailers", wrapW)))

	subject := sanitizeSingleLine(strings.TrimSpace(ctx.entry.Subject))
	if subject == "" {
		subject = "(no subject)"
	}
	for _, sl := range wrapCellText(subject, wrapW) {
		lines = append(lines, styles.Title.Render(sl))
	}

	var body string
	switch {
	case ctx.localDetail != nil && strings.TrimSpace(ctx.localDetail.Summary.Body) != "":
		body = ctx.localDetail.Summary.Body
	case ctx.local != nil && strings.TrimSpace(ctx.local.Body) != "":
		body = ctx.local.Body
	case ctx.remote != nil && strings.TrimSpace(ctx.remote.Body) != "":
		body = ctx.remote.Body
	}

	if strings.TrimSpace(body) != "" {
		mdLines := renderMarkdownLines(body, wrapW, styles)
		if len(mdLines) > 0 {
			lines = append(lines, "")
			lines = append(lines, mdLines...)
		} else {
			lines = append(lines, styles.Muted.Render(truncateCell("(no description)", wrapW)))
		}
	} else {
		lines = append(lines, styles.Muted.Render(truncateCell("(no description)", wrapW)))
	}

	if ctx.localDetail != nil && len(ctx.localDetail.Trailers) > 0 {
		lines = append(lines, "")
		lines = append(lines, styles.Accent.Render(truncateCell("Trailers:", wrapW)))
		for _, tr := range ctx.localDetail.Trailers {
			clean := sanitizeSingleLine(strings.TrimSpace(tr))
			if clean == "" {
				continue
			}
			for _, wl := range wrapCellText(clean, wrapW) {
				lines = append(lines, styles.Muted.Render(wl))
			}
		}
	}

	if ctx.localDetail != nil && len(ctx.localDetail.ContainedIn) > 0 {
		branches := make([]string, 0, len(ctx.localDetail.ContainedIn))
		for _, br := range ctx.localDetail.ContainedIn {
			if c := sanitizeSingleLine(strings.TrimSpace(br)); c != "" {
				branches = append(branches, c)
			}
		}
		if len(branches) > 0 {
			for _, wl := range wrapCellText("Branches: "+strings.Join(branches, ", "), wrapW) {
				lines = append(lines, styles.Muted.Render(wl))
			}
		}
	}

	if st.detailLoading {
		loadingText := strings.TrimSpace(sanitizeSingleLine(st.spinnerView))
		if loadingText != "" {
			loadingText += " "
		}
		loadingText += "Loading commit details..."
		lines = append(lines, styles.Warning.Render(truncateCell(loadingText, wrapW)))
	}
	if st.detailErr != nil {
		errText := "Detail error: " + sanitizeSingleLine(st.detailErr.Error())
		for _, wl := range wrapCellText(errText, wrapW) {
			lines = append(lines, styles.Error.Render(wl))
		}
	}

	return lines
}

func renderCIStatusSection(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	var lines []string
	ex := ctx.extras

	headingTitle := styles.TitleFocused.Render("CI/CD Status")
	rollupBadge := formatCIRollupBadge(st, ex, styles)
	if rollupBadge != "" && lipgloss.Width(headingTitle)+1+lipgloss.Width(rollupBadge) <= wrapW {
		lines = append(lines, headingTitle+" "+rollupBadge)
	} else {
		lines = append(lines, styles.TitleFocused.Render(truncateCell("CI/CD Status", wrapW)))
		if rollupBadge != "" {
			lines = append(lines, rollupBadge)
		}
	}

	if st.extrasLoading {
		loadingText := strings.TrimSpace(sanitizeSingleLine(st.spinnerView))
		if loadingText != "" {
			loadingText += " "
		}
		loadingText += "Loading CI/CD checks..."
		lines = append(lines, styles.Warning.Render(truncateCell(loadingText, wrapW)))
	}

	if ex != nil && ex.RateLimited {
		for _, wl := range wrapCellText("Rate limited by provider API — CI checks and comments may be incomplete.", wrapW) {
			lines = append(lines, styles.Warning.Render(wl))
		}
	}

	if st.extrasErr != nil {
		errText := "Provider error: " + sanitizeSingleLine(st.extrasErr.Error())
		errStyle := styles.Error
		if ex != nil && ex.RateLimited {
			errStyle = styles.Warning
		}
		for _, wl := range wrapCellText(errText, wrapW) {
			lines = append(lines, errStyle.Render(wl))
		}
	}

	if ex == nil {
		if !st.extrasLoading && st.extrasErr == nil {
			msg := "No CI/CD check data available (offline or unsupported remote)."
			if st.isLocal && ctx.entry.PushStatus != engine.PushSynced {
				msg = "Local commit — push to remote to view CI/CD checks."
			}
			for _, wl := range wrapCellText(msg, wrapW) {
				lines = append(lines, styles.Muted.Render(wl))
			}
		}
		return lines
	}

	if ex.ChecksUnsupported && len(ex.Checks) == 0 {
		for _, wl := range wrapCellText("CI/CD checks are unsupported or unavailable for this repository.", wrapW) {
			lines = append(lines, styles.Muted.Render(wl))
		}
		return lines
	}

	if len(ex.Checks) == 0 {
		if !ex.RateLimited && !st.extrasLoading && st.extrasErr == nil {
			lines = append(lines, styles.Muted.Render(truncateCell("No CI checks reported.", wrapW)))
		}
		return lines
	}

	for _, ck := range ex.Checks {
		lines = append(lines, formatCheckRunRow(ck, wrapW, styles))
	}
	return lines
}

func formatCIRollupBadge(st commitsViewState, ex *providers.CommitProviderExtras, styles theme.Styles) string {
	switch {
	case st.extrasLoading && ex == nil:
		return styles.Warning.Render("[loading]")
	case ex != nil && ex.RateLimited:
		return styles.Warning.Render("[rate-limited]")
	case ex != nil && ex.ChecksUnsupported && len(ex.Checks) == 0:
		return styles.Muted.Render("[unsupported]")
	case ex == nil:
		return styles.Muted.Render("[offline]")
	}

	switch ex.OverallCheck {
	case providers.CheckSuccess:
		return styles.Success.Render("[✓ passing]")
	case providers.CheckFailure:
		return styles.Error.Render("[✗ failing]")
	case providers.CheckPending:
		return styles.Warning.Render("[◔ pending]")
	case providers.CheckNeutral:
		return styles.Muted.Render("[· neutral]")
	default:
		return styles.Muted.Render("[· none]")
	}
}

func formatCheckRunRow(ck providers.CommitCheckRun, maxW int, styles theme.Styles) string {
	iconPlain, iconStyled := checkStateIcon(ck.State, styles)
	name := sanitizeSingleLine(strings.TrimSpace(ck.Name))
	if name == "" {
		name = "unnamed check"
	}

	conclusion := sanitizeSingleLine(strings.TrimSpace(ck.Conclusion))
	if conclusion == "" {
		conclusion = sanitizeSingleLine(strings.TrimSpace(ck.Status))
	}

	var metaParts []string
	if conclusion != "" {
		metaParts = append(metaParts, conclusion)
	}
	if ck.DurationSec > 0 {
		metaParts = append(metaParts, formatDurationSec(ck.DurationSec))
	}
	if app := sanitizeSingleLine(strings.TrimSpace(ck.AppName)); app != "" {
		metaParts = append(metaParts, app)
	}

	suffixPlain := ""
	if len(metaParts) > 0 {
		suffixPlain = " · " + strings.Join(metaParts, " · ")
	}

	if maxW <= 2 {
		return truncateCell(iconPlain, maxW)
	}

	prefix := iconStyled + " "
	rem := maxW - lipgloss.Width(prefix)
	if suffixPlain == "" {
		return prefix + truncateCell(name, rem)
	}

	suffixStyled := styles.Muted.Render(suffixPlain)
	suffixW := lipgloss.Width(suffixStyled)
	if suffixW > 0 && rem-suffixW >= 10 {
		return prefix + truncateCell(name, rem-suffixW) + suffixStyled
	}
	return prefix + truncateCell(name+suffixPlain, rem)
}

func formatDurationSec(sec int) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	m := sec / 60
	s := sec % 60
	if m < 60 {
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm%ds", m, s)
	}
	h := m / 60
	m %= 60
	return fmt.Sprintf("%dh%dm", h, m)
}

func renderChangedFilesSection(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	files := collectCommitFiles(ctx)

	heading := fmt.Sprintf("Changed Files (%d)", len(files))
	if len(files) > 0 && wrapW >= len(heading)+10 {
		heading += "  [d: diff]"
	}
	lines := []string{styles.TitleFocused.Render(truncateCell(heading, wrapW))}

	if len(files) == 0 {
		if st.detailLoading || st.extrasLoading {
			lines = append(lines, styles.Warning.Render(truncateCell("Loading changed files...", wrapW)))
		} else {
			lines = append(lines, styles.Muted.Render(truncateCell("(no changed files)", wrapW)))
		}
		return lines
	}

	for _, f := range files {
		lines = append(lines, formatCommitFileRow(f, wrapW, styles))
	}
	return lines
}

func collectCommitFiles(ctx commitResolvedContext) []engine.CommitFileStat {
	if ctx.localDetail != nil && len(ctx.localDetail.Files) > 0 {
		return ctx.localDetail.Files
	}
	if ctx.extras != nil && len(ctx.extras.Files) > 0 {
		out := make([]engine.CommitFileStat, 0, len(ctx.extras.Files))
		for _, rf := range ctx.extras.Files {
			out = append(out, engine.CommitFileStat{
				Path:      rf.Path,
				Status:    normalizeRemoteFileStatus(rf.Status),
				Additions: rf.Additions,
				Deletions: rf.Deletions,
			})
		}
		return out
	}
	return nil
}

func normalizeRemoteFileStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "added", "a":
		return "A"
	case "removed", "deleted", "d":
		return "D"
	case "renamed", "r":
		return "R"
	case "copied", "c":
		return "C"
	case "modified", "changed", "m", "":
		return "M"
	default:
		clean := sanitizeSingleLine(strings.TrimSpace(status))
		if clean == "" {
			return "M"
		}
		return strings.ToUpper(clean[:1])
	}
}

func formatCommitFileRow(f engine.CommitFileStat, maxW int, styles theme.Styles) string {
	status := sanitizeSingleLine(strings.TrimSpace(f.Status))
	if status == "" {
		status = "M"
	} else {
		status = strings.ToUpper(status[:1])
	}

	var statusStyled string
	switch status {
	case "A":
		statusStyled = styles.Success.Render(status)
	case "D":
		statusStyled = styles.Error.Render(status)
	case "R", "C":
		statusStyled = styles.Accent.Render(status)
	default:
		statusStyled = styles.Warning.Render(status)
	}

	pathText := sanitizeSingleLine(strings.TrimSpace(f.Path))
	if oldPath := sanitizeSingleLine(strings.TrimSpace(f.OldPath)); oldPath != "" && status == "R" {
		pathText = oldPath + " -> " + pathText
	}
	if pathText == "" {
		pathText = "(unknown)"
	}

	var badgeStyled string
	if f.IsBinary {
		badgeStyled = styles.Muted.Render("[bin]")
	} else {
		badgeStyled = styles.Success.Render(fmt.Sprintf("+%d", f.Additions)) +
			styles.Muted.Render("/") +
			styles.Error.Render(fmt.Sprintf("-%d", f.Deletions))
	}

	prefix := statusStyled + " "
	prefixW := lipgloss.Width(prefix)
	if prefixW >= maxW {
		return truncateCell(status, maxW)
	}

	rem := maxW - prefixW
	badgeW := lipgloss.Width(badgeStyled)
	if badgeW > 0 && rem-badgeW-1 >= 6 {
		return prefix + truncateCell(pathText, rem-badgeW-1) + " " + badgeStyled
	}
	return prefix + truncateCell(pathText, rem)
}

func renderPatchDiffSection(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	heading := "Patch Diff"
	if wrapW >= len(heading)+12 {
		heading += "  [d: files]"
	}
	lines := []string{styles.TitleFocused.Render(truncateCell(heading, wrapW))}

	if st.detailLoading && (ctx.localDetail == nil || ctx.localDetail.Patch == "") {
		lines = append(lines, styles.Warning.Render(truncateCell("Loading patch diff...", wrapW)))
		return lines
	}

	if ctx.localDetail == nil {
		msg := "(no patch diff available)"
		if !st.isLocal {
			msg = "Unified patch diff is available for local repositories."
		}
		for _, wl := range wrapCellText(msg, wrapW) {
			lines = append(lines, styles.Muted.Render(wl))
		}
		return lines
	}

	if ctx.localDetail.PatchTruncated {
		lines = append(lines, styles.Warning.Render(truncateCell("[diff truncated — showing first 64 KiB]", wrapW)))
	}

	normalized := strings.ReplaceAll(ctx.localDetail.Patch, "\r\n", "\n")
	if strings.TrimSpace(normalized) == "" {
		lines = append(lines, styles.Muted.Render(truncateCell("(empty patch)", wrapW)))
		return lines
	}

	rawLines := strings.Split(normalized, "\n")
	if len(rawLines) > 1 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	for _, raw := range rawLines {
		lines = append(lines, styleDiffLine(raw, wrapW, styles))
	}
	return lines
}

func styleDiffLine(raw string, maxW int, styles theme.Styles) string {
	clean := sanitizeSingleLine(raw)
	clipped := truncateCell(clean, maxW)
	switch {
	case strings.HasPrefix(clean, "diff --git"):
		return styles.TitleFocused.Render(clipped)
	case strings.HasPrefix(clean, "+++ "), strings.HasPrefix(clean, "--- "):
		return styles.Title.Render(clipped)
	case strings.HasPrefix(clean, "index "):
		return styles.Muted.Render(clipped)
	case strings.HasPrefix(clean, "@@"):
		return styles.Accent.Render(clipped)
	case strings.HasPrefix(clean, "+"):
		return styles.Success.Render(clipped)
	case strings.HasPrefix(clean, "-"):
		return styles.Error.Render(clipped)
	default:
		return clipped
	}
}

func renderCommitCommentsSection(
	st commitsViewState,
	ctx commitResolvedContext,
	wrapW int,
	styles theme.Styles,
) []string {
	var comments []providers.CommitComment
	if ctx.extras != nil {
		comments = ctx.extras.Comments
	}

	heading := fmt.Sprintf("Comments (%d)", len(comments))
	lines := []string{styles.TitleFocused.Render(truncateCell(heading, wrapW))}

	if len(comments) == 0 {
		if st.extrasLoading {
			lines = append(lines, styles.Warning.Render(truncateCell("Loading comments...", wrapW)))
		} else {
			lines = append(lines, styles.Muted.Render(truncateCell("(no comments)", wrapW)))
		}
		return lines
	}

	for i, c := range comments {
		if i > 0 {
			lines = append(lines, "")
		}
		author := sanitizeSingleLine(strings.TrimSpace(c.Author))
		if author == "" {
			author = "unknown"
		}
		headerParts := []string{"@" + author}
		if path := sanitizeSingleLine(strings.TrimSpace(c.Path)); path != "" {
			if c.Line > 0 {
				headerParts = append(headerParts, fmt.Sprintf("%s:%d", path, c.Line))
			} else {
				headerParts = append(headerParts, path)
			}
		}
		if date := formatCommitShortDate(c.CreatedAt); date != "" {
			headerParts = append(headerParts, date)
		}
		lines = append(lines, styles.Accent.Render(truncateCell(strings.Join(headerParts, " · "), wrapW)))

		mdLines := renderMarkdownLines(c.Body, wrapW, styles)
		if len(mdLines) > 0 {
			lines = append(lines, mdLines...)
		} else {
			lines = append(lines, styles.Muted.Render(truncateCell("(empty comment)", wrapW)))
		}
	}

	return lines
}

func sanitizeSingleLine(s string) string {
	if s == "" {
		return ""
	}
	clean := sanitizeMarkdownInput(s)
	if strings.ContainsRune(clean, '\n') {
		clean = strings.ReplaceAll(clean, "\n", " ")
	}
	return clean
}

func shortSHA(hash string) string {
	h := sanitizeSingleLine(strings.TrimSpace(hash))
	if len(h) <= 7 {
		return h
	}
	return h[:7]
}

func formatCommitShortDate(raw string) string {
	s := sanitizeSingleLine(strings.TrimSpace(raw))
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
