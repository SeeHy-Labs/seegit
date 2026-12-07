package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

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
