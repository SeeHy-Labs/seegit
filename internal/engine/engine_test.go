package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SeeHy-Labs/seegit/internal/selection"
)

type fixtureRepo struct {
	bareURL   string
	mainSHA   string
	branchRef string
	tagRef    string
}

func runFixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Fixture Author",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture Author",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_CONFIG_NOSYSTEM=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func configureFixtureGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	configPath := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(configPath, []byte("[core]\n  autocrlf = false\n  symlinks = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", configPath)
}

func buildFixtureRepo(t *testing.T) fixtureRepo {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	// Keep clone/checkout and fixture Git on the same config across runners.
	configureFixtureGit(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, "repo.git")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runFixtureGit(t, workDir, "init", "-b", "main")
	runFixtureGit(t, workDir, "config", "user.name", "Fixture Author")
	runFixtureGit(t, workDir, "config", "user.email", "fixture@example.invalid")

	writeFile := func(rel, content string, perm os.FileMode) {
		t.Helper()
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
	}

	// Root files
	writeFile("README.md", "# Synthetic Fixture Repo\n", 0o644)
	writeFile("ROOT_ONLY.txt", "root file content\n", 0o644)

	// Nested folders
	writeFile("src/app/main.go", "package main\n\nfunc main() {}\n", 0o644)
	writeFile("src/lib/util.go", "package lib\n\nfunc Helper() int { return 42 }\n", 0o644)
	writeFile("docs/guide.md", "# Guide\n", 0o644)

	// Unicode, spaced, and special-char filenames
	writeFile("special/[test].txt", "brackets content\n", 0o644)
	writeFile("special/space file.txt", "spaced content\n", 0o644)
	writeFile("special/שלום.txt", "unicode content\n", 0o644)

	// Executable script
	writeFile("scripts/run.sh", "#!/bin/sh\necho ok\n", 0o755)

	// Symlinks: valid relative, dangling, and escaping
	writeFile("links/target.txt", "symlink target content\n", 0o644)
	if err := os.Symlink("target.txt", filepath.Join(workDir, "links", "valid.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target.txt", filepath.Join(workDir, "links", "dangling.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "badlinks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../etc/passwd", filepath.Join(workDir, "badlinks", "escape.txt")); err != nil {
		t.Fatal(err)
	}

	// Synthetic LFS pointer file
	lfsPointer := "version https://git-lfs.github.com/spec/v1\n" +
		"oid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\n" +
		"size 12345\n"
	writeFile("assets/model.bin", lfsPointer, 0o644)

	runFixtureGit(t, workDir, "add", "-A")
	// Record the executable bit even on filesystems without Unix modes.
	runFixtureGit(t, workDir, "update-index", "--chmod=+x", "scripts/run.sh")
	// Add a synthetic submodule gitlink entry (mode 160000) without needing a real remote submodule.
	runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,submod")
	runFixtureGit(t, workDir, "commit", "-m", "initial fixture commit")
	mainSHA := runFixtureGit(t, workDir, "rev-parse", "HEAD")

	// Tag v1.0.0 at initial commit
	runFixtureGit(t, workDir, "tag", "v1.0.0")

	// Create secondary branch with an extra file
	runFixtureGit(t, workDir, "checkout", "-b", "feature/extra")
	writeFile("src/app/extra.go", "package main\n\nconst Extra = true\n", 0o644)
	runFixtureGit(t, workDir, "add", "src/app/extra.go")
	runFixtureGit(t, workDir, "commit", "-m", "add extra file on feature branch")
	runFixtureGit(t, workDir, "checkout", "main")

	// Clone into a bare repo and enable uploadpack.allowFilter + allowAnySHA1InWant
	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")
	runFixtureGit(t, bareDir, "config", "uploadpack.allowAnySHA1InWant", "true")

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}

	return fixtureRepo{
		bareURL:   bareURL,
		mainSHA:   mainSHA,
		branchRef: "feature/extra",
		tagRef:    "v1.0.0",
	}
}

func TestParseGitVersion(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantMaj   int
		wantMin   int
		wantPatch int
		wantOK    bool
		wantErr   bool
	}{
		{
			name:      "standard linux",
			input:     "git version 2.43.0\n",
			wantMaj:   2,
			wantMin:   43,
			wantPatch: 0,
			wantOK:    true,
		},
		{
			name:      "apple git",
			input:     "git version 2.39.3 (Apple Git-146)",
			wantMaj:   2,
			wantMin:   39,
			wantPatch: 3,
			wantOK:    true,
		},
		{
			name:      "windows git",
			input:     "git version 2.44.0.windows.1",
			wantMaj:   2,
			wantMin:   44,
			wantPatch: 0,
			wantOK:    true,
		},
		{
			name:      "minimum exact",
			input:     "git version 2.37.0",
			wantMaj:   2,
			wantMin:   37,
			wantPatch: 0,
			wantOK:    true,
		},
		{
			name:      "rc suffix",
			input:     "git version 2.37.0-rc0",
			wantMaj:   2,
			wantMin:   37,
			wantPatch: 0,
			wantOK:    true,
		},
		{
			name:      "too old",
			input:     "git version 2.36.9",
			wantMaj:   2,
			wantMin:   36,
			wantPatch: 9,
			wantOK:    false,
		},
		{
			name:      "future major",
			input:     "git version 3.0.0",
			wantMaj:   3,
			wantMin:   0,
			wantPatch: 0,
			wantOK:    true,
		},
		{
			name:    "empty",
			input:   "",
			wantErr: true,
		},
		{
			name:    "garbage",
			input:   "not a version string",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			maj, min, patch, err := ParseGitVersion(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %d.%d.%d", tc.input, maj, min, patch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if maj != tc.wantMaj || min != tc.wantMin || patch != tc.wantPatch {
				t.Fatalf("got %d.%d.%d, want %d.%d.%d", maj, min, patch, tc.wantMaj, tc.wantMin, tc.wantPatch)
			}
			if gotOK := IsGitVersionSupported(maj, min, patch); gotOK != tc.wantOK {
				t.Fatalf("IsGitVersionSupported(%d,%d,%d) = %v, want %v", maj, min, patch, gotOK, tc.wantOK)
			}
		})
	}
}

