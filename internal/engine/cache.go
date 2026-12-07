package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultCacheMaxBytes is the default maximum size of the blobless clone cache (1 GiB).
	DefaultCacheMaxBytes int64 = 1 << 30

	defaultLockStaleAfter    = 10 * time.Minute
	defaultLockRetryInterval = 25 * time.Millisecond
	warmCacheTTL             = 30 * time.Second
	cacheLastRefFileName     = ".seegit-last-ref"
)

func defaultCacheDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(xdg, "seegit", "repos"), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolving user cache directory: %w", err)
	}
	return filepath.Join(base, "seegit", "repos"), nil
}

func (e *GitEngine) resolveCacheDir() (string, error) {
	if custom := strings.TrimSpace(e.opts.CacheDir); custom != "" {
		return custom, nil
	}
	return defaultCacheDir()
}

func (e *GitEngine) cacheMaxBytes() int64 {
	if e.opts.CacheMaxBytes > 0 {
		return e.opts.CacheMaxBytes
	}
	return DefaultCacheMaxBytes
}

// cacheKey returns a deterministic SHA-256 hex key for a normalized repository URL.
func cacheKey(normURL string) string {
	sum := sha256.Sum256([]byte(normURL))
	return hex.EncodeToString(sum[:])
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating cache directory %q: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("securing cache directory permissions %q: %w", dir, err)
	}
	return nil
}

