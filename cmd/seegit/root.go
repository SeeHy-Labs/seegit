package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/security"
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
	engOpts := o.EngineOptions
	engOpts.Force = engOpts.Force || force
	engOpts.NoCache = engOpts.NoCache || noCache
	engOpts.StripPrefix = engOpts.StripPrefix || stripPrefix
	engOpts.DryRun = engOpts.DryRun || dryRun
	return o.resolveEngineWithOptions(engOpts)
}

func (o RootOptions) resolveTUIEngine(noCache bool) engine.Engine {
	engOpts := o.EngineOptions
	engOpts.NoCache = engOpts.NoCache || noCache
	engOpts.NonInteractive = true
	return o.resolveEngineWithOptions(engOpts)
}

func (o RootOptions) resolveEngineWithOptions(engOpts engine.Options) engine.Engine {
	if o.Engine != nil {
		return o.Engine
	}
	cfg := o.loadConfig()
	if engOpts.CacheMaxBytes <= 0 && cfg.CacheMaxBytes > 0 {
		engOpts.CacheMaxBytes = cfg.CacheMaxBytes
	}
	if engOpts.SecretStore == nil {
		engOpts.SecretStore = o.secretStore()
	}
	if engOpts.TokenResolver == nil && o.TokenResolver != nil {
		engOpts.TokenResolver = o.TokenResolver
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
	if o.TokenResolver == nil {
		o.TokenResolver = o.tokenResolver()
	}
	return o.buildTUIConfigWithEngine(o.resolveTUIEngine(noCache), initialURL, initialRef, initialPath, themeFlag)
}

func (o RootOptions) buildTUIConfigWithEngine(eng engine.Engine, initialURL, initialRef, initialPath, themeFlag string) tui.Config {
	if o.TokenResolver == nil {
		o.TokenResolver = o.tokenResolver()
	}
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
	if opts.TokenResolver == nil {
		opts.TokenResolver = opts.tokenResolver()
	}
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
		newCompletionCmd(),
	)

	return rootCmd
}