func TestCheckPreflight(t *testing.T) {
	ctx := context.Background()

	eng := New(Options{})
	info, err := eng.CheckPreflight(ctx)
	if err != nil {
		t.Fatalf("CheckPreflight failed: %v", err)
	}
	if !IsGitVersionSupported(info.Major, info.Minor, info.Patch) {
		t.Fatalf("expected supported git version, got %+v", info)
	}
	if info.Binary == "" {
		t.Fatalf("expected resolved git binary path")
	}

	missing := New(Options{GitBinary: "definitely-not-a-real-git-binary-xyz"})
	_, err = missing.CheckPreflight(ctx)
	if !errors.Is(err, ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}
}

func TestBuildGitEnv(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")

	envDefault := buildGitEnv(Options{AllowFileProtocol: false, NonInteractive: true}, nil)
	if v := lookupEnv(envDefault, "GIT_ALLOW_PROTOCOL"); v != "https:ssh" {
		t.Fatalf("GIT_ALLOW_PROTOCOL = %q, want https:ssh", v)
	}
	if v := lookupEnv(envDefault, "GIT_TERMINAL_PROMPT"); v != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q, want 0", v)
	}
	if v := lookupEnv(envDefault, "SSH_ASKPASS_REQUIRE"); v != "never" {
		t.Fatalf("SSH_ASKPASS_REQUIRE = %q, want never", v)
	}
	if v := lookupEnv(envDefault, "GIT_SSH_COMMAND"); v != "ssh -o BatchMode=yes" {
		t.Fatalf("GIT_SSH_COMMAND = %q, want ssh -o BatchMode=yes", v)
	}

	// Custom GIT_SSH_COMMAND must be preserved.
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /custom/key")
	envCustom := buildGitEnv(Options{AllowFileProtocol: true, NonInteractive: true}, nil)
	if v := lookupEnv(envCustom, "GIT_ALLOW_PROTOCOL"); v != "https:ssh:file" {
		t.Fatalf("GIT_ALLOW_PROTOCOL = %q, want https:ssh:file", v)
	}
	if v := lookupEnv(envCustom, "GIT_SSH_COMMAND"); v != "ssh -i /custom/key" {
		t.Fatalf("GIT_SSH_COMMAND = %q, want preserved custom value", v)
	}
}

func lookupEnv(env []string, key string) string {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}

func TestTreeAndFilterPrefix(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	tree, err := eng.Tree(context.Background(), Source{URL: fx.bareURL})
	if err != nil {
		t.Fatalf("Tree failed: %v", err)
	}

	byPath := make(map[string]Entry, len(tree.Entries))
	for _, e := range tree.Entries {
		byPath[e.Path] = e
	}

	if e, ok := byPath["scripts/run.sh"]; !ok || e.Kind != KindFile || !e.Executable {
		t.Fatalf("expected executable scripts/run.sh, got %+v (ok=%v)", e, ok)
	}
	if e, ok := byPath["links/valid.txt"]; !ok || e.Kind != KindSymlink {
		t.Fatalf("expected symlink links/valid.txt, got %+v (ok=%v)", e, ok)
	}
	if e, ok := byPath["submod"]; !ok || e.Kind != KindSubmodule {
		t.Fatalf("expected submodule submod, got %+v (ok=%v)", e, ok)
	}
	for _, special := range []string{"special/[test].txt", "special/space file.txt", "special/שלום.txt"} {
		if _, ok := byPath[special]; !ok {
			t.Fatalf("expected special filename %q in tree", special)
		}
	}

	srcEntries := tree.FilterPrefix("src/")
	if len(srcEntries) != 2 {
		t.Fatalf("FilterPrefix(src/) returned %d entries (%+v), want 2", len(srcEntries), srcEntries)
	}
	allEntries := tree.FilterPrefix("")
	if len(allEntries) != len(tree.Entries) {
		t.Fatalf("FilterPrefix('') returned %d entries, want %d", len(allEntries), len(tree.Entries))
	}
}

func TestFetchExportCone(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatalf("selection.New failed: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "export-cone")
	var stages []string
	res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, func(ev Event) {
		stages = append(stages, ev.Stage)
	})
	if err != nil {
		t.Fatalf("Fetch Export cone failed: %v", err)
	}

	if !res.ConeMode {
		t.Fatalf("expected ConeMode=true for folder-only selection")
	}
	if res.FilesCopied != 2 {
		t.Fatalf("FilesCopied = %d, want 2", res.FilesCopied)
	}
	if len(stages) == 0 {
		t.Fatalf("expected progress events to be emitted")
	}

	assertExists(t, filepath.Join(outDir, "src", "app", "main.go"))
	assertExists(t, filepath.Join(outDir, "src", "lib", "util.go"))
	// Root files and .git must NOT leak into Export output.
	assertNotExists(t, filepath.Join(outDir, "README.md"))
	assertNotExists(t, filepath.Join(outDir, ".git"))
}

func TestFetchExportNonConeSpecialCharsSymlinksExec(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{
		"special/[test].txt",
		"special/space file.txt",
		"special/שלום.txt",
		"scripts/run.sh",
		"links/target.txt",
		"links/valid.txt",
		"links/dangling.txt",
	})
	if err != nil {
		t.Fatalf("selection.New failed: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "export-noncone")
	res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("Fetch Export non-cone failed: %v", err)
	}

	if res.ConeMode {
		t.Fatalf("expected ConeMode=false for file selection")
	}
	if res.FilesCopied != 7 {
		t.Fatalf("FilesCopied = %d, want 7", res.FilesCopied)
	}

	assertExists(t, filepath.Join(outDir, "special", "[test].txt"))
	assertExists(t, filepath.Join(outDir, "special", "space file.txt"))
	assertExists(t, filepath.Join(outDir, "special", "שלום.txt"))

	// Executable bit preserved on scripts/run.sh (Unix).
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(outDir, "scripts", "run.sh"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&0o111 == 0 {
			t.Fatalf("expected executable bit on scripts/run.sh, got mode %v", fi.Mode())
		}
	}

	// Valid symlink preserved.
	target, err := os.Readlink(filepath.Join(outDir, "links", "valid.txt"))
	if err != nil {
		t.Fatalf("expected links/valid.txt to be a symlink: %v", err)
	}
	if target != "target.txt" {
		t.Fatalf("symlink target = %q, want target.txt", target)
	}

	// Dangling symlink warning present.
	if !containsWarning(res.Warnings, "dangling symlink") {
		t.Fatalf("expected dangling symlink warning, got warnings: %v", res.Warnings)
	}
}

