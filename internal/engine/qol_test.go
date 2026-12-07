package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/selection"
)

func TestParseLsRemoteRefs(t *testing.T) {
	raw := strings.Join([]string{
		"1111111111111111111111111111111111111111\trefs/heads/zeta",
		"2222222222222222222222222222222222222222\trefs/heads/main",
		"3333333333333333333333333333333333333333\trefs/heads/feature/auth",
		"4444444444444444444444444444444444444444\trefs/tags/v2.0.0",
		"5555555555555555555555555555555555555555\trefs/tags/v2.0.0^{}",
		"6666666666666666666666666666666666666666\trefs/tags/v1.0.0",
		"7777777777777777777777777777777777777777\trefs/tags/main",
		"",
	}, "\n")

	got := parseLsRemoteRefs([]byte(raw))
	want := []string{"feature/auth", "main", "zeta", "v1.0.0", "v2.0.0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseLsRemoteRefs() = %v, want %v", got, want)
	}
}

func TestComputeCommonPrefix(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{
			name:  "single folder",
			paths: []string{"demos/landing-demo/"},
			want:  "demos/landing-demo/",
		},
		{
			name:  "single nested file",
			paths: []string{"demos/landing-demo/index.html"},
			want:  "demos/landing-demo/",
		},
		{
			name:  "multiple files same folder",
			paths: []string{"demos/landing-demo/index.html", "demos/landing-demo/css/style.css"},
			want:  "demos/landing-demo/",
		},
		{
			name:  "sibling folders under common parent",
			paths: []string{"demos/a/", "demos/b/"},
			want:  "demos/",
		},
		{
			name:  "similarly named folders share segment parent only",
			paths: []string{"src/app-1/", "src/app-2/"},
			want:  "src/",
		},
		{
			name:  "multi-root files no common prefix",
			paths: []string{"a/x.go", "b/y.go"},
			want:  "",
		},
		{
			name:  "root file has no prefix",
			paths: []string{"README.md"},
			want:  "",
		},
		{
			name:  "root file mixed with nested file",
			paths: []string{"README.md", "src/app/main.go"},
			want:  "",
		},
		{
			name:  "empty slice",
			paths: nil,
			want:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeCommonPrefix(tc.paths); got != tc.want {
				t.Fatalf("ComputeCommonPrefix(%v) = %q, want %q", tc.paths, got, tc.want)
			}
		})
	}
}

func TestListRefs_Integration(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	refs, err := eng.ListRefs(context.Background(), fx.bareURL)
	if err != nil {
		t.Fatalf("ListRefs failed: %v", err)
	}

	want := []string{"feature/extra", "main", "v1.0.0"}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("ListRefs() = %v, want %v", refs, want)
	}

	// Disallowed file:// URL when AllowFileProtocol is false.
	engStrict := New(Options{AllowFileProtocol: false, NonInteractive: true})
	if _, err := engStrict.ListRefs(context.Background(), fx.bareURL); err == nil {
		t.Fatal("expected error for file:// URL when AllowFileProtocol is false")
	}
}

