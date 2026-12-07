package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
)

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
