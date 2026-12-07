package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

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
