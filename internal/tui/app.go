package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/security"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

// Screen identifies the active top-level TUI screen.
type Screen int

const (
	ScreenOpen Screen = iota
	ScreenBrowse
	ScreenReview
	ScreenFetch
)

// String returns a lowercase identifier for the screen.
func (s Screen) String() string {
	switch s {
	case ScreenOpen:
		return "open"
	case ScreenBrowse:
		return "browse"
	case ScreenReview:
		return "review"
	case ScreenFetch:
		return "fetch"
	default:
		return "unknown"
	}
}

// PillLabel returns the uppercase status-bar mode pill label for the screen.
func (s Screen) PillLabel() string {
	switch s {
	case ScreenOpen:
		return "OPEN"
	case ScreenBrowse:
		return "BROWSE"
	case ScreenReview:
		return "REVIEW"
	case ScreenFetch:
		return "FETCH"
	default:
		return "SEEGIT"
	}
}

// BrowseTab identifies the active sub-tab within ScreenBrowse.
type BrowseTab int

const (
	TabFiles BrowseTab = iota
	TabBranches
	TabIssues
)

// String returns a lowercase identifier for the browse tab.
func (t BrowseTab) String() string {
	switch t {
	case TabFiles:
		return "files"
	case TabBranches:
		return "branches"
	case TabIssues:
		return "issues"
	default:
		return "files"
	}
}

func normalizeBrowseTab(t BrowseTab) BrowseTab {
	switch t {
	case TabBranches, TabIssues:
		return t
	default:
		return TabFiles
	}
}

type focusPane int

const (
	focusTree focusPane = iota
	focusSidebar
	focusPreview
)

type inputMode int

const (
	inputNone inputMode = iota
	inputFilter
	inputRef
	inputOutDir
)

// Config configures the root Bubble Tea v2 TUI model.
type Config struct {
	BinName            string
	InitialURL         string
	InitialRef         string
	InitialPath        string
	LocalRepoDir       string
	InitialTab         BrowseTab
	ThemeName          string
	NoColor            bool
	Service            *actions.Service
	RecentRepos        []string
	Providers          *providers.Registry
	OnThemeChange      func(themeName string)
	OnRepoOpened       func(repoURL string)
	Version            string
	Updater            updater.Service
	AutoCheckUpdates   bool
	ShouldAutoCheckNow bool
	CacheMaxBytes      int64
	OnAutoCheckChange  func(enabled bool)
	OnUpdateChecked    func(checkedAt time.Time)
	OnCacheMaxChange   func(maxBytes int64)
}

type treeLoadedMsg struct {
	url     string
	ref     string
	entries []engine.Entry
	err     error
}

type metaLoadedMsg struct {
	url  string
	meta *providers.RepoMeta
}

type refsLoadedMsg struct {
	url  string
	refs []string
	err  error
}

type filePeekedMsg struct {
	path string
	res  *engine.PeekResult
	err  error
}

type fetchProgressMsg struct {
	event engine.Event
}

type fetchDoneMsg struct {
	result *engine.Result
	events []engine.Event
	err    error
}

type toastClearMsg struct {
	id int
}

type updateCheckedMsg struct {
	info    *updater.ReleaseInfo
	passive bool
	err     error
}

type updateAppliedMsg struct {
	version string
	err     error
}

type cacheCleanedMsg struct {
	status engine.CacheStatus
	err    error
}

type overviewLoadedMsg struct {
	localDir string
	url      string
	overview *engine.RepoOverview
	refs     []string
	err      error
}

type branchCheckedOutMsg struct {
	branch string
	err    error
}

type issuesLoadedMsg struct {
	url         string
	items       []providers.IssueItem
	unsupported bool
	err         error
}

const (
	defaultPeekMaxBytes    = 64 * 1024
	defaultGraphMaxCommits = 60
	defaultIssuesFetchMax  = 30
)

