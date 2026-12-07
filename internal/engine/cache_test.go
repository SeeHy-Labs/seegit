package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/selection"
)

func TestCacheDefaultDirAndPermissions(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", xdg)

	eng := New(Options{})
	dir, err := eng.resolveCacheDir()
	if err != nil {
		t.Fatalf("resolveCacheDir failed: %v", err)
	}
	want := filepath.Join(xdg, "seegit", "repos")
	if dir != want {
		t.Fatalf("resolveCacheDir = %q, want %q", dir, want)
	}

	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir failed: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o700 {
			t.Fatalf("cache dir perm = %o, want 0700", perm)
		}
	}
}

func TestCacheKeyDeterministic(t *testing.T) {
	u := "https://github.com/owner/repo.git"
	k1 := cacheKey(u)
	k2 := cacheKey(u)
	if k1 != k2 {
		t.Fatalf("cacheKey not deterministic: %q != %q", k1, k2)
	}
	if len(k1) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex key, got len %d (%q)", len(k1), k1)
	}
	if k1 == cacheKey("https://github.com/owner/other.git") {
		t.Fatal("distinct URLs produced identical cache keys")
	}
}

func TestCacheLock_ContentionAndContextCancel(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "repo.lock")

	release1, err := acquireCacheLock(context.Background(), lockPath, time.Minute, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("first acquireCacheLock failed: %v", err)
	}

	// Context cancellation while lock is held must fail promptly with DeadlineExceeded.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := acquireCacheLock(cancelCtx, lockPath, time.Minute, 10*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded while lock held, got %v", err)
	}

	// A second waiter must acquire the lock once release1 is called.
	var wg sync.WaitGroup
	wg.Add(1)
	var acquire2Err error
	acquired := make(chan struct{})
	go func() {
		defer wg.Done()
		rel2, err := acquireCacheLock(context.Background(), lockPath, time.Minute, 10*time.Millisecond)
		if err != nil {
			acquire2Err = err
			return
		}
		close(acquired)
		rel2()
	}()

	time.Sleep(35 * time.Millisecond)
	select {
	case <-acquired:
		t.Fatal("second acquirer succeeded before first lock was released")
	default:
	}

	release1()
	wg.Wait()
	if acquire2Err != nil {
		t.Fatalf("second acquireCacheLock failed: %v", acquire2Err)
	}
}

func TestCacheLock_StaleLockRecovery(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "stale.lock")
	if err := os.WriteFile(lockPath, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(lockPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	release, err := acquireCacheLock(context.Background(), lockPath, 50*time.Millisecond, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("expected stale lock to be recovered, got %v", err)
	}
	release()

	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected lock file removed on release, stat err = %v", err)
	}
}

