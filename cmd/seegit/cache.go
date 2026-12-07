package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
)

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