// App is the root Bubble Tea v2 model for SeeGit.
type App struct {
	cfg    Config
	screen Screen
	focus  focusPane

	width            int
	height           int
	sidebarCollapsed bool
	previewToggle    *bool
	splitRatio       float64
	draggingDivider  bool
	layout           Layout

	palette theme.Palette
	styles  theme.Styles

	repos      []RepoItem
	activeRepo int
	currentURL string
	currentRef string

	// Open screen inputs.
	urlInput     string
	openRefInput string
	openField    int // 0 = URL, 1 = Ref
	recentCursor int

	// Browse state.
	browseTab         BrowseTab
	localRepoDir      string
	tree              *TreeModel
	repoMeta          *providers.RepoMeta
	pendingSelectPath string
	loadingTree       bool
	loadErr           error
	inputMode         inputMode
	filterInput       string
	refInput          string
	availableRefs     []string
	loadingRefs       bool
	refsErr           error
	refCursor         int
	peekedFile        *engine.PeekResult
	peekingPath       string
	peekErr           error
	showHelp          bool

	// Tab 2: Branches & Graph state.
	overview         *engine.RepoOverview
	branchRemoteRefs []string
	loadingOverview  bool
	overviewErr      error
	branchCursor     int
	graphCursor      int
	focusGraph       bool

	// Tab 3: Issues & PRs state.
	issues            []providers.IssueItem
	issueFilter       issueFilter
	issueCursor       int
	loadingIssues     bool
	issuesUnsupported bool
	issuesErr         error

	// Review / Fetch state.
	mode        engine.Mode
	outDir      string
	force       bool
	stripPrefix bool
	fetching    bool
	fetchEvents []engine.Event
	fetchResult *engine.Result
	fetchErr    error

	// Settings, updates, and cache state.
	showSettings     bool
	settingsCursor   int
	settingsScroll   int
	autoCheckUpdates bool
	cacheMaxBytes    int64
	updateInfo       *updater.ReleaseInfo
	checkingUpdate   bool
	applyingUpdate   bool
	updateApplied    bool
	updatedVersion   string
	updateErr        error
	cleaningCache    bool
	cacheCleanResult *engine.CacheStatus
	cacheCleanErr    error

	// GUI polish: spinner, mouse hover, and clipboard toast.
	spinner          spinner.Model
	spinnerTick      int
	hoverTreeRow     int
	hoverSidebarRow  int
	hoverActionBtn   bool
	hoverOpenBtn     bool
	hoverSettingsBtn bool
	toastMsg         string
	toastID          int
}

// NewApp creates a new root TUI App configured from cfg.
func NewApp(cfg Config) *App {
	if strings.TrimSpace(cfg.BinName) == "" {
		cfg.BinName = "seegit"
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "dev"
	}
	cacheMax := cfg.CacheMaxBytes
	if cacheMax <= 0 {
		cacheMax = 1 << 30
	}

	pal := theme.ByName(cfg.ThemeName)
	styles := theme.NewStyles(pal, cfg.NoColor)

	a := &App{
		cfg:              cfg,
		screen:           ScreenOpen,
		browseTab:        normalizeBrowseTab(cfg.InitialTab),
		localRepoDir:     strings.TrimSpace(cfg.LocalRepoDir),
		focus:            focusTree,
		width:            120,
		height:           32,
		splitRatio:       DefaultSplitRatio,
		palette:          pal,
		styles:           styles,
		activeRepo:       -1,
		tree:             NewTreeModel(nil),
		mode:             engine.Export,
		autoCheckUpdates: cfg.AutoCheckUpdates,
		cacheMaxBytes:    cacheMax,
		spinner:          spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(styles.Accent)),
		hoverTreeRow:     -1,
		hoverSidebarRow:  -1,
	}

	seen := make(map[string]struct{})
	if rawURL := strings.TrimSpace(cfg.InitialURL); rawURL != "" {
		u, ref, dlPath := resolveDeepLinkInput(rawURL, strings.TrimSpace(cfg.InitialRef))
		a.repos = append(a.repos, RepoItem{
			URL:    u,
			Ref:    ref,
			Status: StatusBrowsing,
		})
		seen[u] = struct{}{}
		a.activeRepo = 0
		a.currentURL = u
		a.currentRef = ref
		if p := strings.TrimSpace(cfg.InitialPath); p != "" {
			a.pendingSelectPath = p
		} else if dlPath != "" {
			a.pendingSelectPath = dlPath
		}
		a.screen = ScreenBrowse
		a.loadingTree = true
	} else if a.localRepoDir != "" && a.browseTab == TabBranches {
		a.screen = ScreenBrowse
		a.loadingOverview = true
	}

	for _, r := range cfg.RecentRepos {
		u := strings.TrimSpace(r)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		a.repos = append(a.repos, RepoItem{
			URL:    u,
			Status: StatusIdle,
		})
	}

	a.recomputeLayout()
	return a
}

