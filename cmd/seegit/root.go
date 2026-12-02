package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/security"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

// DefaultBinName is the CLI binary name for SeeGit.
const DefaultBinName = "seegit"

// BuildInfo carries build-time version metadata displayed by the version command.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// RootOptions configures the root Cobra command and its engine wiring.
type RootOptions struct {
	// BinName overrides DefaultBinName in command usage and version output.
	BinName string
	// BuildInfo supplies version, commit, and build date strings.
	BuildInfo BuildInfo
	// Engine, when non-nil, is used directly for all subcommands (useful for tests).
	Engine engine.Engine
	// EngineFactory, when non-nil (and Engine is nil), builds an Engine from resolved options.
	EngineFactory func(engine.Options) engine.Engine
	// EngineOptions provides base engine options (such as AllowFileProtocol in integration tests).
	EngineOptions engine.Options
	// RunTUI launches the interactive TUI. Defaults to tui.Run when nil.
	RunTUI func(ctx context.Context, cfg tui.Config) error
	// ConfigPath overrides the default TOML config file path (useful for tests).
	ConfigPath string
	// SecretStore overrides the OS keyring store (useful for headless tests).
	SecretStore config.SecretStore
	// TokenResolver overrides the default CLI/env/keyring token resolver (useful for tests).
	TokenResolver *engine.DefaultTokenResolver
	// Providers overrides the default GitHub/GitLab provider registry (useful for tests).
	Providers *providers.Registry
	// Updater overrides the default GitHub Releases self-updater (useful for tests).
	Updater updater.Service
}

func (o RootOptions) binName() string {
	if strings.TrimSpace(o.BinName) != "" {
		return o.BinName
	}
	return DefaultBinName
}

func (o RootOptions) buildInfo() BuildInfo {
	info := o.BuildInfo
	if info.Version == "" {
		info.Version = "dev"
	}
	if info.Commit == "" {
		info.Commit = "none"
	}
	if info.Date == "" {
		info.Date = "unknown"
	}
	return info
}

func (o RootOptions) configPath() string {
	if p := strings.TrimSpace(o.ConfigPath); p != "" {
		return p
	}
	p, err := config.DefaultPath(o.binName())
	if err != nil {
		return ""
	}
	return p
}

func (o RootOptions) secretStore() config.SecretStore {
	if o.SecretStore != nil {
		return o.SecretStore
	}
	return &config.OSKeyring{Service: config.ServiceName}
}

func (o RootOptions) tokenResolver() *engine.DefaultTokenResolver {
	if o.TokenResolver != nil {
		return o.TokenResolver
	}
	return &engine.DefaultTokenResolver{Keyring: o.secretStore()}
}

