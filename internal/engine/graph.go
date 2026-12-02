package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	defaultMaxCommits = 60
	maxAllowedCommits = 200
)

var graphReplacer = strings.NewReplacer(
	"*", "●",
	"|", "│",
	"/", "╱",
	"\\", "╲",
)

// LocalRepoInfo summarizes basic identity for a local Git working tree.
type LocalRepoInfo struct {
	RootPath      string `json:"root_path"`
	OriginURL     string `json:"origin_url,omitempty"`
	CurrentBranch string `json:"current_branch,omitempty"`
}

// BranchInfo describes a local or remote-tracking Git branch.
type BranchInfo struct {
	Name        string `json:"name"`
	ShortHash   string `json:"short_hash"`
	Upstream    string `json:"upstream,omitempty"`
	Ahead       int    `json:"ahead"`
	Behind      int    `json:"behind"`
	IsCurrent   bool   `json:"is_current"`
	IsRemote    bool   `json:"is_remote"`
	Merged      bool   `json:"merged"`
	LastSubject string `json:"last_subject,omitempty"`
	LastDate    string `json:"last_date,omitempty"`
}

// CommitNode represents a single line in the visual commit graph, either a commit
// row or a pure graph-connector row between commits.
type CommitNode struct {
	Graph     string   `json:"graph"`
	Hash      string   `json:"hash,omitempty"`
	ShortHash string   `json:"short_hash,omitempty"`
	Refs      []string `json:"refs,omitempty"`
	Author    string   `json:"author,omitempty"`
	Date      string   `json:"date,omitempty"`
	Subject   string   `json:"subject,omitempty"`
}

// WorktreeInfo describes a Git worktree reported by `git worktree list --porcelain`.
type WorktreeInfo struct {
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Head   string `json:"head,omitempty"`
	IsMain bool   `json:"is_main"`
}

// RepoOverview aggregates branches, visual commit graph, worktrees, and working-tree
// status for a local Git repository.
type RepoOverview struct {
	IsLocal       bool           `json:"is_local"`
	RootPath      string         `json:"root_path,omitempty"`
	OriginURL     string         `json:"origin_url,omitempty"`
	CurrentBranch string         `json:"current_branch,omitempty"`
	DirtyCount    int            `json:"dirty_count"`
	Branches      []BranchInfo   `json:"branches"`
	Commits       []CommitNode   `json:"commits"`
	Worktrees     []WorktreeInfo `json:"worktrees,omitempty"`
}

// DetectLocalRepo checks whether dir is inside a local Git repository.
// It returns (nil, nil) when dir is not inside a Git working tree.
func (e *GitEngine) DetectLocalRepo(ctx context.Context, dir string) (*LocalRepoInfo, error) {
	targetDir := strings.TrimSpace(dir)
	if targetDir == "" {
		targetDir = "."
	}

	out, stderr, err := e.runGit(ctx, "", nil, nil, "-C", targetDir, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		lowerStderr := strings.ToLower(string(stderr))
		if strings.Contains(lowerStderr, "not a git repository") ||
			strings.Contains(lowerStderr, "must be run in a work tree") {
			return nil, nil
		}
		return nil, err
	}

	rootPath := strings.TrimSpace(string(out))
	if rootPath == "" {
		return nil, nil
	}

	info := &LocalRepoInfo{
		RootPath: rootPath,
	}

	if originOut, _, originErr := e.runGit(ctx, "", nil, nil, "-C", rootPath, "remote", "get-url", "origin"); originErr == nil {
		info.OriginURL = security.RedactSecrets(strings.TrimSpace(string(originOut)))
	}

	if headOut, _, headErr := e.runGit(ctx, "", nil, nil, "-C", rootPath, "rev-parse", "--abbrev-ref", "HEAD"); headErr == nil {
		info.CurrentBranch = strings.TrimSpace(string(headOut))
	} else if symOut, _, symErr := e.runGit(ctx, "", nil, nil, "-C", rootPath, "symbolic-ref", "--short", "HEAD"); symErr == nil {
		info.CurrentBranch = strings.TrimSpace(string(symOut))
	}

	return info, nil
}