func TestCache_HitRefreshesUpdatedBranchAndExportsCleanly(t *testing.T) {
	configureFixtureGit(t)
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, "repo.git")
	cacheDir := filepath.Join(root, "cache")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, workDir, "init", "-b", "main")
	runFixtureGit(t, workDir, "config", "user.name", "Fixture Author")
	runFixtureGit(t, workDir, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, workDir, "add", "-A")
	runFixtureGit(t, workDir, "commit", "-m", "initial")

	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")
	runFixtureGit(t, workDir, "remote", "add", "origin", bareDir)

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}

	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
	})

	ctx := context.Background()

	// 1. First Tree populates the cache.
	tree1, err := eng.Tree(ctx, Source{URL: bareURL})
	if err != nil {
		t.Fatalf("initial Tree failed: %v", err)
	}
	if len(tree1.Entries) != 1 || tree1.Entries[0].Path != "README.md" {
		t.Fatalf("unexpected initial tree entries: %+v", tree1.Entries)
	}

	status, err := eng.CacheInfo(ctx)
	if err != nil {
		t.Fatalf("CacheInfo failed: %v", err)
	}
	if status.RepoCount != 1 || status.TotalBytes <= 0 {
		t.Fatalf("expected 1 cached repo with >0 bytes, got %+v", status)
	}

	// 2. Push a new file to main in the remote bare repo.
	if err := os.MkdirAll(filepath.Join(workDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "docs", "fresh.md"), []byte("fresh content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, workDir, "add", "docs/fresh.md")
	runFixtureGit(t, workDir, "commit", "-m", "add fresh doc")
	runFixtureGit(t, workDir, "push", "origin", "main")

	// 3. Second Tree hits the cache and refreshes HEAD, seeing docs/fresh.md.
	tree2, err := eng.Tree(ctx, Source{URL: bareURL})
	if err != nil {
		t.Fatalf("refreshed Tree failed: %v", err)
	}
	foundFresh := false
	for _, e := range tree2.Entries {
		if e.Path == "docs/fresh.md" {
			foundFresh = true
		}
	}
	if !foundFresh {
		t.Fatalf("expected refreshed cached tree to include docs/fresh.md, got %+v", tree2.Entries)
	}

	// 4. Export using the cache must write docs/fresh.md cleanly.
	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "export")
	res, err := eng.Fetch(ctx, Source{URL: bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("cached Fetch Export failed: %v", err)
	}
	if res.FilesCopied != 1 {
		t.Fatalf("FilesCopied = %d, want 1", res.FilesCopied)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "docs", "fresh.md"))
	if err != nil {
		t.Fatalf("reading exported file failed: %v", err)
	}
	if string(data) != "fresh content\n" {
		t.Fatalf("exported content = %q, want %q", string(data), "fresh content\n")
	}

	// 5. CacheClean removes the repo and reports reclaimed metrics.
	cleaned, err := eng.CacheClean(ctx)
	if err != nil {
		t.Fatalf("CacheClean failed: %v", err)
	}
	if cleaned.RepoCount != 1 || cleaned.TotalBytes <= 0 {
		t.Fatalf("unexpected CacheClean result: %+v", cleaned)
	}
	after, err := eng.CacheInfo(ctx)
	if err != nil {
		t.Fatalf("CacheInfo after clean failed: %v", err)
	}
	if after.RepoCount != 0 || after.TotalBytes != 0 {
		t.Fatalf("expected empty cache after clean, got %+v", after)
	}
}

func TestCache_NoCacheDisablesCaching(t *testing.T) {
	fx := buildFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "cache")

	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
		NoCache:           true,
	})

	ctx := context.Background()
	if _, err := eng.Tree(ctx, Source{URL: fx.bareURL}); err != nil {
		t.Fatalf("Tree with NoCache failed: %v", err)
	}

	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, filepath.Join(t.TempDir(), "out"), Export, nil); err != nil {
		t.Fatalf("Fetch with NoCache failed: %v", err)
	}

	status, err := eng.CacheInfo(ctx)
	if err != nil {
		t.Fatalf("CacheInfo failed: %v", err)
	}
	if status.RepoCount != 0 {
		t.Fatalf("expected 0 cached repos with NoCache=true, got %d", status.RepoCount)
	}
}

func TestCache_SparseCloneIsSelfContainedAfterCacheClean(t *testing.T) {
	fx := buildFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "cache")

	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
	})
	ctx := context.Background()

	// Populate cache first.
	if _, err := eng.Tree(ctx, Source{URL: fx.bareURL}); err != nil {
		t.Fatalf("Tree failed: %v", err)
	}

	// SparseClone must produce an independent .git without alternates into cache.
	sel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatal(err)
	}
	cloneDir := filepath.Join(t.TempDir(), "sparse-clone")
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, cloneDir, SparseClone, nil); err != nil {
		t.Fatalf("SparseClone Fetch failed: %v", err)
	}

	// Verify no alternates file pointing to cache exists.
	altPath := filepath.Join(cloneDir, ".git", "objects", "info", "alternates")
	if _, err := os.Stat(altPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sparse clone must not use .git/objects/info/alternates")
	}

	// Clean cache completely.
	if _, err := eng.CacheClean(ctx); err != nil {
		t.Fatalf("CacheClean failed: %v", err)
	}

	// Sparse clone working copy must remain healthy after cache clean.
	statusOut := runFixtureGit(t, cloneDir, "status", "--short")
	if strings.TrimSpace(statusOut) != "" {
		t.Fatalf("expected clean git status after cache clean, got %q", statusOut)
	}
	_ = runFixtureGit(t, cloneDir, "rev-parse", "HEAD")
}

