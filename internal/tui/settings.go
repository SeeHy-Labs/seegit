package tui

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

type cacheLimitOption struct {
	bytes int64
	label string
}

var cacheLimitPresets = []cacheLimitOption{
	{bytes: 512 << 20, label: "512 MiB"},
	{bytes: 1 << 30, label: "1 GiB"},
	{bytes: 2 << 30, label: "2 GiB"},
	{bytes: 5 << 30, label: "5 GiB"},
}

type settingsItemKind int

const (
	settingsItemTheme settingsItemKind = iota
	settingsItemAutoCheck
	settingsItemCheckUpdates
	settingsItemInstallUpdate
	settingsItemCacheLimit
	settingsItemCleanCache
)

type settingsItem struct {
	kind      settingsItemKind
	themeName string
}

func (a *App) openSettings() {
	a.showSettings = true
	a.settingsCursor = 0
	a.settingsScroll = 0
	a.clearHover()
}

func (a *App) toggleSettings() {
	if a.showSettings {
		a.showSettings = false
		a.clearHover()
		return
	}
	a.openSettings()
}

func (a *App) settingsItems() []settingsItem {
	names := theme.Names()
	items := make([]settingsItem, 0, len(names)+5)
	for _, name := range names {
		items = append(items, settingsItem{
			kind:      settingsItemTheme,
			themeName: name,
		})
	}
	items = append(items,
		settingsItem{kind: settingsItemAutoCheck},
		settingsItem{kind: settingsItemCheckUpdates},
	)
	if a.updateInfo != nil && a.updateInfo.UpdateAvailable && a.updateInfo.SelfUpdatable && !a.updateApplied {
		items = append(items, settingsItem{kind: settingsItemInstallUpdate})
	}
	items = append(items,
		settingsItem{kind: settingsItemCacheLimit},
		settingsItem{kind: settingsItemCleanCache},
	)
	return items
}

func (a *App) clampSettingsCursor(items []settingsItem) {
	if len(items) == 0 {
		a.settingsCursor = 0
		return
	}
	if a.settingsCursor < 0 {
		a.settingsCursor = 0
	}
	if a.settingsCursor >= len(items) {
		a.settingsCursor = len(items) - 1
	}
}

func (a *App) setTheme(name string) {
	pal := theme.ByName(name)
	if strings.EqualFold(a.palette.Name, pal.Name) {
		return
	}
	a.palette = pal
	a.styles = theme.NewStyles(a.palette, a.cfg.NoColor)
	a.spinner.Style = a.styles.Accent
	a.recomputeLayout()
	if a.cfg.OnThemeChange != nil {
		a.cfg.OnThemeChange(a.palette.Name)
	}
}

func (a *App) cycleCacheLimit(delta int) {
	n := len(cacheLimitPresets)
	idx := cacheLimitPresetIndex(a.cacheMaxBytes)
	var next int
	if idx >= 0 {
		next = (idx + delta + n) % n
	} else if delta >= 0 {
		next = nextCachePresetAfter(a.cacheMaxBytes)
	} else {
		next = prevCachePresetBefore(a.cacheMaxBytes)
	}
	a.cacheMaxBytes = cacheLimitPresets[next].bytes
	if a.cfg.OnCacheMaxChange != nil {
		a.cfg.OnCacheMaxChange(a.cacheMaxBytes)
	}
}

func cacheLimitPresetIndex(bytes int64) int {
	for i, opt := range cacheLimitPresets {
		if opt.bytes == bytes {
			return i
		}
	}
	return -1
}

func nextCachePresetAfter(bytes int64) int {
	for i, opt := range cacheLimitPresets {
		if opt.bytes > bytes {
			return i
		}
	}
	return 0
}

func prevCachePresetBefore(bytes int64) int {
	for i := len(cacheLimitPresets) - 1; i >= 0; i-- {
		if cacheLimitPresets[i].bytes < bytes {
			return i
		}
	}
	return len(cacheLimitPresets) - 1
}

func cacheLimitLabel(bytes int64) string {
	if idx := cacheLimitPresetIndex(bytes); idx >= 0 {
		return cacheLimitPresets[idx].label
	}
	if bytes <= 0 {
		return cacheLimitPresets[1].label // 1 GiB default
	}
	return formatBytes(bytes)
}

