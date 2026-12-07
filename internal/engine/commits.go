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

const defaultCommitPatchMaxBytes = 64 * 1024

// PushState describes whether a local commit has been pushed to a remote,
// is ahead of a tracked upstream, or exists only locally without remote tracking.
type PushState string

const (
	PushSynced    PushState = "pushed"
	PushUnpushed  PushState = "unpushed"
	PushLocalOnly PushState = "local-only"
)

// CommitListOptions configures how local commits are listed.
type CommitListOptions struct {
	MaxCommits  int
	AllBranches bool
}

// CommitSummary holds metadata, aggregate diff stats, and push state for a single commit.
type CommitSummary struct {
	Hash          string    `json:"hash"`
	ShortHash     string    `json:"short_hash"`
	AuthorName    string    `json:"author_name"`
	AuthorEmail   string    `json:"author_email"`
	AuthorDate    string    `json:"author_date"`
	AuthorRel     string    `json:"author_rel"`
	CommitterName string    `json:"committer_name"`
	CommitterRel  string    `json:"committer_rel"`
	Subject       string    `json:"subject"`
	Body          string    `json:"body,omitempty"`
	Refs          []string  `json:"refs,omitempty"`
	Parents       []string  `json:"parents,omitempty"`
	FilesChanged  int       `json:"files_changed"`
	Additions     int       `json:"additions"`
	Deletions     int       `json:"deletions"`
	PushStatus    PushState `json:"push_status"`
	UpstreamRef   string    `json:"upstream_ref,omitempty"`
}

// CommitFileStat holds per-file status and line diff statistics for a commit.
type CommitFileStat struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	IsBinary  bool   `json:"is_binary,omitempty"`
}

// CommitDetail holds full commit metadata, trailers, branch containment,
// per-file diff stats, and a bounded unified patch.
type CommitDetail struct {
	Summary        CommitSummary    `json:"summary"`
	Trailers       []string         `json:"trailers,omitempty"`
	ContainedIn    []string         `json:"contained_in,omitempty"`
	Files          []CommitFileStat `json:"files,omitempty"`
	Patch          string           `json:"patch,omitempty"`
	PatchTruncated bool             `json:"patch_truncated,omitempty"`
	TotalFiles     int              `json:"total_files"`
	TotalAdd       int              `json:"total_add"`
	TotalDel       int              `json:"total_del"`
}

const commitLogFormat = "--format=%x1e%H%x1f%h%x1f%an%x1f%ae%x1f%aI%x1f%ar%x1f%cn%x1f%cr%x1f%P%x1f%D%x1f%s%x1f%b%x1d"
const commitDetailFormat = "--format=%x1e%H%x1f%h%x1f%an%x1f%ae%x1f%aI%x1f%ar%x1f%cn%x1f%cr%x1f%P%x1f%D%x1f%s%x1f%b%x1f%(trailers:unfold,separator=%x1c)%x1d"

// ListLocalCommits lists commits for the local Git repository containing dir
// with batched diff stats and pushed/unpushed status.
// Unborn repositories with no commits return an empty slice and nil error.
func (e *GitEngine) ListLocalCommits(ctx context.Context, dir string, opts CommitListOptions) ([]CommitSummary, error) {
	info, err := e.DetectLocalRepo(ctx, dir)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("not a git repository: %s", dir)
	}

	maxCommits := normalizeMaxCommits(opts.MaxCommits)

	args := []string{
		"-C", info.RootPath,
		"log",
		"--cc",
		"--numstat",
		"-M",
		"-z",
		"--decorate=short",
		fmt.Sprintf("--max-count=%d", maxCommits),
		commitLogFormat,
	}
	if opts.AllBranches {
		args = append(args, "--all")
	}

	logOut, logStderr, logErr := e.runGit(ctx, "", nil, nil, args...)
	if logErr != nil {
		if isUnbornRepoError(logStderr) {
			return []CommitSummary{}, nil
		}
		return nil, fmt.Errorf("listing local commits: %w", logErr)
	}

	commits := parseCommitLogBatch(string(logOut))
	if len(commits) == 0 {
		return []CommitSummary{}, nil
	}

	if err := e.populateCommitPushStates(ctx, info, commits, opts.AllBranches); err != nil {
		return nil, err
	}

	return commits, nil
}

