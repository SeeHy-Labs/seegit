package tui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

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
	TabCommits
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
	case TabCommits:
		return "commits"
	default:
		return "files"
	}
}

func normalizeBrowseTab(t BrowseTab) BrowseTab {
	switch t {
	case TabBranches, TabIssues, TabCommits:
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
	inputIssueFilter
	inputCommitsFilter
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
	OpenURL            func(url string) error
}

type tabCacheKey struct {
	url      string
	ref      string
	localDir string
}

type cachedOverview struct {
	overview   *engine.RepoOverview
	remoteRefs []string
}

type issuesCacheKey struct {
	url      string
	ref      string
	localDir string
	state    string
}

type cachedIssues struct {
	items       []providers.IssueItem
	unsupported bool
}

type commitsListCacheKey struct {
	url         string
	ref         string
	localDir    string
	allBranches bool
}

type cachedCommitsList struct {
	isLocal       bool
	localCommits  []engine.CommitSummary
	remoteCommits []providers.RemoteCommitItem
	dirtyCount    int
}

type commitDetailCacheKey struct {
	localDir string
	sha      string
}

type commitExtrasCacheKey struct {
	url string
	sha string
}

const (
	defaultPeekMaxBytes    = 64 * 1024
	defaultGraphMaxCommits = 60
	defaultIssuesFetchMax  = 30
	defaultCommitsFetchMax = 60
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
	initialLocalDir   string
	initialLocalURL   string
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
	previewScroll     int
	previewRawMode    bool
	showHelp          bool

	// Tab 2: Branches & Graph state.
	overview         *engine.RepoOverview
	branchRemoteRefs []string
	overviewCache    map[tabCacheKey]cachedOverview
	loadingOverview  bool
	overviewErr      error
	branchCursor     int
	graphCursor      int
	focusGraph       bool

	// Tab 3: Issues & PRs state.
	issues            []providers.IssueItem
	issuesCache       map[issuesCacheKey]cachedIssues
	issueFilter       issueFilter
	issueFilterInput  string
	issueState        issueState
	issueCursor       int
	issueDetailScroll int
	loadingIssues     bool
	issuesUnsupported bool
	issuesErr         error

	// Tab 4: Commits Git Toolbox state.
	commitsLocal            []engine.CommitSummary
	commitsRemote           []providers.RemoteCommitItem
	commitsIsLocal          bool
	commitsDirtyCount       int
	commitsAllBranches      bool
	commitsFilterInput      string
	commitsNarrowDetailOpen bool
	commitsCursor           int
	commitsDetailScroll     int
	commitsShowDiff         bool
	commitsLoading          bool
	commitsErr              error
	commitsLocalDetail      *engine.CommitDetail
	commitsDetailLoading    bool
	commitsDetailErr        error
	commitsExtras           *providers.CommitProviderExtras
	commitsExtrasLoading    bool
	commitsExtrasErr        error
	commitsExtrasBySHA      map[string]*providers.CommitProviderExtras
	commitsDebounceSeq      int
	commitsListCache        map[commitsListCacheKey]cachedCommitsList
	commitsLocalDetailCache map[commitDetailCacheKey]*engine.CommitDetail
	commitsExtrasCache      map[commitExtrasCacheKey]*providers.CommitProviderExtras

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
		cfg:                     cfg,
		screen:                  ScreenOpen,
		browseTab:               normalizeBrowseTab(cfg.InitialTab),
		localRepoDir:            strings.TrimSpace(cfg.LocalRepoDir),
		initialLocalDir:         strings.TrimSpace(cfg.LocalRepoDir),
		focus:                   focusTree,
		width:                   120,
		height:                  32,
		splitRatio:              DefaultSplitRatio,
		palette:                 pal,
		styles:                  styles,
		activeRepo:              -1,
		tree:                    NewTreeModel(nil),
		mode:                    engine.Export,
		autoCheckUpdates:        cfg.AutoCheckUpdates,
		cacheMaxBytes:           cacheMax,
		spinner:                 spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(styles.Accent)),
		hoverTreeRow:            -1,
		hoverSidebarRow:         -1,
		overviewCache:           make(map[tabCacheKey]cachedOverview),
		issuesCache:             make(map[issuesCacheKey]cachedIssues),
		commitsExtrasBySHA:      make(map[string]*providers.CommitProviderExtras),
		commitsListCache:        make(map[commitsListCacheKey]cachedCommitsList),
		commitsLocalDetailCache: make(map[commitDetailCacheKey]*engine.CommitDetail),
		commitsExtrasCache:      make(map[commitExtrasCacheKey]*providers.CommitProviderExtras),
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
		a.initialLocalURL = u
		if p := strings.TrimSpace(cfg.InitialPath); p != "" {
			a.pendingSelectPath = p
		} else if dlPath != "" {
			a.pendingSelectPath = dlPath
		}
		a.screen = ScreenBrowse
		a.loadingTree = true
	} else if a.localRepoDir != "" && (a.browseTab == TabBranches || a.browseTab == TabCommits) {
		a.screen = ScreenBrowse
		if a.browseTab == TabBranches {
			a.loadingOverview = true
		} else {
			a.commitsIsLocal = true
			a.commitsLoading = true
		}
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
		case TabCommits:
			if a.localRepoDir != "" || a.currentURL != "" {
				a.commitsIsLocal = a.localRepoDir != ""
				a.commitsLoading = true
				cmds = append(cmds, a.loadCommitsCmd())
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
		if msg.hasKey {
			if msg.url != a.currentURL || msg.ref != a.currentRef {
				return a, nil
			}
		} else {
			if (a.currentURL != "" && msg.url != a.currentURL) || (a.currentRef != "" && msg.ref != "" && msg.ref != a.currentRef) {
				return a, nil
			}
		}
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
		a.resetTabPreviewState()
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
		if msg.hasKey {
			if msg.url != a.currentURL || msg.ref != a.currentRef {
				return a, nil
			}
		} else if (msg.url != "" && msg.url != a.currentURL) || (msg.ref != "" && a.currentRef != "" && msg.ref != a.currentRef) {
			return a, nil
		}
		if a.peekingPath == msg.path {
			a.peekingPath = ""
		}
		if msg.path != currentTreePath(a.tree) {
			return a, nil
		}
		if msg.err != nil {
			a.peekErr = msg.err
			a.peekedFile = nil
		} else {
			a.peekErr = nil
			a.peekedFile = msg.res
			a.previewScroll = 0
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
		if msg.err == nil && msg.hasKey && (msg.localDir != "" || msg.url != "") {
			a.storeOverviewCache(tabCacheKey{url: msg.url, ref: msg.ref, localDir: msg.localDir}, cachedOverview{
				overview:   msg.overview,
				remoteRefs: msg.refs,
			})
		}
		matches := msg.localDir == a.localRepoDir && msg.url == a.currentURL && (!msg.hasKey || msg.ref == a.currentRef)
		if matches {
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
		a.invalidateOverviewCacheForLocalDir(a.localRepoDir)
		a.invalidateCommitsCacheForLocalDir(a.localRepoDir)
		a.currentRef = msg.branch
		a.overview = nil
		a.loadingOverview = true
		a.overviewErr = nil
		return a, tea.Batch(
			a.showToastCmd("Switched to "+msg.branch),
			a.loadOverviewCmd(),
			a.spinner.Tick,
		)

	case issuesLoadedMsg:
		if msg.err == nil && msg.hasKey {
			a.storeIssuesCache(issuesCacheKey{
				url:      msg.url,
				ref:      msg.ref,
				localDir: msg.localDir,
				state:    msg.state,
			}, cachedIssues{
				items:       msg.items,
				unsupported: msg.unsupported,
			})
		}
		matches := msg.url == a.currentURL && (!msg.hasKey || (msg.ref == a.currentRef && msg.localDir == a.localRepoDir && msg.state == a.issueState.APIValue()))
		if matches {
			a.loadingIssues = false
			a.issuesErr = msg.err
			a.issuesUnsupported = msg.unsupported
			if msg.err == nil {
				a.issues = msg.items
				a.issueCursor = clampIndex(a.issueCursor, len(a.filteredIssues()))
				a.issueDetailScroll = 0
			}
		}
		return a, nil

	case commitsLoadedMsg:
		if msg.err == nil && msg.hasKey && (msg.localDir != "" || msg.url != "") {
			a.storeCommitsListCache(commitsListCacheKey{
				url:         msg.url,
				ref:         msg.ref,
				localDir:    msg.localDir,
				allBranches: msg.allBranches,
			}, cachedCommitsList{
				isLocal:       msg.isLocal,
				localCommits:  msg.localCommits,
				remoteCommits: msg.remoteCommits,
				dirtyCount:    msg.dirtyCount,
			})
		}
		matches := msg.localDir == a.localRepoDir && msg.url == a.currentURL &&
			(!msg.hasKey || (msg.ref == a.currentRef && msg.allBranches == a.commitsAllBranches))
		if matches {
			a.commitsLoading = false
			a.commitsErr = msg.err
			if msg.err == nil {
				a.applyLoadedCommitsList(cachedCommitsList{
					isLocal:       msg.isLocal,
					localCommits:  msg.localCommits,
					remoteCommits: msg.remoteCommits,
					dirtyCount:    msg.dirtyCount,
				})
				return a, a.hydrateSelectedCommitCmd(true)
			}
		}
		return a, nil

	case commitInspectDebounceMsg:
		if msg.seq != a.commitsDebounceSeq {
			return a, nil
		}
		if a.browseTab != TabCommits || msg.localDir != a.localRepoDir || msg.url != a.currentURL {
			a.commitsDetailLoading = false
			a.commitsExtrasLoading = false
			return a, nil
		}
		entry, ok := a.selectedCommitEntry()
		if !ok || commitEntrySHA(entry) != msg.sha {
			a.commitsDetailLoading = false
			a.commitsExtrasLoading = false
			return a, nil
		}
		return a, a.dispatchCommitInspectionCmd(entry)

	case commitLocalDetailLoadedMsg:
		if msg.err == nil && msg.detail != nil && msg.localDir != "" && msg.sha != "" {
			a.storeCommitDetailCache(msg.localDir, msg.sha, msg.detail)
		}
		if msg.localDir == a.localRepoDir {
			if entry, ok := a.selectedCommitEntry(); ok && commitEntryMatchesSHA(entry, msg.sha) {
				a.commitsDetailLoading = false
				a.commitsDetailErr = msg.err
				if msg.err == nil {
					a.commitsLocalDetail = msg.detail
				}
			}
		}
		return a, nil

	case commitExtrasLoadedMsg:
		if msg.err == nil && msg.extras != nil && msg.url != "" && msg.sha != "" {
			a.storeCommitExtrasCache(msg.url, msg.sha, msg.extras)
			if msg.url == a.currentURL {
				if a.commitsExtrasBySHA == nil {
					a.commitsExtrasBySHA = make(map[string]*providers.CommitProviderExtras)
				}
				a.commitsExtrasBySHA[msg.sha] = msg.extras
			}
		}
		if msg.url == a.currentURL {
			if entry, ok := a.selectedCommitEntry(); ok && commitEntryMatchesSHA(entry, msg.sha) {
				a.commitsExtrasLoading = false
				a.commitsExtrasErr = msg.err
				if msg.err == nil || (msg.extras != nil && msg.extras.RateLimited) {
					a.commitsExtras = msg.extras
				}
			}
		}
		return a, nil

	case urlOpenedMsg:
		if msg.err != nil {
			return a, a.showToastCmd("Open failed: " + msg.err.Error())
		}
		return a, a.showToastCmd("Opened in browser")

	case spinner.TickMsg:
		if a.loadingTree || a.fetching || a.loadingRefs || a.peekingPath != "" ||
			a.loadingOverview || a.loadingIssues ||
			a.commitsLoading || a.commitsDetailLoading || a.commitsExtrasLoading ||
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

	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		return a.handleMouse(msg)
	}

	return a, nil
}

// View implements tea.Model (Bubble Tea v2).
func (a *App) View() tea.View {
	content := a.renderContent()
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (a *App) resetTabPreviewState() {
	a.peekedFile = nil
	a.peekingPath = ""
	a.peekErr = nil
	a.previewScroll = 0
	a.previewRawMode = false
	a.overview = nil
	a.branchRemoteRefs = nil
	a.overviewErr = nil
	a.issues = nil
	a.issuesErr = nil
	a.issuesUnsupported = false
	a.issueFilterInput = ""
	a.issueCursor = 0
	a.issueDetailScroll = 0
	a.commitsLocal = nil
	a.commitsRemote = nil
	a.commitsIsLocal = false
	a.commitsDirtyCount = 0
	a.commitsErr = nil
	a.commitsFilterInput = ""
	a.commitsNarrowDetailOpen = false
	a.commitsCursor = 0
	a.commitsDetailScroll = 0
	a.commitsLocalDetail = nil
	a.commitsDetailLoading = false
	a.commitsDetailErr = nil
	a.commitsExtras = nil
	a.commitsExtrasLoading = false
	a.commitsExtrasErr = nil
	a.commitsExtrasBySHA = make(map[string]*providers.CommitProviderExtras)
	a.commitsDebounceSeq++
}

func (a *App) switchToBranchesTab() tea.Cmd {
	a.browseTab = TabBranches
	a.clearHover()
	if a.localRepoDir == "" && a.currentURL == "" {
		return nil
	}
	if cached, ok := a.overviewCache[a.currentTabCacheKey()]; ok {
		a.overview = cached.overview
		a.branchRemoteRefs = cached.remoteRefs
		a.loadingOverview = false
		a.overviewErr = nil
		if cached.overview != nil {
			a.branchCursor = clampIndex(a.branchCursor, len(cached.overview.Branches))
			a.graphCursor = clampIndex(a.graphCursor, len(cached.overview.Commits))
		} else if cached.remoteRefs != nil && a.localRepoDir == "" {
			a.branchCursor = clampIndex(a.branchCursor, len(cached.remoteRefs))
		}
		return nil
	}
	a.overview = nil
	a.branchRemoteRefs = nil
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
	if cached, ok := a.issuesCache[a.currentIssuesCacheKey()]; ok {
		a.issues = cached.items
		a.issuesUnsupported = cached.unsupported
		a.loadingIssues = false
		a.issuesErr = nil
		a.issueCursor = clampIndex(a.issueCursor, len(a.filteredIssues()))
		a.issueDetailScroll = 0
		return nil
	}
	a.issues = nil
	a.loadingIssues = true
	a.issuesErr = nil
	a.issuesUnsupported = false
	a.issueDetailScroll = 0
	return tea.Batch(a.loadIssuesCmd(), a.spinner.Tick)
}

func (a *App) switchToCommitsTab() tea.Cmd {
	a.browseTab = TabCommits
	a.clearHover()
	if a.localRepoDir == "" && strings.TrimSpace(a.currentURL) == "" {
		a.commitsIsLocal = false
		a.commitsLoading = false
		a.commitsErr = nil
		return nil
	}
	if cached, ok := a.commitsListCache[a.currentCommitsListCacheKey()]; ok {
		a.commitsLoading = false
		a.commitsErr = nil
		a.applyLoadedCommitsList(cached)
		return a.hydrateSelectedCommitCmd(true)
	}
	a.commitsLocal = nil
	a.commitsRemote = nil
	a.commitsIsLocal = a.localRepoDir != ""
	a.commitsLoading = true
	a.commitsErr = nil
	a.commitsLocalDetail = nil
	a.commitsDetailLoading = false
	a.commitsDetailErr = nil
	a.commitsExtras = nil
	a.commitsExtrasLoading = false
	a.commitsExtrasErr = nil
	a.commitsDetailScroll = 0
	return tea.Batch(a.loadCommitsCmd(), a.spinner.Tick)
}

func (a *App) switchRepo(repoURL, ref, pendingPath string) tea.Cmd {
	a.currentURL = repoURL
	a.currentRef = ref
	a.pendingSelectPath = pendingPath
	a.browseTab = TabFiles
	a.focus = focusTree
	a.focusGraph = false
	a.branchCursor = 0
	a.graphCursor = 0
	a.commitsAllBranches = false
	a.commitsShowDiff = false
	a.inputMode = inputNone
	a.filterInput = ""
	a.loadingOverview = false
	a.loadingIssues = false
	a.commitsLoading = false
	a.repoMeta = nil
	a.resetTabPreviewState()
	if a.initialLocalDir != "" && a.initialLocalURL != "" && repoURL == a.initialLocalURL {
		a.localRepoDir = a.initialLocalDir
	} else {
		a.localRepoDir = ""
	}
	a.loadingTree = true
	a.loadErr = nil
	a.ensureRepo(repoURL, ref, StatusBrowsing)
	a.screen = ScreenBrowse
	return tea.Batch(a.loadRepoCmd(repoURL, ref), a.spinner.Tick)
}

func (a *App) switchToRefInFilesTab(ref string) tea.Cmd {
	a.currentRef = ref
	a.browseTab = TabFiles
	a.focus = focusTree
	a.inputMode = inputNone
	a.repoMeta = nil
	a.resetTabPreviewState()
	a.loadingTree = true
	a.loadErr = nil
	a.ensureRepo(a.currentURL, ref, StatusBrowsing)
	return tea.Batch(a.loadRepoCmd(a.currentURL, ref), a.spinner.Tick)
}

func (a *App) filteredIssues() []providers.IssueItem {
	return filterIssues(a.issues, a.issueFilter, a.issueFilterInput)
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
	filtered := a.filteredIssues()
	if len(filtered) > 0 {
		next := clampIndex(a.issueCursor+delta, len(filtered))
		if next != a.issueCursor {
			a.issueDetailScroll = 0
		}
		a.issueCursor = next
	}
}

func (a *App) currentTabCacheKey() tabCacheKey {
	return tabCacheKey{
		url:      a.currentURL,
		ref:      a.currentRef,
		localDir: a.localRepoDir,
	}
}

func (a *App) currentIssuesCacheKey() issuesCacheKey {
	return issuesCacheKey{
		url:      a.currentURL,
		ref:      a.currentRef,
		localDir: a.localRepoDir,
		state:    a.issueState.APIValue(),
	}
}

func (a *App) storeOverviewCache(key tabCacheKey, val cachedOverview) {
	if a.overviewCache == nil {
		a.overviewCache = make(map[tabCacheKey]cachedOverview)
	}
	a.overviewCache[key] = val
}

func (a *App) invalidateOverviewCacheForLocalDir(localDir string) {
	if localDir == "" || a.overviewCache == nil {
		return
	}
	for k := range a.overviewCache {
		if k.localDir == localDir {
			delete(a.overviewCache, k)
		}
	}
}

func (a *App) storeIssuesCache(key issuesCacheKey, val cachedIssues) {
	if a.issuesCache == nil {
		a.issuesCache = make(map[issuesCacheKey]cachedIssues)
	}
	a.issuesCache[key] = val
}

func (a *App) currentCommitsListCacheKey() commitsListCacheKey {
	return commitsListCacheKey{
		url:         a.currentURL,
		ref:         a.currentRef,
		localDir:    a.localRepoDir,
		allBranches: a.commitsAllBranches,
	}
}

func (a *App) storeCommitsListCache(key commitsListCacheKey, val cachedCommitsList) {
	if a.commitsListCache == nil {
		a.commitsListCache = make(map[commitsListCacheKey]cachedCommitsList)
	}
	a.commitsListCache[key] = val
}

func (a *App) invalidateCommitsCacheForLocalDir(localDir string) {
	if localDir == "" || a.commitsListCache == nil {
		return
	}
	for k := range a.commitsListCache {
		if k.localDir == localDir {
			delete(a.commitsListCache, k)
		}
	}
}

func (a *App) storeCommitDetailCache(localDir, sha string, detail *engine.CommitDetail) {
	if localDir == "" || sha == "" || detail == nil {
		return
	}
	if a.commitsLocalDetailCache == nil {
		a.commitsLocalDetailCache = make(map[commitDetailCacheKey]*engine.CommitDetail)
	}
	a.commitsLocalDetailCache[commitDetailCacheKey{localDir: localDir, sha: sha}] = detail
	if h := strings.TrimSpace(detail.Summary.Hash); h != "" && h != sha {
		a.commitsLocalDetailCache[commitDetailCacheKey{localDir: localDir, sha: h}] = detail
	}
}

func (a *App) lookupCommitDetailCache(localDir string, entry commitListEntry) (*engine.CommitDetail, bool) {
	if len(a.commitsLocalDetailCache) == 0 || localDir == "" {
		return nil, false
	}
	if entry.Hash != "" {
		if d, ok := a.commitsLocalDetailCache[commitDetailCacheKey{localDir: localDir, sha: entry.Hash}]; ok {
			return d, true
		}
	}
	if entry.ShortHash != "" {
		if d, ok := a.commitsLocalDetailCache[commitDetailCacheKey{localDir: localDir, sha: entry.ShortHash}]; ok {
			return d, true
		}
	}
	return nil, false
}

func (a *App) storeCommitExtrasCache(repoURL, sha string, extras *providers.CommitProviderExtras) {
	if repoURL == "" || sha == "" || extras == nil {
		return
	}
	if a.commitsExtrasCache == nil {
		a.commitsExtrasCache = make(map[commitExtrasCacheKey]*providers.CommitProviderExtras)
	}
	a.commitsExtrasCache[commitExtrasCacheKey{url: repoURL, sha: sha}] = extras
}

func (a *App) lookupCommitExtrasCache(repoURL string, entry commitListEntry) (*providers.CommitProviderExtras, bool) {
	if len(a.commitsExtrasCache) == 0 || repoURL == "" {
		return nil, false
	}
	if entry.Hash != "" {
		if ex, ok := a.commitsExtrasCache[commitExtrasCacheKey{url: repoURL, sha: entry.Hash}]; ok {
			return ex, true
		}
	}
	if entry.ShortHash != "" {
		if ex, ok := a.commitsExtrasCache[commitExtrasCacheKey{url: repoURL, sha: entry.ShortHash}]; ok {
			return ex, true
		}
	}
	return nil, false
}

func commitEntrySHA(entry commitListEntry) string {
	if h := strings.TrimSpace(entry.Hash); h != "" {
		return h
	}
	return strings.TrimSpace(entry.ShortHash)
}

func commitEntryMatchesSHA(entry commitListEntry, sha string) bool {
	s := strings.TrimSpace(sha)
	if s == "" {
		return false
	}
	return strings.TrimSpace(entry.Hash) == s || strings.TrimSpace(entry.ShortHash) == s
}

func (a *App) applyLoadedCommitsList(data cachedCommitsList) {
	a.commitsIsLocal = data.isLocal
	a.commitsLocal = data.localCommits
	a.commitsRemote = data.remoteCommits
	a.commitsDirtyCount = data.dirtyCount
	if a.commitsExtrasBySHA == nil {
		a.commitsExtrasBySHA = make(map[string]*providers.CommitProviderExtras)
	} else {
		clear(a.commitsExtrasBySHA)
	}
	if a.currentURL != "" && len(a.commitsExtrasCache) > 0 {
		for _, entry := range buildCommitListEntries(a.commitsState()) {
			if ex, ok := a.lookupCommitExtrasCache(a.currentURL, entry); ok {
				if sha := commitEntrySHA(entry); sha != "" {
					a.commitsExtrasBySHA[sha] = ex
				}
			}
		}
	}
	filtered := a.filteredCommits()
	a.commitsCursor = clampIndex(a.commitsCursor, len(filtered))
	a.commitsDetailScroll = 0
}

func (a *App) filteredCommits() []commitListEntry {
	return filterCommitEntries(buildCommitListEntries(a.commitsState()), a.commitsFilterInput)
}

func (a *App) selectedCommitEntry() (commitListEntry, bool) {
	filtered := a.filteredCommits()
	if len(filtered) == 0 {
		return commitListEntry{}, false
	}
	idx := clampIndex(a.commitsCursor, len(filtered))
	return filtered[idx], true
}

func (a *App) setCommitsCursor(target int) tea.Cmd {
	filtered := a.filteredCommits()
	if len(filtered) == 0 {
		return nil
	}
	next := clampIndex(target, len(filtered))
	if next == a.commitsCursor {
		return nil
	}
	a.commitsCursor = next
	a.commitsDetailScroll = 0
	return a.hydrateSelectedCommitCmd(false)
}

func (a *App) moveCommitsCursor(delta int) tea.Cmd {
	return a.setCommitsCursor(a.commitsCursor + delta)
}

func (a *App) commitsListPageStep() int {
	bodyH := max(1, a.height-a.layout.TopBar.H-statusBarHeight)
	return max(1, bodyH-4)
}

func (a *App) commitDetailBounds() (bodyAvail, maxScroll int) {
	bodyH := max(1, a.height-a.layout.TopBar.H-statusBarHeight)
	return commitDetailScrollBounds(a.commitsState(), a.width, bodyH, a.styles)
}

func (a *App) commitDetailHalfPageStep() int {
	avail, _ := a.commitDetailBounds()
	return max(1, avail/2)
}

func (a *App) scrollCommitDetail(delta int) {
	_, maxScroll := a.commitDetailBounds()
	cur := min(max(0, a.commitsDetailScroll), maxScroll)
	next := min(max(0, cur+delta), maxScroll)
	a.commitsDetailScroll = next
}

func (a *App) hydrateSelectedCommitCmd(immediate bool) tea.Cmd {
	a.commitsDebounceSeq++
	seq := a.commitsDebounceSeq

	entry, ok := a.selectedCommitEntry()
	if !ok {
		a.commitsLocalDetail = nil
		a.commitsDetailLoading = false
		a.commitsDetailErr = nil
		a.commitsExtras = nil
		a.commitsExtrasLoading = false
		a.commitsExtrasErr = nil
		return nil
	}

	sha := commitEntrySHA(entry)
	needLocal := a.commitsIsLocal && a.localRepoDir != "" && a.cfg.Service != nil && sha != ""
	canRemote := a.cfg.Providers != nil && strings.TrimSpace(a.currentURL) != "" && sha != "" && a.cfg.Providers.CanProvideCommits(a.currentURL)

	fetchLocal := false
	if needLocal {
		if d, ok := a.lookupCommitDetailCache(a.localRepoDir, entry); ok {
			a.commitsLocalDetail = d
			a.commitsDetailLoading = false
			a.commitsDetailErr = nil
		} else {
			a.commitsLocalDetail = nil
			a.commitsDetailErr = nil
			a.commitsDetailLoading = true
			fetchLocal = true
		}
	} else {
		a.commitsLocalDetail = nil
		a.commitsDetailLoading = false
		a.commitsDetailErr = nil
	}

	fetchExtras := false
	if canRemote {
		if ex, ok := a.lookupCommitExtrasCache(a.currentURL, entry); ok {
			a.commitsExtras = ex
			a.commitsExtrasLoading = false
			a.commitsExtrasErr = nil
			if a.commitsExtrasBySHA == nil {
				a.commitsExtrasBySHA = make(map[string]*providers.CommitProviderExtras)
			}
			a.commitsExtrasBySHA[sha] = ex
		} else {
			a.commitsExtras = nil
			a.commitsExtrasErr = nil
			a.commitsExtrasLoading = true
			fetchExtras = true
		}
	} else {
		a.commitsExtras = nil
		a.commitsExtrasLoading = false
		a.commitsExtrasErr = nil
	}

	if !fetchLocal && !fetchExtras {
		return nil
	}
	if immediate {
		return a.dispatchCommitInspectionCmd(entry)
	}
	localDir := a.localRepoDir
	repoURL := a.currentURL
	return tea.Batch(
		tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg {
			return commitInspectDebounceMsg{
				seq:      seq,
				localDir: localDir,
				url:      repoURL,
				sha:      sha,
			}
		}),
		a.spinner.Tick,
	)
}

func (a *App) dispatchCommitInspectionCmd(entry commitListEntry) tea.Cmd {
	sha := commitEntrySHA(entry)
	if sha == "" {
		return nil
	}
	var cmds []tea.Cmd
	if a.commitsIsLocal && a.localRepoDir != "" && a.cfg.Service != nil {
		if _, ok := a.lookupCommitDetailCache(a.localRepoDir, entry); !ok {
			a.commitsDetailLoading = true
			cmds = append(cmds, a.inspectLocalCommitCmd(a.localRepoDir, sha))
		}
	}
	if a.cfg.Providers != nil && strings.TrimSpace(a.currentURL) != "" && a.cfg.Providers.CanProvideCommits(a.currentURL) {
		if _, ok := a.lookupCommitExtrasCache(a.currentURL, entry); !ok {
			a.commitsExtrasLoading = true
			cmds = append(cmds, a.fetchCommitExtrasCmd(a.currentURL, sha))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	cmds = append(cmds, a.spinner.Tick)
	return tea.Batch(cmds...)
}

func currentTreePath(tree *TreeModel) string {
	if tree == nil {
		return ""
	}
	if row := tree.CurrentRow(); row != nil {
		return row.Path
	}
	return ""
}

func (a *App) onTreePathChanged(prevPath string) {
	if currentTreePath(a.tree) != prevPath {
		a.previewScroll = 0
		a.previewRawMode = false
		a.peekErr = nil
	}
}

func (a *App) hasActivePeek() bool {
	if a.tree == nil || a.peekedFile == nil {
		return false
	}
	row := a.tree.CurrentRow()
	return row != nil && !row.IsDir && a.peekedFile.Path == row.Path
}

func (a *App) previewScrollBounds() (avail, maxScroll int) {
	if !a.layout.ShowPreview || a.tree == nil {
		return 0, 0
	}
	sel, _ := a.tree.BuildSelection()
	return previewPeekScrollBoundsWithOptions(
		a.tree.CurrentRow(),
		a.repoMeta,
		a.peekedFile,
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
}

func (a *App) previewPageStep() int {
	avail, _ := a.previewScrollBounds()
	return max(1, avail-1)
}

func (a *App) previewMaxScroll() int {
	_, maxScroll := a.previewScrollBounds()
	return maxScroll
}

func (a *App) scrollPreview(delta int) {
	if !a.hasActivePeek() {
		return
	}
	_, maxScroll := a.previewScrollBounds()
	cur := min(max(0, a.previewScroll), maxScroll)
	next := min(max(0, cur+delta), maxScroll)
	a.previewScroll = next
}

func (a *App) issueDetailBounds() (bodyAvail, maxScroll int) {
	filtered := a.filteredIssues()
	if len(filtered) == 0 {
		return 0, 0
	}
	it := filtered[clampIndex(a.issueCursor, len(filtered))]
	bodyH := max(1, a.height-a.layout.TopBar.H-statusBarHeight)
	return issueDetailScrollBounds(&it, a.width, bodyH, a.styles)
}

func (a *App) issueDetailPageStep() int {
	avail, _ := a.issueDetailBounds()
	return max(1, avail-1)
}

func (a *App) scrollIssueDetail(delta int) {
	_, maxScroll := a.issueDetailBounds()
	cur := min(max(0, a.issueDetailScroll), maxScroll)
	next := min(max(0, cur+delta), maxScroll)
	a.issueDetailScroll = next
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
		items:        a.issues,
		filter:       a.issueFilter,
		filterQuery:  a.issueFilterInput,
		filtering:    a.inputMode == inputIssueFilter,
		state:        a.issueState,
		cursor:       a.issueCursor,
		detailScroll: a.issueDetailScroll,
		loading:      a.loadingIssues,
		unsupported:  a.issuesUnsupported,
		err:          a.issuesErr,
		currentURL:   a.currentURL,
		spinnerView:  a.spinner.View(),
	}
}

func (a *App) commitsState() commitsViewState {
	dirtyCount := a.commitsDirtyCount
	if a.overview != nil && a.overview.IsLocal {
		dirtyCount = a.overview.DirtyCount
	}
	return commitsViewState{
		localCommits:     a.commitsLocal,
		remoteCommits:    a.commitsRemote,
		isLocal:          a.commitsIsLocal,
		localRepoDir:     a.localRepoDir,
		currentURL:       a.currentURL,
		currentRef:       a.currentRef,
		dirtyCount:       dirtyCount,
		allBranches:      a.commitsAllBranches,
		filterQuery:      a.commitsFilterInput,
		filtering:        a.inputMode == inputCommitsFilter,
		narrowDetailOpen: a.commitsNarrowDetailOpen,
		cursor:           a.commitsCursor,
		detailScroll:     a.commitsDetailScroll,
		showDiff:         a.commitsShowDiff,
		loading:          a.commitsLoading,
		err:              a.commitsErr,
		localDetail:      a.commitsLocalDetail,
		detailLoading:    a.commitsDetailLoading,
		detailErr:        a.commitsDetailErr,
		extras:           a.commitsExtras,
		extrasLoading:    a.commitsExtrasLoading,
		extrasErr:        a.commitsExtrasErr,
		extrasBySHA:      a.commitsExtrasBySHA,
		spinnerView:      a.spinner.View(),
	}
}

func (a *App) openRepoModal() {
	a.inputMode = inputNone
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
		a.inputMode = inputNone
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
	if !a.layout.ShowPreview && a.focus == focusPreview {
		a.focus = focusTree
	}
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

func sanitizePaste(raw string) string {
	cleaned := strings.NewReplacer("\r\n", "", "\n", "", "\r", "").Replace(raw)
	return strings.TrimSpace(cleaned)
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
