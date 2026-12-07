package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func (a *App) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()
	if keyStr == "ctrl+c" {
		return a, tea.Quit
	}

	if a.showHelp {
		switch keyStr {
		case "?", "esc", "q":
			a.showHelp = false
		}
		return a, nil
	}

	if a.showSettings {
		return a.handleSettingsKey(msg)
	}

	switch a.screen {
	case ScreenOpen:
		return a.handleOpenKey(msg)
	case ScreenBrowse:
		return a.handleBrowseKey(msg)
	case ScreenReview:
		return a.handleReviewKey(msg)
	case ScreenFetch:
		return a.handleFetchKey(msg)
	}
	return a, nil
}

func (a *App) handleOpenKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()
	switch keyStr {
	case "esc":
		if a.currentURL != "" {
			a.screen = ScreenBrowse
			a.loadErr = nil
			return a, nil
		}
		return a, tea.Quit
	case "tab":
		a.openField = (a.openField + 1) % 2
		return a, nil
	case "up":
		if len(a.repos) > 0 && a.recentCursor > 0 {
			a.recentCursor--
		}
		return a, nil
	case "down":
		if len(a.repos) > 0 && a.recentCursor < len(a.repos)-1 {
			a.recentCursor++
		}
		return a, nil
	case "enter":
		targetURL := strings.TrimSpace(a.urlInput)
		targetRef := strings.TrimSpace(a.openRefInput)
		if targetURL == "" && len(a.repos) > 0 && a.recentCursor >= 0 && a.recentCursor < len(a.repos) {
			targetURL = a.repos[a.recentCursor].URL
			if targetRef == "" {
				targetRef = a.repos[a.recentCursor].Ref
			}
		}
		if targetURL == "" {
			return a, nil
		}
		resolvedURL, resolvedRef, dlPath := resolveDeepLinkInput(targetURL, targetRef)
		return a, a.switchRepo(resolvedURL, resolvedRef, dlPath)
	case "backspace":
		if a.openField == 0 {
			a.urlInput = dropLastRune(a.urlInput)
		} else {
			a.openRefInput = dropLastRune(a.openRefInput)
		}
		return a, nil
	case "ctrl+u":
		if a.openField == 0 {
			a.urlInput = ""
		} else {
			a.openRefInput = ""
		}
		return a, nil
	}

	if msg.Text != "" {
		if a.openField == 0 {
			a.urlInput += msg.Text
		} else {
			a.openRefInput += msg.Text
		}
	}
	return a, nil
}

func (a *App) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if a.showHelp || a.showSettings {
		return a, nil
	}
	text := sanitizePaste(msg.Content)
	if text == "" {
		return a, nil
	}

	switch a.screen {
	case ScreenOpen:
		if a.openField == 0 {
			a.urlInput += text
		} else {
			a.openRefInput += text
		}
	case ScreenBrowse:
		switch a.inputMode {
		case inputFilter:
			a.filterInput += text
			if a.tree != nil {
				a.tree.SetFilter(a.filterInput)
			}
		case inputIssueFilter:
			a.issueFilterInput += text
			a.issueCursor = 0
			a.issueDetailScroll = 0
		case inputCommitsFilter:
			a.commitsFilterInput += text
			a.commitsCursor = 0
			a.commitsDetailScroll = 0
			return a, a.hydrateSelectedCommitCmd(false)
		case inputRef:
			a.refInput += text
		}
	case ScreenReview:
		if a.inputMode == inputOutDir {
			a.outDir += text
		}
	}
	return a, nil
}

func (a *App) handleFileFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	prevPath := currentTreePath(a.tree)
	switch msg.String() {
	case "esc":
		a.inputMode = inputNone
		a.filterInput = ""
		a.tree.SetFilter("")
	case "enter":
		a.inputMode = inputNone
	case "backspace":
		a.filterInput = dropLastRune(a.filterInput)
		a.tree.SetFilter(a.filterInput)
	default:
		if msg.Text != "" {
			a.filterInput += msg.Text
			a.tree.SetFilter(a.filterInput)
		}
	}
	a.onTreePathChanged(prevPath)
	return a, nil
}