// Run launches the Bubble Tea v2 program until quit or context cancellation.
func Run(ctx context.Context, cfg Config) error {
	p := tea.NewProgram(NewApp(cfg), tea.WithContext(ctx))
	_, err := p.Run()
	return err
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	var cmds []tea.Cmd
	needSpinner := false
	if a.screen == ScreenBrowse {
		if a.currentURL != "" {
			cmds = append(cmds, a.loadRepoCmd(a.currentURL, a.currentRef))
			needSpinner = true
		}
		switch a.browseTab {
		case TabBranches:
			if a.localRepoDir != "" || a.currentURL != "" {
				a.loadingOverview = true
				cmds = append(cmds, a.loadOverviewCmd())
				needSpinner = true
			}
		case TabIssues:
			if a.currentURL != "" {
				a.loadingIssues = true
				cmds = append(cmds, a.loadIssuesCmd())
				needSpinner = true
			}
		}
	}
	if needSpinner {
		cmds = append(cmds, a.spinner.Tick)
	}
	if a.cfg.ShouldAutoCheckNow && a.cfg.Updater != nil {
		cmds = append(cmds, a.checkUpdateCmd(true))
	}
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	default:
		return tea.Batch(cmds...)
	}
}

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.recomputeLayout()
		return a, nil

	case treeLoadedMsg:
		a.loadingTree = false
		if msg.err != nil {
			a.loadErr = msg.err
			a.setRepoStatus(msg.url, StatusError, msg.err)
			return a, nil
		}
		a.loadErr = nil
		a.currentURL = msg.url
		a.currentRef = msg.ref
		a.tree = NewTreeModel(msg.entries)
		a.peekedFile = nil
		a.peekingPath = ""
		a.peekErr = nil
		if a.pendingSelectPath != "" {
			a.tree.SelectPath(a.pendingSelectPath)
			a.pendingSelectPath = ""
		}
		a.filterInput = ""
		a.inputMode = inputNone
		a.screen = ScreenBrowse
		a.focus = focusTree
		a.ensureRepo(msg.url, msg.ref, StatusBrowsing)
		if a.cfg.OnRepoOpened != nil {
			a.cfg.OnRepoOpened(msg.url)
		}
		return a, nil

	case metaLoadedMsg:
		if msg.url == a.currentURL && msg.meta != nil {
			a.repoMeta = msg.meta
		}
		return a, nil

	case refsLoadedMsg:
		if msg.url == a.currentURL {
			a.loadingRefs = false
			a.refsErr = msg.err
			a.availableRefs = msg.refs
			a.refCursor = 0
		}
		return a, nil

	case filePeekedMsg:
		if a.peekingPath == msg.path {
			a.peekingPath = ""
		}
		if msg.err != nil {
			a.peekErr = msg.err
			a.peekedFile = nil
		} else {
			a.peekErr = nil
			a.peekedFile = msg.res
		}
		return a, nil

	case fetchProgressMsg:
		a.fetchEvents = append(a.fetchEvents, msg.event)
		return a, nil

	case fetchDoneMsg:
		a.fetching = false
		if len(msg.events) > 0 {
			a.fetchEvents = append(a.fetchEvents, msg.events...)
		}
		a.fetchResult = msg.result
		a.fetchErr = msg.err
		if msg.err != nil {
			a.setRepoStatus(a.currentURL, StatusError, msg.err)
		} else {
			a.setRepoStatus(a.currentURL, StatusDone, nil)
		}
		return a, nil

	case overviewLoadedMsg:
		if msg.localDir == a.localRepoDir && msg.url == a.currentURL {
			a.loadingOverview = false
			a.overviewErr = msg.err
			if msg.err == nil {
				if msg.overview != nil {
					a.overview = msg.overview
					a.branchCursor = clampIndex(a.branchCursor, len(msg.overview.Branches))
					a.graphCursor = clampIndex(a.graphCursor, len(msg.overview.Commits))
				}
				if msg.refs != nil {
					a.branchRemoteRefs = msg.refs
					if a.localRepoDir == "" {
						a.branchCursor = clampIndex(a.branchCursor, len(msg.refs))
					}
				}
			}
		}
		return a, nil

	case branchCheckedOutMsg:
		if msg.err != nil {
			return a, a.showToastCmd("Checkout failed: " + msg.err.Error())
		}
		a.currentRef = msg.branch
		a.loadingOverview = true
		a.overviewErr = nil
		return a, tea.Batch(
			a.showToastCmd("Switched to "+msg.branch),
			a.loadOverviewCmd(),
			a.spinner.Tick,
		)

	case issuesLoadedMsg:
		if msg.url == a.currentURL {
			a.loadingIssues = false
			a.issuesErr = msg.err
			a.issuesUnsupported = msg.unsupported
			if msg.err == nil {
				a.issues = msg.items
				filtered := filterIssues(a.issues, a.issueFilter)
				a.issueCursor = clampIndex(a.issueCursor, len(filtered))
			}
		}
		return a, nil

	case spinner.TickMsg:
		if a.loadingTree || a.fetching || a.loadingRefs || a.peekingPath != "" ||
			a.loadingOverview || a.loadingIssues ||
			a.checkingUpdate || a.applyingUpdate || a.cleaningCache {
			var cmd tea.Cmd
			a.spinner, cmd = a.spinner.Update(msg)
			a.spinnerTick++
			return a, cmd
		}
		return a, nil

	case toastClearMsg:
		if msg.id == a.toastID {
			a.toastMsg = ""
		}
		return a, nil

	case updateCheckedMsg:
		a.checkingUpdate = false
		if msg.err != nil {
			if !msg.passive {
				a.updateErr = msg.err
			}
			return a, nil
		}
		a.updateInfo = msg.info
		a.updateErr = nil
		a.clampSettingsCursor(a.settingsItems())
		if a.cfg.OnUpdateChecked != nil {
			a.cfg.OnUpdateChecked(time.Now())
		}
		return a, nil

	case updateAppliedMsg:
		a.applyingUpdate = false
		if msg.err != nil {
			a.updateErr = msg.err
			return a, nil
		}
		a.updateApplied = true
		a.updatedVersion = msg.version
		a.updateErr = nil
		a.clampSettingsCursor(a.settingsItems())
		return a, a.showToastCmd("Updated! Restart " + a.binName())

	case cacheCleanedMsg:
		a.cleaningCache = false
		if msg.err != nil {
			a.cacheCleanErr = msg.err
			a.cacheCleanResult = nil
			return a, a.showToastCmd("Cache clean failed")
		}
		res := msg.status
		a.cacheCleanErr = nil
		a.cacheCleanResult = &res
		return a, a.showToastCmd(fmt.Sprintf("Cleaned %d cached repos", msg.status.RepoCount))

	case tea.KeyPressMsg:
		return a.handleKey(msg)

	case tea.PasteMsg:
		return a.handlePaste(msg)

	case tea.MouseClickMsg:
		return a.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		if a.draggingDivider {
			a.splitRatio = SplitRatioFromMouseX(a.layout, msg.X)
			a.recomputeLayout()
			a.clearHover()
			return a, nil
		}
		a.updateHover(msg.X, msg.Y)
		return a, nil

	case tea.MouseReleaseMsg:
		a.draggingDivider = false
		return a, nil

	case tea.MouseWheelMsg:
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
				switch msg.Button {
				case tea.MouseWheelUp:
					a.moveIssuesCursor(-1)
				case tea.MouseWheelDown:
					a.moveIssuesCursor(1)
				}
			default:
				if a.tree != nil {
					switch msg.Button {
					case tea.MouseWheelUp:
						a.tree.MoveUp()
						a.peekErr = nil
					case tea.MouseWheelDown:
						a.tree.MoveDown()
						a.peekErr = nil
					}
				}
			}
		}
		return a, nil
	}

	return a, nil
}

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
		a.currentURL = resolvedURL
		a.currentRef = resolvedRef
		a.pendingSelectPath = dlPath
		a.repoMeta = nil
		a.peekedFile = nil
		a.peekingPath = ""
		a.peekErr = nil
		a.loadingTree = true
		a.loadErr = nil
		a.ensureRepo(resolvedURL, resolvedRef, StatusBrowsing)
		a.screen = ScreenBrowse
		return a, tea.Batch(a.loadRepoCmd(resolvedURL, resolvedRef), a.spinner.Tick)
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