func TestFetchSparseClone(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatalf("selection.New failed: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "sparse-clone")
	res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, SparseClone, nil)
	if err != nil {
		t.Fatalf("Fetch SparseClone failed: %v", err)
	}

	if !res.ConeMode {
		t.Fatalf("expected ConeMode=true")
	}
	assertExists(t, filepath.Join(outDir, ".git"))
	assertExists(t, filepath.Join(outDir, "src", "app", "main.go"))
	assertNotExists(t, filepath.Join(outDir, "docs", "guide.md"))
	// Must be self-contained (no alternates file).
	assertNotExists(t, filepath.Join(outDir, ".git", "objects", "info", "alternates"))

	// Verify git status works inside the sparse clone.
	statusOut := runFixtureGit(t, outDir, "status", "--short")
	if statusOut != "" {
		t.Fatalf("expected clean git status in sparse clone, got %q", statusOut)
	}
}

func TestFetchSparseClonePreservesDestination(t *testing.T) {
	fx := buildFixtureRepo(t)
	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		force   bool
		wantErr error
	}{
		{name: "destination filled during fetch", wantErr: ErrOutputConflict},
		{name: "cancelled before forced replacement", force: true, wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "output")
			marker := filepath.Join(outDir, "keep.txt")
			writeDestination := func() {
				t.Helper()
				if err := os.Mkdir(outDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, []byte("previous content"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.force {
				writeDestination()
			}
			eng := New(Options{AllowFileProtocol: true, NonInteractive: true, Force: tc.force})
			_, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, outDir, SparseClone, func(event Event) {
				if event.Stage != "copy" || event.Percent != 0 {
					return
				}
				if tc.force {
					cancel()
				} else {
					writeDestination()
				}
			})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Fetch error = %v, want %v", err, tc.wantErr)
			}
			if got, err := os.ReadFile(marker); err != nil || string(got) != "previous content" {
				t.Errorf("previous destination content = (%q, %v)", got, err)
			}
			assertNotExists(t, filepath.Join(outDir, ".git"))
			entries, err := os.ReadDir(filepath.Dir(outDir))
			if err != nil || len(entries) != 1 {
				t.Errorf("destination parent entries = (%v, %v), want only the original output", entries, err)
			}
		})
	}
}

func TestFetchOutputConflictAndForce(t *testing.T) {
	fx := buildFixtureRepo(t)
	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "existing")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "keep.txt"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	engNoForce := New(Options{AllowFileProtocol: true, Force: false, NonInteractive: true})
	_, err = engNoForce.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if !errors.Is(err, ErrOutputConflict) {
		t.Fatalf("expected ErrOutputConflict without Force, got %v", err)
	}

	engForce := New(Options{AllowFileProtocol: true, Force: true, NonInteractive: true})
	res, err := engForce.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("expected Fetch with Force=true to succeed, got %v", err)
	}
	if res.FilesCopied != 1 {
		t.Fatalf("FilesCopied = %d, want 1", res.FilesCopied)
	}
	assertExists(t, filepath.Join(outDir, "docs", "guide.md"))
}

func TestFetchEscapingSymlinkRejected(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"badlinks/"})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "bad-out")
	_, err = eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if !errors.Is(err, ErrSymlinkEscape) {
		t.Fatalf("expected ErrSymlinkEscape, got %v", err)
	}
}

func TestFetchLFSPointerWarning(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"assets/"})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "lfs-out")
	res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("Fetch assets failed: %v", err)
	}
	if !res.LFSDetected {
		t.Fatalf("expected LFSDetected=true")
	}
	if !res.LFSPulled && !containsWarning(res.Warnings, "LFS") {
		t.Fatalf("expected LFS warning when LFS not pulled, got warnings: %v", res.Warnings)
	}
	assertExists(t, filepath.Join(outDir, "assets", "model.bin"))
}

func TestFetchSubmoduleWarning(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"submod", "docs/guide.md"})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "submod-out")
	res, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("Fetch with submodule failed: %v", err)
	}
	if !containsWarning(res.Warnings, "not fetched") {
		t.Fatalf("expected submodule 'not fetched' warning, got warnings: %v", res.Warnings)
	}
	assertExists(t, filepath.Join(outDir, "docs", "guide.md"))
}

func TestFetchRefsBranchTagCommitSHA(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatal(err)
	}

	// Branch ref (feature/extra has src/app/extra.go)
	branchOut := filepath.Join(t.TempDir(), "branch")
	resBranch, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL, Ref: fx.branchRef}, sel, branchOut, Export, nil)
	if err != nil {
		t.Fatalf("Fetch branch ref failed: %v", err)
	}
	if resBranch.FilesCopied != 3 {
		t.Fatalf("branch FilesCopied = %d, want 3", resBranch.FilesCopied)
	}
	assertExists(t, filepath.Join(branchOut, "src", "app", "extra.go"))

	// Tag ref (v1.0.0 does not have extra.go)
	tagOut := filepath.Join(t.TempDir(), "tag")
	resTag, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL, Ref: fx.tagRef}, sel, tagOut, Export, nil)
	if err != nil {
		t.Fatalf("Fetch tag ref failed: %v", err)
	}
	if resTag.FilesCopied != 2 {
		t.Fatalf("tag FilesCopied = %d, want 2", resTag.FilesCopied)
	}
	assertNotExists(t, filepath.Join(tagOut, "src", "app", "extra.go"))

	// Commit SHA ref (mainSHA)
	shaOut := filepath.Join(t.TempDir(), "sha")
	resSHA, err := eng.Fetch(context.Background(), Source{URL: fx.bareURL, Ref: fx.mainSHA}, sel, shaOut, Export, nil)
	if err != nil {
		t.Fatalf("Fetch commit SHA ref failed: %v", err)
	}
	if resSHA.FilesCopied != 2 {
		t.Fatalf("SHA FilesCopied = %d, want 2", resSHA.FilesCopied)
	}
	assertExists(t, filepath.Join(shaOut, "src", "app", "main.go"))

	// Tree by commit SHA
	treeSHA, err := eng.Tree(context.Background(), Source{URL: fx.bareURL, Ref: fx.mainSHA})
	if err != nil {
		t.Fatalf("Tree by commit SHA failed: %v", err)
	}
	if len(treeSHA.Entries) == 0 {
		t.Fatalf("expected non-empty tree for commit SHA")
	}
}

