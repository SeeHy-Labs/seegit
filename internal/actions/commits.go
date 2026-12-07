package actions

import (
	"context"
	"errors"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

type localCommitsEngine interface {
	ListLocalCommits(ctx context.Context, dir string, opts engine.CommitListOptions) ([]engine.CommitSummary, error)
	InspectLocalCommit(ctx context.Context, dir, sha string) (*engine.CommitDetail, error)
}

// ListLocalCommits checks Git preflight and returns commits with batched diff stats
// and pushed/unpushed status for the local Git repository containing dir.
func (s *Service) ListLocalCommits(ctx context.Context, dir string, opts engine.CommitListOptions) ([]engine.CommitSummary, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	local, ok := s.engine.(localCommitsEngine)
	if !ok {
		return nil, errors.New("actions: engine does not support local commit inspection")
	}
	return local.ListLocalCommits(ctx, dir, opts)
}

// InspectLocalCommit checks Git preflight, validates sha, and returns full commit
// metadata, trailers, containing branches, per-file diff stats, and a bounded patch.
func (s *Service) InspectLocalCommit(ctx context.Context, dir, sha string) (*engine.CommitDetail, error) {
	if s == nil || s.engine == nil {
		return nil, errors.New("actions: engine must not be nil")
	}
	if _, err := s.engine.CheckPreflight(ctx); err != nil {
		return nil, err
	}
	cleanSHA := strings.TrimSpace(sha)
	if cleanSHA == "" {
		return nil, errors.New("actions: commit sha must not be empty")
	}
	if err := security.ValidateRef(cleanSHA); err != nil {
		return nil, err
	}
	local, ok := s.engine.(localCommitsEngine)
	if !ok {
		return nil, errors.New("actions: engine does not support local commit inspection")
	}
	return local.InspectLocalCommit(ctx, dir, cleanSHA)
}
