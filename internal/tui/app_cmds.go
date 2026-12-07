package tui

import (
	"context"
	"errors"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

type treeLoadedMsg struct {
	url     string
	ref     string
	hasKey  bool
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
	url    string
	ref    string
	path   string
	hasKey bool
	res    *engine.PeekResult
	err    error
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
	ref      string
	hasKey   bool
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
	ref         string
	localDir    string
	state       string
	hasKey      bool
	items       []providers.IssueItem
	unsupported bool
	err         error
}

type urlOpenedMsg struct {
	url string
	err error
}

type commitsLoadedMsg struct {
	url           string
	ref           string
	localDir      string
	allBranches   bool
	isLocal       bool
	localCommits  []engine.CommitSummary
	remoteCommits []providers.RemoteCommitItem
	dirtyCount    int
	hasKey        bool
	err           error
}

type commitInspectDebounceMsg struct {
	seq      int
	localDir string
	url      string
	sha      string
}

type commitLocalDetailLoadedMsg struct {
	localDir string
	sha      string
	detail   *engine.CommitDetail
	err      error
}

type commitExtrasLoadedMsg struct {
	url    string
	sha    string
	extras *providers.CommitProviderExtras
	err    error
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
				url:    url,
				ref:    ref,
				hasKey: true,
				err:    errors.New("repository service is not configured"),
			}
		}
		resp, err := svc.List(context.Background(), actions.ListRequest{
			URL: url,
			Ref: ref,
		})
		if err != nil {
			return treeLoadedMsg{url: url, ref: ref, hasKey: true, err: err}
		}
		return treeLoadedMsg{
			url:     url,
			ref:     ref,
			hasKey:  true,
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
	localDir := a.localRepoDir
	maxBytes := defaultPeekMaxBytes
	if engine.IsImagePath(repoPath) {
		maxBytes = engine.DefaultImagePeekMaxBytes
	}
	return func() tea.Msg {
		if svc == nil {
			return filePeekedMsg{
				url:    url,
				ref:    ref,
				path:   repoPath,
				hasKey: true,
				err:    errors.New("repository service is not configured"),
			}
		}
		if localDir != "" && (strings.TrimSpace(url) == "" || strings.TrimSpace(ref) == "") {
			res, err := svc.PeekLocalFile(context.Background(), localDir, ref, repoPath, maxBytes)
			if err == nil || strings.TrimSpace(url) == "" {
				return filePeekedMsg{
					url:    url,
					ref:    ref,
					path:   repoPath,
					hasKey: true,
					res:    res,
					err:    err,
				}
			}
		}
		res, err := svc.PeekFile(context.Background(), engine.Source{
			URL: url,
			Ref: ref,
		}, repoPath, maxBytes)
		return filePeekedMsg{
			url:    url,
			ref:    ref,
			path:   repoPath,
			hasKey: true,
			res:    res,
			err:    err,
		}
	}
}