func TestFetch_CaseClashWarnings(t *testing.T) {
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

	// Add two blobs that differ only by case via git index so the test works
	// reliably even on case-insensitive filesystems.
	f1 := filepath.Join(workDir, "upper.tmp")
	f2 := filepath.Join(workDir, "lower.tmp")
	if err := os.WriteFile(f1, []byte("# UPPER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("# lower\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hash1 := runFixtureGit(t, workDir, "hash-object", "-w", f1)
	hash2 := runFixtureGit(t, workDir, "hash-object", "-w", f2)
	_ = os.Remove(f1)
	_ = os.Remove(f2)

	runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "100644,"+hash1+",docs/README.md")
	runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "100644,"+hash2+",docs/readme.md")
	runFixtureGit(t, workDir, "commit", "-m", "add case-clashing docs")
	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}

	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})
	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	res, err := eng.Fetch(context.Background(), Source{URL: bareURL}, sel, outDir, Export, nil)
	if err != nil {
		t.Fatalf("Fetch with case-clashing paths failed: %v", err)
	}
	if !containsWarning(res.Warnings, "case-insensitive filesystem conflict") {
		t.Fatalf("expected case-insensitive filesystem conflict warning, got %v", res.Warnings)
	}
	if !containsWarning(res.Warnings, "docs/README.md") || !containsWarning(res.Warnings, "docs/readme.md") {
		t.Fatalf("expected both clashing paths in warning, got %v", res.Warnings)
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected %s to exist, got error: %v", path, err)
	}
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s not to exist, got err=%v", path, err)
	}
}

func containsWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

func TestNoCacheRefsTreeAndFetch(t *testing.T) {
	fx := buildFixtureRepo(t)
	eng := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		NoCache:           true,
	})
	ctx := context.Background()

	sel, err := selection.New([]string{"src/"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. NoCache + full commit SHA in Tree, Export, and SparseClone.
	treeSHA, err := eng.Tree(ctx, Source{URL: fx.bareURL, Ref: fx.mainSHA})
	if err != nil {
		t.Fatalf("NoCache Tree(full SHA) failed: %v", err)
	}
	if !hasEntryPath(treeSHA.Entries, "src/app/main.go") || hasEntryPath(treeSHA.Entries, "src/app/extra.go") {
		t.Fatalf("unexpected tree entries for mainSHA: %+v", treeSHA.Entries)
	}

	exportSHA := filepath.Join(t.TempDir(), "export-sha")
	resExportSHA, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.mainSHA}, sel, exportSHA, Export, nil)
	if err != nil {
		t.Fatalf("NoCache Fetch(Export, full SHA) failed: %v", err)
	}
	if resExportSHA.FilesCopied != 2 {
		t.Fatalf("export SHA FilesCopied = %d, want 2", resExportSHA.FilesCopied)
	}
	assertExists(t, filepath.Join(exportSHA, "src", "app", "main.go"))

	cloneSHA := filepath.Join(t.TempDir(), "clone-sha")
	resCloneSHA, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.mainSHA}, sel, cloneSHA, SparseClone, nil)
	if err != nil {
		t.Fatalf("NoCache Fetch(SparseClone, full SHA) failed: %v", err)
	}
	if resCloneSHA.FilesCopied == 0 {
		t.Fatalf("expected non-zero FilesCopied for SparseClone SHA")
	}
	assertExists(t, filepath.Join(cloneSHA, ".git"))
	assertExists(t, filepath.Join(cloneSHA, "src", "app", "main.go"))
	if head := runFixtureGit(t, cloneSHA, "rev-parse", "HEAD"); head != fx.mainSHA {
		t.Fatalf("SparseClone SHA HEAD = %s, want %s", head, fx.mainSHA)
	}

	// 2. NoCache + short commit SHA exercises isShortHexSHA -> clearDirIfExists -> fetchCommitSHA path.
	shortSHA := fx.mainSHA[:10]
	treeShort, shortErr := eng.Tree(ctx, Source{URL: fx.bareURL, Ref: shortSHA})
	if shortErr == nil {
		if !hasEntryPath(treeShort.Entries, "src/app/main.go") {
			t.Fatalf("short SHA tree missing src/app/main.go")
		}
	} else if !errors.Is(shortErr, ErrUnsupportedSHA) && !strings.Contains(strings.ToLower(shortErr.Error()), "ref") {
		t.Fatalf("unexpected error for short SHA %s: %v", shortSHA, shortErr)
	}

	// 3. NoCache + branch ref in Tree, Export, and SparseClone.
	treeBranch, err := eng.Tree(ctx, Source{URL: fx.bareURL, Ref: fx.branchRef})
	if err != nil {
		t.Fatalf("NoCache Tree(branch) failed: %v", err)
	}
	if !hasEntryPath(treeBranch.Entries, "src/app/extra.go") {
		t.Fatalf("expected src/app/extra.go on branch %s", fx.branchRef)
	}

	exportBranch := filepath.Join(t.TempDir(), "export-branch")
	resExportBranch, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.branchRef}, sel, exportBranch, Export, nil)
	if err != nil {
		t.Fatalf("NoCache Fetch(Export, branch) failed: %v", err)
	}
	if resExportBranch.FilesCopied != 3 {
		t.Fatalf("export branch FilesCopied = %d, want 3", resExportBranch.FilesCopied)
	}
	assertExists(t, filepath.Join(exportBranch, "src", "app", "extra.go"))

	cloneBranch := filepath.Join(t.TempDir(), "clone-branch")
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.branchRef}, sel, cloneBranch, SparseClone, nil); err != nil {
		t.Fatalf("NoCache Fetch(SparseClone, branch) failed: %v", err)
	}
	assertExists(t, filepath.Join(cloneBranch, ".git"))
	assertExists(t, filepath.Join(cloneBranch, "src", "app", "extra.go"))

	// 4. NoCache + tag ref in Tree, Export, and SparseClone.
	treeTag, err := eng.Tree(ctx, Source{URL: fx.bareURL, Ref: fx.tagRef})
	if err != nil {
		t.Fatalf("NoCache Tree(tag) failed: %v", err)
	}
	if hasEntryPath(treeTag.Entries, "src/app/extra.go") {
		t.Fatalf("did not expect src/app/extra.go on tag %s", fx.tagRef)
	}

	exportTag := filepath.Join(t.TempDir(), "export-tag")
	resExportTag, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.tagRef}, sel, exportTag, Export, nil)
	if err != nil {
		t.Fatalf("NoCache Fetch(Export, tag) failed: %v", err)
	}
	if resExportTag.FilesCopied != 2 {
		t.Fatalf("export tag FilesCopied = %d, want 2", resExportTag.FilesCopied)
	}

	cloneTag := filepath.Join(t.TempDir(), "clone-tag")
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.tagRef}, sel, cloneTag, SparseClone, nil); err != nil {
		t.Fatalf("NoCache Fetch(SparseClone, tag) failed: %v", err)
	}
	assertExists(t, filepath.Join(cloneTag, ".git"))
	assertNotExists(t, filepath.Join(cloneTag, "src", "app", "extra.go"))
}