func (a *App) currentVersionLabel() string {
	v := strings.TrimSpace(a.cfg.Version)
	if v == "" {
		return "dev"
	}
	return v
}

func (a *App) binName() string {
	b := strings.TrimSpace(a.cfg.BinName)
	if b == "" {
		return "seegit"
	}
	return b
}

func (a *App) detectedInstallMethod() updater.InstallMethod {
	if a.updateInfo != nil && a.updateInfo.InstallMethod != "" {
		return a.updateInfo.InstallMethod
	}
	if a.cfg.Updater != nil {
		if m := a.cfg.Updater.InstallMethod(); m != "" {
			return m
		}
	}
	return updater.InstallStandalone
}

func (a *App) handleSettingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	items := a.settingsItems()
	a.clampSettingsCursor(items)

	keyStr := msg.String()
	switch keyStr {
	case "esc", ",":
		a.showSettings = false
		a.clearHover()
		return a, nil
	case "q":
		return a, tea.Quit
	case "up", "k":
		if a.settingsCursor > 0 {
			a.settingsCursor--
		}
		return a, nil
	case "down", "j":
		if a.settingsCursor < len(items)-1 {
			a.settingsCursor++
		}
		return a, nil
	case "pgup":
		a.settingsCursor = max(0, a.settingsCursor-5)
		return a, nil
	case "pgdown":
		a.settingsCursor = min(max(0, len(items)-1), a.settingsCursor+5)
		return a, nil
	case "g":
		a.settingsCursor = 0
		return a, nil
	case "G":
		a.settingsCursor = max(0, len(items)-1)
		return a, nil
	}

	isSpace := keyStr == "space" || keyStr == " " || msg.Code == tea.KeySpace
	isActivate := keyStr == "enter" || isSpace
	isRight := keyStr == "right" || keyStr == "l"
	isLeft := keyStr == "left" || keyStr == "h"

	if !isActivate && !isRight && !isLeft || len(items) == 0 {
		return a, nil
	}

	item := items[a.settingsCursor]
	switch item.kind {
	case settingsItemTheme:
		switch {
		case isActivate:
			a.setTheme(item.themeName)
		case isRight:
			if !strings.EqualFold(a.palette.Name, item.themeName) {
				a.setTheme(item.themeName)
			} else {
				themeCount := len(theme.Names())
				nextIdx := (a.settingsCursor + 1) % themeCount
				a.settingsCursor = nextIdx
				a.setTheme(items[nextIdx].themeName)
			}
		case isLeft:
			if !strings.EqualFold(a.palette.Name, item.themeName) {
				a.setTheme(item.themeName)
			} else {
				themeCount := len(theme.Names())
				prevIdx := (a.settingsCursor - 1 + themeCount) % themeCount
				a.settingsCursor = prevIdx
				a.setTheme(items[prevIdx].themeName)
			}
		}

	case settingsItemAutoCheck:
		a.autoCheckUpdates = !a.autoCheckUpdates
		if a.cfg.OnAutoCheckChange != nil {
			a.cfg.OnAutoCheckChange(a.autoCheckUpdates)
		}

	case settingsItemCheckUpdates:
		if isActivate && !a.checkingUpdate && !a.applyingUpdate {
			a.checkingUpdate = true
			a.updateErr = nil
			return a, tea.Batch(a.checkUpdateCmd(false), a.spinner.Tick)
		}

	case settingsItemInstallUpdate:
		if isActivate && !a.checkingUpdate && !a.applyingUpdate &&
			a.updateInfo != nil && a.updateInfo.UpdateAvailable && a.updateInfo.SelfUpdatable && !a.updateApplied {
			a.applyingUpdate = true
			a.updateErr = nil
			return a, tea.Batch(a.applyUpdateCmd(), a.spinner.Tick)
		}

	case settingsItemCacheLimit:
		if isLeft {
			a.cycleCacheLimit(-1)
		} else {
			a.cycleCacheLimit(1)
		}

	case settingsItemCleanCache:
		if isActivate && !a.cleaningCache {
			a.cleaningCache = true
			a.cacheCleanErr = nil
			return a, tea.Batch(a.cleanCacheCmd(), a.spinner.Tick)
		}
	}

	return a, nil
}

