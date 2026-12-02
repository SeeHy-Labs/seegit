package tui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func sampleEntries() []engine.Entry {
	return []engine.Entry{
		{Path: "README.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "scripts/build.sh", Mode: "100755", Kind: engine.KindFile, Executable: true},
		{Path: "src/app/main.go", Mode: "100644", Kind: engine.KindFile},
		{Path: "src/app/config.go", Mode: "100644", Kind: engine.KindFile},
		{Path: "src/util/hash.go", Mode: "100644", Kind: engine.KindFile},
		{Path: "docs/guide.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "docs/latest", Mode: "120000", Kind: engine.KindSymlink},
		{Path: "vendor/ext-lib", Mode: "160000", Kind: engine.KindSubmodule},
		{Path: "LICENSE", Mode: "100644", Kind: engine.KindFile},
	}
}

func TestTreeHierarchyAndSorting(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Top-level should be dirs sorted alphabetically, then files sorted alphabetically:
	// docs/, scripts/, src/, vendor/, LICENSE, README.md
	wantTop := []struct {
		path       string
		name       string
		isDir      bool
		childCount int
		fileCount  int
	}{
		{"docs/", "docs", true, 2, 2},
		{"scripts/", "scripts", true, 1, 1},
		{"src/", "src", true, 2, 3},
		{"vendor/", "vendor", true, 1, 1},
		{"LICENSE", "LICENSE", false, 0, 0},
		{"README.md", "README.md", false, 0, 0},
	}

	if tm.Len() != len(wantTop) {
		t.Fatalf("Len() = %d, want %d", tm.Len(), len(wantTop))
	}

	rows, offset, cursorInSlice := tm.VisibleSlice(20)
	if offset != 0 || cursorInSlice != 0 {
		t.Fatalf("VisibleSlice(20) offset=%d cursorInSlice=%d, want 0, 0", offset, cursorInSlice)
	}

	for i, w := range wantTop {
		got := rows[i]
		if got.Path != w.path || got.Name != w.name || got.IsDir != w.isDir ||
			got.Depth != 0 || got.ChildCount != w.childCount || got.FileCount != w.fileCount {
			t.Errorf("row[%d] = %+v, want path=%q name=%q isDir=%v depth=0 childCount=%d fileCount=%d",
				i, got, w.path, w.name, w.isDir, w.childCount, w.fileCount)
		}
	}

	// Expand docs/ and verify symlink metadata.
	tm.SelectVisibleIndex(0) // docs/
	tm.Expand()
	rows, _, _ = tm.VisibleSlice(20)
	// docs/, docs/guide.md, docs/latest, scripts/, ...
	if rows[1].Path != "docs/guide.md" || rows[1].Kind != engine.KindFile || rows[1].Depth != 1 {
		t.Errorf("unexpected docs/guide.md row: %+v", rows[1])
	}
	if rows[2].Path != "docs/latest" || rows[2].Kind != engine.KindSymlink || rows[2].Mode != "120000" {
		t.Errorf("unexpected symlink row: %+v", rows[2])
	}

	// Expand scripts/ and verify executable bit.
	tm.SelectVisibleIndex(3) // scripts/
	tm.Expand()
	rows, _, _ = tm.VisibleSlice(20)
	if rows[4].Path != "scripts/build.sh" || !rows[4].Executable || rows[4].Mode != "100755" {
		t.Errorf("unexpected executable row: %+v", rows[4])
	}

	// Expand vendor/ and verify submodule kind.
	// Visible: docs/, guide.md, latest, scripts/, build.sh, src/, vendor/, LICENSE, README.md
	tm.SelectVisibleIndex(6) // vendor/
	tm.Expand()
	rows, _, _ = tm.VisibleSlice(20)
	if rows[7].Path != "vendor/ext-lib" || rows[7].Kind != engine.KindSubmodule || rows[7].Mode != "160000" {
		t.Errorf("unexpected submodule row: %+v", rows[7])
	}
}

func TestTreeEmptySafe(t *testing.T) {
	tm := NewTreeModel(nil)
	if tm.Len() != 0 || tm.Cursor() != 0 || tm.CurrentRow() != nil || tm.SelectedCount() != 0 {
		t.Fatalf("unexpected non-empty state for nil entries")
	}
	// None of these should panic.
	tm.MoveUp()
	tm.MoveDown()
	tm.PageUp(10)
	tm.PageDown(10)
	tm.GoTop()
	tm.GoBottom()
	tm.SelectVisibleIndex(5)
	tm.Expand()
	tm.Collapse()
	tm.ToggleExpand()
	tm.ExpandAllInCurrent()
	tm.CollapseAllInCurrent()
	tm.ToggleSelect()
	tm.SelectAllInCurrentFolder()
	tm.ClearSelection()
	if tm.SelectPath("anything") {
		t.Fatalf("SelectPath on empty tree should return false")
	}
	tm.SetSelectedOnly(true)
	tm.SetSelectedOnly(false)
	if got := tm.SmartDefaultOutDir("https://github.com/SeeHy-Labs/seegit"); got != "" {
		t.Fatalf("SmartDefaultOutDir on empty tree = %q, want empty", got)
	}
	tm.SetFilter("abc")
	tm.SetFilter("")

	rows, off, cur := tm.VisibleSlice(10)
	if rows != nil || off != 0 || cur != 0 {
		t.Fatalf("VisibleSlice on empty tree = (%v, %d, %d), want (nil, 0, 0)", rows, off, cur)
	}
	sel, err := tm.BuildSelection()
	if err != nil || !sel.IsEmpty() {
		t.Fatalf("BuildSelection on empty tree = (%v, %v), want empty, nil", sel, err)
	}
}

func TestTreeExpandCollapseAndNavigation(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Move to src/ (index 2).
	tm.SelectVisibleIndex(2)
	if r := tm.CurrentRow(); r == nil || r.Path != "src/" {
		t.Fatalf("expected src/, got %+v", r)
	}

	// First Expand opens src/.
	tm.Expand()
	if r := tm.CurrentRow(); r == nil || !r.Expanded || r.Path != "src/" {
		t.Fatalf("expected expanded src/, got %+v", r)
	}
	// Second Expand on already-expanded folder moves to its first child (src/app/).
	tm.Expand()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/" || r.Depth != 1 {
		t.Fatalf("expected src/app/ at depth 1, got %+v", r)
	}

	// Expand src/app/ and move into src/app/config.go.
	tm.Expand()
	tm.Expand()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/config.go" || r.Depth != 2 {
		t.Fatalf("expected src/app/config.go at depth 2, got %+v", r)
	}

	// Collapse on a file jumps to parent folder (src/app/).
	tm.Collapse()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/" || !r.Expanded {
		t.Fatalf("Collapse on file should jump to expanded parent src/app/, got %+v", r)
	}

	// Collapse on expanded folder collapses it (stays on src/app/).
	tm.Collapse()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/" || r.Expanded {
		t.Fatalf("Collapse on expanded folder should collapse src/app/, got %+v", r)
	}

	// Collapse on already-collapsed folder jumps to parent (src/).
	tm.Collapse()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/" || !r.Expanded {
		t.Fatalf("Collapse on collapsed nested folder should jump to src/, got %+v", r)
	}

	// ToggleExpand collapses src/, then expands it again.
	tm.ToggleExpand()
	if r := tm.CurrentRow(); r == nil || r.Expanded {
		t.Fatalf("ToggleExpand should collapse src/")
	}
	tm.ToggleExpand()
	if r := tm.CurrentRow(); r == nil || !r.Expanded {
		t.Fatalf("ToggleExpand should expand src/")
	}

	// GoBottom / GoTop / MoveUp / MoveDown / PageUp / PageDown.
	tm.GoBottom()
	if r := tm.CurrentRow(); r == nil || r.Path != "README.md" {
		t.Fatalf("GoBottom expected README.md, got %+v", r)
	}
	tm.MoveDown() // clamped at bottom
	if tm.Cursor() != tm.Len()-1 {
		t.Fatalf("MoveDown at bottom should stay at %d, got %d", tm.Len()-1, tm.Cursor())
	}
	tm.PageUp(3)
	if tm.Cursor() != tm.Len()-1-3 {
		t.Fatalf("PageUp(3) cursor = %d, want %d", tm.Cursor(), tm.Len()-4)
	}
	tm.GoTop()
	if tm.Cursor() != 0 {
		t.Fatalf("GoTop cursor = %d, want 0", tm.Cursor())
	}
	tm.MoveUp() // clamped at top
	if tm.Cursor() != 0 {
		t.Fatalf("MoveUp at top should stay 0, got %d", tm.Cursor())
	}
	tm.PageDown(4)
	if tm.Cursor() != 4 {
		t.Fatalf("PageDown(4) cursor = %d, want 4", tm.Cursor())
	}
}