func sanitizePaste(raw string) string {
	cleaned := strings.NewReplacer("\r\n", "", "\n", "", "\r", "").Replace(raw)
	return strings.TrimSpace(cleaned)
}

func (a *App) handleBrowseKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()

	if a.inputMode == inputFilter {
		switch keyStr {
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
		return a, nil
	}

	if a.inputMode == inputRef {
		switch keyStr {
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
			a.peekedFile = nil
			a.peekingPath = ""
			a.peekErr = nil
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

	// Global browse tab switching (1: Files, 2: Branches, 3: Issues).
	switch keyStr {
	case "1":
		a.browseTab = TabFiles
		return a, nil
	case "2":
		return a, a.switchToBranchesTab()
	case "3":
		return a, a.switchToIssuesTab()
	}

	switch a.browseTab {
	case TabBranches:
		return a.handleBranchesTabKey(msg)
	case TabIssues:
		return a.handleIssuesTabKey(msg)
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
	return a, nil
}

func (a *App) switchToBranchesTab() tea.Cmd {
	a.browseTab = TabBranches
	a.clearHover()
	if a.localRepoDir == "" && a.currentURL == "" {
		return nil
	}
	a.loadingOverview = true
	a.overviewErr = nil
	return tea.Batch(a.loadOverviewCmd(), a.spinner.Tick)
}

func (a *App) switchToIssuesTab() tea.Cmd {
	a.browseTab = TabIssues
	a.clearHover()
	if strings.TrimSpace(a.currentURL) == "" {
		a.loadingIssues = false
		a.issuesUnsupported = true
		a.issuesErr = nil
		return nil
	}
	a.loadingIssues = true
	a.issuesErr = nil
	a.issuesUnsupported = false
	return tea.Batch(a.loadIssuesCmd(), a.spinner.Tick)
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
			a.loadingOverview = true
			a.overviewErr = nil
			return a, tea.Batch(a.loadOverviewCmd(), a.spinner.Tick)
		}
	case "enter":
		if a.localRepoDir != "" && a.overview != nil && a.overview.IsLocal && len(a.overview.Branches) > 0 {
			if a.focusGraph {
				return a, nil
			}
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
	case "up", "k":
		a.moveIssuesCursor(-1)
	case "down", "j":
		a.moveIssuesCursor(1)
	case "f":
		a.issueFilter = a.issueFilter.Next()
		a.issueCursor = 0
	case "r":
		if strings.TrimSpace(a.currentURL) != "" {
			a.loadingIssues = true
			a.issuesErr = nil
			a.issuesUnsupported = false
			return a, tea.Batch(a.loadIssuesCmd(), a.spinner.Tick)
		}
	case "y":
		filtered := filterIssues(a.issues, a.issueFilter)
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
		filtered := filterIssues(a.issues, a.issueFilter)
		if len(filtered) > 0 {
			it := filtered[clampIndex(a.issueCursor, len(filtered))]
			if it.IsPR && strings.TrimSpace(it.HeadBranch) != "" && a.currentURL != "" {
				return a, a.switchToRefInFilesTab(strings.TrimSpace(it.HeadBranch))
			}
		}
	}
	return a, nil
}

func (a *App) switchToRefInFilesTab(ref string) tea.Cmd {
	a.currentRef = ref
	a.browseTab = TabFiles
	a.repoMeta = nil
	a.peekedFile = nil
	a.peekingPath = ""
	a.peekErr = nil
	a.loadingTree = true
	a.loadErr = nil
	a.ensureRepo(a.currentURL, ref, StatusBrowsing)
	return tea.Batch(a.loadRepoCmd(a.currentURL, ref), a.spinner.Tick)
}

func (a *App) moveBranchesCursor(delta int) {
	if a.focusGraph {
		total := 0
		if a.overview != nil {
			total = len(a.overview.Commits)
		}
		if total > 0 {
			a.graphCursor = clampIndex(a.graphCursor+delta, total)
		}
		return
	}

	total := len(a.branchRemoteRefs)
	if a.localRepoDir != "" && a.overview != nil && a.overview.IsLocal {
		total = len(a.overview.Branches)
	}
	if total > 0 {
		a.branchCursor = clampIndex(a.branchCursor+delta, total)
	}
}

func (a *App) moveIssuesCursor(delta int) {
	filtered := filterIssues(a.issues, a.issueFilter)
	if len(filtered) > 0 {
		a.issueCursor = clampIndex(a.issueCursor+delta, len(filtered))
	}
}

func (a *App) branchesState() branchesViewState {
	return branchesViewState{
		overview:     a.overview,
		remoteRefs:   a.branchRemoteRefs,
		localRepoDir: a.localRepoDir,
		currentURL:   a.currentURL,
		currentRef:   a.currentRef,
		loading:      a.loadingOverview,
		err:          a.overviewErr,
		focusGraph:   a.focusGraph,
		branchCursor: a.branchCursor,
		graphCursor:  a.graphCursor,
		spinnerView:  a.spinner.View(),
	}
}

func (a *App) issuesState() issuesViewState {
	return issuesViewState{
		items:       a.issues,
		filter:      a.issueFilter,
		cursor:      a.issueCursor,
		loading:     a.loadingIssues,
		unsupported: a.issuesUnsupported,
		err:         a.issuesErr,
		currentURL:  a.currentURL,
		spinnerView: a.spinner.View(),
	}
}

func (a *App) loadOverviewCmd() tea.Cmd {
	svc := a.cfg.Service
	localDir := a.localRepoDir
	url := a.currentURL
	return func() tea.Msg {
		if svc == nil {
			return overviewLoadedMsg{
				localDir: localDir,
				url:      url,
				err:      errors.New("repository service is not configured"),
			}
		}
		if localDir != "" {
			ov, err := svc.InspectLocalRepo(context.Background(), localDir, defaultGraphMaxCommits)
			return overviewLoadedMsg{
				localDir: localDir,
				url:      url,
				overview: ov,
				err:      err,
			}
		}
		if strings.TrimSpace(url) == "" {
			return overviewLoadedMsg{localDir: localDir, url: url}
		}
		refs, err := svc.ListRefs(context.Background(), url)
		return overviewLoadedMsg{
			localDir: localDir,
			url:      url,
			refs:     refs,
			err:      err,
		}
	}
}

func (a *App) checkoutBranchCmd(dir, branch string) tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return branchCheckedOutMsg{
				branch: branch,
				err:    errors.New("repository service is not configured"),
			}
		}
		err := svc.CheckoutBranch(context.Background(), dir, branch)
		return branchCheckedOutMsg{
			branch: branch,
			err:    err,
		}
	}
}

