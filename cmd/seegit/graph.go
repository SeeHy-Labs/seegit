package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
)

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
