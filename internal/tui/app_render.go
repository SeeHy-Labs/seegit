package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func (a *App) renderContent() string {
	if a.width <= 0 || a.height <= 0 {
		return ""
	}
	a.recomputeLayout()

	bodyH := max(1, a.height-a.layout.TopBar.H-statusBarHeight)

	var topBar string
	if a.layout.TopBar.H > 0 {
		selCnt := 0
		if a.tree != nil {
			selCnt = a.tree.SelectedCount()
		}
		selBytes, hasSizes := a.selectedBytes()
		var updateAvailableVer string
		if a.updateInfo != nil && a.updateInfo.UpdateAvailable && !a.updateApplied {
			updateAvailableVer = strings.TrimSpace(a.updateInfo.LatestVersion)
		}
		topBar = renderTopBarFull(
			a.screen,
			a.browseTab,
			a.currentURL,
			a.currentRef,
			selCnt,
			selBytes,
			hasSizes,
			a.hoverActionBtn,
			a.hoverSettingsBtn,
			a.showSettings,
			updateAvailableVer,
			a.width,
			a.styles,
		)
	}

	var body string
	switch {
	case a.showHelp:
		body = a.renderHelpOverlay(a.width, bodyH)
	case a.showSettings:
		body = a.renderSettingsModal(a.width, bodyH)
	default:
		switch a.screen {
		case ScreenOpen:
			body = a.renderOpenScreen(a.width, bodyH)
		case ScreenBrowse:
			if a.inputMode == inputRef {
				body = a.renderRefPickerModal(a.width, bodyH)
			} else {
				switch a.browseTab {
				case TabBranches:
					body = renderBranchesTab(a.branchesState(), a.width, bodyH, a.styles)
				case TabIssues:
					body = renderIssuesTab(a.issuesState(), a.width, bodyH, a.styles)
				case TabCommits:
					body = renderCommitsTab(a.commitsState(), a.width, bodyH, a.styles)
				default:
					body = a.renderBrowseScreen()
				}
			}
		case ScreenReview:
			sel, _ := a.tree.BuildSelection()
			body = renderReviewScreenFull(
				a.cfg.BinName,
				a.currentURL,
				a.currentRef,
				sel,
				a.mode,
				a.outDir,
				a.inputMode == inputOutDir,
				a.force,
				a.stripPrefix,
				a.width,
				bodyH,
				a.styles,
			)
		case ScreenFetch:
			sel, _ := a.tree.BuildSelection()
			body = renderFetchScreenFull(
				a.cfg.BinName,
				a.currentURL,
				a.currentRef,
				sel,
				a.mode,
				a.outDir,
				a.force,
				a.stripPrefix,
				a.fetching,
				a.fetchEvents,
				a.fetchResult,
				a.fetchErr,
				a.spinner.View(),
				a.spinnerTick,
				a.width,
				bodyH,
				a.styles,
			)
		}
	}

	bar := renderStatusBarWithToast(a.screen, a.statusHints(), a.palette.Name, a.toastMsg, a.width, a.styles)
	if topBar != "" {
		return lipgloss.JoinVertical(lipgloss.Left, topBar, body, bar)
	}
	return lipgloss.JoinVertical(lipgloss.Left, body, bar)
}

