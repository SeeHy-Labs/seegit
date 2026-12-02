package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

const (
	lfsPointerHeader   = "version https://git-lfs.github.com/spec/v1"
	maxLFSPointerBytes = 1024
)

// GitEngine implements Engine using the system git CLI via os/exec.
type GitEngine struct {
	opts Options
}

// Compile-time check that *GitEngine satisfies Engine.
var _ Engine = (*GitEngine)(nil)

// New returns a new GitEngine configured with opts.
func New(opts Options) *GitEngine {
	return &GitEngine{opts: opts}
}

// WithFetchOptions returns a shallow copy of GitEngine with the requested
// per-fetch flags enabled (preserving any flags already configured on e).
func (e *GitEngine) WithFetchOptions(force, stripPrefix, dryRun bool) Engine {
	opts := e.opts
	opts.Force = opts.Force || force
	opts.StripPrefix = opts.StripPrefix || stripPrefix
	opts.DryRun = opts.DryRun || dryRun
	return &GitEngine{opts: opts}
}

// Tree fetches the repository's file tree without downloading file blobs.
func (e *GitEngine) Tree(ctx context.Context, src Source) (*Tree, error) {
	normURL, err := security.NormalizeURL(src.URL, e.opts.AllowFileProtocol)
	if err != nil {
		return nil, err
	}
	if src.Ref != "" {
		if err := security.ValidateRef(src.Ref); err != nil {
			return nil, err
		}
	}

	if !e.opts.NoCache {
		repoDir, _, _, _, release, err := e.prepareCachedRepo(ctx, normURL, src.Ref)
		if err != nil {
			return nil, err
		}
		defer release()

		entries, err := e.lsTree(ctx, repoDir)
		if err != nil {
			return nil, err
		}
		return &Tree{Entries: entries}, nil
	}

	tmpDir, err := createPrivateTempDir("seegit-tree-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	if _, _, _, err := e.cloneBlobless(ctx, tmpDir, normURL, src.Ref); err != nil {
		return nil, err
	}

	entries, err := e.lsTree(ctx, tmpDir)
	if err != nil {
		return nil, err
	}
	return &Tree{Entries: entries}, nil
}

