package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SeeHy-Labs/seegit/internal/actions"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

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
