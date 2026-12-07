package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	defaultPeekMaxBytes = 64 * 1024
	// DefaultImagePeekMaxBytes is the default byte limit when peeking image files (2 MiB).
	DefaultImagePeekMaxBytes = 2 << 20
	// MaxPeekBytes is the hard upper bound for file peek byte limits (4 MiB).
	MaxPeekBytes = 4 << 20
)

// IsImagePath reports whether repoPath has a supported image file extension
// (case-insensitive: .png, .jpg, .jpeg, .gif, .webp, .bmp, .svg).
func IsImagePath(repoPath string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(repoPath))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg":
		return true
	default:
		return false
	}
}

func normalizePeekMaxBytes(maxBytes int) int {
	if maxBytes <= 0 {
		return defaultPeekMaxBytes
	}
	if maxBytes > MaxPeekBytes {
		return MaxPeekBytes
	}
	return maxBytes
}

func validatePeekPath(repoPath string) (string, error) {
	cleanPath, err := security.ValidateRepoPath(repoPath)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(cleanPath, "/") {
		return "", fmt.Errorf("cannot peek directory path %q", cleanPath)
	}
	return cleanPath, nil
}

func newPeekResult(cleanPath string, data []byte, truncated bool) *PeekResult {
	return &PeekResult{
		Path:      cleanPath,
		Content:   data,
		IsBinary:  bytes.IndexByte(data, 0) >= 0,
		Truncated: truncated,
	}
}

// ListRefs queries the remote repository for branch and tag names using
// `git ls-remote --heads --tags`, returning a deduplicated, deterministically
// sorted list (branches alphabetically first, followed by tags alphabetically).
func (e *GitEngine) ListRefs(ctx context.Context, rawURL string) ([]string, error) {
	normURL, err := security.NormalizeURL(rawURL, e.opts.AllowFileProtocol)
	if err != nil {
		return nil, err
	}

	out, _, _, err := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		return e.runGit(ctx, "", nil, env, "ls-remote", "--heads", "--tags", "--", normURL)
	})
	if err != nil {
		return nil, err
	}

	return parseLsRemoteRefs(out), nil
}

func parseLsRemoteRefs(output []byte) []string {
	var branches []string
	var tags []string

	for line := range strings.SplitSeq(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		_, refName, ok := strings.Cut(line, "\t")
		if !ok {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			refName = fields[1]
		}
		if strings.HasSuffix(refName, "^{}") {
			continue
		}
		if name, ok := strings.CutPrefix(refName, "refs/heads/"); ok && name != "" {
			branches = append(branches, name)
		} else if name, ok := strings.CutPrefix(refName, "refs/tags/"); ok && name != "" {
			tags = append(tags, name)
		}
	}

	slices.Sort(branches)
	slices.Sort(tags)

	seen := make(map[string]struct{}, len(branches)+len(tags))
	refs := make([]string, 0, len(branches)+len(tags))
	for _, b := range branches {
		if _, dup := seen[b]; dup {
			continue
		}
		seen[b] = struct{}{}
		refs = append(refs, b)
	}
	for _, t := range tags {
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		refs = append(refs, t)
	}
	return refs
}