func (a *App) handleIssueFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		a.inputMode = inputNone
		a.issueFilterInput = ""
		a.issueCursor = 0
		a.issueDetailScroll = 0
	case "enter":
		a.inputMode = inputNone
		a.issueCursor = clampIndex(a.issueCursor, len(a.filteredIssues()))
	case "backspace":
		a.issueFilterInput = dropLastRune(a.issueFilterInput)
		a.issueCursor = 0
		a.issueDetailScroll = 0
	case "ctrl+u":
		a.issueFilterInput = ""
		a.issueCursor = 0
		a.issueDetailScroll = 0
	default:
		if msg.Text != "" {
			a.issueFilterInput += msg.Text
			a.issueCursor = 0
			a.issueDetailScroll = 0
		}
	}
	return a, nil
}

func (a *App) handleCommitsFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		a.inputMode = inputNone
		a.commitsFilterInput = ""
		a.commitsCursor = 0
		a.commitsDetailScroll = 0
		return a, a.hydrateSelectedCommitCmd(false)
	case "enter":
		a.inputMode = inputNone
		a.commitsCursor = clampIndex(a.commitsCursor, len(a.filteredCommits()))
		return a, nil
	case "backspace":
		a.commitsFilterInput = dropLastRune(a.commitsFilterInput)
		a.commitsCursor = 0
		a.commitsDetailScroll = 0
		return a, a.hydrateSelectedCommitCmd(false)
	case "ctrl+u":
		a.commitsFilterInput = ""
		a.commitsCursor = 0
		a.commitsDetailScroll = 0
		return a, a.hydrateSelectedCommitCmd(false)
	default:
		if msg.Text != "" {
			a.commitsFilterInput += msg.Text
			a.commitsCursor = 0
			a.commitsDetailScroll = 0
			return a, a.hydrateSelectedCommitCmd(false)
		}
	}
	return a, nil
}

func (a *App) handleRefPickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		a.inputMode = inputNone
		a.loadingRefs = false
	case "up":
		if a.refCursor > 0 {
			a.refCursor--
		}
	case "down":
		if filtered := a.filteredRefs(); a.refCursor < len(filtered)-1 {
			a.refCursor++
		}
	case "enter":
		filtered := a.filteredRefs()
		newRef := strings.TrimSpace(a.refInput)
		if len(filtered) > 0 && a.refCursor >= 0 && a.refCursor < len(filtered) {
			newRef = filtered[a.refCursor]
		}
		a.inputMode = inputNone
		a.loadingRefs = false
		a.currentRef = newRef
		a.repoMeta = nil
		a.resetTabPreviewState()
		a.loadingTree = true
		a.loadErr = nil
		a.ensureRepo(a.currentURL, newRef, StatusBrowsing)
		return a, tea.Batch(a.loadRepoCmd(a.currentURL, newRef), a.spinner.Tick)
	case "backspace":
		a.refInput = dropLastRune(a.refInput)
		a.refCursor = 0
	case "ctrl+u":
		a.refInput = ""
		a.refCursor = 0
	default:
		if msg.Text != "" {
			a.refInput += msg.Text
			a.refCursor = 0
		}
	}
	return a, nil
}