func (a *App) loadIssuesCmd() tea.Cmd {
	reg := a.cfg.Providers
	url := a.currentURL
	return func() tea.Msg {
		if reg == nil || strings.TrimSpace(url) == "" {
			return issuesLoadedMsg{url: url, unsupported: true}
		}
		matched := reg.Match(url)
		if matched == nil {
			return issuesLoadedMsg{url: url, unsupported: true}
		}
		if _, ok := matched.(providers.IssueProvider); !ok {
			return issuesLoadedMsg{url: url, unsupported: true}
		}
		items, err := reg.ListIssues(context.Background(), url, "open", defaultIssuesFetchMax)
		return issuesLoadedMsg{
			url:   url,
			items: items,
			err:   err,
		}
	}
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
			a.activeRepo = rowIdx
			repo := a.repos[rowIdx]
			a.currentURL = repo.URL
			a.currentRef = repo.Ref
			a.repoMeta = nil
			a.loadingTree = true
			a.loadErr = nil
			a.repos[rowIdx].Status = StatusBrowsing
			return a, tea.Batch(a.loadRepoCmd(repo.URL, repo.Ref), a.spinner.Tick)
		}
		return a, nil
	}

	if rowIdx, ok := a.layout.HitTreeRow(msg.X, msg.Y); ok && a.tree != nil {
		_, offset, _ := a.tree.VisibleSlice(a.treeViewportHeight())
		targetIdx := offset + rowIdx
		if targetIdx >= 0 && targetIdx < a.tree.Len() {
			a.focus = focusTree
			a.tree.SelectVisibleIndex(targetIdx)
			a.tree.ToggleSelect()
			a.peekErr = nil
		}
	}

	return a, nil
}