func TestHexSHAHelpersAndPartialCloneAndClearDir(t *testing.T) {
	t.Run("isAllHex isShortHexSHA isFullHexSHA", func(t *testing.T) {
		sha40 := strings.Repeat("a", 40)
		sha64 := strings.Repeat("F", 64)

		if isAllHex("") || isAllHex("12345g") || !isAllHex("0123456789abcdefABCDEF") {
			t.Fatal("isAllHex returned unexpected result")
		}
		if !isFullHexSHA(sha40) || !isFullHexSHA(sha64) || isFullHexSHA("abcdef0") || isFullHexSHA(strings.Repeat("z", 40)) {
			t.Fatal("isFullHexSHA returned unexpected result")
		}
		if !isShortHexSHA("abcdef0") || !isShortHexSHA(strings.Repeat("9", 39)) || isShortHexSHA("abc123") || isShortHexSHA(sha40) || isShortHexSHA("abcdefg") {
			t.Fatal("isShortHexSHA returned unexpected result")
		}
	})

	t.Run("isPartialCloneUnsupported", func(t *testing.T) {
		positives := []string{
			"warning: filtering not recognized by server",
			"fatal: uploadpack.allowFilter is disabled",
			"error: invalid filter-spec 'blob:none'",
			"fatal: remote does not support filter requests",
			"error: partial clone is not supported by this host",
		}
		for _, s := range positives {
			if !isPartialCloneUnsupported(s) {
				t.Errorf("isPartialCloneUnsupported(%q) = false, want true", s)
			}
		}
		negatives := []string{
			"",
			"fatal: repository not found",
			"fatal: authentication failed",
			"fatal: remote branch foo not found",
		}
		for _, s := range negatives {
			if isPartialCloneUnsupported(s) {
				t.Errorf("isPartialCloneUnsupported(%q) = true, want false", s)
			}
		}
	})

	t.Run("clearDirIfExists", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if err := clearDirIfExists(missing); err != nil {
			t.Fatalf("clearDirIfExists(missing) = %v, want nil", err)
		}

		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("hi"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "top.txt"), []byte("top"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := clearDirIfExists(dir); err != nil {
			t.Fatalf("clearDirIfExists(populated) = %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected empty dir after clearDirIfExists, got %d entries", len(entries))
		}

		filePath := filepath.Join(t.TempDir(), "regular-file")
		if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := clearDirIfExists(filePath); err == nil {
			t.Fatal("expected error when clearDirIfExists called on a regular file")
		}
	})
}

func TestParseLsTreeEdgeCases(t *testing.T) {
	t.Run("empty input", func(t *testing.T) {
		got, err := parseLsTree(nil)
		if err != nil || got != nil {
			t.Fatalf("parseLsTree(nil) = (%v, %v), want (nil, nil)", got, err)
		}
		got, err = parseLsTree([]byte{})
		if err != nil || got != nil {
			t.Fatalf("parseLsTree(empty) = (%v, %v), want (nil, nil)", got, err)
		}
	})

	t.Run("malformed records", func(t *testing.T) {
		if _, err := parseLsTree([]byte("100644 blob abcdef no-tab-here\x00")); err == nil {
			t.Fatal("expected error for record missing tab")
		}
		if _, err := parseLsTree([]byte("100644 blob\tmissing-hash.txt\x00")); err == nil {
			t.Fatal("expected error for record with <3 metadata fields")
		}
	})

	t.Run("all entry kinds and special filenames", func(t *testing.T) {
		raw := strings.Join([]string{
			"100644 blob 1111111111111111111111111111111111111111\tdir with spaces/file name.txt",
			"100755 blob 2222222222222222222222222222222222222222\tscripts/שלום.sh",
			"040000 tree 3333333333333333333333333333333333333333\tnested/subdir",
			"120000 blob 4444444444444444444444444444444444444444\tlinks/日本語.link",
			"160000 commit 5555555555555555555555555555555555555555\tvendor/sub",
			"100644 blob 6666666666666666666666666666666666666666\tweird/tab\tin\tname.txt",
		}, "\x00") + "\x00"

		entries, err := parseLsTree([]byte(raw))
		if err != nil {
			t.Fatalf("parseLsTree failed: %v", err)
		}
		if len(entries) != 6 {
			t.Fatalf("len(entries) = %d, want 6", len(entries))
		}
		if entries[0].Kind != KindFile || entries[0].Executable || entries[0].Path != "dir with spaces/file name.txt" {
			t.Errorf("entries[0] = %+v", entries[0])
		}
		if entries[1].Kind != KindFile || !entries[1].Executable || entries[1].Path != "scripts/שלום.sh" {
			t.Errorf("entries[1] = %+v", entries[1])
		}
		if entries[2].Kind != KindDir || entries[2].Path != "nested/subdir" {
			t.Errorf("entries[2] = %+v", entries[2])
		}
		if entries[3].Kind != KindSymlink || entries[3].Path != "links/日本語.link" {
			t.Errorf("entries[3] = %+v", entries[3])
		}
		if entries[4].Kind != KindSubmodule || entries[4].Path != "vendor/sub" {
			t.Errorf("entries[4] = %+v", entries[4])
		}
		if entries[5].Kind != KindFile || entries[5].Path != "weird/tab\tin\tname.txt" {
			t.Errorf("entries[5] = %+v, want preserved tabs in filename", entries[5])
		}
	})
}