func (a *App) handleBrowseKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch a.inputMode {
	case inputFilter:
		return a.handleFileFilterKey(msg)
	case inputIssueFilter:
		return a.handleIssueFilterKey(msg)
	case inputCommitsFilter:
		return a.handleCommitsFilterKey(msg)
	case inputRef:
		return a.handleRefPickerKey(msg)
	}

	keyStr := msg.String()

	// Global browse tab switching (1: Files, 2: Branches, 3: Issues, 4: Commits).
	switch keyStr {
	case "1":
		a.browseTab = TabFiles
		return a, nil
	case "2":
		return a, a.switchToBranchesTab()
	case "3":
		return a, a.switchToIssuesTab()
	case "4":
		return a, a.switchToCommitsTab()
	}

	switch a.browseTab {
	case TabBranches:
		return a.handleBranchesTabKey(msg)
	case TabIssues:
		return a.handleIssuesTabKey(msg)
	case TabCommits:
		return a.handleCommitsTabKey(msg)
	}

	if a.handlePreviewKey(keyStr) {
		return a, nil
	}

	prevPath := currentTreePath(a.tree)

	switch keyStr {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "tab":
		if a.layout.ShowPreview {
			if a.focus == focusPreview {
				a.focus = focusTree
			} else {
				a.focus = focusPreview
			}
		}
	case "up", "k":
		a.tree.MoveUp()
		a.peekErr = nil
	case "down", "j":
		a.tree.MoveDown()
		a.peekErr = nil
	case "pgup":
		a.tree.PageUp(a.treeViewportHeight())
		a.peekErr = nil
	case "pgdown":
		a.tree.PageDown(a.treeViewportHeight())
		a.peekErr = nil
	case "g":
		a.tree.GoTop()
		a.peekErr = nil
	case "G":
		a.tree.GoBottom()
		a.peekErr = nil
	case "right", "l":
		a.tree.Expand()
		a.peekErr = nil
	case "left", "h":
		a.tree.Collapse()
		a.peekErr = nil
	case "e":
		a.tree.ExpandAllInCurrent()
		a.peekErr = nil
	case "C":
		a.tree.CollapseAllInCurrent()
		a.peekErr = nil
	case "space", " ":
		a.tree.ToggleSelect()
	case "a":
		a.tree.SelectAllInCurrentFolder()
	case "c":
		a.tree.ClearSelection()
		return a, a.showToastCmd("Selection cleared")
	case "S":
		a.tree.SetSelectedOnly(!a.tree.SelectedOnly())
		a.peekErr = nil
	case "v":
		if row := a.tree.CurrentRow(); row != nil && !row.IsDir {
			if !a.layout.ShowPreview {
				show := true
				a.previewToggle = &show
				a.recomputeLayout()
			}
			a.peekingPath = row.Path
			a.peekErr = nil
			a.previewScroll = 0
			a.previewRawMode = false
			return a, tea.Batch(a.peekFileCmd(a.currentURL, a.currentRef, row.Path), a.spinner.Tick)
		}
	case "/":
		a.inputMode = inputFilter
		a.filterInput = a.tree.Filter()
	case "b":
		a.inputMode = inputRef
		a.refInput = ""
		a.refCursor = 0
		a.availableRefs = nil
		a.refsErr = nil
		a.loadingRefs = true
		return a, tea.Batch(a.loadRefsCmd(a.currentURL), a.spinner.Tick)
	case "p":
		next := !a.layout.ShowPreview
		a.previewToggle = &next
		if !next && a.focus == focusPreview {
			a.focus = focusTree
		}
		a.recomputeLayout()
	case "ctrl+b", "[":
		a.sidebarCollapsed = !a.sidebarCollapsed
		a.recomputeLayout()
	case "O":
		a.openRepoModal()
	case "y":
		return a, a.copyCommandCmd()
	case "esc":
		if a.tree.Filter() != "" {
			a.filterInput = ""
			a.tree.SetFilter("")
		}
	case "enter":
		a.enterReviewScreen()
	default:
		if msg.Code == tea.KeySpace {
			a.tree.ToggleSelect()
		}
	}
	a.onTreePathChanged(prevPath)
	return a, nil
}

func (a *App) handlePreviewKey(keyStr string) bool {
	if !a.layout.ShowPreview {
		return false
	}
	switch keyStr {
	case "m":
		if a.hasActivePeek() {
			a.previewRawMode = !a.previewRawMode
			a.previewScroll = 0
			return true
		}
		return false
	case "J":
		a.scrollPreview(1)
		return true
	case "K":
		a.scrollPreview(-1)
		return true
	}
	if a.focus != focusPreview {
		return false
	}
	switch keyStr {
	case "up", "k":
		a.scrollPreview(-1)
	case "down", "j":
		a.scrollPreview(1)
	case "pgup":
		a.scrollPreview(-a.previewPageStep())
	case "pgdown":
		a.scrollPreview(a.previewPageStep())
	case "g":
		a.previewScroll = 0
	case "G":
		a.previewScroll = a.previewMaxScroll()
	case "esc":
		a.focus = focusTree
	default:
		return false
	}
	return true
}