func (a *App) renderOpenScreen(width, height int) string {
	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 76, a.styles)

	var lines []string
	lines = append(lines, a.styles.TitleFocused.Render(truncateCell("Open Git Repository", innerW)))
	lines = append(lines, a.styles.Muted.Render(truncateCell("Enter an HTTPS/SSH URL or owner/repo shorthand, then press Enter.", innerW)))
	lines = append(lines, "")

	urlVal := a.urlInput
	if a.openField == 0 {
		urlVal = a.styles.Cursor.Render(urlVal + "▌")
	}
	refVal := a.openRefInput
	if a.openField == 1 {
		refVal = a.styles.Cursor.Render(refVal + "▌")
	}

	lines = append(lines, fmt.Sprintf("URL: %s", urlVal))
	lines = append(lines, fmt.Sprintf("Ref: %s %s", refVal, a.styles.Muted.Render("(optional: branch, tag, or commit)")))
	lines = append(lines, "")

	if len(a.repos) > 0 {
		lines = append(lines, a.styles.Title.Render("Recent repositories:"))
		for i, r := range a.repos {
			prefix := "  "
			if i == a.recentCursor {
				prefix = "> "
			}
			label := prefix + r.DisplayLabel() + " (" + r.URL + ")"
			if i == a.recentCursor {
				lines = append(lines, a.styles.Cursor.Render(padRightCell(truncateCell(label, innerW), innerW)))
			} else {
				lines = append(lines, truncateCell(label, innerW))
			}
		}
	}

	if a.loadErr != nil {
		lines = append(lines, "")
		lines = append(lines, a.styles.Error.Render(truncateCell("Error: "+a.loadErr.Error(), innerW)))
	}

	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

func (a *App) renderBrowseScreen() string {
	sidebarView := renderSidebarWithHover(
		a.repos,
		a.activeRepo,
		a.hoverSidebarRow,
		a.hoverOpenBtn,
		a.layout.SidebarCollapsed,
		a.focus == focusSidebar,
		a.layout.Sidebar.W,
		a.layout.Sidebar.H,
		a.styles,
	)

	treeView := a.renderTreePane(a.layout.Tree.W, a.layout.Tree.H)

	if !a.layout.ShowPreview {
		return lipgloss.JoinHorizontal(lipgloss.Top, sidebarView, treeView)
	}

	sel, _ := a.tree.BuildSelection()
	previewView := renderPreviewWithPeekOptions(
		a.tree.CurrentRow(),
		a.repoMeta,
		a.peekedFile,
		a.peekingPath,
		a.peekErr,
		a.previewScroll,
		a.previewRawMode,
		a.cfg.NoColor,
		a.cfg.BinName,
		a.currentURL,
		a.currentRef,
		sel,
		a.mode,
		a.outDir,
		a.force,
		a.stripPrefix,
		a.focus == focusPreview,
		a.layout.Preview.W,
		a.layout.Preview.H,
		a.styles,
	)

	return lipgloss.JoinHorizontal(lipgloss.Top, sidebarView, treeView, previewView)
}

func (a *App) renderRefPickerModal(width, height int) string {
	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 72, a.styles)

	var lines []string
	lines = append(lines, a.styles.TitleFocused.Render(truncateCell("Switch Ref", innerW)))
	if a.currentRef != "" {
		lines = append(lines, a.styles.Muted.Render(truncateCell("Current: "+a.currentRef, innerW)))
	} else {
		lines = append(lines, a.styles.Muted.Render(truncateCell("Current: default branch", innerW)))
	}
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("Filter / Ref: %s", a.styles.Cursor.Render(a.refInput+"▌")))
	lines = append(lines, "")

	switch {
	case a.loadingRefs:
		lines = append(lines, a.styles.Warning.Render(truncateCell(a.spinner.View()+" Loading branches and tags...", innerW)))
	case a.refsErr != nil:
		lines = append(lines, a.styles.Error.Render(truncateCell("Could not load refs: "+a.refsErr.Error(), innerW)))
		lines = append(lines, a.styles.Muted.Render(truncateCell("Type a branch, tag, or commit SHA and press Enter.", innerW)))
	default:
		filtered := a.filteredRefs()
		if len(filtered) == 0 {
			if strings.TrimSpace(a.refInput) != "" {
				lines = append(lines, a.styles.Muted.Render(truncateCell("No matching ref — press Enter to load "+strings.TrimSpace(a.refInput), innerW)))
			} else {
				lines = append(lines, a.styles.Muted.Render(truncateCell("No branches or tags found. Type a ref/SHA and press Enter.", innerW)))
			}
		} else {
			avail := max(1, maxInnerH-len(lines)-2)
			start := 0
			if a.refCursor >= avail {
				start = a.refCursor - avail + 1
			}
			end := min(len(filtered), start+avail)
			for i := start; i < end; i++ {
				r := filtered[i]
				if i == a.refCursor {
					lines = append(lines, a.styles.Cursor.Render(padRightCell(truncateCell("> "+r, innerW), innerW)))
				} else {
					lines = append(lines, truncateCell("  "+r, innerW))
				}
			}
		}
	}

	if len(lines) < maxInnerH {
		lines = append(lines, "")
	}
	if len(lines) < maxInnerH {
		lines = append(lines, a.styles.KeyHint.Render(truncateCell("↑↓: select · Type: filter or SHA · Enter: switch · Esc: cancel", innerW)))
	}
	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