func TestIsLFSPointerFileAndDetectEdgeCases(t *testing.T) {
	dir := t.TempDir()

	validPtr := filepath.Join(dir, "valid.bin")
	if err := os.WriteFile(validPtr, []byte(lfsPointerHeader+"\noid sha256:0000\nsize 10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := isLFSPointerFile(validPtr); err != nil || !ok {
		t.Fatalf("isLFSPointerFile(valid) = (%v, %v), want (true, nil)", ok, err)
	}

	// Oversized file (> 1024 bytes) starting with LFS header must NOT be treated as a pointer.
	oversized := filepath.Join(dir, "oversized.bin")
	bigContent := lfsPointerHeader + "\n" + strings.Repeat("x", maxLFSPointerBytes)
	if err := os.WriteFile(oversized, []byte(bigContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := isLFSPointerFile(oversized); err != nil || ok {
		t.Fatalf("isLFSPointerFile(oversized) = (%v, %v), want (false, nil)", ok, err)
	}

	// Empty file.
	emptyFile := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := isLFSPointerFile(emptyFile); err != nil || ok {
		t.Fatalf("isLFSPointerFile(empty) = (%v, %v), want (false, nil)", ok, err)
	}

	// Normal non-LFS text file.
	plainText := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(plainText, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := isLFSPointerFile(plainText); err != nil || ok {
		t.Fatalf("isLFSPointerFile(plain) = (%v, %v), want (false, nil)", ok, err)
	}

	// Directory returns false, nil.
	if ok, err := isLFSPointerFile(dir); err != nil || ok {
		t.Fatalf("isLFSPointerFile(dir) = (%v, %v), want (false, nil)", ok, err)
	}

	// Symlink returns false, nil.
	linkPath := filepath.Join(dir, "link.bin")
	if err := os.Symlink(validPtr, linkPath); err != nil {
		t.Fatal(err)
	}
	if ok, err := isLFSPointerFile(linkPath); err != nil || ok {
		t.Fatalf("isLFSPointerFile(symlink) = (%v, %v), want (false, nil)", ok, err)
	}

	// Missing file returns ErrNotExist.
	if _, err := isLFSPointerFile(filepath.Join(dir, "missing.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("isLFSPointerFile(missing) err = %v, want os.ErrNotExist", err)
	}

	// detectLFSPointers skips non-file entries and missing files, and rejects invalid repo paths.
	ok, err := detectLFSPointers(dir, []Entry{
		{Path: "subdir", Kind: KindDir},
		{Path: "link.bin", Kind: KindSymlink},
		{Path: "submod", Kind: KindSubmodule},
		{Path: "not-checked-out.txt", Kind: KindFile},
		{Path: "plain.txt", Kind: KindFile},
	})
	if err != nil || ok {
		t.Fatalf("detectLFSPointers(non-LFS) = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := detectLFSPointers(dir, []Entry{{Path: "../escape.txt", Kind: KindFile}}); err == nil {
		t.Fatal("expected error for invalid repo path in detectLFSPointers")
	}
}

func TestClassifyGitErrorAndParseGitVersionEdgeCases(t *testing.T) {
	t.Run("ParseGitVersion edge cases", func(t *testing.T) {
		if maj, min, patch, err := ParseGitVersion("2.43.1"); err != nil || maj != 2 || min != 43 || patch != 1 {
			t.Fatalf("ParseGitVersion(bare) = (%d,%d,%d,%v), want (2,43,1,nil)", maj, min, patch, err)
		}
		if maj, min, patch, err := ParseGitVersion("git version 2.43"); err != nil || maj != 2 || min != 43 || patch != 0 {
			t.Fatalf("ParseGitVersion(2-part) = (%d,%d,%d,%v), want (2,43,0,nil)", maj, min, patch, err)
		}
		for _, bad := range []string{
			"git version 2",
			"git version x.1.0",
			"git version 2.x.0",
			"git version 2.43.x",
		} {
			if _, _, _, err := ParseGitVersion(bad); err == nil {
				t.Errorf("ParseGitVersion(%q) = nil error, want error", bad)
			}
		}
	})

	t.Run("classifyGitError", func(t *testing.T) {
		baseErr := errors.New("exit status 128")

		if err := classifyGitError(context.Canceled, "", []string{"clone"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if err := classifyGitError(context.DeadlineExceeded, "", []string{"clone"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}

		cases := []struct {
			name   string
			stderr string
			want   error
		}{
			{name: "auth failed", stderr: "fatal: Authentication failed for repo", want: ErrAuthFailed},
			{name: "username prompt", stderr: "fatal: could not read Username for 'https://github.com'", want: ErrAuthFailed},
			{name: "terminal prompts", stderr: "fatal: terminal prompts disabled", want: ErrAuthFailed},
			{name: "publickey", stderr: "git@github.com: Permission denied (publickey).", want: ErrAuthFailed},
			{name: "host key", stderr: "Host key verification failed.", want: ErrAuthFailed},
			{name: "repo not found", stderr: "ERROR: Repository not found.", want: ErrAuthFailed},
			{name: "http 401", stderr: "fatal: HTTP 401 unauthorized", want: ErrAuthFailed},
			{name: "http 403", stderr: "fatal: The requested URL returned error: 403", want: ErrAuthFailed},
			{name: "not our ref", stderr: "fatal: remote error: upload-pack: not our ref deadbeef", want: ErrUnsupportedSHA},
			{name: "unadvertised object", stderr: "error: Server does not allow request for unadvertised object", want: ErrUnsupportedSHA},
			{name: "resolve host", stderr: "fatal: Could not resolve host: github.com", want: ErrNetworkFailed},
			{name: "unable to access", stderr: "fatal: unable to access 'https://github.com/a/b': error", want: ErrNetworkFailed},
			{name: "connection refused", stderr: "fatal: Connection refused", want: ErrNetworkFailed},
			{name: "connection timed out", stderr: "fatal: Connection timed out", want: ErrNetworkFailed},
			{name: "network unreachable", stderr: "fatal: Network is unreachable", want: ErrNetworkFailed},
			{name: "failed to connect", stderr: "fatal: Failed to connect to github.com port 443", want: ErrNetworkFailed},
		}
		for _, tc := range cases {
			err := classifyGitError(baseErr, tc.stderr, []string{"fetch"})
			if !errors.Is(err, tc.want) {
				t.Errorf("%s: classifyGitError() = %v, want %v", tc.name, err, tc.want)
			}
		}

		// Empty stderr falls back to runErr, and empty args still formats cleanly.
		generic := classifyGitError(baseErr, "", nil)
		if !strings.Contains(generic.Error(), "exit status 128") {
			t.Errorf("generic error = %q, want exit status 128", generic.Error())
		}
	})
}

func TestBuildGitEnvExtraProtections(t *testing.T) {
	t.Setenv("SEEGIT_EXISTING_VAR", "old")
	env := buildGitEnv(Options{AllowFileProtocol: false, NonInteractive: false}, []string{
		"GIT_ALLOW_PROTOCOL=file:http:https:ssh",
		"git_allow_protocol=file",
		"MALFORMED_ENTRY_WITHOUT_EQUALS",
		"=empty-key",
		"SEEGIT_EXISTING_VAR=new",
		"SEEGIT_CUSTOM_KEY=custom-val",
	})

	if v := lookupEnv(env, "GIT_ALLOW_PROTOCOL"); v != "https:ssh" {
		t.Fatalf("GIT_ALLOW_PROTOCOL was weakened to %q, want https:ssh", v)
	}
	if v := lookupEnv(env, "SEEGIT_EXISTING_VAR"); v != "new" {
		t.Fatalf("SEEGIT_EXISTING_VAR = %q, want new", v)
	}
	if v := lookupEnv(env, "SEEGIT_CUSTOM_KEY"); v != "custom-val" {
		t.Fatalf("SEEGIT_CUSTOM_KEY = %q, want custom-val", v)
	}
}

func TestCheckPreflightAndPartialCloneFallbackWithWrapperGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell wrapper script test")
	}

	writeFakeGit := func(t *testing.T, script string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "fake-git")
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	ctx := context.Background()

	// 1. Old git version triggers ErrGitTooOld.
	oldGit := writeFakeGit(t, `echo "git version 2.36.0"`)
	if _, err := New(Options{GitBinary: oldGit}).CheckPreflight(ctx); !errors.Is(err, ErrGitTooOld) {
		t.Fatalf("expected ErrGitTooOld, got %v", err)
	}

	// 2. Garbage git version triggers parse error.
	badVerGit := writeFakeGit(t, `echo "not-a-git-version"`)
	if _, err := New(Options{GitBinary: badVerGit}).CheckPreflight(ctx); err == nil {
		t.Fatal("expected parse error for unparseable git version")
	}

	// 3. Failing --version triggers error.
	failGit := writeFakeGit(t, `echo "boom" >&2; exit 1`)
	if _, err := New(Options{GitBinary: failGit}).CheckPreflight(ctx); err == nil {
		t.Fatal("expected error when git --version fails")
	}

	// 4. Wrapper git that rejects --filter=blob:none with "filtering not recognized"
	// exercises the partial-clone fallback paths in cloneBlobless, fetchCommitSHA, and refreshCachedRepo.
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("real git not found")
	}
	noFilterGit := writeFakeGit(t, `for arg in "$@"; do
  if [ "$arg" = "--filter=blob:none" ]; then
    echo "fatal: filtering not recognized by server" >&2
    exit 128
  fi
done
exec "`+realGit+`" "$@"`)

	fx := buildFixtureRepo(t)
	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}

	// Exercise cloneBlobless fallback (NoCache + branch).
	engNoCache := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		NoCache:           true,
		GitBinary:         noFilterGit,
	})
	out1 := filepath.Join(t.TempDir(), "fallback-clone")
	res1, err := engNoCache.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.branchRef}, sel, out1, Export, nil)
	if err != nil {
		t.Fatalf("cloneBlobless fallback Fetch failed: %v", err)
	}
	if !containsWarning(res1.Warnings, "partial clone") {
		t.Fatalf("expected partial clone fallback warning, got %v", res1.Warnings)
	}

	// Exercise fetchCommitSHA fallback (NoCache + full SHA).
	out2 := filepath.Join(t.TempDir(), "fallback-sha")
	res2, err := engNoCache.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.mainSHA}, sel, out2, Export, nil)
	if err != nil {
		t.Fatalf("fetchCommitSHA fallback Fetch failed: %v", err)
	}
	if !containsWarning(res2.Warnings, "partial clone") {
		t.Fatalf("expected partial clone fallback warning for SHA, got %v", res2.Warnings)
	}

	// Exercise refreshCachedRepo fallback (cached repo refresh).
	cacheDir := filepath.Join(t.TempDir(), "cache-fb")
	engCached := New(Options{
		AllowFileProtocol: true,
		NonInteractive:    true,
		CacheDir:          cacheDir,
		GitBinary:         noFilterGit,
	})
	if _, err := engCached.Tree(ctx, Source{URL: fx.bareURL}); err != nil {
		t.Fatalf("initial cached Tree with fallback failed: %v", err)
	}
	out3 := filepath.Join(t.TempDir(), "fallback-cached")
	res3, err := engCached.Fetch(ctx, Source{URL: fx.bareURL, Ref: fx.tagRef}, sel, out3, Export, nil)
	if err != nil {
		t.Fatalf("refreshCachedRepo fallback Fetch failed: %v", err)
	}
	if !containsWarning(res3.Warnings, "partial clone") {
		t.Fatalf("expected partial clone fallback warning on cache refresh, got %v", res3.Warnings)
	}
}