func (a *App) handleBranchesTabKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "O":
		a.openRepoModal()
	case "tab":
		a.focusGraph = !a.focusGraph
	case "up", "k":
		a.moveBranchesCursor(-1)
	case "down", "j":
		a.moveBranchesCursor(1)
	case "r":
		if a.localRepoDir != "" || a.currentURL != "" {
			delete(a.overviewCache, a.currentTabCacheKey())
			a.loadingOverview = true
			a.overviewErr = nil
			return a, tea.Batch(a.loadOverviewCmd(), a.spinner.Tick)
		}
	case "enter":
		if a.focusGraph {
			if a.overview != nil && len(a.overview.Commits) > 0 {
				node := a.overview.Commits[clampIndex(a.graphCursor, len(a.overview.Commits))]
				sha := strings.TrimSpace(node.Hash)
				if sha == "" {
					sha = strings.TrimSpace(node.ShortHash)
				}
				if sha != "" {
					if strings.TrimSpace(a.currentURL) == "" {
						return a, a.showToastCmd("No remote URL — open a repo URL to browse commit files")
					}
					return a, a.switchToRefInFilesTab(sha)
				}
			}
			return a, nil
		}
		if a.localRepoDir != "" && a.overview != nil && a.overview.IsLocal && len(a.overview.Branches) > 0 {
			b := a.overview.Branches[clampIndex(a.branchCursor, len(a.overview.Branches))]
			if !b.IsRemote {
				return a, a.checkoutBranchCmd(a.localRepoDir, b.Name)
			}
			if a.currentURL != "" {
				ref := b.Name
				if _, after, ok := strings.Cut(ref, "/"); ok && after != "" {
					ref = after
				}
				return a, a.switchToRefInFilesTab(ref)
			}
		} else if len(a.branchRemoteRefs) > 0 && a.currentURL != "" {
			ref := a.branchRemoteRefs[clampIndex(a.branchCursor, len(a.branchRemoteRefs))]
			return a, a.switchToRefInFilesTab(ref)
		}
	}
	return a, nil
}

func (a *App) handleIssuesTabKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "O":
		a.openRepoModal()
	case "/":
		a.inputMode = inputIssueFilter
	case "esc":
		if a.issueFilterInput != "" {
			a.issueFilterInput = ""
			a.issueCursor = 0
			a.issueDetailScroll = 0
		}
	case "up", "k":
		a.moveIssuesCursor(-1)
	case "down", "j":
		a.moveIssuesCursor(1)
	case "J":
		a.scrollIssueDetail(1)
	case "K":
		a.scrollIssueDetail(-1)
	case "pgdown":
		a.scrollIssueDetail(a.issueDetailPageStep())
	case "pgup":
		a.scrollIssueDetail(-a.issueDetailPageStep())
	case "f":
		a.issueFilter = a.issueFilter.Next()
		a.issueCursor = 0
		a.issueDetailScroll = 0
	case "s":
		a.issueState = a.issueState.Next()
		a.issueCursor = 0
		a.issueDetailScroll = 0
		if strings.TrimSpace(a.currentURL) != "" {
			delete(a.issuesCache, a.currentIssuesCacheKey())
			a.loadingIssues = true
			a.issuesErr = nil
			a.issuesUnsupported = false
			return a, tea.Batch(a.loadIssuesCmd(), a.spinner.Tick)
		}
	case "r":
		if strings.TrimSpace(a.currentURL) != "" {
			delete(a.issuesCache, a.currentIssuesCacheKey())
			a.loadingIssues = true
			a.issuesErr = nil
			a.issuesUnsupported = false
			return a, tea.Batch(a.loadIssuesCmd(), a.spinner.Tick)
		}
	case "o":
		filtered := a.filteredIssues()
		if len(filtered) > 0 {
			it := filtered[clampIndex(a.issueCursor, len(filtered))]
			safeURL, err := validateHTTPSURL(it.URL)
			if err != nil {
				return a, a.showToastCmd("Invalid or unsupported URL")
			}
			return a, a.openURLCmd(safeURL)
		}
	case "y":
		filtered := a.filteredIssues()
		if len(filtered) > 0 {
			it := filtered[clampIndex(a.issueCursor, len(filtered))]
			if u := strings.TrimSpace(it.URL); u != "" {
				return a, tea.Batch(
					tea.SetClipboard(u),
					a.showToastCmd("Copied URL!"),
				)
			}
		}
	case "enter":
		filtered := a.filteredIssues()
		if len(filtered) > 0 {
			it := filtered[clampIndex(a.issueCursor, len(filtered))]
			if it.IsPR && strings.TrimSpace(it.HeadBranch) != "" && a.currentURL != "" {
				return a, a.switchToRefInFilesTab(strings.TrimSpace(it.HeadBranch))
			}
		}
	}
	return a, nil
}