func (a *App) openRepoModal() {
	a.urlInput = ""
	a.openRefInput = ""
	a.openField = 0
	a.loadErr = nil
	a.clearHover()
	a.screen = ScreenOpen
}

func (a *App) enterReviewScreen() {
	sel, err := a.tree.BuildSelection()
	if err == nil && !sel.IsEmpty() {
		if strings.TrimSpace(a.outDir) == "" {
			smart := a.tree.SmartDefaultOutDir(a.currentURL)
			if smart == "" {
				smart = defaultOutDirName(a.currentURL)
			}
			a.outDir = "./" + smart
		}
		a.clearHover()
		a.screen = ScreenReview
	}
}

func (a *App) showToastCmd(msg string) tea.Cmd {
	a.toastMsg = msg
	a.toastID++
	id := a.toastID
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return toastClearMsg{id: id}
	})
}

func (a *App) copyCommandCmd() tea.Cmd {
	sel, _ := a.tree.BuildSelection()
	outDir := a.outDir
	if a.screen == ScreenFetch && a.fetchResult != nil && strings.TrimSpace(a.fetchResult.OutputDir) != "" {
		outDir = a.fetchResult.OutputDir
	}
	cmdStr := buildEquivalentCommandFull(a.cfg.BinName, a.currentURL, a.currentRef, sel, a.mode, outDir, a.force, a.stripPrefix)
	return tea.Batch(
		tea.SetClipboard(cmdStr),
		a.showToastCmd("Copied!"),
	)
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

func (a *App) selectedBytes() (int64, bool) {
	if a.tree == nil || a.repoMeta == nil || len(a.repoMeta.FileSizes) == 0 {
		return 0, false
	}
	return a.tree.SelectedBytes(a.repoMeta.FileSizes)
}

func (a *App) cycleTheme() {
	a.setTheme(theme.Next(a.palette.Name).Name)
}

func (a *App) recomputeLayout() {
	a.layout = ComputeLayout(
		a.width,
		a.height,
		a.sidebarCollapsed,
		a.previewToggle,
		a.splitRatio,
		themePillWidth(a.palette.Name),
	)
}

func (a *App) treeViewportHeight() int {
	// Top border + header + bottom border = 3 rows.
	return max(1, a.layout.Tree.H-3)
}

func (a *App) ensureRepo(url, ref string, status RepoStatus) {
	for i := range a.repos {
		if a.repos[i].URL == url {
			a.repos[i].Ref = ref
			a.repos[i].Status = status
			a.repos[i].Err = nil
			a.activeRepo = i
			return
		}
	}
	a.repos = append(a.repos, RepoItem{
		URL:    url,
		Ref:    ref,
		Status: status,
	})
	a.activeRepo = len(a.repos) - 1
}

func (a *App) setRepoStatus(url string, status RepoStatus, err error) {
	for i := range a.repos {
		if a.repos[i].URL == url {
			a.repos[i].Status = status
			a.repos[i].Err = err
			return
		}
	}
}

func (a *App) loadRepoCmd(url, ref string) tea.Cmd {
	treeCmd := a.loadTreeCmd(url, ref)
	if a.cfg.Providers == nil {
		return treeCmd
	}
	return tea.Batch(treeCmd, a.loadMetaCmd(url, ref))
}

func (a *App) loadMetaCmd(url, ref string) tea.Cmd {
	reg := a.cfg.Providers
	if reg == nil {
		return nil
	}
	return func() tea.Msg {
		meta, err := reg.Meta(context.Background(), engine.Source{
			URL: url,
			Ref: ref,
		})
		if err != nil || meta == nil {
			return metaLoadedMsg{url: url, meta: nil}
		}
		return metaLoadedMsg{url: url, meta: meta}
	}
}

func (a *App) loadTreeCmd(url, ref string) tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return treeLoadedMsg{
				url: url,
				ref: ref,
				err: errors.New("repository service is not configured"),
			}
		}
		resp, err := svc.List(context.Background(), actions.ListRequest{
			URL: url,
			Ref: ref,
		})
		if err != nil {
			return treeLoadedMsg{url: url, ref: ref, err: err}
		}
		return treeLoadedMsg{
			url:     url,
			ref:     ref,
			entries: resp.Entries,
		}
	}
}