func TestTreeThreeStateSelectionPropagation(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Expand src/ -> src/app/ -> select src/app/config.go
	tm.SelectVisibleIndex(2) // src/
	tm.Expand()
	tm.Expand() // src/app/
	tm.Expand()
	tm.Expand() // src/app/config.go

	tm.ToggleSelect()
	if tm.SelectedCount() != 1 {
		t.Fatalf("SelectedCount() = %d, want 1", tm.SelectedCount())
	}

	// Verify 3-state propagation:
	// src/app/config.go = SelectAll
	// src/app/main.go   = SelectNone
	// src/app/          = SelectPartial
	// src/              = SelectPartial
	// src/util/         = SelectNone
	rows, _, _ := tm.VisibleSlice(30)
	stateByPath := make(map[string]SelectState, len(rows))
	for _, r := range rows {
		stateByPath[r.Path] = r.SelectState
	}

	if stateByPath["src/app/config.go"] != SelectAll {
		t.Errorf("src/app/config.go = %v, want SelectAll", stateByPath["src/app/config.go"])
	}
	if stateByPath["src/app/main.go"] != SelectNone {
		t.Errorf("src/app/main.go = %v, want SelectNone", stateByPath["src/app/main.go"])
	}
	if stateByPath["src/app/"] != SelectPartial {
		t.Errorf("src/app/ = %v, want SelectPartial", stateByPath["src/app/"])
	}
	if stateByPath["src/"] != SelectPartial {
		t.Errorf("src/ = %v, want SelectPartial", stateByPath["src/"])
	}

	// Select src/app/main.go as well -> src/app/ becomes SelectAll, src/ stays SelectPartial.
	tm.MoveDown() // src/app/main.go
	tm.ToggleSelect()
	if tm.SelectedCount() != 2 {
		t.Fatalf("SelectedCount() = %d, want 2", tm.SelectedCount())
	}

	rows, _, _ = tm.VisibleSlice(30)
	for _, r := range rows {
		stateByPath[r.Path] = r.SelectState
	}
	if stateByPath["src/app/"] != SelectAll {
		t.Errorf("src/app/ = %v, want SelectAll", stateByPath["src/app/"])
	}
	if stateByPath["src/"] != SelectPartial {
		t.Errorf("src/ = %v, want SelectPartial", stateByPath["src/"])
	}

	// Toggling partial folder src/ should select ALL descendants of src/ (3 files total).
	tm.SelectVisibleIndex(2) // src/
	tm.ToggleSelect()
	if tm.SelectedCount() != 3 {
		t.Fatalf("SelectedCount() after toggling partial src/ = %d, want 3", tm.SelectedCount())
	}
	if r := tm.CurrentRow(); r == nil || r.SelectState != SelectAll {
		t.Errorf("src/ = %+v, want SelectAll", r)
	}

	// Toggling SelectAll folder src/ again should deselect all descendants.
	tm.ToggleSelect()
	if tm.SelectedCount() != 0 {
		t.Fatalf("SelectedCount() after deselecting src/ = %d, want 0", tm.SelectedCount())
	}
	if r := tm.CurrentRow(); r == nil || r.SelectState != SelectNone {
		t.Errorf("src/ = %+v, want SelectNone", r)
	}
}