// InspectLocalCommit returns full commit details, trailers, branch containment,
// per-file diff stats, and a bounded unified patch (64 KiB max) for sha.
func (e *GitEngine) InspectLocalCommit(ctx context.Context, dir, sha string) (*CommitDetail, error) {
	cleanSHA := strings.TrimSpace(sha)
	if cleanSHA == "" {
		return nil, errors.New("commit sha must not be empty")
	}
	if err := security.ValidateRef(cleanSHA); err != nil {
		return nil, fmt.Errorf("invalid commit ref %q: %w", cleanSHA, err)
	}

	info, err := e.DetectLocalRepo(ctx, dir)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, fmt.Errorf("not a git repository: %s", dir)
	}

	out, _, err := e.runGit(ctx, "", nil, nil,
		"-C", info.RootPath,
		"log",
		"-1",
		"-m",
		"--first-parent",
		"-M",
		"--raw",
		"--numstat",
		"-z",
		"--decorate=short",
		commitDetailFormat,
		cleanSHA,
	)
	if err != nil {
		return nil, fmt.Errorf("inspecting commit %q: %w", cleanSHA, err)
	}

	detail, ok := parseCommitDetailOutput(string(out))
	if !ok {
		return nil, fmt.Errorf("commit %q not found", cleanSHA)
	}

	resolvedHash := detail.Summary.Hash

	refs, err := e.readRepoRefState(ctx, info)
	if err != nil {
		return nil, err
	}

	containedRefs, err := e.listContainingBranches(ctx, info.RootPath, resolvedHash)
	if err != nil {
		return nil, err
	}
	detail.ContainedIn = containedRefs.displayNames
	detail.Summary.PushStatus, detail.Summary.UpstreamRef = classifySingleCommitPushState(info, refs, containedRefs)

	patchBytes, truncated, _, patchErr := e.runGitStreamingLimited(
		ctx,
		info.RootPath,
		nil,
		defaultCommitPatchMaxBytes,
		"show",
		"-m",
		"--first-parent",
		"-M",
		"--format=",
		"-p",
		resolvedHash,
	)
	if patchErr != nil {
		return nil, fmt.Errorf("reading patch for commit %q: %w", cleanSHA, patchErr)
	}
	detail.Patch = string(patchBytes)
	detail.PatchTruncated = truncated

	return detail, nil
}

func normalizeMaxCommits(maxCommits int) int {
	if maxCommits <= 0 {
		return defaultMaxCommits
	}
	if maxCommits > maxAllowedCommits {
		return maxAllowedCommits
	}
	return maxCommits
}

func isUnbornRepoError(stderr []byte) bool {
	lower := strings.ToLower(string(stderr))
	return strings.Contains(lower, "does not have any commits yet") ||
		strings.Contains(lower, "bad default revision 'head'")
}

func parseCommitLogBatch(output string) []CommitSummary {
	if strings.TrimSpace(output) == "" {
		return nil
	}

	chunks := strings.Split(output, "\x1e")
	commits := make([]CommitSummary, 0, len(chunks))
	for _, chunk := range chunks {
		if chunk == "" {
			continue
		}
		meta, rest, ok := strings.Cut(chunk, "\x1d")
		if !ok {
			continue
		}
		summary, _, parsed := parseCommitMetadata(meta)
		if !parsed {
			continue
		}
		stats := parseNumstatZ(rest)
		for _, st := range stats {
			summary.FilesChanged++
			summary.Additions += st.Additions
			summary.Deletions += st.Deletions
		}
		commits = append(commits, summary)
	}
	return commits
}