func TestDeliverSparseClone(t *testing.T) {
	for _, tc := range []struct {
		name        string
		createClone bool
	}{
		{name: "publishes replacement", createClone: true},
		{name: "restores output on rename failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			staged := filepath.Join(parent, "staged")
			out := filepath.Join(parent, "output")
			if err := os.Mkdir(out, 0o755); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(out, "old.txt")
			if err := os.WriteFile(old, []byte("previous content"), 0o644); err != nil {
				t.Fatal(err)
			}
			if tc.createClone {
				if err := os.Mkdir(staged, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(staged, "new.txt"), []byte("replacement"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			warning, err := deliverSparseClone(staged, out, true)
			if warning != "" {
				t.Errorf("unexpected delivery warning: %s", warning)
			}
			if tc.createClone {
				if err != nil {
					t.Fatalf("deliverSparseClone failed: %v", err)
				}
				assertNotExists(t, old)
				assertExists(t, filepath.Join(out, "new.txt"))
			} else {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("delivery error = %v, want missing staged clone", err)
				}
				if got, err := os.ReadFile(old); err != nil || string(got) != "previous content" {
					t.Errorf("previous output = (%q, %v)", got, err)
				}
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != "output" {
				t.Errorf("destination parent entries = (%v, %v), want only the output", entries, err)
			}
		})
	}
}

func TestFetchValidationAndOutputFileConflict(t *testing.T) {
	fx := buildFixtureRepo(t)
	ctx := context.Background()
	eng := New(Options{AllowFileProtocol: true, NonInteractive: true})

	sel, err := selection.New([]string{"docs/"})
	if err != nil {
		t.Fatal(err)
	}

	// Empty selection.
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, selection.Selection{}, t.TempDir(), Export, nil); !errors.Is(err, ErrEmptySelection) {
		t.Fatalf("expected ErrEmptySelection, got %v", err)
	}
	// Empty output dir.
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, "   ", Export, nil); err == nil {
		t.Fatal("expected error for empty output dir")
	}
	// Disallowed file:// URL when AllowFileProtocol is false.
	strictEng := New(Options{AllowFileProtocol: false, NonInteractive: true})
	if _, err := strictEng.Tree(ctx, Source{URL: fx.bareURL}); err == nil {
		t.Fatal("expected error for disallowed file:// URL in Tree")
	}
	if _, err := strictEng.Fetch(ctx, Source{URL: fx.bareURL}, sel, filepath.Join(t.TempDir(), "out"), Export, nil); err == nil {
		t.Fatal("expected error for disallowed file:// URL in Fetch")
	}
	// Invalid ref.
	if _, err := eng.Tree(ctx, Source{URL: fx.bareURL, Ref: "-badref"}); err == nil {
		t.Fatal("expected error for invalid ref in Tree")
	}
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL, Ref: "-badref"}, sel, filepath.Join(t.TempDir(), "out"), Export, nil); err == nil {
		t.Fatal("expected error for invalid ref in Fetch")
	}
	// Unsupported mode.
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, filepath.Join(t.TempDir(), "out"), Mode(99), nil); err == nil {
		t.Fatal("expected error for unsupported mode")
	}

	// Output path is an existing regular file: conflict without Force, replaced with Force.
	conflictFile := filepath.Join(t.TempDir(), "out-is-file")
	if err := os.WriteFile(conflictFile, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Fetch(ctx, Source{URL: fx.bareURL}, sel, conflictFile, Export, nil); !errors.Is(err, ErrOutputConflict) {
		t.Fatalf("expected ErrOutputConflict when output is a file, got %v", err)
	}
	forceEng := New(Options{AllowFileProtocol: true, NonInteractive: true, Force: true})
	if _, err := forceEng.Fetch(ctx, Source{URL: fx.bareURL}, sel, conflictFile, Export, nil); err != nil {
		t.Fatalf("expected Force=true to replace conflicting file, got %v", err)
	}
	assertExists(t, filepath.Join(conflictFile, "docs", "guide.md"))
}