func TestTreeSelectAllInCurrentFolder(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// At root level (cursor on docs/ at depth 0): selects entire repo (9 leaf entries).
	tm.SelectAllInCurrentFolder()
	if tm.SelectedCount() != 9 {
		t.Fatalf("SelectAllInCurrentFolder at root = %d, want 9", tm.SelectedCount())
	}

	// Pressing 'a' again at root toggles everything off.
	tm.SelectAllInCurrentFolder()
	if tm.SelectedCount() != 0 {
		t.Fatalf("second SelectAllInCurrentFolder at root = %d, want 0", tm.SelectedCount())
	}

	// Navigate inside src/app/ (cursor on src/app/config.go).
	tm.SelectVisibleIndex(2) // src/
	tm.Expand()
	tm.Expand() // src/app/
	tm.Expand()
	tm.Expand() // src/app/config.go

	// 'a' selects all items in src/app/ (2 files), making src/ partial.
	tm.SelectAllInCurrentFolder()
	if tm.SelectedCount() != 2 {
		t.Fatalf("SelectAllInCurrentFolder in src/app/ = %d, want 2", tm.SelectedCount())
	}
	sel, err := tm.BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection error: %v", err)
	}
	if !slices.Equal(sel.Paths, []string{"src/app/"}) {
		t.Errorf("BuildSelection() = %v, want [src/app/]", sel.Paths)
	}

	// Pressing 'a' again in src/app/ toggles src/app/ off.
	tm.SelectAllInCurrentFolder()
	if tm.SelectedCount() != 0 {
		t.Fatalf("second SelectAllInCurrentFolder in src/app/ = %d, want 0", tm.SelectedCount())
	}
}

