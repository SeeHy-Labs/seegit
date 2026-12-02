// Package tui implements the responsive layout geometry, hit-testing, and TUI components.
package tui

import "math"

// Layout dimension and split-ratio constants.
const (
	BreakpointMediumMin = 80
	BreakpointWideMin   = 120

	SidebarWidthWide      = 24
	SidebarWidthMedium    = 22
	SidebarWidthCollapsed = 5

	MinSplitRatio     = 0.30
	MaxSplitRatio     = 0.80
	DefaultSplitRatio = 0.55

	statusBarHeight     = 1
	topBarHeight        = 1
	topBarMinHeight     = 10
	actionButtonLabel   = "Export →"
	actionButtonWidth   = 10 // " Export → " (Padding(0, 1) + 8-cell label)
	settingsButtonGlyph = "⚙"
	settingsButtonWidth = 3 // " ⚙ " (Padding(0, 1) + 1-cell glyph)
)

// Rect represents a screen-space rectangle in terminal cells.
type Rect struct {
	X, Y, W, H int
}

// Contains reports whether the cell (x, y) lies inside r.
func (r Rect) Contains(x, y int) bool {
	if r.W <= 0 || r.H <= 0 {
		return false
	}
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Breakpoint classifies terminal width into responsive layout tiers.
type Breakpoint int

const (
	// BreakpointNarrow is for terminals narrower than 80 columns.
	BreakpointNarrow Breakpoint = iota
	// BreakpointMedium is for terminals between 80 and 119 columns.
	BreakpointMedium
	// BreakpointWide is for terminals with 120 or more columns.
	BreakpointWide
)

// String returns the human-readable name of the breakpoint.
func (b Breakpoint) String() string {
	switch b {
	case BreakpointWide:
		return "wide"
	case BreakpointMedium:
		return "medium"
	default:
		return "narrow"
	}
}

// Layout holds the computed pane rectangles and interactive hit zones for a frame.
type Layout struct {
	Width, Height    int
	Breakpoint       Breakpoint
	SidebarCollapsed bool
	ShowPreview      bool

	TopBar        Rect
	ActionBtn     Rect
	SettingsBtn   Rect
	OpenBtn       Rect
	Sidebar       Rect
	Tree          Rect
	Preview       Rect
	StatusBar     Rect
	ThemePill     Rect
	SidebarToggle Rect

	DividerX int
}

// ComputeLayout calculates responsive pane geometry and clickable hit zones.
//
// Breakpoints:
//   - >= 120 cols (Wide): sidebar 24 cols (5 when collapsed); preview visible by default.
//   - 80..119 cols (Medium): sidebar 22 cols (5 when collapsed); preview hidden by default.
//   - < 80 cols (Narrow): sidebar forced to 5-col dot strip; preview hidden by default.
//
// Pass previewToggle == nil to use the breakpoint default, or a non-nil pointer to override.
func ComputeLayout(width, height int, sidebarCollapsed bool, previewToggle *bool, splitRatio float64, themeLabelWidth int) Layout {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}

	var bp Breakpoint
	switch {
	case width >= BreakpointWideMin:
		bp = BreakpointWide
	case width >= BreakpointMediumMin:
		bp = BreakpointMedium
	default:
		bp = BreakpointNarrow
	}

	effCollapsed := sidebarCollapsed
	var sidebarW int
	switch bp {
	case BreakpointWide:
		if effCollapsed {
			sidebarW = SidebarWidthCollapsed
		} else {
			sidebarW = SidebarWidthWide
		}
	case BreakpointMedium:
		if effCollapsed {
			sidebarW = SidebarWidthCollapsed
		} else {
			sidebarW = SidebarWidthMedium
		}
	default:
		effCollapsed = true
		sidebarW = SidebarWidthCollapsed
	}
	if sidebarW > width {
		sidebarW = width
	}

	showPreview := bp == BreakpointWide
	if previewToggle != nil {
		showPreview = *previewToggle
	}

	var topBar, actionBtn, settingsBtn Rect
	if height >= topBarMinHeight && width > 0 {
		topBar = Rect{X: 0, Y: 0, W: width, H: topBarHeight}
		settingsW := min(settingsButtonWidth, topBar.W)
		settingsBtn = Rect{
			X: topBar.X + topBar.W - settingsW,
			Y: topBar.Y,
			W: settingsW,
			H: topBar.H,
		}
		availAction := settingsBtn.X - topBar.X - 1 // 1-cell gap left of SettingsBtn
		if availAction > 0 {
			btnW := min(actionButtonWidth, availAction)
			actionBtn = Rect{
				X: settingsBtn.X - 1 - btnW,
				Y: topBar.Y,
				W: btnW,
				H: topBar.H,
			}
		}
	}

	bodyY := topBar.H
	bodyH := 0
	var statusBar Rect
	if height > 0 {
		bodyH = max(0, height-topBar.H-statusBarHeight)
		statusBar = Rect{X: 0, Y: bodyY + bodyH, W: width, H: statusBarHeight}
	}

	sidebar := Rect{X: 0, Y: bodyY, W: sidebarW, H: bodyH}

	var sidebarToggle Rect
	if sidebarW >= 3 && bodyH >= 2 {
		innerW := sidebarW - 2
		toggleW := min(3, innerW)
		sidebarToggle = Rect{
			X: sidebar.X + sidebar.W - 1 - toggleW,
			Y: sidebar.Y + 1,
			W: toggleW,
			H: 1,
		}
	}

	var openBtn Rect
	if sidebarW >= 3 && bodyH >= 4 {
		openBtn = Rect{
			X: sidebar.X + 1,
			Y: sidebar.Y + sidebar.H - 2,
			W: sidebarW - 2,
			H: 1,
		}
	}

	remainX := sidebarW
	remainW := max(0, width-sidebarW)

	if remainW < 2 {
		showPreview = false
	}

	var tree, preview Rect
	dividerX := -1
	if !showPreview {
		tree = Rect{X: remainX, Y: bodyY, W: remainW, H: bodyH}
	} else {
		ratio := normalizeSplitRatio(splitRatio)
		treeW := int(math.Round(float64(remainW) * ratio))
		if treeW < 1 {
			treeW = 1
		}
		if treeW >= remainW {
			treeW = remainW - 1
		}
		previewW := remainW - treeW
		tree = Rect{X: remainX, Y: bodyY, W: treeW, H: bodyH}
		preview = Rect{X: remainX + treeW, Y: bodyY, W: previewW, H: bodyH}
		dividerX = remainX + treeW
	}

	var themePill Rect
	if themeLabelWidth > 0 && statusBar.W > 0 && statusBar.H > 0 {
		pillW := min(themeLabelWidth, statusBar.W)
		themePill = Rect{
			X: statusBar.X + statusBar.W - pillW,
			Y: statusBar.Y,
			W: pillW,
			H: statusBar.H,
		}
	}

	return Layout{
		Width:            width,
		Height:           height,
		Breakpoint:       bp,
		SidebarCollapsed: effCollapsed,
		ShowPreview:      showPreview,
		TopBar:           topBar,
		ActionBtn:        actionBtn,
		SettingsBtn:      settingsBtn,
		OpenBtn:          openBtn,
		Sidebar:          sidebar,
		Tree:             tree,
		Preview:          preview,
		StatusBar:        statusBar,
		ThemePill:        themePill,
		SidebarToggle:    sidebarToggle,
		DividerX:         dividerX,
	}
}