// acquireCacheLock creates lockPath exclusively using O_CREATE|O_EXCL so locking
// works identically across Linux, macOS, and Windows without cgo or platform syscalls.
// It recovers stale locks older than staleAfter and respects ctx cancellation.
func acquireCacheLock(ctx context.Context, lockPath string, staleAfter, retryInterval time.Duration) (func(), error) {
	if retryInterval <= 0 {
		retryInterval = defaultLockRetryInterval
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n" + time.Now().UTC().Format(time.RFC3339Nano) + "\n")
			_ = f.Close()
			return func() {
				_ = os.Remove(lockPath)
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("acquiring cache lock %q: %w", lockPath, err)
		}

		// Check if the existing lock is stale.
		if staleAfter > 0 {
			if fi, statErr := os.Stat(lockPath); statErr == nil {
				if time.Since(fi.ModTime()) > staleAfter {
					_ = os.Remove(lockPath)
					continue
				}
			}
		}

		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// prepareCachedRepo acquires the per-URL cache lock, populates or refreshes the cached
// blobless clone for normURL at ref, updates its mtime, and evicts oldest entries if
// the cache exceeds CacheMaxBytes. The caller MUST invoke release when done using repoDir.
func (e *GitEngine) prepareCachedRepo(ctx context.Context, normURL, ref string) (repoDir string, detached bool, authEnv []string, warnings []string, release func(), err error) {
	return e.prepareCachedRepoInternal(ctx, normURL, ref, false)
}

// prepareCachedRepoWarm behaves like prepareCachedRepo, except it allows skipping the
// remote fetch when the locked cached repository already has a warm local HEAD matching
// normURL+ref (either a locally available 40-char commit SHA or a recent refresh within warmCacheTTL).
func (e *GitEngine) prepareCachedRepoWarm(ctx context.Context, normURL, ref string) (repoDir string, detached bool, authEnv []string, warnings []string, release func(), err error) {
	return e.prepareCachedRepoInternal(ctx, normURL, ref, true)
}

func (e *GitEngine) prepareCachedRepoInternal(ctx context.Context, normURL, ref string, allowWarm bool) (repoDir string, detached bool, authEnv []string, warnings []string, release func(), err error) {
	cacheDir, err := e.resolveCacheDir()
	if err != nil {
		return "", false, nil, nil, nil, err
	}
	if err := ensurePrivateDir(cacheDir); err != nil {
		return "", false, nil, nil, nil, err
	}

	key := cacheKey(normURL)
	lockPath := filepath.Join(cacheDir, key+".lock")
	repoDir = filepath.Join(cacheDir, key)

	unlock, err := acquireCacheLock(ctx, lockPath, defaultLockStaleAfter, defaultLockRetryInterval)
	if err != nil {
		return "", false, nil, nil, nil, err
	}

	ok := false
	defer func() {
		if !ok {
			unlock()
		}
	}()

	if hasGitDir(repoDir) {
		if allowWarm && e.canUseWarmCache(ctx, repoDir, normURL, ref) {
			detached = true
		} else {
			// Cache hit: refresh target ref so cached branches are never stale.
			authEnv, warnings, err = e.refreshCachedRepo(ctx, repoDir, normURL, ref)
			if err != nil {
				_ = os.Remove(cacheLastRefPath(repoDir))
				return "", false, nil, nil, nil, err
			}
			detached = true
		}
	} else {
		// Cache miss (or incomplete directory): clone fresh into repoDir.
		if err := os.RemoveAll(repoDir); err != nil {
			return "", false, nil, nil, nil, fmt.Errorf("clearing stale cache entry: %w", err)
		}
		detached, authEnv, warnings, err = e.cloneBlobless(ctx, repoDir, normURL, ref)
		if err != nil {
			_ = os.RemoveAll(repoDir)
			return "", false, nil, nil, nil, err
		}
		_ = os.Chmod(repoDir, 0o700)
		_ = writeCacheLastRef(repoDir, normURL, ref)
	}

	// Touch mtime so eviction treats this entry as most recently used.
	now := time.Now()
	_ = os.Chtimes(repoDir, now, now)

	// Best-effort LRU eviction excluding the currently locked key.
	_ = evictCacheLocked(cacheDir, key, e.cacheMaxBytes())

	ok = true
	return repoDir, detached, authEnv, warnings, unlock, nil
}

type cacheLastRefMeta struct {
	URL string `json:"url"`
	Ref string `json:"ref"`
}

func cacheLastRefPath(repoDir string) string {
	return filepath.Join(repoDir, ".git", cacheLastRefFileName)
}

func writeCacheLastRef(repoDir, normURL, ref string) error {
	payload, err := json.Marshal(cacheLastRefMeta{
		URL: normURL,
		Ref: ref,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(cacheLastRefPath(repoDir), payload, 0o600)
}

func (e *GitEngine) canUseWarmCache(ctx context.Context, repoDir, normURL, ref string) bool {
	headOut, _, err := e.runGit(ctx, repoDir, nil, nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return false
	}
	headSHA := strings.TrimSpace(string(headOut))

	if isFullHexSHA(ref) {
		if _, _, err := e.runGit(ctx, repoDir, nil, nil, "cat-file", "-e", ref+"^{commit}"); err != nil {
			return false
		}
		if !strings.EqualFold(headSHA, ref) {
			if _, _, updErr := e.runGit(ctx, repoDir, nil, nil, "update-ref", "--no-deref", "HEAD", ref); updErr != nil {
				return false
			}
			_ = writeCacheLastRef(repoDir, normURL, ref)
		}
		return true
	}

	markerPath := cacheLastRefPath(repoDir)
	fi, err := os.Stat(markerPath)
	if err != nil {
		return false
	}
	age := time.Since(fi.ModTime())
	if age < 0 || age > warmCacheTTL {
		return false
	}
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return false
	}
	var meta cacheLastRefMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return false
	}
	return meta.URL == normURL && meta.Ref == ref
}

func hasGitDir(repoDir string) bool {
	fi, err := os.Stat(filepath.Join(repoDir, ".git"))
	return err == nil && fi.IsDir()
}

// refreshCachedRepo fetches the latest target ref (or remote HEAD) into an existing
// cached blobless clone and points HEAD at FETCH_HEAD.
func (e *GitEngine) refreshCachedRepo(ctx context.Context, repoDir, normURL, ref string) (authEnv []string, warnings []string, err error) {
	targetRef := ref
	if targetRef == "" {
		targetRef = "HEAD"
	}

	_, stderr, usedAuth, fetchErr := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
		return e.runGit(ctx, repoDir, nil, env, "fetch", "--depth=1", "--filter=blob:none", "origin", targetRef)
	})
	if fetchErr != nil {
		if isPartialCloneUnsupported(string(stderr)) {
			_, _, fbAuth, fbErr := e.withAuthRetry(ctx, normURL, func(env []string) ([]byte, []byte, error) {
				return e.runGit(ctx, repoDir, nil, env, "fetch", "--depth=1", "origin", targetRef)
			})
			if fbErr != nil {
				return nil, nil, fbErr
			}
			usedAuth = fbAuth
			warnings = append(warnings, "remote server does not support partial clone (--filter=blob:none); fell back to plain shallow fetch")
		} else {
			return nil, nil, fetchErr
		}
	}

	if _, _, err := e.runGit(ctx, repoDir, nil, nil, "update-ref", "--no-deref", "HEAD", "FETCH_HEAD"); err != nil {
		return usedAuth, warnings, err
	}
	_ = writeCacheLastRef(repoDir, normURL, ref)
	return usedAuth, warnings, nil
}