func TestTreeBuildSelectionMinimalPaths(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// 1. Select whole folder docs/ -> emits "docs/" (cone mode eligible).
	tm.SelectVisibleIndex(0) // docs/
	tm.ToggleSelect()
	sel, err := tm.BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection error: %v", err)
	}
	if !slices.Equal(sel.Paths, []string{"docs/"}) {
		t.Errorf("whole folder selection = %v, want [docs/]", sel.Paths)
	}
	if !sel.UseCone() {
		t.Errorf("expected UseCone() == true for folder-only selection")
	}

	// 2. Partial selection inside src/: select all of src/app/ + one file from docs?
	// Expand src/ and select src/app/ only.
	tm.SelectVisibleIndex(2) // src/
	tm.Expand()
	tm.MoveDown() // src/app/
	tm.ToggleSelect()

	sel, err = tm.BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection error: %v", err)
	}
	want := []string{"docs/", "src/app/"}
	if !slices.Equal(sel.Paths, want) {
		t.Errorf("partial parent with full child folder = %v, want %v", sel.Paths, want)
	}
	if !sel.UseCone() {
		t.Errorf("expected UseCone() == true for [docs/, src/app/]")
	}

	// 3. Deselect one file inside src/app/ -> emits individual file path, not src/app/.
	tm.Expand()   // expand src/app/
	tm.MoveDown() // src/app/config.go
	tm.ToggleSelect()

	sel, err = tm.BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection error: %v", err)
	}
	want = []string{"docs/", "src/app/main.go"}
	if !slices.Equal(sel.Paths, want) {
		t.Errorf("mixed folder + single file = %v, want %v", sel.Paths, want)
	}
	if sel.UseCone() {
		t.Errorf("expected UseCone() == false when individual file is selected")
	}
}

func TestTreeFuzzySearch(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Case-insensitive fuzzy search for "MAIN".
	tm.SetFilter("MAIN")
	if tm.Filter() != "MAIN" {
		t.Fatalf("Filter() = %q, want %q", tm.Filter(), "MAIN")
	}
	if tm.Len() == 0 {
		t.Fatalf("expected fuzzy matches for MAIN, got 0")
	}
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/main.go" {
		t.Fatalf("top match for MAIN = %+v, want src/app/main.go", r)
	}
	if r := tm.CurrentRow(); r.Depth != 0 {
		t.Errorf("filtered rows should be flat (Depth=0), got Depth=%d", r.Depth)
	}

	// Toggle selection while filtered, then clear filter and verify selection persists.
	tm.ToggleSelect()
	if tm.SelectedCount() != 1 {
		t.Fatalf("SelectedCount() while filtered = %d, want 1", tm.SelectedCount())
	}

	// Non-matching query yields empty visible list safely.
	tm.SetFilter("zzzz-no-match-9999")
	if tm.Len() != 0 || tm.CurrentRow() != nil {
		t.Fatalf("expected 0 matches for non-matching query, got Len=%d", tm.Len())
	}

	// Clearing filter restores hierarchical root view and preserves selection.
	tm.SetFilter("")
	if tm.Filter() != "" {
		t.Fatalf("Filter() after clear = %q, want empty", tm.Filter())
	}
	if tm.Len() != 6 {
		t.Fatalf("restored top-level Len() = %d, want 6", tm.Len())
	}
	if tm.SelectedCount() != 1 {
		t.Fatalf("SelectedCount() after clearing filter = %d, want 1", tm.SelectedCount())
	}

	// src/ (index 2) should show SelectPartial in restored view.
	tm.SelectVisibleIndex(2)
	if r := tm.CurrentRow(); r == nil || r.Path != "src/" || r.SelectState != SelectPartial {
		t.Errorf("expected src/ to be SelectPartial after clearing filter, got %+v", r)
	}
}