func (a *App) renderSettingsModal(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	items := a.settingsItems()
	a.clampSettingsCursor(items)

	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 76, a.styles)
	compact := maxInnerH < 18

	var bodyLines []string
	itemLineIdx := make(map[int]int, len(items))
	sectionFirstItemLine := make(map[int]int, 3)

	// 1. Themes section.
	secThemeLine := len(bodyLines)
	bodyLines = append(bodyLines, a.styles.Title.Render(truncateCell("Themes", innerW)))
	itemIdx := 0
	for i := 0; i < len(items) && items[i].kind == settingsItemTheme; i++ {
		itemLineIdx[itemIdx] = len(bodyLines)
		if i == 0 {
			sectionFirstItemLine[itemIdx] = secThemeLine
		}
		bodyLines = append(bodyLines, a.renderSettingsThemeRow(items[i].themeName, itemIdx == a.settingsCursor, innerW))
		itemIdx++
	}
	bodyLines = append(bodyLines, "")

	// 2. Updates section.
	secUpdatesLine := len(bodyLines)
	bodyLines = append(bodyLines, a.styles.Title.Render(truncateCell("Updates", innerW)))

	infoPlain := fmt.Sprintf("  Version: %s  ·  Install: %s", a.currentVersionLabel(), a.detectedInstallMethod())
	bodyLines = append(bodyLines, a.styles.Muted.Render(truncateCell(infoPlain, innerW)))
	bodyLines = append(bodyLines, a.renderSettingsUpdateStatusLine(innerW))

	// Auto-check toggle.
	if itemIdx < len(items) && items[itemIdx].kind == settingsItemAutoCheck {
		itemLineIdx[itemIdx] = len(bodyLines)
		sectionFirstItemLine[itemIdx] = secUpdatesLine
		bodyLines = append(bodyLines, a.renderSettingsCheckboxRow(
			a.autoCheckUpdates,
			"Auto-check for updates on startup",
			itemIdx == a.settingsCursor,
			innerW,
		))
		itemIdx++
	}

	// [ Check for Updates Now ] button.
	if itemIdx < len(items) && items[itemIdx].kind == settingsItemCheckUpdates {
		itemLineIdx[itemIdx] = len(bodyLines)
		bodyLines = append(bodyLines, a.renderSettingsActionRow(
			"[ Check for Updates Now ]",
			itemIdx == a.settingsCursor,
			innerW,
		))
		itemIdx++
	}

	// Conditional Install button or package-manager upgrade hint.
	if a.updateInfo != nil && a.updateInfo.UpdateAvailable && !a.updateApplied {
		if a.updateInfo.SelfUpdatable {
			if itemIdx < len(items) && items[itemIdx].kind == settingsItemInstallUpdate {
				itemLineIdx[itemIdx] = len(bodyLines)
				label := fmt.Sprintf("[ Install Update %s ]", strings.TrimSpace(a.updateInfo.LatestVersion))
				bodyLines = append(bodyLines, a.renderSettingsActionRow(
					label,
					itemIdx == a.settingsCursor,
					innerW,
				))
				itemIdx++
			}
		} else {
			hint := strings.TrimSpace(a.updateInfo.UpgradeHint)
			if hint == "" {
				hint = "Use your package manager to upgrade"
			}
			bodyLines = append(bodyLines, a.styles.Warning.Render(truncateCell("  Upgrade via: "+hint, innerW)))
		}
	}
	bodyLines = append(bodyLines, "")

	// 3. Cache section.
	secCacheLine := len(bodyLines)
	bodyLines = append(bodyLines, a.styles.Title.Render(truncateCell("Cache", innerW)))

	if itemIdx < len(items) && items[itemIdx].kind == settingsItemCacheLimit {
		itemLineIdx[itemIdx] = len(bodyLines)
		sectionFirstItemLine[itemIdx] = secCacheLine
		bodyLines = append(bodyLines, a.renderSettingsCacheLimitRow(
			cacheLimitLabel(a.cacheMaxBytes),
			itemIdx == a.settingsCursor,
			innerW,
		))
		itemIdx++
	}

	if itemIdx < len(items) && items[itemIdx].kind == settingsItemCleanCache {
		itemLineIdx[itemIdx] = len(bodyLines)
		label := "[ Clean Cache Now ]"
		if a.cleaningCache {
			label = "[ Cleaning Cache... ]"
		}
		bodyLines = append(bodyLines, a.renderSettingsActionRow(
			label,
			itemIdx == a.settingsCursor,
			innerW,
		))
		itemIdx++
	}

	if a.cacheCleanErr != nil {
		bodyLines = append(bodyLines, a.styles.Error.Render(truncateCell("  Error: "+a.cacheCleanErr.Error(), innerW)))
	} else if a.cacheCleanResult != nil {
		if a.cacheCleanResult.RepoCount == 0 {
			bodyLines = append(bodyLines, a.styles.Muted.Render(truncateCell("  Cache is empty (0 repos)", innerW)))
		} else {
			fb := fmt.Sprintf("  Cleaned %d cached repos (%s)", a.cacheCleanResult.RepoCount, formatBytes(a.cacheCleanResult.TotalBytes))
			bodyLines = append(bodyLines, a.styles.Success.Render(truncateCell(fb, innerW)))
		}
	}

	// Build header and footer outside the scrollable viewport.
	hasGapAfterHeader := !compact && maxInnerH >= 6
	var footerLines []string
	if maxInnerH >= 6 {
		footerLines = append(footerLines, "")
	}
	if maxInnerH >= 3 {
		footerLines = append(footerLines, a.styles.KeyHint.Render(truncateCell("↑↓: move · ←→/Enter: select/toggle · ,/Esc: close", innerW)))
	}

	headerCount := 1
	if hasGapAfterHeader {
		headerCount = 2
	}
	viewportH := max(1, maxInnerH-headerCount-len(footerLines))

	totalBody := len(bodyLines)
	scroll := a.settingsScroll
	if totalBody <= viewportH {
		scroll = 0
	} else {
		focusLine := itemLineIdx[a.settingsCursor]
		minVis := focusLine
		if secLine, ok := sectionFirstItemLine[a.settingsCursor]; ok && focusLine-secLine < viewportH {
			minVis = secLine
		}
		if minVis < scroll {
			scroll = minVis
		}
		if focusLine >= scroll+viewportH {
			scroll = focusLine - viewportH + 1
		}
		maxScroll := max(0, totalBody-viewportH)
		if scroll > maxScroll {
			scroll = maxScroll
		}
		if scroll < 0 {
			scroll = 0
		}
	}
	a.settingsScroll = scroll
	end := min(totalBody, scroll+viewportH)

	// Render header with optional scroll indicators when body overflows viewport.
	titleStr := a.styles.TitleFocused.Render(truncateCell("Settings", innerW))
	if totalBody > viewportH {
		var arrows []string
		if scroll > 0 {
			arrows = append(arrows, "↑")
		}
		if end < totalBody {
			arrows = append(arrows, "↓")
		}
		if len(arrows) > 0 {
			ind := strings.Join(arrows, " ")
			indW := lipgloss.Width(ind)
			if lipgloss.Width(titleStr)+1+indW <= innerW {
				gap := innerW - lipgloss.Width(titleStr) - indW
				titleStr += strings.Repeat(" ", gap) + a.styles.Muted.Render(ind)
			}
		}
	}

	lines := make([]string, 0, maxInnerH)
	lines = append(lines, titleStr)
	if hasGapAfterHeader {
		lines = append(lines, "")
	}
	lines = append(lines, bodyLines[scroll:end]...)
	lines = append(lines, footerLines...)

	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
	}

	card := cardStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, card)
}