func (a *App) loadRefsCmd(url string) tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return refsLoadedMsg{url: url, err: errors.New("repository service is not configured")}
		}
		refs, err := svc.ListRefs(context.Background(), url)
		return refsLoadedMsg{url: url, refs: refs, err: err}
	}
}

func (a *App) peekFileCmd(url, ref, repoPath string) tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return filePeekedMsg{path: repoPath, err: errors.New("repository service is not configured")}
		}
		res, err := svc.PeekFile(context.Background(), engine.Source{
			URL: url,
			Ref: ref,
		}, repoPath, defaultPeekMaxBytes)
		return filePeekedMsg{path: repoPath, res: res, err: err}
	}
}

func (a *App) filteredRefs() []string {
	q := strings.ToLower(strings.TrimSpace(a.refInput))
	if q == "" {
		return a.availableRefs
	}
	var out []string
	for _, r := range a.availableRefs {
		if strings.Contains(strings.ToLower(r), q) {
			out = append(out, r)
		}
	}
	return out
}

func resolveDeepLinkInput(rawURL, existingRef string) (repoURL, ref, path string) {
	trimmed := strings.TrimSpace(rawURL)
	allowFile := strings.HasPrefix(strings.ToLower(trimmed), "file://")
	dl, err := security.ParseDeepLink(trimmed, allowFile)
	if err == nil && (dl.Ref != "" || dl.Path != "" || dl.IsDir) {
		resolvedRef := existingRef
		if resolvedRef == "" && dl.Ref != "" {
			resolvedRef = dl.Ref
		}
		return dl.RepoURL, resolvedRef, dl.Path
	}
	return trimmed, existingRef, ""
}

func (a *App) checkUpdateCmd(passive bool) tea.Cmd {
	upd := a.cfg.Updater
	ver := a.currentVersionLabel()
	return func() tea.Msg {
		if upd == nil {
			return updateCheckedMsg{
				passive: passive,
				err:     errors.New("updater is not configured"),
			}
		}
		info, err := upd.Check(context.Background(), ver)
		return updateCheckedMsg{
			info:    info,
			passive: passive,
			err:     err,
		}
	}
}

func (a *App) applyUpdateCmd() tea.Cmd {
	upd := a.cfg.Updater
	info := a.updateInfo
	return func() tea.Msg {
		if upd == nil {
			return updateAppliedMsg{err: errors.New("updater is not configured")}
		}
		if info == nil {
			return updateAppliedMsg{err: errors.New("no release check result available")}
		}
		if err := upd.Apply(context.Background(), info); err != nil {
			return updateAppliedMsg{version: info.LatestVersion, err: err}
		}
		return updateAppliedMsg{version: info.LatestVersion}
	}
}

func (a *App) cleanCacheCmd() tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return cacheCleanedMsg{err: errors.New("repository service is not configured")}
		}
		status, err := svc.CacheClean(context.Background())
		return cacheCleanedMsg{status: status, err: err}
	}
}

