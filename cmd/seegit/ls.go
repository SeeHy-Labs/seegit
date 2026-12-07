package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/engine"
)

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