func (o RootOptions) lookupCLI(name string) (string, error) {
	if o.TokenResolver != nil && o.TokenResolver.LookPath != nil {
		return o.TokenResolver.LookPath(name)
	}
	return exec.LookPath(name)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// defaultGetOutputDir computes a clean default output directory name when -o/--output
// is not explicitly passed to `seegit get`:
//   - If a single folder is selected (e.g., "demos/landing-demo/"), returns its basename ("landing-demo").
//   - Otherwise returns the repository name extracted from repoURL (e.g., "impeccable").
func defaultGetOutputDir(repoURL string, paths []string) string {
	if len(paths) == 1 {
		p := strings.TrimSpace(paths[0])
		if strings.HasSuffix(p, "/") {
			trimmed := strings.Trim(p, "/")
			if idx := strings.LastIndexByte(trimmed, '/'); idx >= 0 {
				trimmed = trimmed[idx+1:]
			}
			if trimmed != "" && trimmed != "." && trimmed != ".." {
				return trimmed
			}
		}
	}

	raw := strings.TrimSpace(repoURL)
	raw = strings.TrimRight(raw, "/")
	raw = strings.TrimSuffix(raw, ".git")
	if idx := strings.LastIndexAny(raw, "/:"); idx >= 0 {
		raw = raw[idx+1:]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == ".." {
		return "repo"
	}
	return raw
}

func (o RootOptions) loadConfig() config.Config {
	p := o.configPath()
	if p == "" {
		return config.Default()
	}
	cfg, err := config.Load(p)
	if err != nil {
		return config.Default()
	}
	return cfg
}

func (o RootOptions) resolveEngine(force, noCache bool) engine.Engine {
	return o.resolveFetchEngine(force, noCache, false, false)
}

func (o RootOptions) resolveFetchEngine(force, noCache, stripPrefix, dryRun bool) engine.Engine {
	if o.Engine != nil {
		return o.Engine
	}
	cfg := o.loadConfig()
	engOpts := o.EngineOptions
	engOpts.Force = engOpts.Force || force
	engOpts.NoCache = engOpts.NoCache || noCache
	engOpts.StripPrefix = engOpts.StripPrefix || stripPrefix
	engOpts.DryRun = engOpts.DryRun || dryRun
	if engOpts.CacheMaxBytes <= 0 && cfg.CacheMaxBytes > 0 {
		engOpts.CacheMaxBytes = cfg.CacheMaxBytes
	}
	if engOpts.SecretStore == nil {
		engOpts.SecretStore = o.secretStore()
	}
	if o.EngineFactory != nil {
		return o.EngineFactory(engOpts)
	}
	return engine.New(engOpts)
}

func (o RootOptions) resolveTUIEngine(noCache bool) engine.Engine {
	if o.Engine != nil {
		return o.Engine
	}
	cfg := o.loadConfig()
	engOpts := o.EngineOptions
	engOpts.NoCache = engOpts.NoCache || noCache
	engOpts.NonInteractive = true
	if engOpts.CacheMaxBytes <= 0 && cfg.CacheMaxBytes > 0 {
		engOpts.CacheMaxBytes = cfg.CacheMaxBytes
	}
	if engOpts.SecretStore == nil {
		engOpts.SecretStore = o.secretStore()
	}
	if o.EngineFactory != nil {
		return o.EngineFactory(engOpts)
	}
	return engine.New(engOpts)
}

func updateConfig(cfgPath string, fn func(*config.Config)) {
	if strings.TrimSpace(cfgPath) == "" || fn == nil {
		return
	}
	c, err := config.Load(cfgPath)
	if err != nil {
		c = config.Default()
	}
	fn(&c)
	_ = config.Save(cfgPath, c)
}

func (o RootOptions) resolveUpdater(cfg config.Config) updater.Service {
	if o.Updater != nil {
		return o.Updater
	}
	repo := strings.TrimSpace(cfg.UpdateRepo)
	if repo == "" {
		repo = updater.DefaultRepo
	}
	resolver := o.tokenResolver()
	return &updater.Client{
		Repo:    repo,
		BinName: o.binName(),
		TokenFn: func(ctx context.Context, host string) string {
			h := strings.TrimSpace(host)
			if h != "" && !strings.EqualFold(h, "github.com") {
				return ""
			}
			tok, ok, _ := resolver.ResolveToken(ctx, "github.com")
			if ok {
				return tok
			}
			return ""
		},
	}
}

type localRepoDetector interface {
	DetectLocalRepo(ctx context.Context, dir string) (*engine.LocalRepoInfo, error)
}

func (o RootOptions) detectLocalRepo(ctx context.Context, eng engine.Engine, dir string) (*engine.LocalRepoInfo, bool) {
	detector, ok := eng.(localRepoDetector)
	if !ok {
		return nil, false
	}
	info, err := detector.DetectLocalRepo(ctx, dir)
	if err != nil || info == nil || strings.TrimSpace(info.RootPath) == "" {
		return nil, false
	}
	return info, true
}

func (o RootOptions) resolveProviders() *providers.Registry {
	if o.Providers != nil {
		return o.Providers
	}
	resolver := o.tokenResolver()
	return providers.NewDefaultRegistry(nil, func(ctx context.Context, host string) string {
		tok, ok, _ := resolver.ResolveToken(ctx, host)
		if ok {
			return tok
		}
		return ""
	})
}

func (o RootOptions) buildTUIConfig(initialURL, initialRef, themeFlag string, noCache bool) tui.Config {
	return o.buildTUIConfigWithPath(initialURL, initialRef, "", themeFlag, noCache)
}

func (o RootOptions) buildTUIConfigWithPath(initialURL, initialRef, initialPath, themeFlag string, noCache bool) tui.Config {
	return o.buildTUIConfigWithEngine(o.resolveTUIEngine(noCache), initialURL, initialRef, initialPath, themeFlag)
}

func (o RootOptions) buildTUIConfigWithEngine(eng engine.Engine, initialURL, initialRef, initialPath, themeFlag string) tui.Config {
	cfg := o.loadConfig()
	resolvedTheme := strings.TrimSpace(themeFlag)
	if resolvedTheme == "" {
		resolvedTheme = cfg.Theme
	}

	reg := o.resolveProviders()

	cfgPath := o.configPath()
	onThemeChange := func(newTheme string) {
		updateConfig(cfgPath, func(c *config.Config) {
			c.Theme = newTheme
		})
	}
	onRepoOpened := func(repoURL string) {
		updateConfig(cfgPath, func(c *config.Config) {
			c.AddRecent(repoURL)
		})
	}
	onAutoCheckChange := func(enabled bool) {
		updateConfig(cfgPath, func(c *config.Config) {
			c.SetAutoCheckUpdates(enabled)
		})
	}
	onUpdateChecked := func(checkedAt time.Time) {
		updateConfig(cfgPath, func(c *config.Config) {
			if checkedAt.IsZero() {
				checkedAt = time.Now()
			}
			c.LastUpdateCheck = checkedAt.UTC().Format(time.RFC3339)
		})
	}
	onCacheMaxChange := func(maxBytes int64) {
		if maxBytes <= 0 {
			return
		}
		updateConfig(cfgPath, func(c *config.Config) {
			c.CacheMaxBytes = maxBytes
		})
	}

	autoCheck := cfg.ShouldAutoCheckUpdates()
	svc := actions.New(eng)
	return tui.Config{
		BinName:            o.binName(),
		InitialURL:         initialURL,
		InitialRef:         initialRef,
		InitialPath:        initialPath,
		ThemeName:          resolvedTheme,
		NoColor:            theme.IsNoColorEnv(),
		Service:            svc,
		RecentRepos:        cfg.RecentRepos,
		Providers:          reg,
		OnThemeChange:      onThemeChange,
		OnRepoOpened:       onRepoOpened,
		Version:            o.buildInfo().Version,
		Updater:            o.resolveUpdater(cfg),
		AutoCheckUpdates:   autoCheck,
		ShouldAutoCheckNow: autoCheck && cfg.IsUpdateCheckDue(time.Now(), config.DefaultUpdateCheckInterval),
		CacheMaxBytes:      cfg.CacheMaxBytes,
		OnAutoCheckChange:  onAutoCheckChange,
		OnUpdateChecked:    onUpdateChecked,
		OnCacheMaxChange:   onCacheMaxChange,
	}
}

func (o RootOptions) runTUI(ctx context.Context, cfg tui.Config) error {
	if o.RunTUI != nil {
		return o.RunTUI(ctx, cfg)
	}
	return tui.Run(ctx, cfg)
}

// NewRootCmd constructs the root CLI command tree without calling os.Exit.
func NewRootCmd(opts RootOptions) *cobra.Command {
	binName := opts.binName()
	var themeName string

	rootCmd := &cobra.Command{
		Use:           binName,
		Short:         "Browse any Git repo and fetch just the parts you need",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			eng := opts.resolveTUIEngine(false)
			tuiCfg := opts.buildTUIConfigWithEngine(eng, "", "", "", themeName)
			if info, ok := opts.detectLocalRepo(cmd.Context(), eng, "."); ok {
				tuiCfg.LocalRepoDir = info.RootPath
			}
			return opts.runTUI(cmd.Context(), tuiCfg)
		},
	}

	rootCmd.Flags().StringVar(&themeName, "theme", "", "TUI color theme name")

	rootCmd.AddCommand(
		newBrowseCmd(opts),
		newLsCmd(opts),
		newGetCmd(opts),
		newGraphCmd(opts),
		newIssuesCmd(opts),
		newCacheCmd(opts),
		newAuthCmd(opts),
		newDoctorCmd(opts),
		newUpdateCmd(opts),
		newVersionCmd(opts),
	)

	return rootCmd
}

func resolveCLIDeepLink(rawURL string, allowFile bool) (repoURL, ref, path string, matched bool, err error) {
	dl, err := security.ParseDeepLink(rawURL, allowFile)
	if err != nil {
		return "", "", "", false, err
	}
	if dl.Ref != "" || dl.Path != "" || dl.IsDir {
		return dl.RepoURL, dl.Ref, dl.Path, true, nil
	}
	return rawURL, "", "", false, nil
}

func newBrowseCmd(opts RootOptions) *cobra.Command {
	var (
		ref       string
		noCache   bool
		themeName string
	)

	cmd := &cobra.Command{
		Use:   "browse [url|path]",
		Short: "Open the interactive TUI, optionally straight into a repository or local directory",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			eng := opts.resolveTUIEngine(noCache)
			url := ""
			initialPath := ""
			resolvedRef := ref
			localRepoDir := ""
			initialTab := tui.TabFiles

			if len(args) == 1 {
				arg := strings.TrimSpace(args[0])
				isLocalDir := false
				if arg != "" {
					if fi, statErr := os.Stat(arg); statErr == nil && fi.IsDir() {
						if info, ok := opts.detectLocalRepo(cmd.Context(), eng, arg); ok {
							isLocalDir = true
							localRepoDir = info.RootPath
							initialTab = tui.TabBranches
							if info.OriginURL != "" {
								url = info.OriginURL
								if resolvedRef == "" && info.CurrentBranch != "" && info.CurrentBranch != "HEAD" {
									resolvedRef = info.CurrentBranch
								}
							}
						}
					}
				}
				if !isLocalDir {
					dlURL, dlRef, dlPath, matched, err := resolveCLIDeepLink(args[0], opts.EngineOptions.AllowFileProtocol)
					if err != nil {
						return err
					}
					url = dlURL
					if matched {
						if resolvedRef == "" && dlRef != "" {
							resolvedRef = dlRef
						}
						initialPath = dlPath
					}
				}
			} else if info, ok := opts.detectLocalRepo(cmd.Context(), eng, "."); ok {
				localRepoDir = info.RootPath
			}

			tuiCfg := opts.buildTUIConfigWithEngine(eng, url, resolvedRef, initialPath, themeName)
			tuiCfg.LocalRepoDir = localRepoDir
			tuiCfg.InitialTab = initialTab
			return opts.runTUI(cmd.Context(), tuiCfg)
		},
	}

	cmd.Flags().StringVar(&ref, "ref", "", "branch, tag, or commit SHA to browse")
	cmd.Flags().BoolVar(&noCache, "no-cache", false, "disable local repository cache for this session")
	cmd.Flags().StringVar(&themeName, "theme", "", "TUI color theme name")
	return cmd
}