func TestCache_EvictsOldestEntriesExcludingLocked(t *testing.T) {
	fx1 := buildFixtureRepo(t)
	fx2 := buildFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "cache")

	// First populate fx1 with a generous cap so it stays.
	eng1 := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
		CacheMaxBytes:     DefaultCacheMaxBytes,
	})
	ctx := context.Background()
	if _, err := eng1.Tree(ctx, Source{URL: fx1.bareURL}); err != nil {
		t.Fatalf("Tree fx1 failed: %v", err)
	}

	// Backdate fx1 cache directory mtime so it is unambiguously oldest.
	key1 := cacheKey(fx1.bareURL)
	path1 := filepath.Join(cacheDir, key1)
	oldTime := time.Now().Add(-1 * time.Hour)
	if err := os.Chtimes(path1, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Now run Tree on fx2 with a tiny CacheMaxBytes (1 byte) so eviction runs and
	// must evict fx1 while keeping the currently locked fx2.
	eng2 := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
		CacheMaxBytes:     1,
	})
	if _, err := eng2.Tree(ctx, Source{URL: fx2.bareURL}); err != nil {
		t.Fatalf("Tree fx2 failed: %v", err)
	}

	if _, err := os.Stat(path1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected oldest cache entry fx1 to be evicted, stat err = %v", err)
	}

	key2 := cacheKey(fx2.bareURL)
	path2 := filepath.Join(cacheDir, key2)
	if _, err := os.Stat(path2); err != nil {
		t.Fatalf("expected currently active cache entry fx2 to be kept, stat err = %v", err)
	}
}

func TestDefaultCacheDirFallback(t *testing.T) {
	t.Run("with XDG_CACHE_HOME set", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", xdg)
		got, err := defaultCacheDir()
		if err != nil {
			t.Fatalf("defaultCacheDir failed: %v", err)
		}
		want := filepath.Join(xdg, "seegit", "repos")
		if got != want {
			t.Fatalf("defaultCacheDir() = %q, want %q", got, want)
		}
	})

	t.Run("without XDG_CACHE_HOME falls back to os.UserCacheDir", func(t *testing.T) {
		t.Setenv("XDG_CACHE_HOME", "")
		base, err := os.UserCacheDir()
		if err != nil {
			t.Skipf("os.UserCacheDir unavailable: %v", err)
		}
		got, err := defaultCacheDir()
		if err != nil {
			t.Fatalf("defaultCacheDir failed: %v", err)
		}
		want := filepath.Join(base, "seegit", "repos")
		if got != want {
			t.Fatalf("defaultCacheDir() = %q, want %q", got, want)
		}
	})
}

func TestDirSizeEdgeCases(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "one.bin"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "two.bin"), []byte("1234567"), 0o644); err != nil {
		t.Fatal(err)
	}

	sz, err := dirSize(context.Background(), dir)
	if err != nil {
		t.Fatalf("dirSize failed: %v", err)
	}
	if sz != 12 {
		t.Fatalf("dirSize = %d, want 12", sz)
	}

	// Nonexistent directory returns 0, nil (gracefully ignores ErrNotExist).
	szMissing, err := dirSize(context.Background(), filepath.Join(dir, "does-not-exist"))
	if err != nil || szMissing != 0 {
		t.Fatalf("dirSize(missing) = (%d, %v), want (0, nil)", szMissing, err)
	}

	// Cancelled context aborts walk.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dirSize(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("dirSize(canceled) = %v, want context.Canceled", err)
	}
}

func TestCacheInfoAndCleanEdgeCases(t *testing.T) {
	ctx := context.Background()

	t.Run("missing cache dir returns zero status", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		eng := New(Options{CacheDir: missing})

		info, err := eng.CacheInfo(ctx)
		if err != nil {
			t.Fatalf("CacheInfo(missing) error: %v", err)
		}
		if info.Dir != missing || info.RepoCount != 0 || info.TotalBytes != 0 {
			t.Fatalf("CacheInfo(missing) = %+v, want zero counts", info)
		}

		cleaned, err := eng.CacheClean(ctx)
		if err != nil {
			t.Fatalf("CacheClean(missing) error: %v", err)
		}
		if cleaned.Dir != missing || cleaned.RepoCount != 0 || cleaned.TotalBytes != 0 {
			t.Fatalf("CacheClean(missing) = %+v, want zero counts", cleaned)
		}
	})

	t.Run("empty cache dir and stray non-dir files", func(t *testing.T) {
		cacheDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cacheDir, "stray.lock"), []byte("123"), 0o600); err != nil {
			t.Fatal(err)
		}
		eng := New(Options{CacheDir: cacheDir})

		info, err := eng.CacheInfo(ctx)
		if err != nil || info.RepoCount != 0 || info.TotalBytes != 0 {
			t.Fatalf("CacheInfo(stray file only) = (%+v, %v), want zero counts", info, err)
		}

		cleaned, err := eng.CacheClean(ctx)
		if err != nil || cleaned.RepoCount != 0 || cleaned.TotalBytes != 0 {
			t.Fatalf("CacheClean(stray file only) = (%+v, %v), want zero counts", cleaned, err)
		}
	})

	t.Run("cache path is a regular file returns error", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		eng := New(Options{CacheDir: filePath})
		if _, err := eng.CacheInfo(ctx); err == nil {
			t.Fatal("expected CacheInfo error when cache dir is a file")
		}
		if _, err := eng.CacheClean(ctx); err == nil {
			t.Fatal("expected CacheClean error when cache dir is a file")
		}
	})

	t.Run("cancelled context stops CacheInfo and CacheClean", func(t *testing.T) {
		cacheDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cacheDir, "repo-a"), 0o700); err != nil {
			t.Fatal(err)
		}
		eng := New(Options{CacheDir: cacheDir})
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()

		if _, err := eng.CacheInfo(cancelCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("CacheInfo(canceled) = %v, want context.Canceled", err)
		}
		if _, err := eng.CacheClean(cancelCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("CacheClean(canceled) = %v, want context.Canceled", err)
		}
	})
}