func (a *App) handleCommitsTabKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "O":
		a.openRepoModal()
	case "/":
		a.inputMode = inputCommitsFilter
	case "esc":
		if a.width < BreakpointMediumMin && a.commitsNarrowDetailOpen {
			a.commitsNarrowDetailOpen = false
			return a, nil
		}
		if a.commitsFilterInput != "" {
			a.commitsFilterInput = ""
			a.commitsCursor = 0
			a.commitsDetailScroll = 0
			return a, a.hydrateSelectedCommitCmd(false)
		}
	case "up", "k":
		return a, a.moveCommitsCursor(-1)
	case "down", "j":
		return a, a.moveCommitsCursor(1)
	case "pgup":
		if a.width < BreakpointMediumMin && a.commitsNarrowDetailOpen {
			avail, _ := a.commitDetailBounds()
			a.scrollCommitDetail(-max(1, avail-1))
			return a, nil
		}
		return a, a.moveCommitsCursor(-a.commitsListPageStep())
	case "pgdown":
		if a.width < BreakpointMediumMin && a.commitsNarrowDetailOpen {
			avail, _ := a.commitDetailBounds()
			a.scrollCommitDetail(max(1, avail-1))
			return a, nil
		}
		return a, a.moveCommitsCursor(a.commitsListPageStep())
	case "g":
		return a, a.setCommitsCursor(0)
	case "G":
		return a, a.setCommitsCursor(len(a.filteredCommits()) - 1)
	case "J":
		a.scrollCommitDetail(1)
	case "K":
		a.scrollCommitDetail(-1)
	case "ctrl+d":
		a.scrollCommitDetail(a.commitDetailHalfPageStep())
	case "ctrl+u":
		a.scrollCommitDetail(-a.commitDetailHalfPageStep())
	case "a":
		if a.localRepoDir == "" {
			return a, nil
		}
		a.commitsAllBranches = !a.commitsAllBranches
		a.commitsCursor = 0
		a.commitsDetailScroll = 0
		if cached, ok := a.commitsListCache[a.currentCommitsListCacheKey()]; ok {
			a.commitsLoading = false
			a.commitsErr = nil
			a.applyLoadedCommitsList(cached)
			return a, a.hydrateSelectedCommitCmd(true)
		}
		a.commitsLocal = nil
		a.commitsLoading = true
		a.commitsErr = nil
		a.commitsLocalDetail = nil
		a.commitsDetailLoading = false
		a.commitsDetailErr = nil
		a.commitsExtras = nil
		a.commitsExtrasLoading = false
		a.commitsExtrasErr = nil
		return a, tea.Batch(a.loadCommitsCmd(), a.spinner.Tick)
	case "d":
		a.commitsShowDiff = !a.commitsShowDiff
		a.commitsDetailScroll = 0
	case "y":
		if entry, ok := a.selectedCommitEntry(); ok {
			if sha := commitEntrySHA(entry); sha != "" {
				return a, tea.Batch(
					tea.SetClipboard(sha),
					a.showToastCmd("Copied SHA!"),
				)
			}
		}
	case "o":
		if entry, ok := a.selectedCommitEntry(); ok {
			commitURL := strings.TrimSpace(entry.CommitURL)
			if commitURL == "" && a.commitsExtras != nil {
				commitURL = strings.TrimSpace(a.commitsExtras.CommitURL)
			}
			safeURL, err := validateHTTPSURL(commitURL)
			if err != nil {
				return a, a.showToastCmd("Invalid or unsupported URL")
			}
			return a, a.openURLCmd(safeURL)
		}
	case "r":
		if a.localRepoDir != "" || strings.TrimSpace(a.currentURL) != "" {
			delete(a.commitsListCache, a.currentCommitsListCacheKey())
			if entry, ok := a.selectedCommitEntry(); ok {
				sha := commitEntrySHA(entry)
				if a.localRepoDir != "" && sha != "" {
					delete(a.commitsLocalDetailCache, commitDetailCacheKey{localDir: a.localRepoDir, sha: sha})
				}
				if a.currentURL != "" && sha != "" {
					delete(a.commitsExtrasCache, commitExtrasCacheKey{url: a.currentURL, sha: sha})
					delete(a.commitsExtrasBySHA, sha)
				}
				if a.currentURL != "" && entry.ShortHash != "" {
					delete(a.commitsExtrasCache, commitExtrasCacheKey{url: a.currentURL, sha: entry.ShortHash})
					delete(a.commitsExtrasBySHA, entry.ShortHash)
				}
			}
			a.commitsLoading = true
			a.commitsErr = nil
			a.commitsLocalDetail = nil
			a.commitsDetailLoading = false
			a.commitsDetailErr = nil
			a.commitsExtras = nil
			a.commitsExtrasLoading = false
			a.commitsExtrasErr = nil
			a.commitsDebounceSeq++
			return a, tea.Batch(a.loadCommitsCmd(), a.spinner.Tick)
		}
	case "enter":
		if entry, ok := a.selectedCommitEntry(); ok {
			if a.width < BreakpointMediumMin {
				a.commitsNarrowDetailOpen = !a.commitsNarrowDetailOpen
				return a, nil
			}
			if sha := commitEntrySHA(entry); sha != "" {
				if strings.TrimSpace(a.currentURL) == "" {
					return a, a.showToastCmd("No remote URL — open a repo URL to browse commit files")
				}
				return a, a.switchToRefInFilesTab(sha)
			}
		}
	}
	return a, nil
}