func parseCommitDetailOutput(output string) (*CommitDetail, bool) {
	idx := strings.IndexByte(output, '\x1e')
	if idx < 0 {
		return nil, false
	}
	chunk := output[idx+1:]
	meta, rest, ok := strings.Cut(chunk, "\x1d")
	if !ok {
		return nil, false
	}
	summary, trailers, parsed := parseCommitMetadata(meta)
	if !parsed {
		return nil, false
	}

	files := parseRawAndNumstatZ(rest)
	var totalAdd, totalDel int
	for _, f := range files {
		totalAdd += f.Additions
		totalDel += f.Deletions
	}
	summary.FilesChanged = len(files)
	summary.Additions = totalAdd
	summary.Deletions = totalDel

	return &CommitDetail{
		Summary:    summary,
		Trailers:   trailers,
		Files:      files,
		TotalFiles: len(files),
		TotalAdd:   totalAdd,
		TotalDel:   totalDel,
	}, true
}

func parseCommitMetadata(meta string) (CommitSummary, []string, bool) {
	fields := strings.Split(meta, "\x1f")
	if len(fields) < 12 {
		return CommitSummary{}, nil, false
	}

	var parents []string
	if trimmed := strings.TrimSpace(fields[8]); trimmed != "" {
		parents = strings.Fields(trimmed)
	}

	summary := CommitSummary{
		Hash:          strings.TrimSpace(fields[0]),
		ShortHash:     strings.TrimSpace(fields[1]),
		AuthorName:    fields[2],
		AuthorEmail:   fields[3],
		AuthorDate:    strings.TrimSpace(fields[4]),
		AuthorRel:     strings.TrimSpace(fields[5]),
		CommitterName: fields[6],
		CommitterRel:  strings.TrimSpace(fields[7]),
		Parents:       parents,
		Refs:          parseDecorations(fields[9]),
		Subject:       strings.TrimRight(fields[10], "\r\n"),
		Body:          strings.TrimRight(fields[11], "\r\n"),
	}
	if summary.Hash == "" {
		return CommitSummary{}, nil, false
	}

	var trailers []string
	if len(fields) >= 13 {
		rawTrailers := strings.TrimSpace(fields[12])
		if rawTrailers != "" {
			for part := range strings.SplitSeq(rawTrailers, "\x1c") {
				t := strings.TrimSpace(part)
				if t != "" {
					trailers = append(trailers, t)
				}
			}
		}
	}

	return summary, trailers, true
}

func parseNumstatZ(raw string) []CommitFileStat {
	trimmed := strings.TrimPrefix(raw, "\x00")
	if trimmed == "" {
		return nil
	}
	tokens := strings.Split(trimmed, "\x00")
	stats := make([]CommitFileStat, 0, len(tokens))

	for i := 0; i < len(tokens); i++ {
		tok := strings.TrimLeft(tokens[i], "\r\n")
		if tok == "" {
			continue
		}
		stat, nextIdx, ok := consumeNumstatToken(tokens, i, tok)
		if ok {
			stats = append(stats, stat)
			i = nextIdx
		}
	}
	return stats
}