func (a *App) startFetchCmd() tea.Cmd {
	svc := a.cfg.Service
	url := a.currentURL
	ref := a.currentRef
	mode := a.mode
	force := a.force
	stripPrefix := a.stripPrefix && mode == engine.Export
	outDir := strings.TrimSpace(a.outDir)
	if outDir == "" {
		outDir = "."
	}
	sel, selErr := a.tree.BuildSelection()

	return func() tea.Msg {
		if selErr != nil {
			return fetchDoneMsg{err: selErr}
		}
		if svc == nil {
			return fetchDoneMsg{err: errors.New("repository service is not configured")}
		}
		var events []engine.Event
		res, err := svc.Fetch(context.Background(), actions.FetchRequest{
			URL:         url,
			Ref:         ref,
			Paths:       sel.Paths,
			OutputDir:   outDir,
			Mode:        mode,
			Force:       force,
			StripPrefix: stripPrefix,
		}, func(ev engine.Event) {
			events = append(events, ev)
		})
		return fetchDoneMsg{
			result: res,
			events: events,
			err:    err,
		}
	}
}

// View implements tea.Model (Bubble Tea v2).
func (a *App) View() tea.View {
	content := a.renderContent()
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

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
	previewView := renderPreviewWithPeek(
		a.tree.CurrentRow(),
		a.repoMeta,
		a.peekedFile,
		a.peekingPath,
		a.peekErr,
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
			thumbH = max(1, (bodyRows*bodyRows)/total)
			maxOffset := total - bodyRows
			if maxOffset > 0 && bodyRows > thumbH {
				thumbTop = (offset * (bodyRows - thumbH)) / maxOffset
			}
		}

		for i, row := range rows {
			isHover := i == a.hoverTreeRow && i != cursorIdx
			line := a.formatTreeRow(row, rowW, i == cursorIdx, isHover)
			if showScrollbar {
				barGlyph := a.styles.ScrollbarTrack.Render("│")
				if i >= thumbTop && i < thumbTop+thumbH {
					barGlyph = a.styles.ScrollbarThumb.Render("┃")
				}
				line = padRightCell(line, rowW) + barGlyph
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
	cardStyle, innerW, maxInnerH := modalCardStyle(width, height, 76, a.styles)

	helpLines := []string{
		a.styles.TitleFocused.Render(truncateCell("Keyboard & Mouse Reference", innerW)),
		"",
		truncateCell("  1 / 2 / 3        Switch Browse tabs (Files / Branches & Graph / Issues & PRs)", innerW),
		truncateCell("  ↑/↓ or j/k       Move cursor", innerW),
		truncateCell("  →/← or l/h       Expand / collapse folder (e/C: subtree)", innerW),
		truncateCell("  Space / a / c    Toggle / select all in folder / clear all", innerW),
		truncateCell("  S / v / /        Selected-only / peek file / fuzzy-find path", innerW),
		truncateCell("  b / O            Switch ref picker / open another repository", innerW),
		truncateCell("  Tab 2 Branches   Tab: switch pane · Enter: checkout/open ref · r: refresh", innerW),
		truncateCell("  Tab 3 Issues     f: All/Issues/PRs · y: copy URL · Enter: browse PR · r: refresh", innerW),
		truncateCell("  y / p / [        Copy command / toggle preview / collapse sidebar", innerW),
		truncateCell("  Enter            Review & fetch (Review: m mode, o out, f force, x strip)", innerW),
		truncateCell("  , / t / ? / q    Settings / cycle theme / close help / quit", innerW),
		"",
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
		case inputRef:
			return "↑↓: choose · Type: filter/SHA · Enter: load · Esc: cancel"
		default:
			switch a.browseTab {
			case TabBranches:
				return "1:Files [2:Branches] 3:Issues · ↑↓: move · Tab: pane · Enter: checkout/open · r: refresh · ?: help · q: quit"
			case TabIssues:
				return "1:Files 2:Branches [3:Issues] · ↑↓: move · f: filter · y: copy URL · Enter: browse PR · r: refresh · ?: help · q: quit"
			default:
				return "[1:Files] 2:Branches 3:Issues · j/k: move · Space: select · v: peek · /: filter · b: ref · y: copy · ,: settings · Enter: review · ?: help · q: quit"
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

func defaultOutDirName(rawURL string) string {
	label := repoLabel(rawURL)
	if idx := strings.LastIndex(label, "/"); idx >= 0 && idx+1 < len(label) {
		return label[idx+1:]
	}
	if label == "" || label == "(empty)" {
		return "out"
	}
	return label
}

func dropLastRune(s string) string {
	if s == "" {
		return ""
	}
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}
