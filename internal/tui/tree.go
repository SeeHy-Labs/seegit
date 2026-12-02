package tui

import (
	"path"
	"slices"
	"strings"

	"github.com/sahilm/fuzzy"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

// SelectState represents the 3-state selection status of a tree node.
type SelectState int

const (
	SelectNone SelectState = iota
	SelectPartial
	SelectAll
)

// String returns a human-readable representation of SelectState.
func (s SelectState) String() string {
	switch s {
	case SelectNone:
		return "none"
	case SelectPartial:
		return "partial"
	case SelectAll:
		return "all"
	default:
		return "unknown"
	}
}

// TreeRow is a flattened display row derived from a tree node.
type TreeRow struct {
	Path        string // repo path; folders end with "/"
	Name        string // basename
	Depth       int    // 0 for root entries
	IsDir       bool
	Expanded    bool
	Kind        engine.EntryKind
	Mode        string
	Executable  bool
	SelectState SelectState
	ChildCount  int // for folders: number of direct children
	FileCount   int // for folders: total descendant files
}

type treeNode struct {
	path        string // repo path; folders end with "/" (root has "")
	name        string
	depth       int // -1 for synthetic root, 0 for top-level entries
	isDir       bool
	expanded    bool
	kind        engine.EntryKind
	mode        string
	executable  bool
	selectState SelectState
	fileCount   int // for dirs: total descendant leaf entries; for leaves: 1
	selectedCnt int // for dirs: total selected descendant leaf entries; for leaves: 0 or 1
	parent      *treeNode
	children    []*treeNode
}

// nodeFuzzySource adapts a flat slice of tree nodes to fuzzy.Source.
type nodeFuzzySource []*treeNode

func (s nodeFuzzySource) String(i int) string { return s[i].path }
func (s nodeFuzzySource) Len() int            { return len(s) }

// TreeModel holds the hierarchical repository tree, selection state, fuzzy
// filter, cursor position, and viewport scroll offset.
type TreeModel struct {
	root         *treeNode
	allNodes     []*treeNode // deterministic pre-order index for fuzzy search
	visibleNodes []*treeNode // cached visible nodes matching current expand/filter state
	visibleRows  []TreeRow   // cached flat rows rebuilt only on expand/collapse or filter change
	filter       string
	selectedOnly bool
	cursor       int
	offset       int
}

// NewTreeModel builds a hierarchical TreeModel from flat repository entries.
// Directories are sorted before files, alphabetically within each group.
func NewTreeModel(entries []engine.Entry) *TreeModel {
	root := &treeNode{
		depth:    -1,
		isDir:    true,
		expanded: true,
		kind:     engine.KindDir,
	}

	// Temporary lookup maps per directory node during construction.
	childMaps := make(map[*treeNode]map[string]*treeNode)
	getChildMap := func(dir *treeNode) map[string]*treeNode {
		cm, ok := childMaps[dir]
		if !ok {
			cm = make(map[string]*treeNode)
			childMaps[dir] = cm
		}
		return cm
	}

	for _, e := range entries {
		raw := strings.TrimSpace(e.Path)
		if raw == "" || raw == "." || raw == "/" {
			continue
		}
		trailingSlash := strings.HasSuffix(raw, "/")
		clean := strings.Trim(raw, "/")
		if clean == "" || clean == "." {
			continue
		}

		parts := strings.Split(clean, "/")
		cur := root
		var prefix strings.Builder

		for i := 0; i < len(parts)-1; i++ {
			seg := parts[i]
			if seg == "" || seg == "." {
				continue
			}
			if prefix.Len() > 0 {
				prefix.WriteByte('/')
			}
			prefix.WriteString(seg)

			cm := getChildMap(cur)
			next, exists := cm[seg]
			if !exists {
				next = &treeNode{
					path:   prefix.String() + "/",
					name:   seg,
					depth:  cur.depth + 1,
					isDir:  true,
					kind:   engine.KindDir,
					parent: cur,
				}
				cm[seg] = next
				cur.children = append(cur.children, next)
			} else if !next.isDir {
				// Promote to dir if an entry appears under this path.
				next.isDir = true
				next.kind = engine.KindDir
				if !strings.HasSuffix(next.path, "/") {
					next.path += "/"
				}
			}
			cur = next
		}

		lastSeg := parts[len(parts)-1]
		if lastSeg == "" || lastSeg == "." {
			continue
		}
		if prefix.Len() > 0 {
			prefix.WriteByte('/')
		}
		prefix.WriteString(lastSeg)

		isDir := e.Kind == engine.KindDir || trailingSlash
		cm := getChildMap(cur)
		if existing, exists := cm[lastSeg]; exists {
			if isDir {
				existing.isDir = true
				existing.kind = engine.KindDir
				if !strings.HasSuffix(existing.path, "/") {
					existing.path += "/"
				}
				if e.Mode != "" {
					existing.mode = e.Mode
				}
			} else if !existing.isDir {
				existing.kind = e.Kind
				existing.mode = e.Mode
				existing.executable = e.Executable
			}
			continue
		}

		nodePath := prefix.String()
		kind := e.Kind
		if isDir {
			nodePath += "/"
			kind = engine.KindDir
		}
		node := &treeNode{
			path:       nodePath,
			name:       lastSeg,
			depth:      cur.depth + 1,
			isDir:      isDir,
			kind:       kind,
			mode:       e.Mode,
			executable: e.Executable,
			parent:     cur,
		}
		cm[lastSeg] = node
		cur.children = append(cur.children, node)
	}

	m := &TreeModel{
		root: root,
	}
	finalizeTree(root, &m.allNodes)
	m.rebuildVisible()
	return m
}

// finalizeTree sorts children (dirs before files, alphabetically), computes
// descendant file counts, and populates the pre-order fuzzy index.
func finalizeTree(n *treeNode, index *[]*treeNode) int {
	if !n.isDir {
		n.fileCount = 1
		return 1
	}

	slices.SortFunc(n.children, func(a, b *treeNode) int {
		if a.isDir != b.isDir {
			if a.isDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})

	total := 0
	for _, c := range n.children {
		*index = append(*index, c)
		total += finalizeTree(c, index)
	}
	n.fileCount = total
	return total
}

func rowFromNode(n *treeNode, flat bool) TreeRow {
	depth := n.depth
	if flat {
		depth = 0
	}
	childCount := 0
	fileCount := 0
	if n.isDir {
		childCount = len(n.children)
		fileCount = n.fileCount
	}
	return TreeRow{
		Path:        n.path,
		Name:        n.name,
		Depth:       depth,
		IsDir:       n.isDir,
		Expanded:    n.expanded,
		Kind:        n.kind,
		Mode:        n.mode,
		Executable:  n.executable,
		SelectState: n.selectState,
		ChildCount:  childCount,
		FileCount:   fileCount,
	}
}

// rebuildVisible rebuilds the cached flat visible-row slice from either the
// fuzzy filter results or the expanded tree hierarchy.
func (m *TreeModel) rebuildVisible() {
	m.visibleNodes = m.visibleNodes[:0]
	m.visibleRows = m.visibleRows[:0]

	if m.filter != "" {
		matches := fuzzy.FindFrom(m.filter, nodeFuzzySource(m.allNodes))
		for _, match := range matches {
			n := m.allNodes[match.Index]
			if m.selectedOnly && n.selectState == SelectNone {
				continue
			}
			m.visibleNodes = append(m.visibleNodes, n)
			m.visibleRows = append(m.visibleRows, rowFromNode(n, true))
		}
	} else {
		m.appendVisible(m.root)
	}

	m.clampCursor()
}

func (m *TreeModel) appendVisible(dir *treeNode) {
	for _, c := range dir.children {
		if m.selectedOnly && c.selectState == SelectNone {
			continue
		}
		m.visibleNodes = append(m.visibleNodes, c)
		m.visibleRows = append(m.visibleRows, rowFromNode(c, false))
		if c.isDir && c.expanded {
			m.appendVisible(c)
		}
	}
}

// syncVisibleSelection updates SelectState on cached visible rows in-place
// without rebuilding the slice, or rebuilds visible rows when selected-only
// filtering is active.
func (m *TreeModel) syncVisibleSelection() {
	if m.selectedOnly {
		m.rebuildVisible()
		return
	}
	for i, n := range m.visibleNodes {
		m.visibleRows[i].SelectState = n.selectState
	}
}

func (m *TreeModel) clampCursor() {
	if len(m.visibleRows) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.visibleRows) {
		m.cursor = len(m.visibleRows) - 1
	}
}

func (m *TreeModel) currentNode() *treeNode {
	if len(m.visibleNodes) == 0 || m.cursor < 0 || m.cursor >= len(m.visibleNodes) {
		return nil
	}
	return m.visibleNodes[m.cursor]
}

// --- Navigation ---

// MoveUp moves the cursor up by one visible row.
func (m *TreeModel) MoveUp() {
	if m.cursor > 0 {
		m.cursor--
	}
}

// MoveDown moves the cursor down by one visible row.
func (m *TreeModel) MoveDown() {
	if m.cursor < len(m.visibleRows)-1 {
		m.cursor++
	}
}

// PageUp moves the cursor up by height rows (clamped to the top).
func (m *TreeModel) PageUp(height int) {
	if len(m.visibleRows) == 0 {
		return
	}
	step := max(1, height)
	m.cursor = max(0, m.cursor-step)
}

// PageDown moves the cursor down by height rows (clamped to the bottom).
func (m *TreeModel) PageDown(height int) {
	if len(m.visibleRows) == 0 {
		return
	}
	step := max(1, height)
	m.cursor = min(len(m.visibleRows)-1, m.cursor+step)
}

// GoTop moves the cursor to the first visible row.
func (m *TreeModel) GoTop() {
	m.cursor = 0
	m.offset = 0
}

// GoBottom moves the cursor to the last visible row.
func (m *TreeModel) GoBottom() {
	if len(m.visibleRows) == 0 {
		m.cursor = 0
		return
	}
	m.cursor = len(m.visibleRows) - 1
}

// SelectVisibleIndex moves the cursor to the given index in the visible list.
func (m *TreeModel) SelectVisibleIndex(idx int) {
	if len(m.visibleRows) == 0 {
		m.cursor = 0
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(m.visibleRows) {
		idx = len(m.visibleRows) - 1
	}
	m.cursor = idx
}

// --- Expand / Collapse ---

// Expand expands the current folder, or if already expanded moves the cursor
// to its first child. No-op on files or while a fuzzy filter is active.
func (m *TreeModel) Expand() {
	if m.filter != "" {
		return
	}
	cur := m.currentNode()
	if cur == nil || !cur.isDir {
		return
	}
	if !cur.expanded {
		cur.expanded = true
		m.rebuildVisible()
		return
	}
	if len(cur.children) > 0 && m.cursor+1 < len(m.visibleRows) {
		m.cursor++
	}
}

// Collapse collapses the current expanded folder, or jumps the cursor to the
// parent folder when on a file or already-collapsed folder. No-op while a fuzzy
// filter is active.
func (m *TreeModel) Collapse() {
	if m.filter != "" {
		return
	}
	cur := m.currentNode()
	if cur == nil {
		return
	}
	if cur.isDir && cur.expanded {
		cur.expanded = false
		m.rebuildVisible()
		return
	}
	if cur.parent != nil && cur.parent != m.root {
		for i, n := range m.visibleNodes {
			if n == cur.parent {
				m.cursor = i
				return
			}
		}
	}
}

// ToggleExpand expands a collapsed folder or collapses an expanded folder.
// No-op on files or while a fuzzy filter is active.
func (m *TreeModel) ToggleExpand() {
	if m.filter != "" {
		return
	}
	cur := m.currentNode()
	if cur == nil || !cur.isDir {
		return
	}
	cur.expanded = !cur.expanded
	m.rebuildVisible()
}

// ExpandAllInCurrent recursively expands the current directory (or the
// containing directory when on a nested file, or all directories under root
// when on a top-level file) and rebuilds visible rows. No-op while a fuzzy
// filter is active.
func (m *TreeModel) ExpandAllInCurrent() {
	m.setCurrentSubtreeExpanded(true)
}

// CollapseAllInCurrent recursively collapses the current directory (or the
// containing directory when on a nested file, or all directories under root
// when on a top-level file) and rebuilds visible rows. No-op while a fuzzy
// filter is active.
func (m *TreeModel) CollapseAllInCurrent() {
	m.setCurrentSubtreeExpanded(false)
}

func (m *TreeModel) setCurrentSubtreeExpanded(expanded bool) {
	if m.filter != "" {
		return
	}
	cur := m.currentNode()
	if cur == nil {
		return
	}
	target := cur
	if !cur.isDir {
		target = cur.parent
		if target == nil {
			target = m.root
		}
	}
	setSubtreeExpanded(target, expanded, target != m.root)
	m.rebuildVisible()

	for i, n := range m.visibleNodes {
		if n == cur {
			m.cursor = i
			return
		}
	}
	if target != m.root {
		for i, n := range m.visibleNodes {
			if n == target {
				m.cursor = i
				return
			}
		}
	}
}

func setSubtreeExpanded(n *treeNode, expanded bool, includeSelf bool) {
	if !n.isDir {
		return
	}
	if includeSelf {
		n.expanded = expanded
	}
	for _, c := range n.children {
		if c.isDir {
			setSubtreeExpanded(c, expanded, true)
		}
	}
}

// --- Selection ---

// ToggleSelect toggles selection on the current file or folder.
// Folders recursively select or deselect all descendants and propagate
// SelectAll / SelectPartial / SelectNone up to all ancestors.
func (m *TreeModel) ToggleSelect() {
	cur := m.currentNode()
	if cur == nil {
		return
	}
	selectAll := cur.selectState != SelectAll
	setSubtreeSelect(cur, selectAll)
	for p := cur.parent; p != nil; p = p.parent {
		recomputeDirState(p)
	}
	m.syncVisibleSelection()
}

// SelectAllInCurrentFolder selects all items under the current containing
// folder (or root if the cursor is at root level). If all items in that scope
// are already selected, it toggles them all off.
func (m *TreeModel) SelectAllInCurrentFolder() {
	cur := m.currentNode()
	if cur == nil {
		return
	}
	target := cur.parent
	if target == nil {
		target = m.root
	}
	selectAll := target.selectState != SelectAll
	setSubtreeSelect(target, selectAll)
	for p := target.parent; p != nil; p = p.parent {
		recomputeDirState(p)
	}
	m.syncVisibleSelection()
}

// SelectPath finds the node matching repoPath (tolerating with/without a
// trailing "/" for directories), expands all ancestor directories (and the
// target itself if it is a directory), selects the node and its subtree,
// rebuilds visible rows, and moves the cursor directly to that node.
// Returns true if found, false otherwise.
func (m *TreeModel) SelectPath(repoPath string) bool {
	if m.root == nil {
		return false
	}
	raw := strings.TrimSpace(repoPath)
	trailingSlash := strings.HasSuffix(raw, "/")
	clean := strings.Trim(raw, "/")
	if clean == "" || clean == "." {
		return false
	}

	var target *treeNode
	for _, n := range m.allNodes {
		if strings.TrimSuffix(n.path, "/") == clean {
			if trailingSlash && !n.isDir {
				continue
			}
			target = n
			break
		}
	}
	if target == nil {
		return false
	}

	for p := target.parent; p != nil; p = p.parent {
		p.expanded = true
	}
	if target.isDir {
		target.expanded = true
	}

	setSubtreeSelect(target, true)
	for p := target.parent; p != nil; p = p.parent {
		recomputeDirState(p)
	}

	m.rebuildVisible()
	for i, n := range m.visibleNodes {
		if n == target {
			m.cursor = i
			break
		}
	}
	return true
}

// ClearSelection recursively clears selection across the entire tree, resets
// the selected count to 0, and syncs visible rows.
func (m *TreeModel) ClearSelection() {
	if m.root == nil {
		return
	}
	setSubtreeSelect(m.root, false)
	m.syncVisibleSelection()
}

func setSubtreeSelect(n *treeNode, selected bool) {
	if !n.isDir {
		if selected {
			n.selectState = SelectAll
			n.selectedCnt = 1
		} else {
			n.selectState = SelectNone
			n.selectedCnt = 0
		}
		return
	}
	if len(n.children) == 0 {
		if selected {
			n.selectState = SelectAll
		} else {
			n.selectState = SelectNone
		}
		n.selectedCnt = 0
		return
	}
	totalSelected := 0
	for _, c := range n.children {
		setSubtreeSelect(c, selected)
		totalSelected += c.selectedCnt
	}
	n.selectedCnt = totalSelected
	if selected {
		n.selectState = SelectAll
	} else {
		n.selectState = SelectNone
	}
}

func recomputeDirState(dir *treeNode) {
	if dir == nil || !dir.isDir || len(dir.children) == 0 {
		return
	}
	allSelected := true
	anySelected := false
	selectedLeaves := 0
	for _, c := range dir.children {
		selectedLeaves += c.selectedCnt
		switch c.selectState {
		case SelectAll:
			anySelected = true
		case SelectPartial:
			anySelected = true
			allSelected = false
		case SelectNone:
			allSelected = false
		}
	}
	dir.selectedCnt = selectedLeaves
	switch {
	case allSelected:
		dir.selectState = SelectAll
	case anySelected:
		dir.selectState = SelectPartial
	default:
		dir.selectState = SelectNone
	}
}

// BuildSelection emits the minimal canonical selection.Selection.
// If an entire folder is SelectAll, only "folder/" is emitted (not its
// individual children).
func (m *TreeModel) BuildSelection() (selection.Selection, error) {
	var paths []string
	for _, c := range m.root.children {
		collectSelectedPaths(c, &paths)
	}
	return selection.New(paths)
}

func collectSelectedPaths(n *treeNode, out *[]string) {
	switch n.selectState {
	case SelectNone:
		return
	case SelectAll:
		*out = append(*out, n.path)
	case SelectPartial:
		for _, c := range n.children {
			collectSelectedPaths(c, out)
		}
	}
}

// SelectedCount returns the number of selected leaf entries (files, symlinks,
// submodules).
func (m *TreeModel) SelectedCount() int {
	return m.root.selectedCnt
}

// SelectedBytes sums the known byte sizes of selected leaf entries from sizes.
// It returns the total bytes and whether at least one selected file had a known size.
func (m *TreeModel) SelectedBytes(sizes map[string]int64) (int64, bool) {
	if len(sizes) == 0 || m.root.selectedCnt == 0 {
		return 0, false
	}
	var total int64
	found := false
	for _, n := range m.allNodes {
		if n.isDir || n.selectState != SelectAll {
			continue
		}
		if sz, ok := sizes[n.path]; ok {
			total += sz
			found = true
		}
	}
	return total, found
}

// SmartDefaultOutDir derives a context-aware default output folder name from
// the current selection:
//   - Exactly 1 folder selected (e.g. "demos/landing-demo/") -> "landing-demo"
//   - Exactly 1 file inside a folder (e.g. "demos/landing-demo/README.md") -> "landing-demo"
//   - Exactly 1 file at repo root (e.g. "README.md") -> repo name from repoURL (or "" if empty)
//   - 0 or multiple selected paths -> "" (caller falls back to repo name)
func (m *TreeModel) SmartDefaultOutDir(repoURL string) string {
	sel, err := m.BuildSelection()
	if err != nil || len(sel.Paths) != 1 {
		return ""
	}
	p := sel.Paths[0]
	if strings.HasSuffix(p, "/") {
		base := path.Base(strings.TrimSuffix(p, "/"))
		if base == "" || base == "." || base == "/" {
			return ""
		}
		return base
	}
	dir := path.Dir(p)
	if dir != "" && dir != "." && dir != "/" {
		base := path.Base(dir)
		if base != "" && base != "." && base != "/" {
			return base
		}
	}
	if strings.TrimSpace(repoURL) == "" {
		return ""
	}
	return defaultOutDirName(repoURL)
}

// --- Fuzzy Search & Selected-Only Filter ---

// SetFilter sets the case-insensitive fuzzy search query over all indexed
// repository paths. Passing "" restores the normal hierarchical view.
func (m *TreeModel) SetFilter(query string) {
	if query == m.filter {
		return
	}
	m.filter = query
	m.cursor = 0
	m.offset = 0
	m.rebuildVisible()
}

// Filter returns the active fuzzy filter query.
func (m *TreeModel) Filter() string {
	return m.filter
}

// SetSelectedOnly restricts visible rows to nodes whose SelectState is not
// SelectNone (selected files/folders and their partially-selected ancestor
// directories). Composes with SetFilter and selection toggles.
func (m *TreeModel) SetSelectedOnly(enabled bool) {
	if m.selectedOnly == enabled {
		return
	}
	m.selectedOnly = enabled
	m.cursor = 0
	m.offset = 0
	m.rebuildVisible()
}

// SelectedOnly reports whether selected-only filtering is active.
func (m *TreeModel) SelectedOnly() bool {
	return m.selectedOnly
}

// --- Viewport Helpers ---

// Cursor returns the current cursor index in the visible row list.
func (m *TreeModel) Cursor() int {
	return m.cursor
}

// Len returns the number of currently visible rows.
func (m *TreeModel) Len() int {
	return len(m.visibleRows)
}

// CurrentRow returns a copy of the row under the cursor, or nil if the visible
// list is empty.
func (m *TreeModel) CurrentRow() *TreeRow {
	if len(m.visibleRows) == 0 || m.cursor < 0 || m.cursor >= len(m.visibleRows) {
		return nil
	}
	row := m.visibleRows[m.cursor]
	return &row
}

// VisibleSlice returns the slice of rows visible in a viewport of the given
// height, automatically adjusting the internal scroll offset so the cursor
// stays in view.
func (m *TreeModel) VisibleSlice(height int) (rows []TreeRow, offset int, cursorInSlice int) {
	total := len(m.visibleRows)
	if total == 0 || height <= 0 {
		m.offset = 0
		return nil, 0, 0
	}

	m.clampCursor()

	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+height {
		m.offset = m.cursor - height + 1
	}

	maxOffset := total - height
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}

	end := min(m.offset+height, total)
	return m.visibleRows[m.offset:end], m.offset, m.cursor - m.offset
}