func (a *App) loadOverviewCmd() tea.Cmd {
	svc := a.cfg.Service
	localDir := a.localRepoDir
	url := a.currentURL
	ref := a.currentRef
	return func() tea.Msg {
		if svc == nil {
			return overviewLoadedMsg{
				localDir: localDir,
				url:      url,
				ref:      ref,
				hasKey:   true,
				err:      errors.New("repository service is not configured"),
			}
		}
		if localDir != "" {
			ov, err := svc.InspectLocalRepo(context.Background(), localDir, defaultGraphMaxCommits)
			return overviewLoadedMsg{
				localDir: localDir,
				url:      url,
				ref:      ref,
				hasKey:   true,
				overview: ov,
				err:      err,
			}
		}
		if strings.TrimSpace(url) == "" {
			return overviewLoadedMsg{localDir: localDir, url: url, ref: ref, hasKey: true}
		}
		refs, err := svc.ListRefs(context.Background(), url)
		return overviewLoadedMsg{
			localDir: localDir,
			url:      url,
			ref:      ref,
			hasKey:   true,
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
	rawURL := a.currentURL
	ref := a.currentRef
	localDir := a.localRepoDir
	state := a.issueState.APIValue()
	return func() tea.Msg {
		if reg == nil || strings.TrimSpace(rawURL) == "" {
			return issuesLoadedMsg{url: rawURL, ref: ref, localDir: localDir, state: state, hasKey: true, unsupported: true}
		}
		matched := reg.Match(rawURL)
		if matched == nil {
			return issuesLoadedMsg{url: rawURL, ref: ref, localDir: localDir, state: state, hasKey: true, unsupported: true}
		}
		if _, ok := matched.(providers.IssueProvider); !ok {
			return issuesLoadedMsg{url: rawURL, ref: ref, localDir: localDir, state: state, hasKey: true, unsupported: true}
		}
		items, err := reg.ListIssues(context.Background(), rawURL, state, defaultIssuesFetchMax)
		return issuesLoadedMsg{
			url:      rawURL,
			ref:      ref,
			localDir: localDir,
			state:    state,
			hasKey:   true,
			items:    items,
			err:      err,
		}
	}
}

func (a *App) loadCommitsCmd() tea.Cmd {
	svc := a.cfg.Service
	reg := a.cfg.Providers
	localDir := a.localRepoDir
	rawURL := a.currentURL
	ref := a.currentRef
	allBranches := a.commitsAllBranches
	haveDirty := false
	dirtyCount := 0
	if a.overview != nil && a.overview.IsLocal {
		haveDirty = true
		dirtyCount = a.overview.DirtyCount
	} else if cached, ok := a.overviewCache[a.currentTabCacheKey()]; ok && cached.overview != nil && cached.overview.IsLocal {
		haveDirty = true
		dirtyCount = cached.overview.DirtyCount
	}

	return func() tea.Msg {
		if localDir != "" {
			if svc == nil {
				return commitsLoadedMsg{
					url:         rawURL,
					ref:         ref,
					localDir:    localDir,
					allBranches: allBranches,
					isLocal:     true,
					hasKey:      true,
					err:         errors.New("repository service is not configured"),
				}
			}
			commits, err := svc.ListLocalCommits(context.Background(), localDir, engine.CommitListOptions{
				MaxCommits:  defaultCommitsFetchMax,
				AllBranches: allBranches,
			})
			if err == nil && !haveDirty {
				if ov, ovErr := svc.InspectLocalRepo(context.Background(), localDir, 1); ovErr == nil && ov != nil {
					dirtyCount = ov.DirtyCount
				}
			}
			return commitsLoadedMsg{
				url:          rawURL,
				ref:          ref,
				localDir:     localDir,
				allBranches:  allBranches,
				isLocal:      true,
				localCommits: commits,
				dirtyCount:   dirtyCount,
				hasKey:       true,
				err:          err,
			}
		}

		if reg == nil || strings.TrimSpace(rawURL) == "" || !reg.CanProvideCommits(rawURL) {
			return commitsLoadedMsg{
				url:         rawURL,
				ref:         ref,
				localDir:    localDir,
				allBranches: allBranches,
				isLocal:     false,
				hasKey:      true,
			}
		}
		items, err := reg.ListCommits(context.Background(), rawURL, ref, defaultCommitsFetchMax)
		return commitsLoadedMsg{
			url:           rawURL,
			ref:           ref,
			localDir:      localDir,
			allBranches:   allBranches,
			isLocal:       false,
			remoteCommits: items,
			hasKey:        true,
			err:           err,
		}
	}
}

func (a *App) inspectLocalCommitCmd(dir, sha string) tea.Cmd {
	svc := a.cfg.Service
	return func() tea.Msg {
		if svc == nil {
			return commitLocalDetailLoadedMsg{
				localDir: dir,
				sha:      sha,
				err:      errors.New("repository service is not configured"),
			}
		}
		detail, err := svc.InspectLocalCommit(context.Background(), dir, sha)
		return commitLocalDetailLoadedMsg{
			localDir: dir,
			sha:      sha,
			detail:   detail,
			err:      err,
		}
	}
}

func (a *App) fetchCommitExtrasCmd(rawURL, sha string) tea.Cmd {
	reg := a.cfg.Providers
	return func() tea.Msg {
		if reg == nil || strings.TrimSpace(rawURL) == "" || !reg.CanProvideCommits(rawURL) {
			return commitExtrasLoadedMsg{url: rawURL, sha: sha}
		}
		extras, err := reg.GetCommitExtras(context.Background(), rawURL, sha)
		return commitExtrasLoadedMsg{
			url:    rawURL,
			sha:    sha,
			extras: extras,
			err:    err,
		}
	}
}

func validateHTTPSURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty URL")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", errors.New("control characters in URL")
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("only https:// URLs are allowed")
	}
	return parsed.String(), nil
}

func openBrowserURL(rawURL string) error {
	safeURL, err := validateHTTPSURL(rawURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", safeURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", safeURL)
	default:
		cmd = exec.Command("xdg-open", safeURL)
	}
	return cmd.Start()
}

func (a *App) openURLCmd(safeURL string) tea.Cmd {
	opener := a.cfg.OpenURL
	if opener == nil {
		opener = openBrowserURL
	}
	return func() tea.Msg {
		err := opener(safeURL)
		return urlOpenedMsg{url: safeURL, err: err}
	}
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
