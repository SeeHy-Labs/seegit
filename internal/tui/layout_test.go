package tui

import (
	"math"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestRectContains(t *testing.T) {
	r := Rect{X: 10, Y: 5, W: 4, H: 3}
	if !r.Contains(10, 5) {
		t.Error("expected top-left corner inside")
	}
	if !r.Contains(13, 7) {
		t.Error("expected bottom-right interior inside")
	}
	if r.Contains(14, 5) || r.Contains(10, 8) || r.Contains(9, 5) || r.Contains(10, 4) {
		t.Error("expected boundary-outside points to return false")
	}
	if (Rect{X: 0, Y: 0, W: 0, H: 5}).Contains(0, 0) {
		t.Error("zero-width rect should not contain any point")
	}
	if (Rect{X: 0, Y: 0, W: 5, H: 0}).Contains(0, 0) {
		t.Error("zero-height rect should not contain any point")
	}
}

func TestComputeLayoutBreakpoints(t *testing.T) {
	t.Run("wide 140x40 default", func(t *testing.T) {
		l := ComputeLayout(140, 40, false, nil, 0.55, 16)
		if l.Breakpoint != BreakpointWide {
			t.Fatalf("Breakpoint = %v, want BreakpointWide", l.Breakpoint)
		}
		if l.SidebarCollapsed {
			t.Error("SidebarCollapsed = true, want false")
		}
		if !l.ShowPreview {
			t.Error("ShowPreview = false, want true")
		}
		if l.TopBar != (Rect{X: 0, Y: 0, W: 140, H: 1}) {
			t.Errorf("TopBar = %+v, want {0 0 140 1}", l.TopBar)
		}
		if l.SettingsBtn != (Rect{X: 137, Y: 0, W: 3, H: 1}) {
			t.Errorf("SettingsBtn = %+v, want {137 0 3 1}", l.SettingsBtn)
		}
		if l.ActionBtn != (Rect{X: 126, Y: 0, W: 10, H: 1}) {
			t.Errorf("ActionBtn = %+v, want {126 0 10 1}", l.ActionBtn)
		}
		if l.Sidebar != (Rect{X: 0, Y: 1, W: 24, H: 38}) {
			t.Errorf("Sidebar = %+v, want {0 1 24 38}", l.Sidebar)
		}
		if l.OpenBtn != (Rect{X: 1, Y: 37, W: 22, H: 1}) {
			t.Errorf("OpenBtn = %+v, want {1 37 22 1}", l.OpenBtn)
		}
		if l.StatusBar != (Rect{X: 0, Y: 39, W: 140, H: 1}) {
			t.Errorf("StatusBar = %+v, want {0 39 140 1}", l.StatusBar)
		}
		if l.ThemePill != (Rect{X: 124, Y: 39, W: 16, H: 1}) {
			t.Errorf("ThemePill = %+v, want {124 39 16 1}", l.ThemePill)
		}
		if l.Sidebar.W+l.Tree.W+l.Preview.W != 140 {
			t.Errorf("widths sum = %d, want 140", l.Sidebar.W+l.Tree.W+l.Preview.W)
		}
		if l.Tree.X != 24 || l.Tree.Y != 1 || l.Preview.X != l.Tree.X+l.Tree.W || l.Preview.Y != 1 {
			t.Errorf("pane alignment invalid: tree=%+v preview=%+v", l.Tree, l.Preview)
		}
		if l.DividerX != l.Preview.X {
			t.Errorf("DividerX = %d, want %d", l.DividerX, l.Preview.X)
		}
	})

	t.Run("wide 140x40 sidebar collapsed and preview hidden", func(t *testing.T) {
		l := ComputeLayout(140, 40, true, boolPtr(false), 0.55, 10)
		if !l.SidebarCollapsed {
			t.Error("SidebarCollapsed = false, want true")
		}
		if l.Sidebar.W != 5 {
			t.Errorf("Sidebar.W = %d, want 5", l.Sidebar.W)
		}
		if l.ShowPreview {
			t.Error("ShowPreview = true, want false")
		}
		if l.DividerX != -1 {
			t.Errorf("DividerX = %d, want -1", l.DividerX)
		}
		if l.Tree != (Rect{X: 5, Y: 1, W: 135, H: 38}) {
			t.Errorf("Tree = %+v, want {5 1 135 38}", l.Tree)
		}
		if l.Preview != (Rect{}) {
			t.Errorf("Preview = %+v, want empty", l.Preview)
		}
	})

	t.Run("medium 100x30 default", func(t *testing.T) {
		l := ComputeLayout(100, 30, false, nil, 0.55, 12)
		if l.Breakpoint != BreakpointMedium {
			t.Fatalf("Breakpoint = %v, want BreakpointMedium", l.Breakpoint)
		}
		if l.SidebarCollapsed {
			t.Error("SidebarCollapsed = true, want false")
		}
		if l.ShowPreview {
			t.Error("ShowPreview = true, want false by default at medium")
		}
		if l.TopBar != (Rect{X: 0, Y: 0, W: 100, H: 1}) {
			t.Errorf("TopBar = %+v, want {0 0 100 1}", l.TopBar)
		}
		if l.SettingsBtn != (Rect{X: 97, Y: 0, W: 3, H: 1}) {
			t.Errorf("SettingsBtn = %+v, want {97 0 3 1}", l.SettingsBtn)
		}
		if l.ActionBtn != (Rect{X: 86, Y: 0, W: 10, H: 1}) {
			t.Errorf("ActionBtn = %+v, want {86 0 10 1}", l.ActionBtn)
		}
		if l.Sidebar != (Rect{X: 0, Y: 1, W: 22, H: 28}) {
			t.Errorf("Sidebar = %+v, want {0 1 22 28}", l.Sidebar)
		}
		if l.Tree != (Rect{X: 22, Y: 1, W: 78, H: 28}) {
			t.Errorf("Tree = %+v, want {22 1 78 28}", l.Tree)
		}
		if l.DividerX != -1 {
			t.Errorf("DividerX = %d, want -1", l.DividerX)
		}
	})

	t.Run("medium 100x30 preview toggled on", func(t *testing.T) {
		l := ComputeLayout(100, 30, false, boolPtr(true), 0.50, 12)
		if !l.ShowPreview {
			t.Fatal("ShowPreview = false, want true when toggled on")
		}
		if l.Tree.W != 39 || l.Preview.W != 39 {
			t.Errorf("Tree.W=%d Preview.W=%d, want 39/39", l.Tree.W, l.Preview.W)
		}
		if l.DividerX != 22+39 {
			t.Errorf("DividerX = %d, want %d", l.DividerX, 22+39)
		}
	})

	t.Run("narrow 60x24 forces dot strip", func(t *testing.T) {
		l := ComputeLayout(60, 24, false, nil, 0.55, 8)
		if l.Breakpoint != BreakpointNarrow {
			t.Fatalf("Breakpoint = %v, want BreakpointNarrow", l.Breakpoint)
		}
		if !l.SidebarCollapsed {
			t.Error("SidebarCollapsed = false, want forced true at narrow")
		}
		if l.TopBar != (Rect{X: 0, Y: 0, W: 60, H: 1}) {
			t.Errorf("TopBar = %+v, want {0 0 60 1}", l.TopBar)
		}
		if l.SettingsBtn != (Rect{X: 57, Y: 0, W: 3, H: 1}) {
			t.Errorf("SettingsBtn = %+v, want {57 0 3 1}", l.SettingsBtn)
		}
		if l.ActionBtn != (Rect{X: 46, Y: 0, W: 10, H: 1}) {
			t.Errorf("ActionBtn = %+v, want {46 0 10 1}", l.ActionBtn)
		}
		if l.Sidebar != (Rect{X: 0, Y: 1, W: 5, H: 22}) {
			t.Errorf("Sidebar = %+v, want {0 1 5 22}", l.Sidebar)
		}
		if l.OpenBtn != (Rect{X: 1, Y: 21, W: 3, H: 1}) {
			t.Errorf("OpenBtn = %+v, want {1 21 3 1}", l.OpenBtn)
		}
		if l.ShowPreview {
			t.Error("ShowPreview = true, want false by default at narrow")
		}
		if l.Tree != (Rect{X: 5, Y: 1, W: 55, H: 22}) {
			t.Errorf("Tree = %+v, want {5 1 55 22}", l.Tree)
		}
		if l.DividerX != -1 {
			t.Errorf("DividerX = %d, want -1", l.DividerX)
		}
	})

	t.Run("short terminal height < 10 omits TopBar", func(t *testing.T) {
		l := ComputeLayout(100, 9, false, nil, 0.55, 10)
		if l.TopBar != (Rect{}) || l.ActionBtn != (Rect{}) || l.SettingsBtn != (Rect{}) {
			t.Errorf("expected empty TopBar/ActionBtn/SettingsBtn for height 9, got topBar=%+v actionBtn=%+v settingsBtn=%+v", l.TopBar, l.ActionBtn, l.SettingsBtn)
		}
		if l.Sidebar.Y != 0 || l.Sidebar.H != 8 || l.Tree.Y != 0 || l.Tree.H != 8 {
			t.Errorf("expected body at Y=0 H=8 for height 9, got sidebar=%+v tree=%+v", l.Sidebar, l.Tree)
		}
		if l.StatusBar != (Rect{X: 0, Y: 8, W: 100, H: 1}) {
			t.Errorf("StatusBar = %+v, want {0 8 100 1}", l.StatusBar)
		}
	})

	t.Run("exact breakpoint thresholds", func(t *testing.T) {
		if bp := ComputeLayout(79, 20, false, nil, 0, 0).Breakpoint; bp != BreakpointNarrow {
			t.Errorf("79 cols -> %v, want narrow", bp)
		}
		if bp := ComputeLayout(80, 20, false, nil, 0, 0).Breakpoint; bp != BreakpointMedium {
			t.Errorf("80 cols -> %v, want medium", bp)
		}
		if bp := ComputeLayout(119, 20, false, nil, 0, 0).Breakpoint; bp != BreakpointMedium {
			t.Errorf("119 cols -> %v, want medium", bp)
		}
		if bp := ComputeLayout(120, 20, false, nil, 0, 0).Breakpoint; bp != BreakpointWide {
			t.Errorf("120 cols -> %v, want wide", bp)
		}
	})

	t.Run("narrow top bar clamps ActionBtn beside SettingsBtn", func(t *testing.T) {
		l10 := ComputeLayout(10, 20, true, nil, 0.55, 0)
		if l10.SettingsBtn != (Rect{X: 7, Y: 0, W: 3, H: 1}) {
			t.Errorf("width 10 SettingsBtn = %+v, want {7 0 3 1}", l10.SettingsBtn)
		}
		if l10.ActionBtn != (Rect{X: 0, Y: 0, W: 6, H: 1}) {
			t.Errorf("width 10 ActionBtn = %+v, want {0 0 6 1}", l10.ActionBtn)
		}
		if l10.ActionBtn.X+l10.ActionBtn.W >= l10.SettingsBtn.X {
			t.Errorf("expected gap between ActionBtn (%+v) and SettingsBtn (%+v)", l10.ActionBtn, l10.SettingsBtn)
		}

		l4 := ComputeLayout(4, 20, true, nil, 0.55, 0)
		if l4.SettingsBtn != (Rect{X: 1, Y: 0, W: 3, H: 1}) || l4.ActionBtn != (Rect{}) {
			t.Errorf("width 4 expected SettingsBtn={1 0 3 1} empty ActionBtn, got settings=%+v action=%+v", l4.SettingsBtn, l4.ActionBtn)
		}

		l2 := ComputeLayout(2, 20, true, nil, 0.55, 0)
		if l2.SettingsBtn != (Rect{X: 0, Y: 0, W: 2, H: 1}) || l2.ActionBtn != (Rect{}) {
			t.Errorf("width 2 expected SettingsBtn={0 0 2 1} empty ActionBtn, got settings=%+v action=%+v", l2.SettingsBtn, l2.ActionBtn)
		}
	})

	t.Run("degenerate zero dimensions", func(t *testing.T) {
		l := ComputeLayout(0, 0, false, nil, 0.5, 10)
		if l.StatusBar != (Rect{}) || l.ThemePill != (Rect{}) || l.DividerX != -1 {
			t.Errorf("unexpected layout for 0x0: %+v", l)
		}
	})
}

func TestSplitRatioFromMouseX(t *testing.T) {
	// Wide 140x40: sidebar W=24, remainX=24, remainW=116.
	l := ComputeLayout(140, 40, false, nil, 0.55, 16)

	tests := []struct {
		name   string
		mouseX int
		want   float64
	}{
		{"far left clamps to 0.30", 0, MinSplitRatio},
		{"at sidebar edge clamps to 0.30", 24, MinSplitRatio},
		{"below min clamps to 0.30", 24 + 10, MinSplitRatio},
		{"midpoint is 0.50", 24 + 58, 0.50},
		{"near right clamps to 0.80", 139, MaxSplitRatio},
		{"beyond right clamps to 0.80", 200, MaxSplitRatio},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitRatioFromMouseX(l, tc.mouseX)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("SplitRatioFromMouseX(%d) = %v, want %v", tc.mouseX, got, tc.want)
			}
		})
	}

	// Zero remaining width falls back to DefaultSplitRatio.
	tiny := ComputeLayout(5, 20, true, nil, 0.5, 0)
	if got := SplitRatioFromMouseX(tiny, 10); got != DefaultSplitRatio {
		t.Errorf("tiny SplitRatioFromMouseX = %v, want %v", got, DefaultSplitRatio)
	}
}