func TestTreeViewportScrollingBounds(t *testing.T) {
	entries := make([]engine.Entry, 0, 20)
	for i := range 20 {
		entries = append(entries, engine.Entry{
			Path: fmt.Sprintf("file-%02d.txt", i),
			Mode: "100644",
			Kind: engine.KindFile,
		})
	}
	tm := NewTreeModel(entries)

	// Height = 5; start at 0.
	rows, off, cur := tm.VisibleSlice(5)
	if len(rows) != 5 || off != 0 || cur != 0 {
		t.Fatalf("initial VisibleSlice(5) = len=%d off=%d cur=%d, want 5, 0, 0", len(rows), off, cur)
	}

	// Move cursor down to index 7 -> offset should advance to 3, cursorInSlice = 4.
	tm.SelectVisibleIndex(7)
	rows, off, cur = tm.VisibleSlice(5)
	if len(rows) != 5 || off != 3 || cur != 4 || rows[cur].Path != "file-07.txt" {
		t.Fatalf("scrolled down VisibleSlice(5) = len=%d off=%d cur=%d path=%q",
			len(rows), off, cur, rows[cur].Path)
	}

	// Move cursor to bottom (19) -> offset = 15, cursorInSlice = 4.
	tm.GoBottom()
	rows, off, cur = tm.VisibleSlice(5)
	if len(rows) != 5 || off != 15 || cur != 4 || rows[cur].Path != "file-19.txt" {
		t.Fatalf("bottom VisibleSlice(5) = len=%d off=%d cur=%d", len(rows), off, cur)
	}

	// Move cursor back up to index 10 -> offset = 10, cursorInSlice = 0.
	tm.SelectVisibleIndex(10)
	rows, off, cur = tm.VisibleSlice(5)
	if len(rows) != 5 || off != 10 || cur != 0 || rows[cur].Path != "file-10.txt" {
		t.Fatalf("scrolled up VisibleSlice(5) = len=%d off=%d cur=%d", len(rows), off, cur)
	}

	// Viewport taller than list -> offset clamps to 0.
	rows, off, cur = tm.VisibleSlice(50)
	if len(rows) != 20 || off != 0 || cur != 10 {
		t.Fatalf("tall viewport VisibleSlice(50) = len=%d off=%d cur=%d, want 20, 0, 10", len(rows), off, cur)
	}

	// Zero or negative height returns nil safely.
	rows, off, cur = tm.VisibleSlice(0)
	if rows != nil || off != 0 || cur != 0 {
		t.Fatalf("VisibleSlice(0) = (%v, %d, %d), want nil, 0, 0", rows, off, cur)
	}
}

func TestTreeLargePerformanceSanity(t *testing.T) {
	const totalFiles = 2000
	entries := make([]engine.Entry, 0, totalFiles)
	for d := range 20 {
		for s := range 10 {
			for f := range 10 {
				entries = append(entries, engine.Entry{
					Path: fmt.Sprintf("pkg-%02d/sub-%02d/file-%02d.go", d, s, f),
					Mode: "100644",
					Kind: engine.KindFile,
				})
			}
		}
	}

	start := time.Now()
	tm := NewTreeModel(entries)
	if tm.Len() != 20 {
		t.Fatalf("top-level dirs = %d, want 20", tm.Len())
	}

	// Select all 2,000 files in one operation.
	tm.SelectAllInCurrentFolder()
	if tm.SelectedCount() != totalFiles {
		t.Fatalf("SelectedCount() = %d, want %d", tm.SelectedCount(), totalFiles)
	}
	sel, err := tm.BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection error: %v", err)
	}
	if len(sel.Paths) != 20 {
		t.Fatalf("minimal selection should emit 20 top-level dirs, got %d", len(sel.Paths))
	}

	// Fuzzy filter across 2,220 indexed nodes (20 + 200 + 2000).
	tm.SetFilter("pkg-05/sub-03/file-07")
	if tm.Len() == 0 {
		t.Fatalf("expected fuzzy match in large tree")
	}
	if r := tm.CurrentRow(); r == nil || r.Path != "pkg-05/sub-03/file-07.go" {
		t.Fatalf("top fuzzy match = %+v, want pkg-05/sub-03/file-07.go", r)
	}
	tm.SetFilter("")

	// Viewport slicing.
	rows, _, _ := tm.VisibleSlice(15)
	if len(rows) != 15 {
		t.Fatalf("VisibleSlice(15) len = %d, want 15", len(rows))
	}

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("large tree operations took %v, expected < 2s", elapsed)
	}
}

