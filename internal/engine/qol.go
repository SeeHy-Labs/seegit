package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const defaultPeekMaxBytes = 64 * 1024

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
// the working tree. It defaults maxBytes to 64 KiB when maxBytes <= 0.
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
	cleanPath, err := security.ValidateRepoPath(repoPath)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(cleanPath, "/") {
		return nil, fmt.Errorf("cannot peek directory path %q", cleanPath)
	}

	if maxBytes <= 0 {
		maxBytes = defaultPeekMaxBytes
	}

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

	return &PeekResult{
		Path:      cleanPath,
		Content:   data,
		IsBinary:  bytes.IndexByte(data, 0) >= 0,
		Truncated: truncated,
	}, nil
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