func newGraphCmd(opts RootOptions) *cobra.Command {
	var (
		maxCommits int
		jsonOut    bool
	)

	cmd := &cobra.Command{
		Use:   "graph [path]",
		Short: "Show local branches, worktrees, and a visual Unicode commit graph",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
				dir = args[0]
			}

			svc := actions.New(opts.resolveEngine(false, false))
			overview, err := svc.InspectLocalRepo(cmd.Context(), dir, maxCommits)
			if err != nil {
				return err
			}
			if overview == nil || !overview.IsLocal {
				return fmt.Errorf("not a local Git repository: %s", dir)
			}

			out := cmd.OutOrStdout()
			if jsonOut {
				return writeJSON(out, overview)
			}

			fmt.Fprintf(out, "repo: %s\n", overview.RootPath)
			branchLabel := overview.CurrentBranch
			if branchLabel == "" {
				branchLabel = "(detached)"
			}
			dirtyLabel := "clean"
			if overview.DirtyCount == 1 {
				dirtyLabel = "1 uncommitted change"
			} else if overview.DirtyCount > 1 {
				dirtyLabel = fmt.Sprintf("%d uncommitted changes", overview.DirtyCount)
			}
			fmt.Fprintf(out, "branch: %s (%s)\n", branchLabel, dirtyLabel)

			if len(overview.Branches) > 0 {
				fmt.Fprintln(out, "\nbranches:")
				for _, b := range overview.Branches {
					marker := " "
					if b.IsCurrent {
						marker = "*"
					}
					var tags []string
					if b.Ahead > 0 {
						tags = append(tags, fmt.Sprintf("↑%d", b.Ahead))
					}
					if b.Behind > 0 {
						tags = append(tags, fmt.Sprintf("↓%d", b.Behind))
					}
					if b.Merged && !b.IsCurrent {
						tags = append(tags, "[merged]")
					}
					line := fmt.Sprintf("  %s %s %s", marker, b.Name, b.ShortHash)
					if len(tags) > 0 {
						line += " " + strings.Join(tags, " ")
					}
					if b.LastSubject != "" {
						line += " " + b.LastSubject
					}
					fmt.Fprintln(out, line)
				}
			}

			if len(overview.Worktrees) > 1 {
				fmt.Fprintln(out, "\nworktrees:")
				for _, wt := range overview.Worktrees {
					refLabel := wt.Branch
					if refLabel == "" && wt.Head != "" {
						if len(wt.Head) > 7 {
							refLabel = wt.Head[:7]
						} else {
							refLabel = wt.Head
						}
					}
					mainTag := ""
					if wt.IsMain {
						mainTag = " (main)"
					}
					if refLabel != "" {
						fmt.Fprintf(out, "  %s [%s]%s\n", wt.Path, refLabel, mainTag)
					} else {
						fmt.Fprintf(out, "  %s%s\n", wt.Path, mainTag)
					}
				}
			}

			if len(overview.Commits) > 0 {
				fmt.Fprintln(out, "\ngraph:")
				for _, node := range overview.Commits {
					if node.ShortHash == "" {
						fmt.Fprintln(out, node.Graph)
						continue
					}
					graphPart := node.Graph
					if graphPart != "" && !strings.HasSuffix(graphPart, " ") {
						graphPart += " "
					}
					var b strings.Builder
					b.WriteString(graphPart)
					b.WriteString(node.ShortHash)
					if len(node.Refs) > 0 {
						b.WriteString(" (")
						b.WriteString(strings.Join(node.Refs, ", "))
						b.WriteString(")")
					}
					if node.Subject != "" {
						b.WriteString(" ")
						b.WriteString(node.Subject)
					}
					if node.Author != "" && node.Date != "" {
						fmt.Fprintf(&b, " (%s, %s)", node.Author, node.Date)
					} else if node.Author != "" {
						fmt.Fprintf(&b, " (%s)", node.Author)
					} else if node.Date != "" {
						fmt.Fprintf(&b, " (%s)", node.Date)
					}
					fmt.Fprintln(out, b.String())
				}
			}
			return nil
		},
	}

	cmd.Flags().IntVarP(&maxCommits, "max-commits", "n", 30, "maximum number of commits to include in the graph")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	return cmd
}