func (a *App) renderTreePane(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	paneStyle := a.styles.Pane
	titleStyle := a.styles.Title
	if a.focus == focusTree {
		paneStyle = a.styles.PaneFocused
		titleStyle = a.styles.TitleFocused
	}

	innerW := max(1, width-2)
	innerH := max(1, height-2)

	// Header row (1 row, aligns with HitTreeRow starting at Y = Tree.Y + 2).
	headerText := repoLabel(a.currentURL)
	if a.currentRef != "" {
		headerText += " @" + a.currentRef
	}
	switch a.inputMode {
	case inputFilter:
		headerText = "Filter: /" + a.filterInput + "▌"
	case inputRef:
		headerText = "Ref: " + a.refInput + "▌"
	default:
		if a.tree.SelectedOnly() {
			headerText += " [SELECTED]"
		}
		if a.tree.Filter() != "" {
			headerText += " [/" + a.tree.Filter() + "]"
		}
		if cnt := a.tree.SelectedCount(); cnt > 0 {
			headerText += fmt.Sprintf(" (%d selected)", cnt)
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, titleStyle.Render(truncateCell(headerText, innerW)))

	bodyRows := max(0, innerH-1)
	switch {
	case a.loadingTree:
		if bodyRows > 0 {
			loadingText := a.spinner.View() + " Loading repository tree..."
			lines = append(lines, a.styles.Warning.Render(truncateCell(loadingText, innerW)))
		}
	case a.loadErr != nil:
		if bodyRows > 0 {
			lines = append(lines, a.styles.Error.Render(truncateCell("Error: "+a.loadErr.Error(), innerW)))
		}
	case a.tree.Len() == 0:
		if bodyRows > 0 {
			msg := "Empty tree"
			if a.tree.SelectedOnly() {
				msg = "No selected items"
			} else if a.tree.Filter() != "" {
				msg = "No matching paths"
			}
			lines = append(lines, a.styles.Muted.Render(truncateCell(msg, innerW)))
		}
	default:
		total := a.tree.Len()
		showScrollbar := total > bodyRows && bodyRows > 0 && innerW >= 6
		rowW := innerW
		if showScrollbar {
			rowW = innerW - 1
		}

		rows, offset, cursorIdx := a.tree.VisibleSlice(bodyRows)

		var thumbTop, thumbH int
		if showScrollbar {
			thumbTop, thumbH = scrollbarMetrics(offset, total, bodyRows)
		}

		for i, row := range rows {
			isHover := i == a.hoverTreeRow && i != cursorIdx
			line := a.formatTreeRow(row, rowW, i == cursorIdx, isHover)
			if showScrollbar {
				line = withScrollbar(line, i, rowW, thumbTop, thumbH, a.styles)
			}
			lines = append(lines, line)
		}
	}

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

func (a *App) formatTreeRow(row TreeRow, maxW int, isCursor bool, isHover bool) string {
	guidePlain := ""
	guideStyled := ""
	if row.Depth > 0 {
		guidePlain = strings.Repeat("│ ", row.Depth-1) + "├─ "
		guideStyled = a.styles.TreeGuide.Render(guidePlain)
	}

	var mark string
	switch row.SelectState {
	case SelectAll:
		mark = a.styles.Selected.Render("[x]")
	case SelectPartial:
		mark = a.styles.Partial.Render("[-]")
	default:
		mark = a.styles.Unselected.Render("[ ]")
	}

	chevron := "  "
	icon := "· "
	name := row.Name
	if a.tree.Filter() != "" {
		name = row.Path
	}
	if row.IsDir {
		if row.Expanded {
			chevron = "▾ "
		} else {
			chevron = "▸ "
		}
		icon = "◆ "
		if !strings.HasSuffix(name, "/") {
			name += "/"
		}
	} else {
		switch row.Kind {
		case engine.KindSymlink:
			icon = "↗ "
		case engine.KindSubmodule:
			icon = "◈ "
		default:
			if row.Executable {
				icon = "▸ "
			}
		}
	}

	suffix := ""
	switch row.Kind {
	case engine.KindSymlink:
		suffix = " [symlink]"
	case engine.KindSubmodule:
		suffix = " [submodule]"
	default:
		if row.Executable {
			suffix = " [exec]"
		}
	}

	if isCursor {
		plain := fmt.Sprintf("%s%s %s%s%s%s", guidePlain, plainSelectMark(row.SelectState), chevron, icon, name, suffix)
		return a.styles.Cursor.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}
	if isHover {
		plain := fmt.Sprintf("%s%s %s%s%s%s", guidePlain, plainSelectMark(row.SelectState), chevron, icon, name, suffix)
		return a.styles.RowHover.Render(padRightCell(truncateCell(plain, maxW), maxW))
	}

	iconStyled := icon
	if row.IsDir {
		iconStyled = a.styles.TitleFocused.Render(icon)
	} else if row.Executable || row.Kind == engine.KindSymlink || row.Kind == engine.KindSubmodule {
		iconStyled = a.styles.Accent.Render(icon)
	} else {
		iconStyled = a.styles.Muted.Render(icon)
	}

	prefix := fmt.Sprintf("%s%s %s%s", guideStyled, mark, chevron, iconStyled)
	avail := max(1, maxW-lipgloss.Width(prefix))
	return prefix + truncateCell(name+suffix, avail)
}

func plainSelectMark(state SelectState) string {
	switch state {
	case SelectAll:
		return "[x]"
	case SelectPartial:
		return "[-]"
	default:
		return "[ ]"
	}
}

func (a *App) renderHelpOverlay(width, height int) string {
	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 82, a.styles)

	helpLines := []string{
		a.styles.TitleFocused.Render(truncateCell("Keyboard & Mouse Reference", innerW)),
		"",
		truncateCell("  1 / 2 / 3 / 4    Switch tabs (Files / Branches / Issues / Commits)", innerW),
		truncateCell("  ↑/↓ or j/k       Move cursor", innerW),
		truncateCell("  →/← or l/h       Expand / collapse folder (e/C: subtree)", innerW),
		truncateCell("  Space / a / c    Toggle / select all in folder / clear all", innerW),
		truncateCell("  S / v / m / /    Selected-only / peek / m: raw/md|hex / fuzzy-find", innerW),
		truncateCell("  Preview scroll   J/K or Tab + ↑/↓/PgUp/PgDn/g/G (Esc: back to tree)", innerW),
		truncateCell("  b / O            Switch ref picker / open another repository", innerW),
		truncateCell("  Tab 2 Branches   Tab: pane · Enter: checkout/open ref or commit · r", innerW),
		truncateCell("  Tab 3 Issues     /: filter (Esc clear) · f: type · s: open/closed/all", innerW),
		truncateCell("                   J/K/PgUp/PgDn: scroll · o: open URL · y: copy · Enter/r", innerW),
		truncateCell("  Tab 4 Commits    /: filter · a: branch/all · d: diff · J/K/ctrl+d/u: scroll", innerW),
		truncateCell("                   y: SHA · o: open URL · Enter: detail/browse · r: refresh", innerW),
		truncateCell("  y / p / [        Copy command / toggle preview / collapse sidebar", innerW),
		truncateCell("  Enter            Review & fetch (Review: m mode, o out, f force, x strip)", innerW),
		truncateCell("  , / t / ? / q    Settings / cycle theme / close help / quit", innerW),
		a.styles.Muted.Render(truncateCell("Mouse: click tree row to toggle · click Export → to review · click ⚙ for settings · click + Open to add repo · click repo to switch · drag divider · click theme to cycle", innerW)),
	}

	lines := make([]string, 0, len(helpLines))
	lines = append(lines, helpLines...)
	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

func (a *App) statusHints() string {
	if a.showHelp {
		return "?: close help · q: quit"
	}
	if a.showSettings {
		return "↑↓: move · ←→/Enter: select/toggle · ,/Esc: close · q: quit"
	}
	switch a.screen {
	case ScreenOpen:
		if a.currentURL != "" {
			return "Enter: open · Tab: switch field · ↑↓: recent · Esc: back"
		}
		return "Enter: open · Tab: switch field · ↑↓: recent · Esc: quit"
	case ScreenBrowse:
		switch a.inputMode {
		case inputFilter:
			return "Type to filter · Enter: keep · Esc: clear"
		case inputIssueFilter:
			return "Type to filter issues · Enter: keep · Esc: clear"
		case inputCommitsFilter:
			return "Type to filter commits · Enter: keep · Esc: clear"
		case inputRef:
			return "↑↓: choose · Type: filter/SHA · Enter: load · Esc: cancel"
		default:
			switch a.browseTab {
			case TabBranches:
				if a.focusGraph {
					return "1:Files [2:Branches/Graph] 3:Issues 4:Commits · ↑↓: move · Tab: branches · Enter: browse commit · r: refresh · ?: help · q: quit"
				}
				return "1:Files [2:Branches] 3:Issues 4:Commits · ↑↓: move · Tab: graph · Enter: checkout/open · r: refresh · ?: help · q: quit"
			case TabIssues:
				return "1:Files 2:Branches [3:Issues] 4:Commits · ↑↓: move · J/K: scroll · /: filter · f: type · s: state · o: open · y: copy · Enter: PR · r: refresh · ?: help"
			case TabCommits:
				return "1:Files 2:Branches 3:Issues [4:Commits] · j/k: move · J/K: scroll · /: filter · a: scope · d: diff · y: SHA · o: open · Enter: browse/detail · r: refresh · ?: help"
			default:
				if a.focus == focusPreview {
					return "[1:Files/Preview] 2:Branches 3:Issues 4:Commits · ↑↓/PgUp/PgDn: scroll · m: raw/md|hex · Tab/Esc: tree · ?: help · q: quit"
				}
				return "[1:Files] 2:Branches 3:Issues 4:Commits · j/k: move · Space: select · v: peek · m: raw/md|hex · J/K: scroll · /: filter · b: ref · y: copy · Enter: review · ?: help"
			}
		}
	case ScreenReview:
		if a.inputMode == inputOutDir {
			return "Type output path · Enter/Esc: done"
		}
		if a.mode == engine.Export {
			return "Enter: fetch · m/Tab: mode · o: output · f: --force · x: --strip-prefix · y: copy · ,: settings · Esc: back · q: quit"
		}
		return "Enter: fetch · m/Tab: mode · o: output · f: --force · y: copy · ,: settings · Esc: back · q: quit"
	case ScreenFetch:
		return "y: copy · ,: settings · Esc: back to browse · q: quit"
	default:
		return "q: quit"
	}
}