func (a *App) renderSettingsThemeRow(name string, isCursor bool, innerW int) string {
	active := strings.EqualFold(a.palette.Name, name)
	radioPlain := "( )"
	if active {
		radioPlain = "(●)"
	}
	prefixPlain := "  "
	if isCursor {
		prefixPlain = "> "
	}

	showSwatches := !a.styles.NoColor && innerW >= 24
	swatchTotalW := 0
	if showSwatches {
		swatchTotalW = 7 // "  " + "● ● ●"
	}

	textBudget := max(1, innerW-swatchTotalW)
	leadW := lipgloss.Width(prefixPlain) + lipgloss.Width(radioPlain) + 1
	label := truncateCell(name, max(1, textBudget-leadW))

	var swatchStr string
	if showSwatches {
		tp := theme.ByName(name)
		dot := func(c color.Color, txt string) string {
			st := lipgloss.NewStyle().Foreground(c)
			if isCursor {
				st = st.Background(a.palette.Surface1)
			}
			return st.Render(txt)
		}
		spacer := "  "
		if isCursor {
			spacer = lipgloss.NewStyle().Background(a.palette.Surface1).Render("  ")
		}
		swatchStr = spacer + dot(tp.Blue, "●") + dot(tp.Green, " ●") + dot(tp.Mauve, " ●")
	}

	if isCursor {
		plainLeft := fmt.Sprintf("%s%s %s", prefixPlain, radioPlain, label)
		if showSwatches {
			leftPad := padRightCell(truncateCell(plainLeft, textBudget), textBudget)
			return a.styles.Cursor.Render(leftPad) + swatchStr
		}
		return a.styles.Cursor.Render(padRightCell(truncateCell(plainLeft, innerW), innerW))
	}

	radioStyled := a.styles.Unselected.Render(radioPlain)
	if active {
		radioStyled = a.styles.Selected.Render(radioPlain)
	}
	left := fmt.Sprintf("  %s %s", radioStyled, label)
	if showSwatches {
		return padRightCell(left, textBudget) + swatchStr
	}
	return left
}