func newIssuesCmd(opts RootOptions) *cobra.Command {
	var (
		state   string
		limit   int
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:   "issues <url>",
		Short: "List open issues and pull/merge requests for a GitHub or GitLab repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dlURL, _, _, _, err := resolveCLIDeepLink(args[0], opts.EngineOptions.AllowFileProtocol)
			if err != nil {
				return err
			}

			reg := opts.resolveProviders()
			items, err := reg.ListIssues(cmd.Context(), dlURL, state, limit)
			if err != nil {
				return err
			}
			if items == nil {
				return fmt.Errorf("issues are only supported for GitHub and GitLab repositories (unsupported URL: %s)", security.RedactSecrets(dlURL))
			}

			out := cmd.OutOrStdout()
			if jsonOut {
				return writeJSON(out, items)
			}

			if len(items) == 0 {
				fmt.Fprintf(out, "no %s issues or pull requests found\n", state)
				return nil
			}

			for _, item := range items {
				kind := "ISSUE"
				if item.IsPR && item.Draft {
					kind = "DRAFT"
				} else if item.IsPR {
					kind = "PR"
				}
				var b strings.Builder
				fmt.Fprintf(&b, "#%d [%s] %s", item.Number, kind, item.Title)
				if len(item.Labels) > 0 {
					fmt.Fprintf(&b, " (%s)", strings.Join(item.Labels, ", "))
				}
				if item.URL != "" {
					b.WriteString(" ")
					b.WriteString(item.URL)
				}
				fmt.Fprintln(out, b.String())
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&state, "state", "open", "filter by state: open, closed, or all")
	cmd.Flags().IntVarP(&limit, "limit", "n", 30, "maximum number of issues/PRs to return")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	return cmd
}

type lsJSONEntry struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Mode       string `json:"mode"`
	Executable bool   `json:"executable"`
}