// InspectLocalRepo gathers branch metadata, a Unicode visual commit graph,
// linked worktrees, and dirty file count for the local Git repository containing dir.
func (e *GitEngine) InspectLocalRepo(ctx context.Context, dir string, maxCommits int) (*RepoOverview, error) {
	if maxCommits <= 0 {
		maxCommits = defaultMaxCommits
	}
	if maxCommits > maxAllowedCommits {
		maxCommits = maxAllowedCommits
	}

	info, err := e.DetectLocalRepo(ctx, dir)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return &RepoOverview{IsLocal: false}, nil
	}

	overview := &RepoOverview{
		IsLocal:       true,
		RootPath:      info.RootPath,
		OriginURL:     info.OriginURL,
		CurrentBranch: info.CurrentBranch,
		Branches:      []BranchInfo{},
		Commits:       []CommitNode{},
	}

	mergedSet := make(map[string]bool)
	if mergedOut, _, mergedErr := e.runGit(ctx, "", nil, nil,
		"-C", info.RootPath,
		"branch", "--format=%(refname:short)", "--merged",
	); mergedErr == nil {
		for line := range strings.SplitSeq(string(mergedOut), "\n") {
			name := strings.TrimSpace(line)
			if name != "" {
				mergedSet[name] = true
			}
		}
	}

	refOut, _, err := e.runGit(ctx, "", nil, nil,
		"-C", info.RootPath,
		"for-each-ref",
		"--sort=-committerdate",
		"--format=%(HEAD)%1f%(refname)%1f%(objectname:short)%1f%(upstream:short)%1f%(upstream:track)%1f%(committerdate:relative)%1f%(subject)",
		"refs/heads",
		"refs/remotes",
	)
	if err != nil {
		return nil, fmt.Errorf("listing branches: %w", err)
	}
	overview.Branches = parseBranches(string(refOut), mergedSet)

	logOut, logStderr, logErr := e.runGit(ctx, "", nil, nil,
		"-C", info.RootPath,
		"log",
		"--graph",
		"--all",
		"--decorate=short",
		fmt.Sprintf("--max-count=%d", maxCommits),
		"--format=%x1e%H%x1f%h%x1f%D%x1f%an%x1f%ar%x1f%s",
	)
	if logErr != nil {
		if !strings.Contains(strings.ToLower(string(logStderr)), "does not have any commits yet") {
			return nil, fmt.Errorf("building commit graph: %w", logErr)
		}
	} else {
		overview.Commits = parseCommitGraph(string(logOut))
	}

	if wtOut, _, wtErr := e.runGit(ctx, "", nil, nil, "-C", info.RootPath, "worktree", "list", "--porcelain"); wtErr == nil {
		overview.Worktrees = parseWorktrees(string(wtOut))
	}

	if statusOut, _, statusErr := e.runGit(ctx, "", nil, nil, "-C", info.RootPath, "status", "--porcelain"); statusErr == nil {
		overview.DirtyCount = countPorcelainLines(string(statusOut))
	}

	return overview, nil
}

// CheckoutBranch switches the local repository at repoDir to the given branch.
func (e *GitEngine) CheckoutBranch(ctx context.Context, repoDir, branch string) error {
	if strings.TrimSpace(repoDir) == "" {
		return errors.New("repository directory must not be empty")
	}
	if strings.TrimSpace(branch) == "" {
		return errors.New("branch name must not be empty")
	}
	if err := security.ValidateRef(branch); err != nil {
		return fmt.Errorf("invalid branch %q: %w", branch, err)
	}

	if _, _, err := e.runGit(ctx, "", nil, nil, "-C", repoDir, "checkout", branch); err != nil {
		return err
	}
	return nil
}