// SplitRatioFromMouseX converts a mouse X coordinate into a split ratio clamped to [0.30, 0.80].
func SplitRatioFromMouseX(layout Layout, mouseX int) float64 {
	remainX := layout.Sidebar.X + layout.Sidebar.W
	remainW := layout.Width - layout.Sidebar.W
	if remainW <= 0 {
		return DefaultSplitRatio
	}
	ratio := float64(mouseX-remainX) / float64(remainW)
	return clampSplitRatio(ratio)
}

func normalizeSplitRatio(ratio float64) float64 {
	if ratio <= 0 || math.IsNaN(ratio) {
		return DefaultSplitRatio
	}
	return clampSplitRatio(ratio)
}

func clampSplitRatio(ratio float64) float64 {
	if ratio < MinSplitRatio {
		return MinSplitRatio
	}
	if ratio > MaxSplitRatio {
		return MaxSplitRatio
	}
	return ratio
}

// HitSidebarToggle reports whether (x, y) hits the sidebar collapse/expand toggle glyph.
func (l Layout) HitSidebarToggle(x, y int) bool {
	return l.SidebarToggle.Contains(x, y)
}

// HitDivider reports whether (x, y) lies within ±1 column of DividerX inside the body Y range.
func (l Layout) HitDivider(x, y int) bool {
	if !l.ShowPreview || l.DividerX < 0 || l.Tree.H <= 0 {
		return false
	}
	if y < l.Tree.Y || y >= l.Tree.Y+l.Tree.H {
		return false
	}
	return x >= l.DividerX-1 && x <= l.DividerX+1
}

// HitThemePill reports whether (x, y) hits the clickable theme name in the status bar.
func (l Layout) HitThemePill(x, y int) bool {
	return l.ThemePill.Contains(x, y)
}

// HitTreeRow maps (x, y) inside the Tree pane's content area to a 0-based visible row index.
// It accounts for the 1-row top border, 1-row header, 1-row bottom border, and 1-col side borders.
func (l Layout) HitTreeRow(x, y int) (int, bool) {
	return hitPaneRow(l.Tree, x, y)
}

// HitActionBtn reports whether (x, y) hits the action button in the top bar.
func (l Layout) HitActionBtn(x, y int) bool {
	return l.ActionBtn.Contains(x, y)
}

// HitSettingsBtn reports whether (x, y) hits the far-right settings gear button in the top bar.
func (l Layout) HitSettingsBtn(x, y int) bool {
	return l.SettingsBtn.Contains(x, y)
}

// HitOpenBtn reports whether (x, y) hits the Open Repo button at the bottom of the sidebar.
func (l Layout) HitOpenBtn(x, y int) bool {
	return l.OpenBtn.Contains(x, y)
}

// HitSidebarRow maps (x, y) inside the Sidebar pane's content area to a 0-based visible row index.
// It accounts for the 1-row top border, 1-row header, 1-row bottom Open button, 1-row bottom border,
// and 1-col side borders.
func (l Layout) HitSidebarRow(x, y int) (int, bool) {
	if l.HitOpenBtn(x, y) {
		return -1, false
	}
	return hitPaneRow(l.Sidebar, x, y)
}

func hitPaneRow(pane Rect, x, y int) (int, bool) {
	if pane.W <= 2 || pane.H <= 3 {
		return -1, false
	}
	if x <= pane.X || x >= pane.X+pane.W-1 {
		return -1, false
	}
	firstRowY := pane.Y + 2
	lastRowExclusive := pane.Y + pane.H - 1
	if y < firstRowY || y >= lastRowExclusive {
		return -1, false
	}
	return y - firstRowY, true
}
