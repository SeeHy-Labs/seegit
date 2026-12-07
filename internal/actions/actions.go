// Package actions implements high-level repository browsing and fetching use
// cases shared between the CLI and future TUI.
package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

// Service orchestrates repository listing and fetching operations via an Engine.
type Service struct {
	engine engine.Engine
}

// New creates a new actions Service backed by eng.
func New(eng engine.Engine) *Service {
	return &Service{engine: eng}
}

// ListRequest specifies the inputs for listing a repository tree.
type ListRequest struct {
	URL    string
	Ref    string
	Prefix string
}

// ListResponse contains preflight Git metadata and sorted tree entries.
type ListResponse struct {
	GitInfo engine.GitInfo
	Entries []engine.Entry
}

// FetchRequest specifies the inputs for exporting or sparse-cloning selected paths.
type FetchRequest struct {
	URL         string
	Ref         string
	Paths       []string
	OutputDir   string
	Mode        engine.Mode
	Force       bool
	StripPrefix bool
	DryRun      bool
}

// Preflight verifies the local Git installation via the underlying engine.
func (s *Service) Preflight(ctx context.Context) (engine.GitInfo, error) {
	if s == nil || s.engine == nil {
		return engine.GitInfo{}, errors.New("actions: engine must not be nil")
	}
	return s.engine.CheckPreflight(ctx)
}

// List checks Git preflight, fetches the repository tree without downloading
// file blobs, optionally filters by prefix, and returns deterministically
// sorted entries.
func (s *Service) List(ctx context.Context, req ListRequest) (*ListResponse, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}

	gitInfo, err := s.engine.CheckPreflight(ctx)
	if err != nil {
		return nil, err
	}

	prefix := strings.TrimSpace(req.Prefix)
	if prefix != "" && prefix != "." && prefix != "/" {
		cleaned, err := security.ValidateRepoPath(prefix)
		if err != nil {
			return nil, err
		}
		prefix = cleaned
	}

	tree, err := s.engine.Tree(ctx, engine.Source{
		URL: req.URL,
		Ref: req.Ref,
	})
	if err != nil {
		return nil, err
	}

	entries := tree.FilterPrefix(prefix)
	slices.SortFunc(entries, func(a, b engine.Entry) int {
		return strings.Compare(a.Path, b.Path)
	})

	return &ListResponse{
		GitInfo: gitInfo,
		Entries: entries,
	}, nil
}

// Fetch checks Git preflight, validates and builds the path selection, and
// executes the fetch in Export or SparseClone mode.
func (s *Service) Fetch(ctx context.Context, req FetchRequest, progress func(engine.Event)) (*engine.Result, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}

	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}

	sel, err := selection.New(req.Paths)
	if err != nil {
		return nil, err
	}
	if sel.IsEmpty() {
		return nil, engine.ErrEmptySelection
	}

	eng := s.engine
	if req.Force || req.StripPrefix || req.DryRun {
		type fetchOptionConfigurer interface {
			WithFetchOptions(force, stripPrefix, dryRun bool) engine.Engine
		}
		if cfg, ok := eng.(fetchOptionConfigurer); ok {
			eng = cfg.WithFetchOptions(req.Force, req.StripPrefix, req.DryRun)
		}
	}

	return eng.Fetch(
		ctx,
		engine.Source{
			URL: req.URL,
			Ref: req.Ref,
		},
		sel,
		req.OutputDir,
		req.Mode,
		progress,
	)
}

// ListRefs checks Git preflight and returns the remote repository's branches
// and tags.
func (s *Service) ListRefs(ctx context.Context, rawURL string) ([]string, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	return s.engine.ListRefs(ctx, rawURL)
}

// PeekFile checks Git preflight, validates repoPath, and reads up to maxBytes
// of a single file from src without checking out the working tree.
func (s *Service) PeekFile(ctx context.Context, src engine.Source, repoPath string, maxBytes int) (*engine.PeekResult, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	cleanPath, err := security.ValidateRepoPath(repoPath)
	if err != nil {
		return nil, err
	}
	return s.engine.PeekFile(ctx, src, cleanPath, maxBytes)
}

// CacheInfo returns the current status of the local blobless clone cache.
func (s *Service) CacheInfo(ctx context.Context) (engine.CacheStatus, error) {
	if s == nil || s.engine == nil {
		return engine.CacheStatus{}, errors.New("actions: engine must not be nil")
	}
	return s.engine.CacheInfo(ctx)
}

// CacheClean removes all cached repositories and returns the reclaimed count and size.
func (s *Service) CacheClean(ctx context.Context) (engine.CacheStatus, error) {
	if s == nil || s.engine == nil {
		return engine.CacheStatus{}, errors.New("actions: engine must not be nil")
	}
	return s.engine.CacheClean(ctx)
}

type localRepoEngine interface {
	InspectLocalRepo(ctx context.Context, dir string, maxCommits int) (*engine.RepoOverview, error)
	CheckoutBranch(ctx context.Context, dir, branch string) error
}

type localPeekEngine interface {
	PeekLocalFile(ctx context.Context, dir, ref, repoPath string, maxBytes int) (*engine.PeekResult, error)
}

// PeekLocalFile checks Git preflight, validates repoPath (and ref when non-empty),
// and reads up to maxBytes of a file from the local Git repository at dir.
func (s *Service) PeekLocalFile(ctx context.Context, dir, ref, repoPath string, maxBytes int) (*engine.PeekResult, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("actions: repository directory must not be empty")
	}
	if strings.TrimSpace(ref) != "" {
		if err := security.ValidateRef(ref); err != nil {
			return nil, err
		}
	}
	cleanPath, err := security.ValidateRepoPath(repoPath)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(cleanPath, "/") {
		return nil, fmt.Errorf("actions: cannot peek directory path %q", cleanPath)
	}
	local, ok := s.engine.(localPeekEngine)
	if !ok {
		return nil, errors.New("actions: engine does not support local file peeking")
	}
	return local.PeekLocalFile(ctx, dir, ref, cleanPath, maxBytes)
}

// InspectLocalRepo checks Git preflight and inspects the local Git repository
// containing dir, returning branch metadata, commit graph, worktrees, and dirty count.
func (s *Service) InspectLocalRepo(ctx context.Context, dir string, maxCommits int) (*engine.RepoOverview, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	local, ok := s.engine.(localRepoEngine)
	if !ok {
		return nil, errors.New("actions: engine does not support local repository inspection")
	}
	return local.InspectLocalRepo(ctx, dir, maxCommits)
}

// CheckoutBranch checks Git preflight, validates branch, and switches the local
// Git repository at dir to the given branch.
func (s *Service) CheckoutBranch(ctx context.Context, dir, branch string) error {
	if s == nil || s.engine == nil {
		return errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(branch) == "" {
		return errors.New("actions: branch name must not be empty")
	}
	if err := security.ValidateRef(branch); err != nil {
		return err
	}
	local, ok := s.engine.(localRepoEngine)
	if !ok {
		return errors.New("actions: engine does not support local repository inspection")
	}
	return local.CheckoutBranch(ctx, dir, branch)
}