func TestTreeSelectPath(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Deep-link folder with trailing slash: expands ancestors + target, selects subtree, moves cursor to target.
	if !tm.SelectPath("src/app/") {
		t.Fatalf("SelectPath(\"src/app/\") = false, want true")
	}
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/" || !r.Expanded || r.SelectState != SelectAll {
		t.Fatalf("CurrentRow after SelectPath(\"src/app/\") = %+v, want expanded SelectAll src/app/", r)
	}
	if tm.SelectedCount() != 2 {
		t.Fatalf("SelectedCount() = %d, want 2", tm.SelectedCount())
	}

	// Verify children of src/app/ are immediately visible and selected, and parent src/ is SelectPartial.
	rows, _, _ := tm.VisibleSlice(30)
	rowByPath := make(map[string]TreeRow, len(rows))
	for _, r := range rows {
		rowByPath[r.Path] = r
	}
	if r, ok := rowByPath["src/"]; !ok || !r.Expanded || r.SelectState != SelectPartial {
		t.Errorf("src/ = %+v (ok=%v), want expanded SelectPartial", r, ok)
	}
	if r, ok := rowByPath["src/app/config.go"]; !ok || r.SelectState != SelectAll {
		t.Errorf("src/app/config.go = %+v (ok=%v), want visible SelectAll", r, ok)
	}
	if r, ok := rowByPath["src/app/main.go"]; !ok || r.SelectState != SelectAll {
		t.Errorf("src/app/main.go = %+v (ok=%v), want visible SelectAll", r, ok)
	}

	// Deep-link folder WITHOUT trailing slash: tolerated and selects src/util/, making src/ SelectAll.
	if !tm.SelectPath("src/util") {
		t.Fatalf("SelectPath(\"src/util\") = false, want true")
	}
	if r := tm.CurrentRow(); r == nil || r.Path != "src/util/" || !r.Expanded || r.SelectState != SelectAll {
		t.Fatalf("CurrentRow after SelectPath(\"src/util\") = %+v, want expanded SelectAll src/util/", r)
	}
	if tm.SelectedCount() != 3 {
		t.Fatalf("SelectedCount() = %d, want 3", tm.SelectedCount())
	}
	rows, _, _ = tm.VisibleSlice(30)
	for _, r := range rows {
		if r.Path == "src/" && r.SelectState != SelectAll {
			t.Errorf("src/ SelectState = %v, want SelectAll", r.SelectState)
		}
	}

	// Deep-link file: expands parent dir, selects file, moves cursor to file.
	if !tm.SelectPath("docs/guide.md") {
		t.Fatalf("SelectPath(\"docs/guide.md\") = false, want true")
	}
	if r := tm.CurrentRow(); r == nil || r.Path != "docs/guide.md" || r.SelectState != SelectAll {
		t.Fatalf("CurrentRow after SelectPath(\"docs/guide.md\") = %+v, want SelectAll docs/guide.md", r)
	}
	if tm.SelectedCount() != 4 {
		t.Fatalf("SelectedCount() = %d, want 4", tm.SelectedCount())
	}

	// File path with trailing slash should not match a file.
	if tm.SelectPath("docs/guide.md/") {
		t.Errorf("SelectPath(\"docs/guide.md/\") = true, want false")
	}
	// Missing / empty paths return false.
	for _, bad := range []string{"", "/", ".", "does/not/exist"} {
		if tm.SelectPath(bad) {
			t.Errorf("SelectPath(%q) = true, want false", bad)
		}
	}
}

func TestTreeClearSelection(t *testing.T) {
	tm := NewTreeModel(sampleEntries())
	tm.SelectPath("src/app/")
	tm.SelectPath("docs/guide.md")
	if tm.SelectedCount() != 3 {
		t.Fatalf("SelectedCount() = %d, want 3", tm.SelectedCount())
	}

	tm.ClearSelection()
	if tm.SelectedCount() != 0 {
		t.Fatalf("SelectedCount() after ClearSelection = %d, want 0", tm.SelectedCount())
	}
	sel, err := tm.BuildSelection()
	if err != nil || !sel.IsEmpty() {
		t.Fatalf("BuildSelection() after ClearSelection = (%v, %v), want empty", sel, err)
	}
	rows, _, _ := tm.VisibleSlice(50)
	for _, r := range rows {
		if r.SelectState != SelectNone {
			t.Errorf("row %q has SelectState=%v after ClearSelection, want SelectNone", r.Path, r.SelectState)
		}
	}

	// ClearSelection while SelectedOnly is active empties visible rows cleanly.
	tm.SelectPath("docs/guide.md")
	tm.SetSelectedOnly(true)
	if tm.Len() == 0 {
		t.Fatalf("expected non-empty visible rows in selected-only mode")
	}
	tm.ClearSelection()
	if tm.Len() != 0 || tm.Cursor() != 0 || tm.CurrentRow() != nil {
		t.Fatalf("after ClearSelection in selected-only mode: Len=%d Cursor=%d CurrentRow=%v",
			tm.Len(), tm.Cursor(), tm.CurrentRow())
	}
}

