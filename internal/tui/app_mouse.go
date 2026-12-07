package tui

import tea "charm.land/bubbletea/v2"

func (a *App) handleMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return a.handleMouseClick(msg)
	case tea.MouseMotionMsg:
		return a.handleMouseMotion(msg)
	case tea.MouseReleaseMsg:
		a.draggingDivider = false
		return a, nil
	case tea.MouseWheelMsg:
		return a.handleMouseWheel(msg)
	}
	return a, nil
}

func (a *App) handleMouseMotion(msg tea.MouseMotionMsg) (tea.Model, tea.Cmd) {
	if a.draggingDivider {
		a.splitRatio = SplitRatioFromMouseX(a.layout, msg.X)
		a.recomputeLayout()
		a.clearHover()
		return a, nil
	}
	a.updateHover(msg.X, msg.Y)
	return a, nil
}

func (a *App) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if a.showSettings {
		items := a.settingsItems()
		switch msg.Button {
		case tea.MouseWheelUp:
			if a.settingsCursor > 0 {
				a.settingsCursor--
			}
		case tea.MouseWheelDown:
			if a.settingsCursor < len(items)-1 {
				a.settingsCursor++
			}
		}
		return a, nil
	}
	if a.screen == ScreenBrowse && !a.showHelp && a.inputMode == inputNone {
		switch a.browseTab {
		case TabBranches:
			switch msg.Button {
			case tea.MouseWheelUp:
				a.moveBranchesCursor(-1)
			case tea.MouseWheelDown:
				a.moveBranchesCursor(1)
			}
		case TabIssues:
			if a.width >= BreakpointMediumMin {
				listW, _ := issuesPaneWidths(a.width)
				if msg.X >= listW {
					switch msg.Button {
					case tea.MouseWheelUp:
						a.scrollIssueDetail(-1)
					case tea.MouseWheelDown:
						a.scrollIssueDetail(1)
					}
					return a, nil
				}
			}
			switch msg.Button {
			case tea.MouseWheelUp:
				a.moveIssuesCursor(-1)
			case tea.MouseWheelDown:
				a.moveIssuesCursor(1)
			}
		case TabCommits:
			if a.width >= BreakpointMediumMin {
				listW, _ := commitsPaneWidths(a.width)
				if msg.X >= listW {
					switch msg.Button {
					case tea.MouseWheelUp:
						a.scrollCommitDetail(-1)
					case tea.MouseWheelDown:
						a.scrollCommitDetail(1)
					}
					return a, nil
				}
			} else if a.commitsNarrowDetailOpen {
				switch msg.Button {
				case tea.MouseWheelUp:
					a.scrollCommitDetail(-1)
				case tea.MouseWheelDown:
					a.scrollCommitDetail(1)
				}
				return a, nil
			}
			switch msg.Button {
			case tea.MouseWheelUp:
				return a, a.moveCommitsCursor(-1)
			case tea.MouseWheelDown:
				return a, a.moveCommitsCursor(1)
			}
		default:
			if a.layout.ShowPreview && a.layout.Preview.Contains(msg.X, msg.Y) && a.hasActivePeek() {
				switch msg.Button {
				case tea.MouseWheelUp:
					a.scrollPreview(-1)
				case tea.MouseWheelDown:
					a.scrollPreview(1)
				}
			} else if a.tree != nil {
				prevPath := currentTreePath(a.tree)
				switch msg.Button {
				case tea.MouseWheelUp:
					a.tree.MoveUp()
					a.peekErr = nil
				case tea.MouseWheelDown:
					a.tree.MoveDown()
					a.peekErr = nil
				}
				a.onTreePathChanged(prevPath)
			}
		}
	}
	return a, nil
}

func (a *App) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return a, nil
	}

	if a.layout.HitThemePill(msg.X, msg.Y) {
		a.cycleTheme()
		return a, nil
	}

	if !a.showHelp && a.layout.HitSettingsBtn(msg.X, msg.Y) {
		a.toggleSettings()
		return a, nil
	}

	if a.screen != ScreenBrowse || a.showHelp || a.showSettings || a.inputMode == inputRef {
		return a, nil
	}

	if a.layout.HitActionBtn(msg.X, msg.Y) {
		a.enterReviewScreen()
		return a, nil
	}

	if a.browseTab != TabFiles {
		return a, nil
	}

	if a.layout.HitOpenBtn(msg.X, msg.Y) {
		a.openRepoModal()
		return a, nil
	}

	if a.layout.HitDivider(msg.X, msg.Y) {
		a.draggingDivider = true
		return a, nil
	}

	if a.layout.HitSidebarToggle(msg.X, msg.Y) {
		a.sidebarCollapsed = !a.sidebarCollapsed
		a.recomputeLayout()
		return a, nil
	}

	if rowIdx, ok := a.layout.HitSidebarRow(msg.X, msg.Y); ok {
		if rowIdx >= 0 && rowIdx < len(a.repos) {
			repo := a.repos[rowIdx]
			return a, a.switchRepo(repo.URL, repo.Ref, "")
		}
		return a, nil
	}

	if rowIdx, ok := a.layout.HitTreeRow(msg.X, msg.Y); ok && a.tree != nil {
		prevPath := currentTreePath(a.tree)
		_, offset, _ := a.tree.VisibleSlice(a.treeViewportHeight())
		targetIdx := offset + rowIdx
		if targetIdx >= 0 && targetIdx < a.tree.Len() {
			a.focus = focusTree
			a.tree.SelectVisibleIndex(targetIdx)
			a.tree.ToggleSelect()
			a.peekErr = nil
			a.onTreePathChanged(prevPath)
		}
	}

	return a, nil
}

func (a *App) clearHover() {
	a.hoverTreeRow = -1
	a.hoverSidebarRow = -1
	a.hoverActionBtn = false
	a.hoverOpenBtn = false
	a.hoverSettingsBtn = false
}

func (a *App) updateHover(x, y int) {
	a.clearHover()
	if a.showHelp {
		return
	}
	if !a.showSettings {
		a.hoverSettingsBtn = a.layout.HitSettingsBtn(x, y)
	}
	if a.screen != ScreenBrowse || a.showSettings {
		return
	}
	a.hoverActionBtn = a.layout.HitActionBtn(x, y)
	if a.browseTab != TabFiles {
		return
	}
	a.hoverOpenBtn = a.layout.HitOpenBtn(x, y)
	if row, ok := a.layout.HitTreeRow(x, y); ok {
		a.hoverTreeRow = row
	}
	if row, ok := a.layout.HitSidebarRow(x, y); ok {
		a.hoverSidebarRow = row
	}
}