func parseBranches(output string, mergedSet map[string]bool) []BranchInfo {
	branches := make([]BranchInfo, 0)
	for rawLine := range strings.SplitSeq(output, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\x1f")
		if len(fields) < 7 {
			continue
		}

		headMarker := strings.TrimSpace(fields[0])
		refName := strings.TrimSpace(fields[1])
		shortHash := strings.TrimSpace(fields[2])
		upstream := strings.TrimSpace(fields[3])
		track := strings.TrimSpace(fields[4])
		lastDate := strings.TrimSpace(fields[5])
		lastSubject := strings.TrimSpace(fields[6])

		var name string
		var isRemote bool
		switch {
		case strings.HasPrefix(refName, "refs/heads/"):
			name = strings.TrimPrefix(refName, "refs/heads/")
			isRemote = false
		case strings.HasPrefix(refName, "refs/remotes/"):
			name = strings.TrimPrefix(refName, "refs/remotes/")
			if name == "HEAD" || strings.HasSuffix(name, "/HEAD") {
				continue
			}
			isRemote = true
		default:
			continue
		}

		ahead, behind := parseUpstreamTrack(track)
		branches = append(branches, BranchInfo{
			Name:        name,
			ShortHash:   shortHash,
			Upstream:    upstream,
			Ahead:       ahead,
			Behind:      behind,
			IsCurrent:   headMarker == "*",
			IsRemote:    isRemote,
			Merged:      !isRemote && mergedSet[name],
			LastSubject: lastSubject,
			LastDate:    lastDate,
		})
	}

	slices.SortStableFunc(branches, func(a, b BranchInfo) int {
		ra := branchSortRank(a)
		rb := branchSortRank(b)
		if ra < rb {
			return -1
		}
		if ra > rb {
			return 1
		}
		return 0
	})

	return branches
}

func branchSortRank(b BranchInfo) int {
	if b.IsCurrent {
		return 0
	}
	if !b.IsRemote {
		return 1
	}
	return 2
}

func parseUpstreamTrack(track string) (ahead, behind int) {
	trimmed := strings.TrimSpace(track)
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	if trimmed == "" {
		return 0, 0
	}
	for part := range strings.SplitSeq(trimmed, ",") {
		part = strings.TrimSpace(part)
		if rest, ok := strings.CutPrefix(part, "ahead "); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
				ahead = n
			}
		} else if rest, ok := strings.CutPrefix(part, "behind "); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
				behind = n
			}
		}
	}
	return ahead, behind
}

func convertGraphPrefix(ascii string) string {
	return graphReplacer.Replace(ascii)
}

func parseCommitGraph(output string) []CommitNode {
	nodes := make([]CommitNode, 0)
	for rawLine := range strings.SplitSeq(output, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}

		left, right, hasCommit := strings.Cut(line, "\x1e")
		graph := convertGraphPrefix(left)
		if !hasCommit {
			if strings.TrimSpace(graph) == "" {
				continue
			}
			nodes = append(nodes, CommitNode{Graph: graph})
			continue
		}

		fields := strings.Split(right, "\x1f")
		node := CommitNode{Graph: graph}
		if len(fields) > 0 {
			node.Hash = strings.TrimSpace(fields[0])
		}
		if len(fields) > 1 {
			node.ShortHash = strings.TrimSpace(fields[1])
		}
		if len(fields) > 2 {
			node.Refs = parseDecorations(fields[2])
		}
		if len(fields) > 3 {
			node.Author = strings.TrimSpace(fields[3])
		}
		if len(fields) > 4 {
			node.Date = strings.TrimSpace(fields[4])
		}
		if len(fields) > 5 {
			node.Subject = strings.TrimSpace(fields[5])
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func parseDecorations(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var refs []string
	for part := range strings.SplitSeq(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			refs = append(refs, p)
		}
	}
	return refs
}

func parseWorktrees(output string) []WorktreeInfo {
	var worktrees []WorktreeInfo
	var cur *WorktreeInfo

	flush := func() {
		if cur == nil {
			return
		}
		cur.IsMain = len(worktrees) == 0
		worktrees = append(worktrees, *cur)
		cur = nil
	}

	for rawLine := range strings.SplitSeq(output, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &WorktreeInfo{
				Path: strings.TrimPrefix(line, "worktree "),
			}
		case cur != nil && strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case cur != nil && strings.HasPrefix(line, "branch "):
			ref := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	flush()
	return worktrees
}

func countPorcelainLines(output string) int {
	count := 0
	for rawLine := range strings.SplitSeq(output, "\n") {
		if strings.TrimRight(rawLine, "\r") != "" {
			count++
		}
	}
	return count
}