func TestTreeSelectedOnlyMode(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// Select docs/guide.md and src/app/config.go (expands docs/, src/, src/app/).
	tm.SelectPath("docs/guide.md")
	tm.SelectPath("src/app/config.go")

	if tm.SelectedOnly() {
		t.Fatalf("SelectedOnly() should default to false")
	}

	tm.SetSelectedOnly(true)
	if !tm.SelectedOnly() {
		t.Fatalf("SelectedOnly() = false, want true")
	}

	rows, _, _ := tm.VisibleSlice(50)
	gotPaths := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.SelectState == SelectNone {
			t.Errorf("unexpected SelectNone row %q in selected-only mode", r.Path)
		}
		gotPaths = append(gotPaths, r.Path)
	}
	wantPaths := []string{
		"docs/",
		"docs/guide.md",
		"src/",
		"src/app/",
		"src/app/config.go",
	}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("selected-only visible paths = %v, want %v", gotPaths, wantPaths)
	}

	// Compose with fuzzy filter: only selected matches should appear.
	tm.SetFilter("main") // src/app/main.go is NOT selected
	if tm.Len() != 0 {
		t.Fatalf("fuzzy filter for unselected 'main' in selected-only mode = %d rows, want 0", tm.Len())
	}
	tm.SetFilter("config") // src/app/config.go IS selected
	if tm.Len() != 1 || tm.CurrentRow().Path != "src/app/config.go" {
		t.Fatalf("fuzzy filter for selected 'config' = Len=%d row=%+v, want [src/app/config.go]", tm.Len(), tm.CurrentRow())
	}
	tm.SetFilter("")

	// Deselecting docs/guide.md inside selected-only mode immediately removes both docs/guide.md and docs/.
	tm.SelectVisibleIndex(1) // docs/guide.md
	if tm.CurrentRow().Path != "docs/guide.md" {
		t.Fatalf("expected docs/guide.md at index 1, got %+v", tm.CurrentRow())
	}
	tm.ToggleSelect()
	if tm.SelectedCount() != 1 {
		t.Fatalf("SelectedCount() = %d, want 1", tm.SelectedCount())
	}
	rows, _, _ = tm.VisibleSlice(50)
	gotPaths = gotPaths[:0]
	for _, r := range rows {
		gotPaths = append(gotPaths, r.Path)
	}
	wantAfterDeselect := []string{"src/", "src/app/", "src/app/config.go"}
	if !slices.Equal(gotPaths, wantAfterDeselect) {
		t.Fatalf("after deselecting in selected-only mode: %v, want %v", gotPaths, wantAfterDeselect)
	}

	// Turning off selected-only restores full tree view.
	tm.SetSelectedOnly(false)
	if tm.SelectedOnly() {
		t.Fatalf("SelectedOnly() = true, want false")
	}
	if tm.Len() <= len(wantAfterDeselect) {
		t.Fatalf("expected more visible rows after disabling selected-only, got %d", tm.Len())
	}
}

func TestTreeExpandCollapseAllInCurrent(t *testing.T) {
	tm := NewTreeModel(sampleEntries())

	// 1. Cursor on directory src/ (index 2): ExpandAllInCurrent expands src/, src/app/, src/util/.
	tm.SelectVisibleIndex(2)
	if tm.CurrentRow().Path != "src/" {
		t.Fatalf("expected src/, got %+v", tm.CurrentRow())
	}
	tm.ExpandAllInCurrent()
	if tm.CurrentRow().Path != "src/" || !tm.CurrentRow().Expanded {
		t.Fatalf("expected cursor on expanded src/, got %+v", tm.CurrentRow())
	}

	rows, _, _ := tm.VisibleSlice(50)
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		paths = append(paths, r.Path)
	}
	// docs/, scripts/, vendor/ should remain collapsed; all of src/ subtree expanded.
	wantExpandedSrc := []string{
		"docs/",
		"scripts/",
		"src/",
		"src/app/",
		"src/app/config.go",
		"src/app/main.go",
		"src/util/",
		"src/util/hash.go",
		"vendor/",
		"LICENSE",
		"README.md",
	}
	if !slices.Equal(paths, wantExpandedSrc) {
		t.Fatalf("ExpandAllInCurrent on src/ = %v, want %v", paths, wantExpandedSrc)
	}

	// 2. Cursor on nested file src/app/config.go (index 4): CollapseAllInCurrent collapses src/app/ and jumps cursor to src/app/.
	tm.SelectVisibleIndex(4)
	if tm.CurrentRow().Path != "src/app/config.go" {
		t.Fatalf("expected src/app/config.go, got %+v", tm.CurrentRow())
	}
	tm.CollapseAllInCurrent()
	if r := tm.CurrentRow(); r == nil || r.Path != "src/app/" || r.Expanded {
		t.Fatalf("CollapseAllInCurrent on nested file = %+v, want collapsed src/app/", r)
	}

	// 3. CollapseAllInCurrent on src/ collapses src/ and all descendant dirs (src/util/ too).
	tm.SelectVisibleIndex(2) // src/
	tm.CollapseAllInCurrent()
	if tm.Len() != 6 || tm.CurrentRow().Path != "src/" || tm.CurrentRow().Expanded {
		t.Fatalf("CollapseAllInCurrent on src/: Len=%d row=%+v", tm.Len(), tm.CurrentRow())
	}
	// Verify descendant src/util/ was also collapsed: expanding src/ once should NOT show src/util/hash.go.
	tm.Expand()
	rows, _, _ = tm.VisibleSlice(50)
	for _, r := range rows {
		if r.Path == "src/util/hash.go" {
			t.Errorf("src/util/ should have been recursively collapsed, but src/util/hash.go is visible")
		}
	}

	// 4. Cursor on top-level file README.md: ExpandAllInCurrent expands every dir under root; CollapseAllInCurrent collapses all dirs under root.
	tm.GoBottom()
	if tm.CurrentRow().Path != "README.md" {
		t.Fatalf("expected README.md, got %+v", tm.CurrentRow())
	}
	tm.ExpandAllInCurrent()
	if tm.CurrentRow().Path != "README.md" {
		t.Fatalf("cursor should stay on README.md after root ExpandAllInCurrent, got %+v", tm.CurrentRow())
	}
	// All 6 dirs + 9 files = 15 nodes should be visible.
	if tm.Len() != 15 {
		t.Fatalf("Len() after root ExpandAllInCurrent = %d, want 15", tm.Len())
	}

	tm.CollapseAllInCurrent()
	if tm.CurrentRow().Path != "README.md" {
		t.Fatalf("cursor should stay on README.md after root CollapseAllInCurrent, got %+v", tm.CurrentRow())
	}
	if tm.Len() != 6 {
		t.Fatalf("Len() after root CollapseAllInCurrent = %d, want 6", tm.Len())
	}

	// 5. No-op while fuzzy filter is active.
	tm.SetFilter("main")
	before := tm.Len()
	tm.ExpandAllInCurrent()
	tm.CollapseAllInCurrent()
	if tm.Len() != before {
		t.Fatalf("ExpandAllInCurrent/CollapseAllInCurrent should be no-op while filtered")
	}
}