// Fetch retrieves the selected paths from src and writes them to dir according to mode.
func (e *GitEngine) Fetch(ctx context.Context, src Source, sel selection.Selection, dir string, mode Mode, progress func(Event)) (*Result, error) {
	emit := func(stage string, pct float64, msg string) {
		if progress != nil {
			progress(Event{Stage: stage, Percent: pct, Message: msg})
		}
	}

	if sel.IsEmpty() {
		return nil, ErrEmptySelection
	}
	if !e.opts.DryRun && strings.TrimSpace(dir) == "" {
		return nil, errors.New("output directory must not be empty")
	}

	normURL, err := security.NormalizeURL(src.URL, e.opts.AllowFileProtocol)
	if err != nil {
		return nil, err
	}
	if src.Ref != "" {
		if err := security.ValidateRef(src.Ref); err != nil {
			return nil, err
		}
	}

	if !e.opts.DryRun {
		if err := checkOutputDir(dir, e.opts.Force); err != nil {
			return nil, err
		}
	}

	res := &Result{
		OutputDir: dir,
	}

	// Only Export mode (and DryRun, which only inspects the tree) may reuse the
	// local blobless clone cache. SparseClone (--clone) always clones into a
	// fresh private temp directory so the resulting .git directory is completely
	// self-contained and independent of the cache (never using --shared/alternates).
	useCache := !e.opts.NoCache && (mode == Export || e.opts.DryRun)

	var (
		workDir       string
		detached      bool
		authEnv       []string
		cloneWarnings []string
		keepTmp       bool
	)

	if useCache {
		emit("clone", -1, "preparing cached repository metadata")
		var release func()
		workDir, detached, authEnv, cloneWarnings, release, err = e.prepareCachedRepo(ctx, normURL, src.Ref)
		if err != nil {
			return nil, err
		}
		defer release()
		if err := resetCachedWorktree(workDir); err != nil {
			return nil, fmt.Errorf("resetting cached worktree: %w", err)
		}
		defer func() {
			_ = resetCachedWorktree(workDir)
		}()
	} else {
		tmpDir, err := createPrivateTempDir("seegit-fetch-*")
		if err != nil {
			return nil, err
		}
		defer func() {
			if !keepTmp {
				_ = os.RemoveAll(tmpDir)
			}
		}()

		emit("clone", -1, "cloning repository metadata")
		detached, authEnv, cloneWarnings, err = e.cloneBlobless(ctx, tmpDir, normURL, src.Ref)
		if err != nil {
			return nil, err
		}
		workDir = tmpDir
	}
	res.Warnings = append(res.Warnings, cloneWarnings...)

	emit("tree", -1, "inspecting repository tree")
	entries, err := e.lsTree(ctx, workDir)
	if err != nil {
		return nil, err
	}

	// Collect selected entries and warn on any selected submodules (160000).
	selectedEntries := make([]Entry, 0, len(entries))
	selectedPaths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !sel.Matches(entry.Path) {
			continue
		}
		if entry.Kind == KindSubmodule {
			res.Warnings = append(res.Warnings, fmt.Sprintf("submodule %q was not fetched", entry.Path))
			continue
		}
		selectedEntries = append(selectedEntries, entry)
		selectedPaths = append(selectedPaths, entry.Path)
	}

	if clashes := DetectCaseClashes(selectedPaths); len(clashes) > 0 {
		res.Warnings = append(res.Warnings, FormatCaseClashWarnings(clashes)...)
	}

	res.MatchedPaths = selectedPaths
	cone, patterns := sel.SparsePatterns()
	res.ConeMode = cone

	if e.opts.DryRun {
		res.FilesCopied = len(selectedEntries)
		if mode == SparseClone && cone {
			res.Warnings = append(res.Warnings, "sparse-clone in cone mode also includes root-level repository files in the working tree")
		}
		return res, nil
	}

	emit("checkout", -1, "configuring sparse checkout")

	sparseArgs := []string{"sparse-checkout", "set"}
	if !cone {
		sparseArgs = append(sparseArgs, "--no-cone")
	}
	sparseArgs = append(sparseArgs, "--stdin")

	stdinPayload := []byte(strings.Join(patterns, "\n") + "\n")
	if _, _, err := e.runGit(ctx, workDir, stdinPayload, mergeEnv([]string{"GIT_LFS_SKIP_SMUDGE=1"}, authEnv), sparseArgs...); err != nil {
		return nil, err
	}

	checkoutArgs := []string{"checkout"}
	if detached {
		checkoutArgs = append(checkoutArgs, "--force", "HEAD")
	}
	_, _, usedAuth, err := e.runGitWithOptionalAuth(ctx, normURL, workDir, nil, []string{"GIT_LFS_SKIP_SMUDGE=1"}, authEnv, checkoutArgs...)
	if err != nil {
		return nil, err
	}
	if len(usedAuth) > 0 {
		authEnv = usedAuth
	}

	emit("lfs", -1, "checking for Git LFS pointers")
	lfsDetected, err := detectLFSPointers(workDir, selectedEntries)
	if err != nil {
		return nil, err
	}
	res.LFSDetected = lfsDetected
	if lfsDetected {
		if _, _, lfsCheckErr := e.runGitRaw(ctx, "lfs", "version"); lfsCheckErr == nil {
			emit("lfs", -1, "pulling Git LFS objects")
			if _, _, _, pullErr := e.runGitWithOptionalAuth(ctx, normURL, workDir, nil, nil, authEnv, "lfs", "pull"); pullErr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("Git LFS pull failed (pointer files kept): %s", security.RedactSecrets(pullErr.Error())))
			} else {
				res.LFSPulled = true
			}
		} else {
			res.Warnings = append(res.Warnings, "Git LFS pointers detected in selected files, but git-lfs is not installed; pointer files were kept as-is")
		}
	}

	switch mode {
	case Export:
		emit("copy", 0, "exporting selected files")
		var stripPrefix string
		if e.opts.StripPrefix {
			stripPrefix = ComputeCommonPrefix(sel.Paths)
		}
		copied, copyWarnings, err := exportSelected(workDir, dir, selectedEntries, stripPrefix)
		if err != nil {
			return nil, err
		}
		res.FilesCopied = copied
		res.Warnings = append(res.Warnings, copyWarnings...)
		emit("copy", 100, "export complete")

	case SparseClone:
		emit("copy", 0, "finalizing sparse clone")
		filesCount, err := countWorkingTreeFiles(workDir)
		if err != nil {
			return nil, err
		}
		moved, err := deliverSparseClone(workDir, dir)
		if err != nil {
			return nil, err
		}
		if moved {
			keepTmp = true
		}
		res.FilesCopied = filesCount
		emit("copy", 100, "sparse clone complete")

	default:
		return nil, fmt.Errorf("unsupported fetch mode: %v", mode)
	}

	return res, nil
}