// PeekFile reads up to maxBytes of a single file from src without checking out
// the working tree. It defaults maxBytes to 64 KiB when maxBytes <= 0 and caps
// values above MaxPeekBytes.
func (e *GitEngine) PeekFile(ctx context.Context, src Source, repoPath string, maxBytes int) (*PeekResult, error) {
	normURL, err := security.NormalizeURL(src.URL, e.opts.AllowFileProtocol)
	if err != nil {
		return nil, err
	}
	if src.Ref != "" {
		if err := security.ValidateRef(src.Ref); err != nil {
			return nil, err
		}
	}
	cleanPath, err := validatePeekPath(repoPath)
	if err != nil {
		return nil, err
	}
	maxBytes = normalizePeekMaxBytes(maxBytes)

	var (
		repoDir string
		authEnv []string
	)

	if !e.opts.NoCache {
		var release func()
		repoDir, _, authEnv, _, release, err = e.prepareCachedRepoWarm(ctx, normURL, src.Ref)
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		tmpDir, err := createPrivateTempDir("seegit-peek-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmpDir)

		_, authEnv, _, err = e.cloneBlobless(ctx, tmpDir, normURL, src.Ref)
		if err != nil {
			return nil, err
		}
		repoDir = tmpDir
	}

	data, truncated, err := e.runGitShowLimited(ctx, normURL, repoDir, authEnv, maxBytes, "show", "HEAD:"+cleanPath)
	if err != nil {
		return nil, err
	}

	return newPeekResult(cleanPath, data, truncated), nil
}

// PeekLocalFile reads up to maxBytes of a file from a local Git repository at
// repoDir. When ref is non-empty, it reads the blob at ref via `git show`; when
// ref is empty, it reads the working-tree file while verifying symlink
// containment inside repoDir.
func (e *GitEngine) PeekLocalFile(ctx context.Context, repoDir, ref, repoPath string, maxBytes int) (*PeekResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(repoDir) == "" {
		return nil, errors.New("repository directory must not be empty")
	}
	cleanPath, err := validatePeekPath(repoPath)
	if err != nil {
		return nil, err
	}
	maxBytes = normalizePeekMaxBytes(maxBytes)

	if strings.TrimSpace(ref) != "" {
		if err := security.ValidateRef(ref); err != nil {
			return nil, err
		}
		data, truncated, _, err := e.runGitStreamingLimited(ctx, repoDir, nil, maxBytes, "show", ref+":"+cleanPath)
		if err != nil {
			return nil, err
		}
		return newPeekResult(cleanPath, data, truncated), nil
	}

	return peekWorkingTreeFile(repoDir, cleanPath, maxBytes)
}

func peekWorkingTreeFile(repoDir, cleanPath string, maxBytes int) (*PeekResult, error) {
	absRoot, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, fmt.Errorf("resolve repository directory: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve repository directory: %w", err)
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil {
		return nil, fmt.Errorf("stat repository directory: %w", err)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("repository path %q is not a directory", repoDir)
	}

	targetPath := filepath.Join(resolvedRoot, filepath.FromSlash(cleanPath))
	resolvedTarget, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return nil, fmt.Errorf("resolve local file %q: %w", cleanPath, err)
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%w: %s", ErrSymlinkEscape, cleanPath)
	}

	fi, err := os.Stat(resolvedTarget)
	if err != nil {
		return nil, fmt.Errorf("stat local file %q: %w", cleanPath, err)
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("cannot peek directory path %q", cleanPath)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot peek non-regular file %q", cleanPath)
	}

	f, err := os.Open(resolvedTarget)
	if err != nil {
		return nil, fmt.Errorf("open local file %q: %w", cleanPath, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("reading local file %q: %w", cleanPath, err)
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	return newPeekResult(cleanPath, data, truncated), nil
}

func (e *GitEngine) runGitShowLimited(ctx context.Context, normURL, repoDir string, knownAuthEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	if len(knownAuthEnv) > 0 {
		data, truncated, _, err := e.runGitStreamingLimited(ctx, repoDir, knownAuthEnv, maxBytes, args...)
		return data, truncated, err
	}

	var truncated bool
	data, _, _, err := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		var stderr []byte
		var runErr error
		var out []byte
		out, truncated, stderr, runErr = e.runGitStreamingLimited(ctx, repoDir, env, maxBytes, args...)
		return out, stderr, runErr
	})
	return data, truncated, err
}

func (e *GitEngine) runGitStreamingLimited(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, []byte, error) {
	bin := e.gitBinary()
	fullArgs := make([]string, 0, len(args)+4)
	fullArgs = append(fullArgs,
		"-c", "core.hooksPath="+nullDevice(),
		"-c", "core.longpaths=true",
	)
	fullArgs = append(fullArgs, args...)

	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = buildGitEnv(e.opts, extraEnv)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, nil, fmt.Errorf("creating git stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, false, nil, classifyGitError(err, stderr.String(), args)
	}

	limit := int64(maxBytes) + 1
	data, readErr := io.ReadAll(io.LimitReader(stdout, limit))
	if len(data) > maxBytes {
		data = data[:maxBytes]
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return data, true, stderr.Bytes(), nil
	}

	waitErr := cmd.Wait()
	if readErr != nil {
		return data, false, stderr.Bytes(), fmt.Errorf("reading git stdout: %w", readErr)
	}
	if waitErr != nil {
		return data, false, stderr.Bytes(), classifyGitError(waitErr, stderr.String(), args)
	}
	return data, false, stderr.Bytes(), nil
}

// ComputeCommonPrefix returns the longest common parent directory prefix
// (with trailing "/") shared by all selected paths, or "" if they share none.
//
// Examples:
//   - ["demos/landing-demo/"]            -> "demos/landing-demo/"
//   - ["demos/landing-demo/index.html"]  -> "demos/landing-demo/"
//   - ["demos/a/", "demos/b/"]           -> "demos/"
//   - ["a/x.go", "b/y.go"]               -> ""
//   - ["README.md"]                      -> ""
func ComputeCommonPrefix(selPaths []string) string {
	if len(selPaths) == 0 {
		return ""
	}

	var common []string
	for i, p := range selPaths {
		segs := parentDirSegments(p)
		if len(segs) == 0 {
			return ""
		}
		if i == 0 {
			common = segs
			continue
		}
		n := min(len(common), len(segs))
		match := 0
		for match < n && common[match] == segs[match] {
			match++
		}
		if match == 0 {
			return ""
		}
		common = common[:match]
	}

	if len(common) == 0 {
		return ""
	}
	return strings.Join(common, "/") + "/"
}

func parentDirSegments(p string) []string {
	if p == "" {
		return nil
	}
	if strings.HasSuffix(p, "/") {
		trimmed := strings.TrimSuffix(p, "/")
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "/")
	}
	idx := strings.LastIndexByte(p, '/')
	if idx <= 0 {
		return nil
	}
	return strings.Split(p[:idx], "/")
}