func TestTreeSmartDefaultOutDir(t *testing.T) {
	entries := []engine.Entry{
		{Path: "README.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "demos/landing-demo/index.html", Mode: "100644", Kind: engine.KindFile},
		{Path: "demos/landing-demo/README.md", Mode: "100644", Kind: engine.KindFile},
		{Path: "demos/other-demo/index.html", Mode: "100644", Kind: engine.KindFile},
		{Path: "docs/guide.md", Mode: "100644", Kind: engine.KindFile},
	}
	const repoURL = "https://github.com/SeeHy-Labs/seegit.git"

	tm := NewTreeModel(entries)

	// 0 selected -> "".
	if got := tm.SmartDefaultOutDir(repoURL); got != "" {
		t.Errorf("empty selection SmartDefaultOutDir = %q, want empty", got)
	}

	// Single nested folder -> basename ("landing-demo").
	tm.SelectPath("demos/landing-demo/")
	if got := tm.SmartDefaultOutDir(repoURL); got != "landing-demo" {
		t.Errorf("single nested folder SmartDefaultOutDir = %q, want %q", got, "landing-demo")
	}

	// Single top-level folder -> basename ("docs").
	tm.ClearSelection()
	tm.SelectPath("docs/")
	if got := tm.SmartDefaultOutDir(repoURL); got != "docs" {
		t.Errorf("single top-level folder SmartDefaultOutDir = %q, want %q", got, "docs")
	}

	// Single file inside nested folder -> parent folder basename ("landing-demo").
	tm.ClearSelection()
	tm.SelectPath("demos/landing-demo/README.md")
	if got := tm.SmartDefaultOutDir(repoURL); got != "landing-demo" {
		t.Errorf("single nested file SmartDefaultOutDir = %q, want %q", got, "landing-demo")
	}

	// Single file at root -> repo name from repoURL ("seegit"), or "" if repoURL empty.
	tm.ClearSelection()
	tm.SelectPath("README.md")
	if got := tm.SmartDefaultOutDir(repoURL); got != "seegit" {
		t.Errorf("single root file SmartDefaultOutDir = %q, want %q", got, "seegit")
	}
	if got := tm.SmartDefaultOutDir(""); got != "" {
		t.Errorf("single root file with empty repoURL SmartDefaultOutDir = %q, want empty", got)
	}

	// Multiple paths selected -> "" (caller falls back to repo name).
	tm.SelectPath("docs/")
	if got := tm.SmartDefaultOutDir(repoURL); got != "" {
		t.Errorf("multiple paths SmartDefaultOutDir = %q, want empty", got)
	}
}