func newLsCmd(opts RootOptions) *cobra.Command {
	var (
		ref     string
		noCache bool
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:   "ls <url> [prefix]",
		Short: "List files in a remote Git repository without downloading file contents",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dlURL, dlRef, dlPath, matched, err := resolveCLIDeepLink(args[0], opts.EngineOptions.AllowFileProtocol)
			if err != nil {
				return err
			}
			url := dlURL
			resolvedRef := ref
			prefix := ""
			if len(args) == 2 {
				prefix = args[1]
			}
			if matched {
				if resolvedRef == "" && dlRef != "" {
					resolvedRef = dlRef
				}
				if prefix == "" && dlPath != "" {
					prefix = dlPath
				}
			}

			svc := actions.New(opts.resolveEngine(false, noCache))
			resp, err := svc.List(cmd.Context(), actions.ListRequest{
				URL:    url,
				Ref:    resolvedRef,
				Prefix: prefix,
			})
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if jsonOut {
				items := make([]lsJSONEntry, 0, len(resp.Entries))
				for _, entry := range resp.Entries {
					items = append(items, lsJSONEntry{
						Path:       entry.Path,
						Kind:       entry.Kind.String(),
						Mode:       entry.Mode,
						Executable: entry.Executable,
					})
				}
				return writeJSON(out, items)
			}

			for _, entry := range resp.Entries {
				switch entry.Kind {
				case engine.KindSymlink:
					fmt.Fprintf(out, "%s [symlink]\n", entry.Path)
				case engine.KindSubmodule:
					fmt.Fprintf(out, "%s [submodule]\n", entry.Path)
				case engine.KindDir:
					fmt.Fprintf(out, "%s/\n", strings.TrimSuffix(entry.Path, "/"))
				default:
					fmt.Fprintf(out, "%s\n", entry.Path)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&ref, "ref", "", "branch, tag, or commit SHA to inspect")
	cmd.Flags().BoolVar(&noCache, "no-cache", false, "disable local repository cache for this command")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	return cmd
}

type getJSONResult struct {
	OutputDir    string   `json:"output_dir"`
	Mode         string   `json:"mode"`
	DryRun       bool     `json:"dry_run"`
	StripPrefix  bool     `json:"strip_prefix"`
	FilesCopied  int      `json:"files_copied"`
	MatchedPaths []string `json:"matched_paths"`
	Warnings     []string `json:"warnings"`
	LFSDetected  bool     `json:"lfs_detected"`
	LFSPulled    bool     `json:"lfs_pulled"`
	ConeMode     bool     `json:"cone_mode"`
}

func newGetCmd(opts RootOptions) *cobra.Command {
	var (
		outputDir   string
		ref         string
		cloneMode   bool
		force       bool
		noCache     bool
		stripPrefix bool
		dryRun      bool
		jsonOut     bool
		quiet       bool
	)

	cmd := &cobra.Command{
		Use:   "get <url> [path]...",
		Short: "Export or sparse-clone selected files and folders from a Git repository",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dlURL, dlRef, dlPath, matched, err := resolveCLIDeepLink(args[0], opts.EngineOptions.AllowFileProtocol)
			if err != nil {
				return err
			}
			url := dlURL
			resolvedRef := ref
			paths := args[1:]
			if matched {
				if resolvedRef == "" && dlRef != "" {
					resolvedRef = dlRef
				}
				if len(paths) == 0 && dlPath != "" {
					paths = []string{dlPath}
				}
			}
			if len(paths) == 0 {
				return errors.New("at least one path is required (or pass a browser deep-link URL containing a path)")
			}

			resolvedOutputDir := outputDir
			if !cmd.Flags().Changed("output") {
				resolvedOutputDir = defaultGetOutputDir(url, paths)
			}

			mode := engine.Export
			if cloneMode {
				mode = engine.SparseClone
			}

			errOut := cmd.ErrOrStderr()
			var progress func(engine.Event)
			if !quiet {
				progress = func(ev engine.Event) {
					if ev.Percent >= 0 {
						fmt.Fprintf(errOut, "[%s] %.0f%% %s\n", ev.Stage, ev.Percent, ev.Message)
						return
					}
					fmt.Fprintf(errOut, "[%s] %s\n", ev.Stage, ev.Message)
				}
			}

			svc := actions.New(opts.resolveFetchEngine(force, noCache, stripPrefix, dryRun))
			res, err := svc.Fetch(cmd.Context(), actions.FetchRequest{
				URL:         url,
				Ref:         resolvedRef,
				Paths:       paths,
				OutputDir:   resolvedOutputDir,
				Mode:        mode,
				Force:       force,
				StripPrefix: stripPrefix,
				DryRun:      dryRun,
			}, progress)
			if err != nil {
				if errors.Is(err, engine.ErrOutputConflict) {
					return fmt.Errorf("%w: target folder is not empty — pass --force to overwrite or choose another path with -o <dir>", err)
				}
				return err
			}

			if jsonOut {
				matchedPaths := res.MatchedPaths
				if matchedPaths == nil {
					matchedPaths = []string{}
				}
				warnings := make([]string, 0, len(res.Warnings)+1)
				warnings = append(warnings, res.Warnings...)
				if !dryRun && mode == engine.SparseClone && res.ConeMode {
					warnings = append(warnings, fmt.Sprintf("sparse clone uses cone mode; root-level repository files are included in %s", res.OutputDir))
				}
				outDir := res.OutputDir
				if outDir == "" {
					outDir = resolvedOutputDir
				}
				return writeJSON(cmd.OutOrStdout(), getJSONResult{
					OutputDir:    outDir,
					Mode:         mode.String(),
					DryRun:       dryRun,
					StripPrefix:  stripPrefix && mode == engine.Export,
					FilesCopied:  res.FilesCopied,
					MatchedPaths: matchedPaths,
					Warnings:     warnings,
					LFSDetected:  res.LFSDetected,
					LFSPulled:    res.LFSPulled,
					ConeMode:     res.ConeMode,
				})
			}

			if dryRun {
				out := cmd.OutOrStdout()
				var commonPrefix string
				if stripPrefix && mode == engine.Export {
					selPaths := paths
					if sel, selErr := selection.New(paths); selErr == nil {
						selPaths = sel.Paths
					}
					commonPrefix = engine.ComputeCommonPrefix(selPaths)
				}
				for _, p := range res.MatchedPaths {
					if commonPrefix != "" && strings.HasPrefix(p, commonPrefix) {
						if stripped := strings.TrimPrefix(p, commonPrefix); stripped != "" {
							fmt.Fprintf(out, "%s -> %s\n", p, stripped)
							continue
						}
					}
					fmt.Fprintln(out, p)
				}
				if !quiet {
					for _, w := range res.Warnings {
						fmt.Fprintf(errOut, "warning: %s\n", w)
					}
					fmt.Fprintf(errOut, "dry-run (%s): %d files matched (no files written)\n", mode.String(), len(res.MatchedPaths))
				}
				return nil
			}

			if !quiet {
				for _, w := range res.Warnings {
					fmt.Fprintf(errOut, "warning: %s\n", w)
				}
				if mode == engine.SparseClone && res.ConeMode {
					fmt.Fprintf(errOut, "warning: sparse clone uses cone mode; root-level repository files are included in %s\n", res.OutputDir)
				}

				fmt.Fprintf(errOut, "done (%s): %d files written to %s\n", mode.String(), res.FilesCopied, res.OutputDir)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&outputDir, "output", "o", "", "output directory (defaults to selected folder or repo name)")
	cmd.Flags().StringVar(&ref, "ref", "", "branch, tag, or commit SHA to fetch")
	cmd.Flags().BoolVar(&cloneMode, "clone", false, "create a self-contained sparse clone instead of plain file export")
	cmd.Flags().BoolVar(&force, "force", false, "allow writing into an existing non-empty output directory")
	cmd.Flags().BoolVar(&noCache, "no-cache", false, "disable local repository cache for this command")
	cmd.Flags().BoolVar(&stripPrefix, "strip-prefix", false, "strip common parent directory prefix in export mode")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "list matched files without writing to disk")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "suppress progress and summary output on stderr")
	return cmd
}

type cacheStatusJSON struct {
	Dir        string `json:"dir"`
	RepoCount  int    `json:"repo_count"`
	TotalBytes int64  `json:"total_bytes"`
}

func newCacheCmd(opts RootOptions) *cobra.Command {
	cacheCmd := &cobra.Command{
		Use:   "cache",
		Short: "Inspect or clean the local repository cache",
	}

	var statusJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show cache directory, cached repository count, and disk usage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc := actions.New(opts.resolveEngine(false, false))
			status, err := svc.CacheInfo(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if statusJSON {
				return writeJSON(out, cacheStatusJSON{
					Dir:        status.Dir,
					RepoCount:  status.RepoCount,
					TotalBytes: status.TotalBytes,
				})
			}
			fmt.Fprintf(out, "dir: %s\n", status.Dir)
			fmt.Fprintf(out, "repos: %d\n", status.RepoCount)
			fmt.Fprintf(out, "size: %s\n", formatBytes(status.TotalBytes))
			return nil
		},
	}
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "emit machine-readable JSON output")

	cleanCmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove all cached repositories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc := actions.New(opts.resolveEngine(false, false))
			reclaimed, err := svc.CacheClean(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "cleaned %d repos (%s) from %s\n", reclaimed.RepoCount, formatBytes(reclaimed.TotalBytes), reclaimed.Dir)
			return nil
		},
	}

	cacheCmd.AddCommand(statusCmd, cleanCmd)
	return cacheCmd
}