func (e *GitEngine) runGitWithOptionalAuth(ctx context.Context, normURL, dir string, stdin []byte, baseEnv, knownAuthEnv []string, args ...string) ([]byte, []byte, []string, error) {
	if len(knownAuthEnv) > 0 {
		out, errOut, err := e.runGit(ctx, dir, stdin, mergeEnv(baseEnv, knownAuthEnv), args...)
		return out, errOut, knownAuthEnv, err
	}
	return e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		return e.runGit(ctx, dir, stdin, mergeEnv(baseEnv, env), args...)
	})
}

func createPrivateTempDir(pattern string) (string, error) {
	dir, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("creating temp directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("securing temp directory permissions: %w", err)
	}
	return dir, nil
}

func checkOutputDir(dir string, force bool) error {
	fi, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspecting output directory: %w", err)
	}
	if !fi.IsDir() {
		if !force {
			return fmt.Errorf("%w: %s is a file", ErrOutputConflict, dir)
		}
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reading output directory: %w", err)
	}
	if len(entries) > 0 && !force {
		return fmt.Errorf("%w: %s", ErrOutputConflict, dir)
	}
	return nil
}

// cloneBlobless clones normURL at ref into tmpDir without checking out blobs.
// It returns detached=true when HEAD was populated via commit SHA fetch, and
// authEnv when ephemeral fallback credentials were required.
func (e *GitEngine) cloneBlobless(ctx context.Context, tmpDir, normURL, ref string) (detached bool, authEnv []string, warnings []string, err error) {
	if isFullHexSHA(ref) {
		usedAuth, w, err := e.fetchCommitSHA(ctx, tmpDir, normURL, ref)
		return true, usedAuth, w, err
	}

	cloneArgs := []string{"clone", "--filter=blob:none", "--no-checkout", "--depth=1"}
	if ref != "" {
		cloneArgs = append(cloneArgs, "--branch", ref)
	}
	cloneArgs = append(cloneArgs, "--", normURL, tmpDir)

	_, stderr, usedAuth, err := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		if len(env) > 0 {
			_ = clearDirIfExists(tmpDir)
		}
		return e.runGit(ctx, "", nil, env, cloneArgs...)
	})
	if err == nil {
		return false, usedAuth, nil, nil
	}

	stderrStr := string(stderr)
	if isPartialCloneUnsupported(stderrStr) {
		if cleanErr := clearDirIfExists(tmpDir); cleanErr != nil {
			return false, nil, nil, cleanErr
		}
		fallbackArgs := []string{"clone", "--no-checkout", "--depth=1"}
		if ref != "" {
			fallbackArgs = append(fallbackArgs, "--branch", ref)
		}
		fallbackArgs = append(fallbackArgs, "--", normURL, tmpDir)
		_, _, fbAuth, fbErr := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
			if len(env) > 0 {
				_ = clearDirIfExists(tmpDir)
			}
			return e.runGit(ctx, "", nil, env, fallbackArgs...)
		})
		if fbErr != nil {
			return false, nil, nil, fbErr
		}
		warnings = append(warnings, "remote server does not support partial clone (--filter=blob:none); fell back to plain shallow clone")
		return false, fbAuth, warnings, nil
	}

	// If ref looks like an abbreviated commit SHA and --branch failed because no branch/tag matched,
	// try fetching it as a commit SHA.
	if isShortHexSHA(ref) && strings.Contains(strings.ToLower(stderrStr), "not found") {
		if cleanErr := clearDirIfExists(tmpDir); cleanErr != nil {
			return false, nil, nil, cleanErr
		}
		shaAuth, w, shaErr := e.fetchCommitSHA(ctx, tmpDir, normURL, ref)
		if shaErr == nil {
			return true, shaAuth, w, nil
		}
		return true, shaAuth, w, shaErr
	}

	return false, nil, nil, err
}

