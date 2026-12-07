package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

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
