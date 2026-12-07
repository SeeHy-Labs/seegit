package main

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/tui"
)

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