func (e *GitEngine) fetchCommitSHA(ctx context.Context, tmpDir, normURL, sha string) ([]string, []string, error) {
	if _, _, err := e.runGit(ctx, "", nil, nil, "init", tmpDir); err != nil {
		return nil, nil, err
	}
	if _, _, err := e.runGit(ctx, tmpDir, nil, nil, "remote", "add", "origin", "--", normURL); err != nil {
		return nil, nil, err
	}

	var warnings []string
	_, stderr, usedAuth, err := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		return e.runGit(ctx, tmpDir, nil, env, "fetch", "--depth=1", "--filter=blob:none", "origin", sha)
	})
	if err != nil {
		if isPartialCloneUnsupported(string(stderr)) {
			_, _, fbAuth, fbErr := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
				return e.runGit(ctx, tmpDir, nil, env, "fetch", "--depth=1", "origin", sha)
			})
			if fbErr != nil {
				return nil, nil, fbErr
			}
			usedAuth = fbAuth
			warnings = append(warnings, "remote server does not support partial clone (--filter=blob:none); fell back to plain shallow fetch")
		} else {
			return nil, nil, err
		}
	}

	if _, _, err := e.runGit(ctx, tmpDir, nil, nil, "update-ref", "--no-deref", "HEAD", "FETCH_HEAD"); err != nil {
		return usedAuth, warnings, err
	}
	return usedAuth, warnings, nil
}

func (e *GitEngine) lsTree(ctx context.Context, repoDir string) ([]Entry, error) {
	// Never pass -l on a blobless clone (it triggers blob downloads).
	out, _, err := e.runGit(ctx, repoDir, nil, nil, "ls-tree", "-r", "-z", "HEAD")
	if err != nil {
		return nil, err
	}
	return parseLsTree(out)
}

func parseLsTree(data []byte) ([]Entry, error) {
	if len(data) == 0 {
		return nil, nil
	}
	records := bytes.Split(data, []byte{0})
	entries := make([]Entry, 0, len(records))
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		tabIdx := bytes.IndexByte(rec, '\t')
		if tabIdx < 0 {
			return nil, fmt.Errorf("malformed ls-tree record: %q", string(rec))
		}
		meta := strings.Fields(string(rec[:tabIdx]))
		if len(meta) < 3 {
			return nil, fmt.Errorf("malformed ls-tree metadata: %q", string(rec[:tabIdx]))
		}
		mode := meta[0]
		objType := meta[1]
		path := string(rec[tabIdx+1:])

		entry := Entry{
			Path: path,
			Mode: mode,
		}
		switch {
		case mode == "120000":
			entry.Kind = KindSymlink
		case mode == "160000" || objType == "commit":
			entry.Kind = KindSubmodule
		case mode == "040000" || objType == "tree":
			entry.Kind = KindDir
		case mode == "100755":
			entry.Kind = KindFile
			entry.Executable = true
		default:
			entry.Kind = KindFile
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func isFullHexSHA(s string) bool {
	return (len(s) == 40 || len(s) == 64) && isAllHex(s)
}

func isShortHexSHA(s string) bool {
	return len(s) >= 7 && len(s) < 40 && isAllHex(s)
}

func isAllHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func isPartialCloneUnsupported(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "filtering not recognized") ||
		strings.Contains(lower, "uploadpack.allowfilter") ||
		strings.Contains(lower, "invalid filter") ||
		(strings.Contains(lower, "filter") && strings.Contains(lower, "does not support")) ||
		(strings.Contains(lower, "partial clone") && strings.Contains(lower, "not supported"))
}

func clearDirIfExists(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func detectLFSPointers(repoDir string, selected []Entry) (bool, error) {
	for _, entry := range selected {
		if entry.Kind != KindFile {
			continue
		}
		cleanRel, err := security.ValidateRepoPath(entry.Path)
		if err != nil {
			return false, err
		}
		fullPath, err := security.SafeJoin(repoDir, cleanRel)
		if err != nil {
			return false, err
		}
		ok, err := isLFSPointerFile(fullPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func isLFSPointerFile(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	if fi.Size() <= 0 || fi.Size() >= maxLFSPointerBytes {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return bytes.HasPrefix(data, []byte(lfsPointerHeader)), nil
}

type exportedSymlink struct {
	relPath string
	dstPath string
	target  string
}

func exportSelected(tmpDir, outDir string, selected []Entry, stripPrefix string) (int, []string, error) {
	if fi, err := os.Stat(outDir); err == nil && !fi.IsDir() {
		if err := os.Remove(outDir); err != nil {
			return 0, nil, fmt.Errorf("removing conflicting output file: %w", err)
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return 0, nil, fmt.Errorf("creating output directory: %w", err)
	}

	absOutDir, err := filepath.Abs(outDir)
	if err != nil {
		return 0, nil, fmt.Errorf("resolving output directory: %w", err)
	}

	copied := 0
	var warnings []string
	var symlinks []exportedSymlink

	for _, entry := range selected {
		if entry.Kind == KindDir || entry.Kind == KindSubmodule {
			continue
		}

		cleanRel, err := security.ValidateRepoPath(entry.Path)
		if err != nil {
			return copied, warnings, err
		}
		srcPath, err := security.SafeJoin(tmpDir, cleanRel)
		if err != nil {
			return copied, warnings, err
		}

		dstRel := cleanRel
		if stripPrefix != "" && strings.HasPrefix(dstRel, stripPrefix) {
			if stripped := strings.TrimPrefix(dstRel, stripPrefix); stripped != "" {
				dstRel = stripped
			}
		}
		dstPath, err := security.SafeJoin(absOutDir, dstRel)
		if err != nil {
			return copied, warnings, err
		}

		fi, err := os.Lstat(srcPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("selected path %q was not present in checkout", cleanRel))
				continue
			}
			return copied, warnings, err
		}

		if entry.Kind == KindSymlink || fi.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(srcPath)
			if err != nil {
				return copied, warnings, fmt.Errorf("reading symlink %q: %w", cleanRel, err)
			}
			escapes, err := security.ValidateSymlinkTarget(absOutDir, dstPath, target)
			if err != nil {
				return copied, warnings, fmt.Errorf("validating symlink %q: %w", cleanRel, err)
			}
			if escapes {
				return copied, warnings, fmt.Errorf("%w: %s -> %s", ErrSymlinkEscape, cleanRel, target)
			}

			if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
				return copied, warnings, err
			}
			_ = os.Remove(dstPath)
			if err := os.Symlink(target, dstPath); err != nil {
				return copied, warnings, fmt.Errorf("creating symlink %q: %w", cleanRel, err)
			}
			symlinks = append(symlinks, exportedSymlink{
				relPath: cleanRel,
				dstPath: dstPath,
				target:  target,
			})
			copied++
			continue
		}

		if !fi.Mode().IsRegular() {
			continue
		}

		mode := fs.FileMode(0o644)
		if entry.Executable || fi.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := copyFile(srcPath, dstPath, mode); err != nil {
			return copied, warnings, err
		}
		copied++
	}

	// Check for dangling symlinks after all selected files have been exported.
	for _, sl := range symlinks {
		resolved := sl.target
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Clean(filepath.Join(filepath.Dir(sl.dstPath), sl.target))
		}
		if _, err := os.Lstat(resolved); errors.Is(err, os.ErrNotExist) {
			warnings = append(warnings, fmt.Sprintf("dangling symlink %q -> %q (target not in selection)", sl.relPath, sl.target))
		}
	}

	return copied, warnings, nil
}

func copyFile(src, dst string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// Remove any existing symlink or read-only file before creating destination.
	_ = os.Remove(dst)

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func countWorkingTreeFiles(repoDir string) (int, error) {
	count := 0
	err := filepath.WalkDir(repoDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" && filepath.Dir(path) == repoDir {
				return filepath.SkipDir
			}
			return nil
		}
		count++
		return nil
	})
	return count, err
}