func TestPeekFile_TextTruncatedAndBinary(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, "repo.git")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runFixtureGit(t, workDir, "init", "-b", "main")
	runFixtureGit(t, workDir, "config", "user.name", "Fixture Author")
	runFixtureGit(t, workDir, "config", "user.email", "fixture@example.invalid")

	if err := os.WriteFile(filepath.Join(workDir, "hello.txt"), []byte("hello world\nsecond line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	largeContent := bytes.Repeat([]byte("abcdefghij"), 500) // 5000 bytes
	if err := os.WriteFile(filepath.Join(workDir, "large.txt"), largeContent, 0o644); err != nil {
		t.Fatal(err)
	}
	binContent := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x01, 0x02, 0x03}
	if err := os.WriteFile(filepath.Join(workDir, "image.png"), binContent, 0o644); err != nil {
		t.Fatal(err)
	}

	runFixtureGit(t, workDir, "add", "-A")
	runFixtureGit(t, workDir, "commit", "-m", "add peek fixtures")
	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}

	for _, noCache := range []bool{false, true} {
		modeName := "cached"
		if noCache {
			modeName = "nocache"
		}
		t.Run(modeName, func(t *testing.T) {
			eng := New(Options{
				AllowFileProtocol: true,
				NonInteractive:    true,
				NoCache:           noCache,
			})
			src := Source{URL: bareURL}

			// 1. Plain text file (default maxBytes)
			res, err := eng.PeekFile(context.Background(), src, "hello.txt", 0)
			if err != nil {
				t.Fatalf("PeekFile(hello.txt) failed: %v", err)
			}
			if res.Path != "hello.txt" || string(res.Content) != "hello world\nsecond line\n" || res.IsBinary || res.Truncated {
				t.Fatalf("unexpected PeekResult for hello.txt: %+v", res)
			}

			// 2. Truncated large file
			resLarge, err := eng.PeekFile(context.Background(), src, "large.txt", 128)
			if err != nil {
				t.Fatalf("PeekFile(large.txt) failed: %v", err)
			}
			if !resLarge.Truncated {
				t.Fatal("expected Truncated=true for large.txt with maxBytes=128")
			}
			if len(resLarge.Content) != 128 {
				t.Fatalf("len(Content) = %d, want 128", len(resLarge.Content))
			}
			if resLarge.IsBinary {
				t.Fatal("expected IsBinary=false for ASCII large.txt")
			}

			// 3. Binary file
			resBin, err := eng.PeekFile(context.Background(), src, "image.png", 1024)
			if err != nil {
				t.Fatalf("PeekFile(image.png) failed: %v", err)
			}
			if !resBin.IsBinary {
				t.Fatal("expected IsBinary=true for image.png containing NUL byte")
			}
			if resBin.Truncated {
				t.Fatal("expected Truncated=false for small image.png")
			}
			if !bytes.Equal(resBin.Content, binContent) {
				t.Fatalf("binary content mismatch: got %x, want %x", resBin.Content, binContent)
			}

			// 4. Reject directory path (trailing '/')
			if _, err := eng.PeekFile(context.Background(), src, "src/", 1024); err == nil {
				t.Fatal("expected error when peeking a directory path with trailing '/'")
			}

			// 5. Reject traversal
			if _, err := eng.PeekFile(context.Background(), src, "../secret.txt", 1024); err == nil {
				t.Fatal("expected error for traversal path")
			}

			// 6. Missing file returns error
			if _, err := eng.PeekFile(context.Background(), src, "does-not-exist.txt", 1024); err == nil {
				t.Fatal("expected error for missing file")
			}
		})
	}
}