func TestRefreshCachedRepoRefs(t *testing.T) {
	fx := buildFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
	})
	ctx := context.Background()

	// Populate cache on default branch.
	if _, err := eng.Tree(ctx, Source{URL: fx.bareURL}); err != nil {
		t.Fatalf("initial Tree failed: %v", err)
	}
	repoDir := filepath.Join(cacheDir, cacheKey(fx.bareURL))

	// Refresh to feature branch (has src/app/extra.go).
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, fx.branchRef); err != nil {
		t.Fatalf("refreshCachedRepo(branch) failed: %v", err)
	}
	entries, err := eng.lsTree(ctx, repoDir)
	if err != nil {
		t.Fatalf("lsTree after branch refresh failed: %v", err)
	}
	if !hasEntryPath(entries, "src/app/extra.go") {
		t.Fatalf("expected src/app/extra.go after refreshing to %s", fx.branchRef)
	}

	// Refresh to tag (v1.0.0 does not have src/app/extra.go).
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, fx.tagRef); err != nil {
		t.Fatalf("refreshCachedRepo(tag) failed: %v", err)
	}
	entries, err = eng.lsTree(ctx, repoDir)
	if err != nil {
		t.Fatalf("lsTree after tag refresh failed: %v", err)
	}
	if hasEntryPath(entries, "src/app/extra.go") {
		t.Fatalf("did not expect src/app/extra.go on tag %s", fx.tagRef)
	}

	// Refresh to explicit full commit SHA.
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, fx.mainSHA); err != nil {
		t.Fatalf("refreshCachedRepo(SHA) failed: %v", err)
	}
	headSHA := runFixtureGit(t, repoDir, "rev-parse", "HEAD")
	if headSHA != fx.mainSHA {
		t.Fatalf("HEAD after SHA refresh = %s, want %s", headSHA, fx.mainSHA)
	}

	// Refresh to empty ref (remote HEAD).
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, ""); err != nil {
		t.Fatalf("refreshCachedRepo(HEAD) failed: %v", err)
	}

	// Nonexistent ref returns error.
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, "nonexistent-ref-xyz"); err == nil {
		t.Fatal("expected error for nonexistent ref in refreshCachedRepo")
	}
}