func (a *App) handleReviewKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()

	if a.inputMode == inputOutDir {
		switch keyStr {
		case "enter", "esc":
			a.inputMode = inputNone
		case "backspace":
			a.outDir = dropLastRune(a.outDir)
		default:
			if msg.Text != "" {
				a.outDir += msg.Text
			}
		}
		return a, nil
	}

	switch keyStr {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "esc":
		a.screen = ScreenBrowse
	case "m", "tab":
		if a.mode == engine.Export {
			a.mode = engine.SparseClone
		} else {
			a.mode = engine.Export
		}
	case "o":
		a.inputMode = inputOutDir
	case "f":
		a.force = !a.force
	case "x":
		if a.mode == engine.Export {
			a.stripPrefix = !a.stripPrefix
		}
	case "y":
		return a, a.copyCommandCmd()
	case "enter":
		a.screen = ScreenFetch
		a.fetching = true
		a.fetchErr = nil
		a.fetchResult = nil
		a.fetchEvents = nil
		a.setRepoStatus(a.currentURL, StatusFetching, nil)
		return a, tea.Batch(a.startFetchCmd(), a.spinner.Tick)
	}
	return a, nil
}

func (a *App) handleFetchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return a, tea.Quit
	case "?":
		a.showHelp = true
	case ",":
		a.openSettings()
	case "t":
		a.cycleTheme()
	case "y":
		return a, a.copyCommandCmd()
	case "esc":
		a.screen = ScreenBrowse
	case "enter":
		if !a.fetching {
			a.screen = ScreenBrowse
		}
	}
	return a, nil
}