func (a *App) renderSettingsUpdateStatusLine(innerW int) string {
	switch {
	case a.applyingUpdate:
		spin := a.spinner.View()
		spinW := lipgloss.Width(spin)
		msg := truncateCell("Installing update...", max(0, innerW-2-spinW-1))
		return "  " + spin + " " + a.styles.Warning.Render(msg)
	case a.checkingUpdate:
		spin := a.spinner.View()
		spinW := lipgloss.Width(spin)
		msg := truncateCell("Checking...", max(0, innerW-2-spinW-1))
		return "  " + spin + " " + a.styles.Warning.Render(msg)
	case a.updateApplied:
		ver := strings.TrimSpace(a.updatedVersion)
		if ver == "" && a.updateInfo != nil {
			ver = strings.TrimSpace(a.updateInfo.LatestVersion)
		}
		if ver == "" {
			ver = "latest"
		}
		text := fmt.Sprintf("  Updated to %s — restart %s to use new version", ver, a.binName())
		return a.styles.Success.Render(truncateCell(text, innerW))
	case a.updateErr != nil:
		return a.styles.Error.Render(truncateCell("  Error: "+a.updateErr.Error(), innerW))
	case a.updateInfo != nil:
		if a.updateInfo.UpdateAvailable {
			text := fmt.Sprintf("  Update available: %s", strings.TrimSpace(a.updateInfo.LatestVersion))
			return a.styles.Warning.Render(truncateCell(text, innerW))
		}
		return a.styles.Success.Render(truncateCell("  Up to date", innerW))
	default:
		return a.styles.Muted.Render(truncateCell("  Status: not checked", innerW))
	}
}

func (a *App) renderSettingsCheckboxRow(checked bool, label string, isCursor bool, innerW int) string {
	markPlain := "[ ]"
	if checked {
		markPlain = "[x]"
	}
	if isCursor {
		plain := fmt.Sprintf("> %s %s", markPlain, label)
		return a.styles.Cursor.Render(padRightCell(truncateCell(plain, innerW), innerW))
	}
	markStyled := a.styles.Unselected.Render(markPlain)
	if checked {
		markStyled = a.styles.Selected.Render(markPlain)
	}
	text := truncateCell(label, max(1, innerW-6))
	return "  " + markStyled + " " + text
}

func (a *App) renderSettingsActionRow(label string, isCursor bool, innerW int) string {
	if isCursor {
		plain := "> " + label
		return a.styles.Cursor.Render(padRightCell(truncateCell(plain, innerW), innerW))
	}
	return "  " + a.styles.Accent.Render(truncateCell(label, max(1, innerW-2)))
}

func (a *App) renderSettingsCacheLimitRow(limitLabel string, isCursor bool, innerW int) string {
	if isCursor {
		plain := fmt.Sprintf("> Cache size limit: < %s >", limitLabel)
		return a.styles.Cursor.Render(padRightCell(truncateCell(plain, innerW), innerW))
	}
	valuePlain := "< " + limitLabel + " >"
	valueStyled := a.styles.Accent.Render(truncateCell(valuePlain, max(1, innerW-2)))
	valueW := lipgloss.Width(valueStyled)
	prefixMax := innerW - 2 - valueW
	if prefixMax <= 0 {
		return "  " + valueStyled
	}
	return "  " + truncateCell("Cache size limit: ", prefixMax) + valueStyled
}