func TestHitTesting(t *testing.T) {
	l := ComputeLayout(140, 40, false, nil, 0.55, 16)

	// HitActionBtn & HitSettingsBtn: right-aligned inside TopBar (Y=0) with 1-cell gap.
	if !l.HitActionBtn(l.ActionBtn.X, 0) || !l.HitActionBtn(l.ActionBtn.X+l.ActionBtn.W-1, 0) {
		t.Error("expected HitActionBtn on top-bar action button")
	}
	if l.HitActionBtn(l.ActionBtn.X-1, 0) || l.HitActionBtn(l.ActionBtn.X+l.ActionBtn.W, 0) || l.HitActionBtn(l.ActionBtn.X, 1) {
		t.Error("expected miss outside ActionBtn")
	}
	if !l.HitSettingsBtn(l.SettingsBtn.X, 0) || !l.HitSettingsBtn(139, 0) {
		t.Error("expected HitSettingsBtn on top-bar settings gear button")
	}
	if l.HitSettingsBtn(l.SettingsBtn.X-1, 0) || l.HitSettingsBtn(l.SettingsBtn.X, 1) {
		t.Error("expected miss outside SettingsBtn (including 1-cell gap)")
	}

	// HitOpenBtn: bottom interior row inside Sidebar.
	if !l.HitOpenBtn(l.OpenBtn.X, l.OpenBtn.Y) || !l.HitOpenBtn(l.OpenBtn.X+l.OpenBtn.W-1, l.OpenBtn.Y) {
		t.Error("expected HitOpenBtn on sidebar open button")
	}
	if l.HitOpenBtn(0, l.OpenBtn.Y) || l.HitOpenBtn(l.OpenBtn.X, l.OpenBtn.Y-1) {
		t.Error("expected miss outside OpenBtn")
	}
	if _, ok := l.HitSidebarRow(l.OpenBtn.X, l.OpenBtn.Y); ok {
		t.Error("OpenBtn row must not also hit a sidebar repo row")
	}

	// HitSidebarToggle: inside top-right header of Sidebar (Y=Sidebar.Y+1), misses border and rows.
	if !l.HitSidebarToggle(l.SidebarToggle.X, l.SidebarToggle.Y) {
		t.Errorf("expected HitSidebarToggle at (%d,%d)", l.SidebarToggle.X, l.SidebarToggle.Y)
	}
	if l.HitSidebarToggle(l.Sidebar.X, l.Sidebar.Y) {
		t.Error("top-left border should not hit sidebar toggle")
	}
	if l.HitSidebarToggle(l.SidebarToggle.X, l.Sidebar.Y+2) {
		t.Error("first sidebar row should not hit sidebar toggle")
	}

	// HitDivider: ±1 col around DividerX inside body Y range.
	for dx := -1; dx <= 1; dx++ {
		if !l.HitDivider(l.DividerX+dx, 10) {
			t.Errorf("expected HitDivider at X=%d (dx=%d), Y=10", l.DividerX+dx, dx)
		}
	}
	if l.HitDivider(l.DividerX-2, 10) || l.HitDivider(l.DividerX+2, 10) {
		t.Error("columns beyond ±1 of DividerX should miss")
	}
	if l.HitDivider(l.DividerX, 0) {
		t.Error("top bar row should not hit divider")
	}
	if l.HitDivider(l.DividerX, l.StatusBar.Y) {
		t.Error("status bar row should not hit divider")
	}

	// HitDivider when preview is hidden.
	noPrev := ComputeLayout(100, 30, false, nil, 0.55, 12)
	if noPrev.HitDivider(50, 10) {
		t.Error("HitDivider must return false when preview is hidden")
	}

	// HitThemePill: right-aligned inside StatusBar.
	if !l.HitThemePill(124, 39) || !l.HitThemePill(139, 39) {
		t.Error("expected HitThemePill on theme label cells")
	}
	if l.HitThemePill(123, 39) || l.HitThemePill(130, 38) {
		t.Error("expected miss outside ThemePill")
	}

	// HitTreeRow: accounts for TopBar (Y=0) + top border (Y=1) + header (Y=2); first row at Y=3.
	treeInteriorX := l.Tree.X + 2
	if _, ok := l.HitTreeRow(treeInteriorX, l.Tree.Y); ok {
		t.Error("top border should not hit a tree row")
	}
	if _, ok := l.HitTreeRow(treeInteriorX, l.Tree.Y+1); ok {
		t.Error("header should not hit a tree row")
	}
	if row, ok := l.HitTreeRow(treeInteriorX, l.Tree.Y+2); !ok || row != 0 {
		t.Errorf("HitTreeRow(first row) = (%d, %v), want (0, true)", row, ok)
	}
	if row, ok := l.HitTreeRow(treeInteriorX, l.Tree.Y+7); !ok || row != 5 {
		t.Errorf("HitTreeRow(row 5) = (%d, %v), want (5, true)", row, ok)
	}
	if _, ok := l.HitTreeRow(treeInteriorX, l.Tree.Y+l.Tree.H-1); ok {
		t.Error("bottom border should not hit a tree row")
	}
	if _, ok := l.HitTreeRow(l.Tree.X, l.Tree.Y+2); ok {
		t.Error("left border should not hit a tree row")
	}
	if _, ok := l.HitTreeRow(l.Tree.X+l.Tree.W-1, l.Tree.Y+2); ok {
		t.Error("right border should not hit a tree row")
	}

	// HitSidebarRow: expanded and collapsed.
	if _, ok := l.HitSidebarRow(2, l.Sidebar.Y); ok {
		t.Error("sidebar top border should miss")
	}
	if _, ok := l.HitSidebarRow(2, l.Sidebar.Y+1); ok {
		t.Error("sidebar header should miss")
	}
	if row, ok := l.HitSidebarRow(2, l.Sidebar.Y+2); !ok || row != 0 {
		t.Errorf("HitSidebarRow(first row) = (%d, %v), want (0, true)", row, ok)
	}
	if row, ok := l.HitSidebarRow(2, l.Sidebar.Y+5); !ok || row != 3 {
		t.Errorf("HitSidebarRow(row 3) = (%d, %v), want (3, true)", row, ok)
	}

	narrow := ComputeLayout(60, 24, false, nil, 0.55, 8)
	if row, ok := narrow.HitSidebarRow(2, narrow.Sidebar.Y+2); !ok || row != 0 {
		t.Errorf("narrow collapsed HitSidebarRow = (%d, %v), want (0, true)", row, ok)
	}
	if !narrow.HitSidebarToggle(2, narrow.Sidebar.Y+1) {
		t.Error("narrow collapsed HitSidebarToggle should hit")
	}
	if !narrow.HitOpenBtn(2, narrow.OpenBtn.Y) {
		t.Error("narrow collapsed HitOpenBtn should hit")
	}
}