// deliverSparseClone moves tmpDir to outDir, falling back to a recursive copy across filesystems.
// It returns moved=true if tmpDir was renamed into place.
func deliverSparseClone(tmpDir, outDir string) (moved bool, err error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return false, err
	}
	if _, err := os.Lstat(absOut); err == nil {
		if err := os.RemoveAll(absOut); err != nil {
			return false, fmt.Errorf("clearing output directory: %w", err)
		}
	}

	if err := os.Rename(tmpDir, absOut); err == nil {
		// Restore standard directory permissions on the user-facing clone directory.
		_ = os.Chmod(absOut, 0o755)
		return true, nil
	}

	// Cross-device rename fallback: copy full tree including .git.
	if err := copyDirRecursive(tmpDir, absOut); err != nil {
		return false, err
	}
	return false, nil
}

func copyDirRecursive(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		dst := dstRoot
		if rel != "." {
			dst = filepath.Join(dstRoot, rel)
		}

		info, err := os.Lstat(path)
		if err != nil {
			return err
		}

		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			return os.Symlink(target, dst)

		case info.IsDir():
			perm := info.Mode().Perm()
			if rel == "." {
				perm = 0o755
			}
			return os.MkdirAll(dst, perm)

		case info.Mode().IsRegular():
			return copyFile(path, dst, info.Mode().Perm())

		default:
			return nil
		}
	})
}