func newAuthCmd(opts RootOptions) *cobra.Command {
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage stored API tokens in the OS keyring",
	}

	var tokenStdin bool
	addCmd := &cobra.Command{
		Use:   "add <github|gitlab>",
		Short: "Store a provider API token in the OS keyring",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider, err := config.NormalizeProvider(args[0])
			if err != nil {
				return err
			}

			if !tokenStdin {
				fmt.Fprintf(cmd.ErrOrStderr(), "Enter token for %s: ", provider)
			}

			reader := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), 64*1024))
			line, readErr := reader.ReadString('\n')
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return fmt.Errorf("read token: %w", readErr)
			}
			token := strings.TrimSpace(line)
			if token == "" {
				return errors.New("token must not be empty")
			}

			if err := opts.secretStore().Set(provider, token); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "stored token for %s\n", provider)
			return nil
		},
	}
	addCmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read token from standard input without prompting")

	removeCmd := &cobra.Command{
		Use:   "remove <github|gitlab>",
		Short: "Remove a stored provider API token from the OS keyring",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider, err := config.NormalizeProvider(args[0])
			if err != nil {
				return err
			}
			err = opts.secretStore().Delete(provider)
			if errors.Is(err, config.ErrSecretNotFound) {
				fmt.Fprintf(cmd.OutOrStdout(), "no stored token found for %s\n", provider)
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed token for %s\n", provider)
			return nil
		},
	}

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show active authentication sources and CLI helper status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store := opts.secretStore()
			resolver := opts.tokenResolver()
			ghStatus := engine.ProbeGHAuthStatus(cmd.Context(), resolver)
			out := cmd.OutOrStdout()

			getenv := os.Getenv
			if resolver.Getenv != nil {
				getenv = resolver.Getenv
			}

			envVars := map[string]string{
				"github": "GITHUB_TOKEN",
				"gitlab": "GITLAB_TOKEN",
			}
			for _, provider := range config.SupportedProviders {
				var sources []string
				envKey := envVars[provider]
				if envKey != "" && strings.TrimSpace(getenv(envKey)) != "" {
					sources = append(sources, fmt.Sprintf("env (%s)", envKey))
				}
				if provider == "github" && ghStatus.Authenticated {
					sources = append(sources, "gh CLI")
				}
				if tok, err := store.Get(provider); err == nil && strings.TrimSpace(tok) != "" {
					sources = append(sources, "keyring")
				}
				if len(sources) == 0 {
					fmt.Fprintf(out, "%s: not configured\n", provider)
				} else {
					fmt.Fprintf(out, "%s: %s\n", provider, strings.Join(sources, ", "))
				}
			}
			fmt.Fprintf(out, "gh: %s\n", ghStatus.Detail)
			return nil
		},
	}

	authCmd.AddCommand(addCmd, removeCmd, statusCmd)
	return authCmd
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), suffixes[exp])
}