// resetCachedWorktree removes any previously checked-out working tree files and
// index from a cached repo while preserving .git/objects so sparse-checkout set
// behaves identically to a fresh --no-checkout clone.
func resetCachedWorktree(repoDir string) error {
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(repoDir, entry.Name())); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(repoDir, ".git", "index"))
	_ = os.Remove(filepath.Join(repoDir, ".git", "info", "sparse-checkout"))
	return nil
}

type cacheEntryMeta struct {
	name    string
	path    string
	size    int64
	modTime time.Time
}

func evictCacheLocked(cacheDir, keepKey string, maxBytes int64) error {
	if maxBytes <= 0 {
		return nil
	}
	dirEntries, err := os.ReadDir(cacheDir)
	if err != nil {
		return err
	}

	var items []cacheEntryMeta
	var total int64
	for _, de := range dirEntries {
		if !de.IsDir() {
			continue
		}
		fullPath := filepath.Join(cacheDir, de.Name())
		fi, err := os.Stat(fullPath)
		if err != nil {
			continue
		}
		sz, err := dirSize(context.Background(), fullPath)
		if err != nil {
			continue
		}
		total += sz
		items = append(items, cacheEntryMeta{
			name:    de.Name(),
			path:    fullPath,
			size:    sz,
			modTime: fi.ModTime(),
		})
	}

	if total <= maxBytes {
		return nil
	}

	// Evict oldest entries first (by mtime), tie-breaking by name for determinism.
	slices.SortFunc(items, func(a, b cacheEntryMeta) int {
		if a.modTime.Before(b.modTime) {
			return -1
		}
		if a.modTime.After(b.modTime) {
			return 1
		}
		return strings.Compare(a.name, b.name)
	})

	for _, item := range items {
		if total <= maxBytes {
			break
		}
		if item.name == keepKey {
			continue
		}
		// Non-blocking lock check: never evict an entry currently in use.
		lockPath := filepath.Join(cacheDir, item.name+".lock")
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			continue
		}
		_ = f.Close()

		rmErr := os.RemoveAll(item.path)
		_ = os.Remove(lockPath)
		if rmErr == nil {
			total -= item.size
		}
	}
	return nil
}

func dirSize(ctx context.Context, root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// CacheInfo reports the cache directory, number of cached repositories, and total disk usage.
func (e *GitEngine) CacheInfo(ctx context.Context) (CacheStatus, error) {
	cacheDir, err := e.resolveCacheDir()
	if err != nil {
		return CacheStatus{}, err
	}
	status := CacheStatus{Dir: cacheDir}

	entries, err := readDirIfExists(cacheDir)
	if err != nil {
		return status, fmt.Errorf("reading cache directory: %w", err)
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return status, err
		}
		if !entry.IsDir() {
			continue
		}
		sz, err := dirSize(ctx, filepath.Join(cacheDir, entry.Name()))
		if err != nil {
			return status, err
		}
		status.RepoCount++
		status.TotalBytes += sz
	}
	return status, nil
}

// CacheClean removes all cached repositories and returns the number of removed
// repositories and reclaimed bytes.
func (e *GitEngine) CacheClean(ctx context.Context) (CacheStatus, error) {
	cacheDir, err := e.resolveCacheDir()
	if err != nil {
		return CacheStatus{}, err
	}
	reclaimed := CacheStatus{Dir: cacheDir}

	entries, err := readDirIfExists(cacheDir)
	if err != nil {
		return reclaimed, fmt.Errorf("reading cache directory: %w", err)
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return reclaimed, err
		}
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		repoPath := filepath.Join(cacheDir, key)
		lockPath := filepath.Join(cacheDir, key+".lock")

		unlock, err := acquireCacheLock(ctx, lockPath, defaultLockStaleAfter, defaultLockRetryInterval)
		if err != nil {
			return reclaimed, err
		}
		sz, sizeErr := dirSize(ctx, repoPath)
		rmErr := os.RemoveAll(repoPath)
		unlock()

		if sizeErr != nil && !errors.Is(sizeErr, os.ErrNotExist) {
			return reclaimed, sizeErr
		}
		if rmErr != nil {
			return reclaimed, fmt.Errorf("removing cached repo %q: %w", key, rmErr)
		}
		reclaimed.RepoCount++
		reclaimed.TotalBytes += sz
	}

	return reclaimed, nil
}