func parseRawAndNumstatZ(raw string) []CommitFileStat {
	trimmed := strings.TrimPrefix(raw, "\x00")
	if trimmed == "" {
		return nil
	}
	tokens := strings.Split(trimmed, "\x00")

	type rawEntry struct {
		status  string
		oldPath string
		path    string
	}
	var rawEntries []rawEntry
	var numstats []CommitFileStat

	for i := 0; i < len(tokens); i++ {
		tok := strings.TrimLeft(tokens[i], "\r\n")
		if tok == "" {
			continue
		}
		if strings.HasPrefix(tok, ":") {
			fields := strings.Fields(tok)
			if len(fields) < 5 {
				continue
			}
			rawStatus := fields[4]
			status := rawStatus[:1]
			if (status == "R" || status == "C") && i+2 < len(tokens) {
				oldPath := tokens[i+1]
				newPath := tokens[i+2]
				rawEntries = append(rawEntries, rawEntry{
					status:  status,
					oldPath: oldPath,
					path:    newPath,
				})
				i += 2
			} else if i+1 < len(tokens) {
				rawEntries = append(rawEntries, rawEntry{
					status: status,
					path:   tokens[i+1],
				})
				i++
			}
			continue
		}

		stat, nextIdx, ok := consumeNumstatToken(tokens, i, tok)
		if ok {
			numstats = append(numstats, stat)
			i = nextIdx
		}
	}

	if len(rawEntries) == 0 {
		return numstats
	}

	// Index numstats by (oldPath, path) for exact correlation with raw entries.
	type fileKey struct {
		oldPath string
		path    string
	}
	byKey := make(map[fileKey]CommitFileStat, len(numstats))
	for _, st := range numstats {
		byKey[fileKey{oldPath: st.OldPath, path: st.Path}] = st
	}

	files := make([]CommitFileStat, 0, len(rawEntries))
	for idx, r := range rawEntries {
		st, found := byKey[fileKey{oldPath: r.oldPath, path: r.path}]
		if !found && idx < len(numstats) && numstats[idx].Path == r.path {
			st = numstats[idx]
		}
		files = append(files, CommitFileStat{
			Path:      r.path,
			OldPath:   r.oldPath,
			Status:    r.status,
			Additions: st.Additions,
			Deletions: st.Deletions,
			IsBinary:  st.IsBinary,
		})
	}
	return files
}

func consumeNumstatToken(tokens []string, idx int, tok string) (CommitFileStat, int, bool) {
	parts := strings.SplitN(tok, "\t", 3)
	if len(parts) < 3 {
		return CommitFileStat{}, idx, false
	}

	addStr := strings.TrimSpace(parts[0])
	delStr := strings.TrimSpace(parts[1])
	pathPart := parts[2]

	var oldPath, path string
	nextIdx := idx
	if pathPart == "" {
		if idx+2 >= len(tokens) {
			return CommitFileStat{}, idx, false
		}
		oldPath = tokens[idx+1]
		path = tokens[idx+2]
		nextIdx = idx + 2
	} else {
		path = pathPart
	}

	st := CommitFileStat{
		Path:    path,
		OldPath: oldPath,
	}
	if addStr == "-" && delStr == "-" {
		st.IsBinary = true
	} else {
		if n, err := strconv.Atoi(addStr); err == nil {
			st.Additions = n
		}
		if n, err := strconv.Atoi(delStr); err == nil {
			st.Deletions = n
		}
	}
	return st, nextIdx, true
}

type repoRefState struct {
	localUpstreams map[string]string
	remoteRefs     map[string]struct{}
	trackedRefs    []string
}

func (e *GitEngine) readRepoRefState(ctx context.Context, info *LocalRepoInfo) (*repoRefState, error) {
	out, _, err := e.runGit(ctx, "", nil, nil,
		"-C", info.RootPath,
		"for-each-ref",
		"--format=%(refname)%1f%(refname:short)%1f%(upstream:short)",
		"refs/heads",
		"refs/remotes",
	)
	if err != nil {
		return nil, fmt.Errorf("listing repository refs: %w", err)
	}

	state := &repoRefState{
		localUpstreams: make(map[string]string),
		remoteRefs:     make(map[string]struct{}),
	}

	var localBranches []string
	for rawLine := range strings.SplitSeq(string(out), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\x1f")
		if len(fields) < 3 {
			continue
		}
		fullRef := strings.TrimSpace(fields[0])
		shortRef := strings.TrimSpace(fields[1])
		upstream := strings.TrimSpace(fields[2])

		switch {
		case strings.HasPrefix(fullRef, "refs/heads/"):
			branchName := strings.TrimPrefix(fullRef, "refs/heads/")
			localBranches = append(localBranches, branchName)
			state.localUpstreams[branchName] = upstream
		case strings.HasPrefix(fullRef, "refs/remotes/"):
			if shortRef == "HEAD" || strings.HasSuffix(fullRef, "/HEAD") {
				continue
			}
			state.remoteRefs[shortRef] = struct{}{}
		}
	}

	for _, branchName := range localBranches {
		if state.localUpstreams[branchName] == "" {
			fallback := "origin/" + branchName
			if _, ok := state.remoteRefs[fallback]; ok {
				state.localUpstreams[branchName] = fallback
			}
		}
		if state.localUpstreams[branchName] != "" {
			state.trackedRefs = append(state.trackedRefs, "refs/heads/"+branchName)
		}
	}

	return state, nil
}