func TestEvictCacheLockedAndResetWorktreeEdgeCases(t *testing.T) {
	t.Run("evictCacheLocked skips locked entries and handles maxBytes<=0", func(t *testing.T) {
		cacheDir := t.TempDir()
		if err := evictCacheLocked(cacheDir, "", 0); err != nil {
			t.Fatalf("evictCacheLocked(maxBytes=0) failed: %v", err)
		}

		// Create two entries with identical mtime + a stray file.
		if err := os.WriteFile(filepath.Join(cacheDir, "stray.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		dirA := filepath.Join(cacheDir, "entry-a")
		dirB := filepath.Join(cacheDir, "entry-b")
		for _, d := range []string{dirA, dirB} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, "blob.bin"), make([]byte, 64), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		sameTime := time.Now().Add(-10 * time.Minute)
		_ = os.Chtimes(dirA, sameTime, sameTime)
		_ = os.Chtimes(dirB, sameTime, sameTime)

		// Lock entry-a so eviction must skip it and evict entry-b instead.
		lockA := filepath.Join(cacheDir, "entry-a.lock")
		if err := os.WriteFile(lockA, []byte("locked"), 0o600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(lockA)

		if err := evictCacheLocked(cacheDir, "", 1); err != nil {
			t.Fatalf("evictCacheLocked failed: %v", err)
		}
		if _, err := os.Stat(dirA); err != nil {
			t.Fatalf("expected locked entry-a to be preserved, stat err = %v", err)
		}
		if _, err := os.Stat(dirB); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected unlocked entry-b to be evicted, stat err = %v", err)
		}
	})

	t.Run("resetCachedWorktree removes worktree files and preserves .git/objects", func(t *testing.T) {
		repoDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(repoDir, ".git", "objects"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(repoDir, ".git", "info"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoDir, ".git", "index"), []byte("idx"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoDir, ".git", "info", "sparse-checkout"), []byte("/*\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := resetCachedWorktree(repoDir); err != nil {
			t.Fatalf("resetCachedWorktree failed: %v", err)
		}
		assertNotExists(t, filepath.Join(repoDir, "README.md"))
		assertNotExists(t, filepath.Join(repoDir, ".git", "index"))
		assertNotExists(t, filepath.Join(repoDir, ".git", "info", "sparse-checkout"))
		assertExists(t, filepath.Join(repoDir, ".git", "objects"))

		if err := resetCachedWorktree(filepath.Join(repoDir, "missing-dir")); err == nil {
			t.Fatal("expected error for missing dir in resetCachedWorktree")
		}
	})
}

func TestWarmCacheMarkerAndSHAValidation(t *testing.T) {
	fx := buildFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
	})
	ctx := context.Background()

	// Populate cache on default branch.
	if _, err := eng.Tree(ctx, Source{URL: fx.bareURL}); err != nil {
		t.Fatalf("initial Tree failed: %v", err)
	}
	repoDir := filepath.Join(cacheDir, cacheKey(fx.bareURL))

	if !eng.canUseWarmCache(ctx, repoDir, fx.bareURL, "") {
		t.Fatal("expected canUseWarmCache to be true immediately after Tree")
	}
	if eng.canUseWarmCache(ctx, repoDir, "https://example.invalid/other.git", "") {
		t.Fatal("expected canUseWarmCache to reject mismatched URL")
	}
	if eng.canUseWarmCache(ctx, repoDir, fx.bareURL, fx.branchRef) {
		t.Fatal("expected canUseWarmCache to reject mismatched ref")
	}

	// Full SHA present locally passes even when marker is stale.
	staleTime := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(cacheLastRefPath(repoDir), staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	if eng.canUseWarmCache(ctx, repoDir, fx.bareURL, "") {
		t.Fatal("expected canUseWarmCache to reject expired TTL marker")
	}
	if !eng.canUseWarmCache(ctx, repoDir, fx.bareURL, fx.mainSHA) {
		t.Fatal("expected canUseWarmCache to accept locally present full 40-char SHA")
	}
	if eng.canUseWarmCache(ctx, repoDir, fx.bareURL, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("expected canUseWarmCache to reject missing full 40-char SHA")
	}

	// Switching HEAD via local SHA peek updates .seegit-last-ref to that SHA so
	// a subsequent non-SHA ref lookup does not wrongly reuse the wrong HEAD.
	if _, _, err := eng.refreshCachedRepo(ctx, repoDir, fx.bareURL, fx.branchRef); err != nil {
		t.Fatalf("refreshCachedRepo(branch) failed: %v", err)
	}
	if !eng.canUseWarmCache(ctx, repoDir, fx.bareURL, fx.mainSHA) {
		t.Fatal("expected canUseWarmCache to switch HEAD back to local mainSHA")
	}
	if eng.canUseWarmCache(ctx, repoDir, fx.bareURL, fx.branchRef) {
		t.Fatal("expected canUseWarmCache(branchRef) to be false after HEAD moved to mainSHA")
	}

	// Missing/broken HEAD fails warm-cache check safely.
	emptyRepo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(emptyRepo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if eng.canUseWarmCache(ctx, emptyRepo, fx.bareURL, "") {
		t.Fatal("expected canUseWarmCache to return false when HEAD is missing")
	}
}

func hasEntryPath(entries []Entry, target string) bool {
	for _, e := range entries {
		if e.Path == target {
			return true
		}
	}
	return false
}