func TestFetch_StripPrefix(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		StripPrefix:       true,
	})

	t.Run("single folder", func(t *testing.T) {
		sel, err := selection.New([]string{"src/app/"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
		if err != nil {
			t.Fatalf("Fetch with StripPrefix failed: %v", err)
		}
		if res.FilesCopied != 1 {
			t.Fatalf("FilesCopied = %d, want 1", res.FilesCopied)
		}
		if _, err := os.Stat(filepath.Join(outDir, "main.go")); err != nil {
			t.Fatalf("expected stripped file at outDir/main.go: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outDir, "src")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected unstripped src/ dir not to exist, got err=%v", err)
		}
	})

	t.Run("single file", func(t *testing.T) {
		sel, err := selection.New([]string{"src/lib/util.go"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
		if err != nil {
			t.Fatalf("Fetch with StripPrefix single file failed: %v", err)
		}
		if res.FilesCopied != 1 {
			t.Fatalf("FilesCopied = %d, want 1", res.FilesCopied)
		}
		if _, err := os.Stat(filepath.Join(outDir, "util.go")); err != nil {
			t.Fatalf("expected stripped file at outDir/util.go: %v", err)
		}
	})

	t.Run("multi-root no-op", func(t *testing.T) {
		sel, err := selection.New([]string{"src/app/main.go", "docs/guide.md"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
		if err != nil {
			t.Fatalf("Fetch with StripPrefix multi-root failed: %v", err)
		}
		if res.FilesCopied != 2 {
			t.Fatalf("FilesCopied = %d, want 2", res.FilesCopied)
		}
		if _, err := os.Stat(filepath.Join(outDir, "src", "app", "main.go")); err != nil {
			t.Fatalf("expected src/app/main.go to be preserved: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outDir, "docs", "guide.md")); err != nil {
			t.Fatalf("expected docs/guide.md to be preserved: %v", err)
		}
	})

	t.Run("symlink escape still blocked with StripPrefix", func(t *testing.T) {
		sel, err := selection.New([]string{"badlinks/"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		_, err = eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
		if !errors.Is(err, ErrSymlinkEscape) {
			t.Fatalf("expected ErrSymlinkEscape, got %v", err)
		}
	})
}

func TestFetch_DryRun(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		DryRun:            true,
	})

	t.Run("export dry run writes zero bytes and populates matched paths", func(t *testing.T) {
		sel, err := selection.New([]string{"src/", "submod"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "should-not-exist")
		res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
		if err != nil {
			t.Fatalf("DryRun Fetch failed: %v", err)
		}
		if _, err := os.Stat(outDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected output directory not to be created in DryRun, stat err=%v", err)
		}
		if res.FilesCopied != 2 {
			t.Fatalf("FilesCopied = %d, want 2", res.FilesCopied)
		}
		wantPaths := []string{"src/app/main.go", "src/lib/util.go"}
		if !reflect.DeepEqual(res.MatchedPaths, wantPaths) {
			t.Fatalf("MatchedPaths = %v, want %v", res.MatchedPaths, wantPaths)
		}
		if res.ConeMode {
			t.Fatal("expected ConeMode=false when file 'submod' is mixed with folder 'src/'")
		}
		hasSubmodWarn := false
		for _, w := range res.Warnings {
			if strings.Contains(w, "submodule") {
				hasSubmodWarn = true
			}
		}
		if !hasSubmodWarn {
			t.Fatalf("expected submodule warning in DryRun, got warnings: %v", res.Warnings)
		}
	})

	t.Run("dry run skips output conflict check and notes cone root files on SparseClone", func(t *testing.T) {
		// Pre-populate output dir with an existing file to verify no ErrOutputConflict.
		outDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(outDir, "existing.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		sel, err := selection.New([]string{"src/"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, SparseClone, nil)
		if err != nil {
			t.Fatalf("DryRun SparseClone failed: %v", err)
		}
		if !res.ConeMode {
			t.Fatal("expected ConeMode=true for folder-only selection")
		}
		hasConeNote := false
		for _, w := range res.Warnings {
			if strings.Contains(strings.ToLower(w), "root-level") {
				hasConeNote = true
			}
		}
		if !hasConeNote {
			t.Fatalf("expected cone root-files warning on SparseClone DryRun, got warnings: %v", res.Warnings)
		}
		// Verify no extra files were written to outDir.
		entries, err := os.ReadDir(outDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "existing.txt" {
			t.Fatalf("expected outDir to remain untouched, got entries: %v", entries)
		}
	})

	t.Run("dry run reports case clash warnings", func(t *testing.T) {
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		bareDir := filepath.Join(root, "clash.git")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		runFixtureGit(t, workDir, "init", "-b", "main")
		runFixtureGit(t, workDir, "config", "user.name", "Fixture Author")
		runFixtureGit(t, workDir, "config", "user.email", "fixture@example.invalid")

		// Use update-index --cacheinfo so this works even on case-insensitive filesystems.
		tmpBlob := filepath.Join(root, "b.txt")
		if err := os.WriteFile(tmpBlob, []byte("data\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		hash := runFixtureGit(t, workDir, "hash-object", "-w", tmpBlob)
		runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "100644,"+hash+",docs/Readme.md")
		runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "100644,"+hash+",docs/readme.md")
		runFixtureGit(t, workDir, "commit", "-m", "case clash commit")
		runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
		runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")

		clashURL := "file://" + filepath.ToSlash(bareDir)
		if runtime.GOOS == "windows" {
			clashURL = "file:///" + filepath.ToSlash(bareDir)
		}

		sel, err := selection.New([]string{"docs/"})
		if err != nil {
			t.Fatal(err)
		}
		outDir := filepath.Join(t.TempDir(), "never-created")
		res, err := eng.Fetch(context.Background(), Source{URL: clashURL}, sel, outDir, Export, nil)
		if err != nil {
			t.Fatalf("DryRun case-clash Fetch failed: %v", err)
		}
		if _, err := os.Stat(outDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected outDir not to be created, stat err=%v", err)
		}
		hasClash := false
		for _, w := range res.Warnings {
			if strings.Contains(strings.ToLower(w), "case") {
				hasClash = true
			}
		}
		if !hasClash {
			t.Fatalf("expected case-clash warning in DryRun, got warnings: %v", res.Warnings)
		}
	})
}

func TestPeekFile_WarmCacheFastPath(t *testing.T) {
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
	runFixtureGit(t, workDir, "add", "README.md")
	runFixtureGit(t, workDir, "commit", "-m", "v1")
	v1SHA := runFixtureGit(t, workDir, "rev-parse", "HEAD")

	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")
	runFixtureGit(t, bareDir, "config", "uploadpack.allowAnySHA1InWant", "true")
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

	// 1. Tree populates cache at v1 and writes .seegit-last-ref.
	if _, err := eng.Tree(ctx, Source{URL: bareURL}); err != nil {
		t.Fatalf("initial Tree failed: %v", err)
	}

	// Push v2 to remote main while cache is warm.
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, workDir, "add", "README.md")
	runFixtureGit(t, workDir, "commit", "-m", "v2")
	runFixtureGit(t, workDir, "push", "origin", "main")
	v2SHA := runFixtureGit(t, workDir, "rev-parse", "HEAD")

	// 2. PeekFile right after Tree hits warm cache (skips remote fetch) and sees v1.
	resWarm, err := eng.PeekFile(ctx, Source{URL: bareURL}, "README.md", 0)
	if err != nil {
		t.Fatalf("warm PeekFile failed: %v", err)
	}
	if string(resWarm.Content) != "v1\n" {
		t.Fatalf("expected warm PeekFile to skip fetch and return v1, got %q", string(resWarm.Content))
	}

	// 3. Peeking a different explicit ref ("main" != "") must NOT hit the "" warm marker and fetches v2.
	resBranch, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: "main"}, "README.md", 0)
	if err != nil {
		t.Fatalf("PeekFile(main) failed: %v", err)
	}
	if string(resBranch.Content) != "v2\n" {
		t.Fatalf("expected PeekFile(main) to fetch v2, got %q", string(resBranch.Content))
	}

	// 4. Push v3, then backdate .seegit-last-ref past TTL -> PeekFile must refresh and see v3.
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("v3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, workDir, "add", "README.md")
	runFixtureGit(t, workDir, "commit", "-m", "v3")
	runFixtureGit(t, workDir, "push", "origin", "main")

	repoDir := filepath.Join(cacheDir, cacheKey(bareURL))
	staleTime := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(cacheLastRefPath(repoDir), staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	resStale, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: "main"}, "README.md", 0)
	if err != nil {
		t.Fatalf("stale PeekFile failed: %v", err)
	}
	if string(resStale.Content) != "v3\n" {
		t.Fatalf("expected stale PeekFile to refresh and return v3, got %q", string(resStale.Content))
	}

	// 5. Full 40-char SHA fast path works even after TTL expiry and remote deletion
	// when the commit + blob already exist locally; missing SHA falls back to fetch and fails.
	if _, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: v1SHA}, "README.md", 0); err != nil {
		t.Fatalf("PeekFile(v1SHA) failed: %v", err)
	}
	if _, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: v2SHA}, "README.md", 0); err != nil {
		t.Fatalf("PeekFile(v2SHA) failed: %v", err)
	}
	if err := os.Chtimes(cacheLastRefPath(repoDir), staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(bareDir); err != nil {
		t.Fatal(err)
	}

	resSHA, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: v1SHA}, "README.md", 0)
	if err != nil {
		t.Fatalf("offline local-SHA PeekFile failed: %v", err)
	}
	if string(resSHA.Content) != "v1\n" {
		t.Fatalf("local-SHA PeekFile content = %q, want v1", string(resSHA.Content))
	}

	missingSHA := "0123456789abcdef0123456789abcdef01234567"
	if _, err := eng.PeekFile(ctx, Source{URL: bareURL, Ref: missingSHA}, "README.md", 0); err == nil {
		t.Fatal("expected error when peeking missing 40-char SHA after remote removal")
	}
}