func (e *GitEngine) populateCommitPushStates(ctx context.Context, info *LocalRepoInfo, commits []CommitSummary, allBranches bool) error {
	refs, err := e.readRepoRefState(ctx, info)
	if err != nil {
		return err
	}

	hasRemotes := len(refs.remoteRefs) > 0
	isDetached := info.CurrentBranch == "" || info.CurrentBranch == "HEAD"
	currentUpstream := ""
	if !isDetached {
		currentUpstream = refs.localUpstreams[info.CurrentBranch]
	}

	if !hasRemotes && currentUpstream == "" {
		for i := range commits {
			commits[i].PushStatus = PushLocalOnly
		}
		return nil
	}

	if !allBranches {
		if currentUpstream != "" {
			aheadSet, revErr := e.revListSet(ctx, info.RootPath, currentUpstream+"..HEAD")
			if revErr == nil {
				for i := range commits {
					commits[i].UpstreamRef = currentUpstream
					if aheadSet[commits[i].Hash] {
						commits[i].PushStatus = PushUnpushed
					} else {
						commits[i].PushStatus = PushSynced
					}
				}
				return nil
			}
			if !hasRemotes {
				for i := range commits {
					commits[i].PushStatus = PushLocalOnly
				}
				return nil
			}
		}

		// Detached HEAD or local branch with no upstream in a repo that has remotes.
		notOnRemote, revErr := e.revListSet(ctx, info.RootPath, "HEAD", "--not", "--remotes")
		if revErr != nil {
			return fmt.Errorf("checking remote reachability: %w", revErr)
		}
		for i := range commits {
			if notOnRemote[commits[i].Hash] {
				commits[i].PushStatus = PushLocalOnly
			} else {
				commits[i].PushStatus = PushSynced
			}
		}
		return nil
	}

	// AllBranches: classify commits in two batched rev-list queries.
	notOnRemote, err := e.revListSet(ctx, info.RootPath, "--all", "--not", "--remotes")
	if err != nil {
		return fmt.Errorf("checking remote reachability across branches: %w", err)
	}

	var unpushedTracked map[string]bool
	if len(refs.trackedRefs) > 0 {
		unpushedTracked, err = e.revListSetWithRefs(ctx, info.RootPath, refs.trackedRefs)
		if err != nil {
			return fmt.Errorf("checking tracked branch push state: %w", err)
		}
	}

	for i := range commits {
		c := &commits[i]
		c.UpstreamRef = upstreamFromDecorations(c.Refs, refs.localUpstreams, info.CurrentBranch, isDetached)
		switch {
		case !notOnRemote[c.Hash]:
			c.PushStatus = PushSynced
		case unpushedTracked[c.Hash]:
			c.PushStatus = PushUnpushed
		default:
			c.PushStatus = PushLocalOnly
		}
	}
	return nil
}

func upstreamFromDecorations(decorations []string, localUpstreams map[string]string, currentBranch string, isDetached bool) string {
	for _, ref := range decorations {
		name := strings.TrimSpace(ref)
		if after, ok := strings.CutPrefix(name, "HEAD -> "); ok {
			name = strings.TrimSpace(after)
		} else if name == "HEAD" && !isDetached {
			name = currentBranch
		}
		if up := localUpstreams[name]; up != "" {
			return up
		}
	}
	return ""
}