type doctorGitJSON struct {
	OK         bool   `json:"ok"`
	Binary     string `json:"binary,omitempty"`
	Version    string `json:"version,omitempty"`
	HasLFS     bool   `json:"has_lfs"`
	LFSVersion string `json:"lfs_version,omitempty"`
	Error      string `json:"error,omitempty"`
}

type doctorCLIJSON struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Detail    string `json:"detail"`
}

type doctorConfigJSON struct {
	Path   string `json:"path,omitempty"`
	Exists bool   `json:"exists"`
}

type doctorCacheJSON struct {
	Dir        string `json:"dir,omitempty"`
	RepoCount  int    `json:"repo_count"`
	TotalBytes int64  `json:"total_bytes"`
	Error      string `json:"error,omitempty"`
}

type doctorJSON struct {
	Git     doctorGitJSON        `json:"git"`
	GH      engine.CLIAuthStatus `json:"gh"`
	Glab    doctorCLIJSON        `json:"glab"`
	Env     map[string]bool      `json:"env"`
	Keyring map[string]bool      `json:"keyring"`
	Config  doctorConfigJSON     `json:"config"`
	Cache   doctorCacheJSON      `json:"cache"`
}

func newDoctorCmd(opts RootOptions) *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check local Git, authentication, configuration, and cache environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			svc := actions.New(opts.resolveEngine(false, false))
			resolver := opts.tokenResolver()

			getenv := os.Getenv
			if resolver.Getenv != nil {
				getenv = resolver.Getenv
			}

			gitInfo, preflightErr := svc.Preflight(cmd.Context())
			ghStatus := engine.ProbeGHAuthStatus(cmd.Context(), resolver)

			var glabStatus doctorCLIJSON
			if p, err := opts.lookupCLI("glab"); err == nil {
				glabStatus = doctorCLIJSON{
					Installed: true,
					Path:      p,
					Detail:    fmt.Sprintf("available (%s)", p),
				}
			} else {
				glabStatus = doctorCLIJSON{
					Installed: false,
					Detail:    "not found",
				}
			}

			envSet := make(map[string]bool, 2)
			for _, envKey := range []string{"GITHUB_TOKEN", "GITLAB_TOKEN"} {
				envSet[envKey] = strings.TrimSpace(getenv(envKey)) != ""
			}

			store := opts.secretStore()
			keyringSet := make(map[string]bool, len(config.SupportedProviders))
			for _, provider := range config.SupportedProviders {
				tok, err := store.Get(provider)
				keyringSet[provider] = err == nil && strings.TrimSpace(tok) != ""
			}

			cfgPath := opts.configPath()
			cfgExists := false
			if cfgPath != "" {
				if _, err := os.Stat(cfgPath); err == nil {
					cfgExists = true
				}
			}

			cacheStatus, cacheErr := svc.CacheInfo(cmd.Context())

			if jsonOut {
				report := doctorJSON{
					GH:      ghStatus,
					Glab:    glabStatus,
					Env:     envSet,
					Keyring: keyringSet,
					Config: doctorConfigJSON{
						Path:   cfgPath,
						Exists: cfgExists,
					},
				}
				if preflightErr != nil {
					report.Git = doctorGitJSON{
						OK:    false,
						Error: security.RedactSecrets(preflightErr.Error()),
					}
				} else {
					report.Git = doctorGitJSON{
						OK:         true,
						Binary:     gitInfo.Binary,
						Version:    gitInfo.Version,
						HasLFS:     gitInfo.HasLFS,
						LFSVersion: gitInfo.LFSVersion,
					}
				}
				if cacheErr != nil {
					report.Cache = doctorCacheJSON{
						Error: security.RedactSecrets(cacheErr.Error()),
					}
				} else {
					report.Cache = doctorCacheJSON{
						Dir:        cacheStatus.Dir,
						RepoCount:  cacheStatus.RepoCount,
						TotalBytes: cacheStatus.TotalBytes,
					}
				}
				if err := writeJSON(out, report); err != nil {
					return err
				}
				return preflightErr
			}

			if preflightErr != nil {
				fmt.Fprintf(out, "git: ERROR (%v)\n", preflightErr)
				fmt.Fprintf(out, "git-lfs: unknown\n")
			} else {
				fmt.Fprintf(out, "git: ok (%s, %s)\n", gitInfo.Version, gitInfo.Binary)
				if gitInfo.HasLFS {
					fmt.Fprintf(out, "git-lfs: ok (%s)\n", gitInfo.LFSVersion)
				} else {
					fmt.Fprintf(out, "git-lfs: not installed (optional)\n")
				}
			}

			fmt.Fprintf(out, "gh: %s\n", ghStatus.Detail)
			fmt.Fprintf(out, "glab: %s\n", glabStatus.Detail)

			for _, envKey := range []string{"GITHUB_TOKEN", "GITLAB_TOKEN"} {
				if envSet[envKey] {
					fmt.Fprintf(out, "env %s: set\n", envKey)
				} else {
					fmt.Fprintf(out, "env %s: unset\n", envKey)
				}
			}

			for _, provider := range config.SupportedProviders {
				if keyringSet[provider] {
					fmt.Fprintf(out, "keyring %s: configured\n", provider)
				} else {
					fmt.Fprintf(out, "keyring %s: not configured\n", provider)
				}
			}

			if cfgPath == "" {
				fmt.Fprintf(out, "config: unavailable\n")
			} else if cfgExists {
				fmt.Fprintf(out, "config: %s (exists)\n", cfgPath)
			} else {
				fmt.Fprintf(out, "config: %s (not created yet)\n", cfgPath)
			}

			if cacheErr != nil {
				fmt.Fprintf(out, "cache: ERROR (%v)\n", cacheErr)
			} else {
				fmt.Fprintf(out, "cache: %s (%d repos, %s)\n", cacheStatus.Dir, cacheStatus.RepoCount, formatBytes(cacheStatus.TotalBytes))
			}

			return preflightErr
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	return cmd
}