func TestTypesStringAndFilterPrefixEdgeCases(t *testing.T) {
	if Export.String() != "export" || SparseClone.String() != "sparse-clone" || Mode(99).String() != "unknown" {
		t.Fatalf("unexpected Mode.String() values: %q %q %q", Export.String(), SparseClone.String(), Mode(99).String())
	}
	if KindFile.String() != "file" || KindDir.String() != "dir" || KindSymlink.String() != "symlink" || KindSubmodule.String() != "submodule" || EntryKind(99).String() != "unknown" {
		t.Fatalf("unexpected EntryKind.String() values")
	}

	var nilTree *Tree
	if got := nilTree.FilterPrefix("src"); got != nil {
		t.Fatalf("nilTree.FilterPrefix = %v, want nil", got)
	}
	emptyTree := &Tree{}
	if got := emptyTree.FilterPrefix("src"); got != nil {
		t.Fatalf("emptyTree.FilterPrefix = %v, want nil", got)
	}
	tree := &Tree{Entries: []Entry{
		{Path: "README.md", Kind: KindFile},
		{Path: "src/main.go", Kind: KindFile},
	}}
	if got := tree.FilterPrefix("."); len(got) != 2 {
		t.Fatalf("FilterPrefix('.') len = %d, want 2", len(got))
	}
	if got := tree.FilterPrefix("README.md"); len(got) != 1 || got[0].Path != "README.md" {
		t.Fatalf("FilterPrefix('README.md') = %+v", got)
	}
}