func (e *GitEngine) revListSet(ctx context.Context, rootPath string, revArgs ...string) (map[string]bool, error) {
	args := make([]string, 0, len(revArgs)+3)
	args = append(args, "-C", rootPath, "rev-list")
	args = append(args, revArgs...)
	out, _, err := e.runGit(ctx, "", nil, nil, args...)
	if err != nil {
		return nil, err
	}
	return parseSHAHashSet(string(out)), nil
}

func (e *GitEngine) revListSetWithRefs(ctx context.Context, rootPath string, refs []string) (map[string]bool, error) {
	if len(refs) <= 100 {
		args := make([]string, 0, len(refs)+5)
		args = append(args, "-C", rootPath, "rev-list")
		args = append(args, refs...)
		args = append(args, "--not", "--remotes")
		out, _, err := e.runGit(ctx, "", nil, nil, args...)
		if err != nil {
			return nil, err
		}
		return parseSHAHashSet(string(out)), nil
	}

	// Pass large ref lists via stdin to stay well within OS command-line limits.
	stdin := []byte(strings.Join(refs, "\n") + "\n")
	out, _, err := e.runGit(ctx, "", stdin, nil, "-C", rootPath, "rev-list", "--stdin", "--not", "--remotes")
	if err != nil {
		return nil, err
	}
	return parseSHAHashSet(string(out)), nil
}

func parseSHAHashSet(output string) map[string]bool {
	set := make(map[string]bool)
	for line := range strings.SplitSeq(output, "\n") {
		sha := strings.TrimSpace(line)
		if sha != "" {
			set[sha] = true
		}
	}
	return set
}

type containingBranchesResult struct {
	displayNames  []string
	localBranches []string
	remoteRefs    []string
}

func (e *GitEngine) listContainingBranches(ctx context.Context, rootPath, sha string) (containingBranchesResult, error) {
	out, _, err := e.runGit(ctx, "", nil, nil,
		"-C", rootPath,
		"branch",
		"-a",
		"--contains",
		sha,
		"--format=%(refname)",
	)
	if err != nil {
		return containingBranchesResult{}, fmt.Errorf("listing branches containing %s: %w", sha, err)
	}

	var res containingBranchesResult
	for rawLine := range strings.SplitSeq(string(out), "\n") {
		ref := strings.TrimSpace(rawLine)
		if ref == "" {
			continue
		}
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			name := strings.TrimPrefix(ref, "refs/heads/")
			res.localBranches = append(res.localBranches, name)
			res.displayNames = append(res.displayNames, name)
		case strings.HasPrefix(ref, "refs/remotes/"):
			if strings.HasSuffix(ref, "/HEAD") {
				continue
			}
			name := strings.TrimPrefix(ref, "refs/remotes/")
			res.remoteRefs = append(res.remoteRefs, name)
			res.displayNames = append(res.displayNames, name)
		}
	}
	return res, nil
}

func classifySingleCommitPushState(info *LocalRepoInfo, refs *repoRefState, contained containingBranchesResult) (PushState, string) {
	isDetached := info.CurrentBranch == "" || info.CurrentBranch == "HEAD"
	currentUpstream := ""
	if !isDetached {
		currentUpstream = refs.localUpstreams[info.CurrentBranch]
	}

	hasRemotes := len(refs.remoteRefs) > 0
	if !hasRemotes && currentUpstream == "" {
		return PushLocalOnly, ""
	}

	if len(contained.remoteRefs) > 0 {
		upstream := currentUpstream
		if upstream == "" || !slices.Contains(contained.localBranches, info.CurrentBranch) {
			upstream = contained.remoteRefs[0]
		}
		return PushSynced, upstream
	}

	if !isDetached && currentUpstream != "" && slices.Contains(contained.localBranches, info.CurrentBranch) {
		return PushUnpushed, currentUpstream
	}

	for _, br := range contained.localBranches {
		if up := refs.localUpstreams[br]; up != "" {
			return PushUnpushed, up
		}
	}

	return PushLocalOnly, ""
}