type updateJSONResult struct {
	*updater.ReleaseInfo
	Applied bool `json:"applied"`
}

func newUpdateCmd(opts RootOptions) *cobra.Command {
	var (
		checkOnly bool
		jsonOut   bool
		yes       bool
	)

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Check for or install seegit updates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_ = yes
			cfg := opts.loadConfig()
			up := opts.resolveUpdater(cfg)
			currentVer := opts.buildInfo().Version

			info, err := up.Check(cmd.Context(), currentVer)
			if err != nil {
				return err
			}
			if info == nil {
				return errors.New("update check returned no release information")
			}

			updateConfig(opts.configPath(), func(c *config.Config) {
				c.LastUpdateCheck = time.Now().UTC().Format(time.RFC3339)
			})

			current := strings.TrimSpace(info.CurrentVersion)
			if current == "" {
				current = currentVer
			}
			method := info.InstallMethod
			if method == "" {
				method = up.InstallMethod()
			}
			bin := opts.binName()
			out := cmd.OutOrStdout()

			if checkOnly {
				if jsonOut {
					return writeJSON(out, updateJSONResult{
						ReleaseInfo: info,
						Applied:     false,
					})
				}
				fmt.Fprintf(out, "current: %s\n", current)
				fmt.Fprintf(out, "latest: %s\n", info.LatestVersion)
				fmt.Fprintf(out, "install_method: %s\n", method)
				if info.UpdateAvailable {
					fmt.Fprintf(out, "status: update available (%s -> %s)\n", current, info.LatestVersion)
					if releaseURL := strings.TrimSpace(info.ReleaseURL); releaseURL != "" {
						fmt.Fprintf(out, "release_url: %s\n", releaseURL)
					}
					if hint := strings.TrimSpace(info.UpgradeHint); hint != "" {
						fmt.Fprintf(out, "upgrade_hint: %s\n", hint)
					}
				} else {
					fmt.Fprintf(out, "status: up to date\n")
				}
				return nil
			}

			if !info.UpdateAvailable {
				if jsonOut {
					return writeJSON(out, updateJSONResult{
						ReleaseInfo: info,
						Applied:     false,
					})
				}
				fmt.Fprintf(out, "%s is already up to date (%s)\n", bin, current)
				return nil
			}

			if !info.SelfUpdatable {
				if jsonOut {
					return writeJSON(out, updateJSONResult{
						ReleaseInfo: info,
						Applied:     false,
					})
				}
				hint := strings.TrimSpace(info.UpgradeHint)
				if hint == "" {
					hint = "use your package manager to upgrade"
				}
				fmt.Fprintf(out, "%s %s is available (installed via %s; self-update disabled)\n", bin, info.LatestVersion, method)
				fmt.Fprintf(out, "upgrade with: %s\n", hint)
				return nil
			}

			if !jsonOut {
				fmt.Fprintf(out, "updating %s from %s to %s...\n", bin, current, info.LatestVersion)
			}
			if err := up.Apply(cmd.Context(), info); err != nil {
				return err
			}
			if jsonOut {
				return writeJSON(out, updateJSONResult{
					ReleaseInfo: info,
					Applied:     true,
				})
			}
			fmt.Fprintf(out, "updated %s from %s to %s (restart to use new version)\n", bin, current, info.LatestVersion)
			return nil
		},
	}

	cmd.Flags().BoolVar(&checkOnly, "check", false, "check for updates without installing")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON output")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation prompts when installing updates")
	return cmd
}

func newVersionCmd(opts RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version and local Git environment information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := opts.buildInfo()
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s (commit: %s, built: %s)\n", opts.binName(), info.Version, info.Commit, info.Date)

			svc := actions.New(opts.resolveEngine(false, false))
			gitInfo, err := svc.Preflight(cmd.Context())
			if err != nil {
				return err
			}

			fmt.Fprintf(out, "git: %s (%s)\n", gitInfo.Version, gitInfo.Binary)
			if gitInfo.HasLFS {
				fmt.Fprintf(out, "git-lfs: %s\n", gitInfo.LFSVersion)
			} else {
				fmt.Fprintf(out, "git-lfs: not installed\n")
			}
			return nil
		},
	}
}
