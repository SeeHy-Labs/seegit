package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/selection"
	"github.com/SeeHy-Labs/seegit/internal/tui"
	"github.com/SeeHy-Labs/seegit/internal/updater"
)

type cliFixtureRepo struct {
	bareURL   string
	branchRef string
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

func buildCLIFixtureRepo(t *testing.T) cliFixtureRepo {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	configPath := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(configPath, []byte("[core]\n  autocrlf = false\n  symlinks = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", configPath)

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

	writeFile("README.md", "# CLI Fixture Repo\n", 0o644)
	writeFile("ROOT_ONLY.txt", "root only content\n", 0o644)
	writeFile("src/app/main.go", "package main\n\nfunc main() {}\n", 0o644)
	writeFile("docs/guide.md", "# Guide\n", 0o644)

	// Symlinks: valid relative and dangling
	writeFile("links/target.txt", "target content\n", 0o644)
	if err := os.Symlink("target.txt", filepath.Join(workDir, "links", "valid.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.txt", filepath.Join(workDir, "links", "dangling.txt")); err != nil {
		t.Fatal(err)
	}

	// Synthetic LFS pointer file
	lfsPointer := "version https://git-lfs.github.com/spec/v1\n" +
		"oid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\n" +
		"size 12345\n"
	writeFile("assets/model.bin", lfsPointer, 0o644)

	runFixtureGit(t, workDir, "add", "-A")
	runFixtureGit(t, workDir, "update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,submod")
	runFixtureGit(t, workDir, "commit", "-m", "initial commit")

	runFixtureGit(t, workDir, "checkout", "-b", "feature/extra")
	writeFile("src/app/extra.go", "package main\n\nconst Extra = true\n", 0o644)
	runFixtureGit(t, workDir, "add", "src/app/extra.go")
	runFixtureGit(t, workDir, "commit", "-m", "feature commit")
	runFixtureGit(t, workDir, "checkout", "main")

	runFixtureGit(t, root, "clone", "--bare", workDir, bareDir)
	runFixtureGit(t, bareDir, "config", "uploadpack.allowFilter", "true")

	bareURL := "file://" + filepath.ToSlash(bareDir)
	if runtime.GOOS == "windows" {
		bareURL = "file:///" + filepath.ToSlash(bareDir)
	}

	return cliFixtureRepo{
		bareURL:   bareURL,
		branchRef: "feature/extra",
	}
}

func runCLI(t *testing.T, opts RootOptions, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	cmd := NewRootCmd(opts)
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(context.Background())
	return outBuf.String(), errBuf.String(), err
}

func TestExitCodeMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "ok", err: nil, want: ExitOK},
		{name: "general error", err: errors.New("bad args"), want: ExitGeneral},
		{name: "auth failed", err: fmt.Errorf("clone: %w", engine.ErrAuthFailed), want: ExitAuth},
		{name: "network failed", err: fmt.Errorf("clone: %w", engine.ErrNetworkFailed), want: ExitNetwork},
		{name: "git not found", err: fmt.Errorf("preflight: %w", engine.ErrGitNotFound), want: ExitGitUnavailable},
		{name: "git too old", err: fmt.Errorf("preflight: %w", engine.ErrGitTooOld), want: ExitGitUnavailable},
		{name: "output conflict", err: fmt.Errorf("fetch: %w", engine.ErrOutputConflict), want: ExitOutputConflict},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExitCode(tc.err); got != tc.want {
				t.Fatalf("ExitCode(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}

func TestCLI_LsAndRef(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
		},
	}

	stdout, _, err := runCLI(t, opts, "ls", fx.bareURL)
	if err != nil {
		t.Fatalf("seegit ls failed: %v", err)
	}
	if ExitCode(err) != ExitOK {
		t.Fatalf("expected exit code 0, got %d", ExitCode(err))
	}
	for _, want := range []string{
		"README.md",
		"src/app/main.go",
		"links/valid.txt [symlink]",
		"submod [submodule]",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("ls output missing %q:\n%s", want, stdout)
		}
	}

	// Prefix filtering + --ref
	stdout, _, err = runCLI(t, opts, "ls", "--ref", fx.branchRef, fx.bareURL, "src/")
	if err != nil {
		t.Fatalf("seegit ls --ref failed: %v", err)
	}
	if !strings.Contains(stdout, "src/app/extra.go") {
		t.Errorf("expected src/app/extra.go in branch listing:\n%s", stdout)
	}
	if strings.Contains(stdout, "docs/guide.md") {
		t.Errorf("did not expect docs/guide.md under src/ prefix:\n%s", stdout)
	}
}

func TestCLI_GetExportAndForceConflict(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
		},
	}

	outDir := filepath.Join(t.TempDir(), "export-out")
	stdout, stderr, err := runCLI(t, opts, "get", fx.bareURL, "src/", "-o", outDir)
	if err != nil {
		t.Fatalf("seegit get export failed: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("expected clean stdout on seegit get, got %q", stdout)
	}
	if !strings.Contains(stderr, "done (export):") {
		t.Errorf("expected export summary on stderr, got:\n%s", stderr)
	}

	if _, err := os.Stat(filepath.Join(outDir, "src", "app", "main.go")); err != nil {
		t.Fatalf("expected exported file src/app/main.go: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export mode must not contain .git")
	}
	if _, err := os.Stat(filepath.Join(outDir, "ROOT_ONLY.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export mode must not leak root files")
	}

	// Running again on the non-empty output directory without --force must fail with exit code 5.
	_, _, err = runCLI(t, opts, "get", fx.bareURL, "docs/", "-o", outDir)
	if !errors.Is(err, engine.ErrOutputConflict) {
		t.Fatalf("expected ErrOutputConflict, got %v", err)
	}
	if ExitCode(err) != ExitOutputConflict {
		t.Fatalf("expected exit code %d, got %d", ExitOutputConflict, ExitCode(err))
	}

	// Running with --force must succeed.
	stdout, stderr, err = runCLI(t, opts, "get", fx.bareURL, "docs/", "-o", outDir, "--force")
	if err != nil {
		t.Fatalf("seegit get --force failed: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("expected clean stdout on seegit get --force, got %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(outDir, "docs", "guide.md")); err != nil {
		t.Fatalf("expected docs/guide.md after --force export: %v", err)
	}
}

func TestCLI_GetSparseCloneAndConeWarning(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
		},
	}

	outDir := filepath.Join(t.TempDir(), "clone-out")
	stdout, stderr, err := runCLI(t, opts, "get", fx.bareURL, "src/", "--clone", "-o", outDir)
	if err != nil {
		t.Fatalf("seegit get --clone failed: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("expected clean stdout on seegit get --clone, got %q", stdout)
	}
	if !strings.Contains(stderr, "cone mode") || !strings.Contains(stderr, "root-level") {
		t.Errorf("expected cone mode root-files warning on stderr, got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "done (sparse-clone):") {
		t.Errorf("expected sparse-clone summary on stderr, got:\n%s", stderr)
	}

	if _, err := os.Stat(filepath.Join(outDir, ".git")); err != nil {
		t.Fatalf("expected .git in sparse clone output: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "src", "app", "main.go")); err != nil {
		t.Fatalf("expected src/app/main.go in sparse clone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "ROOT_ONLY.txt")); err != nil {
		t.Fatalf("expected root-level file in cone sparse clone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "docs", "guide.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("did not expect unselected docs/guide.md in sparse clone")
	}
}

func TestCLI_GetWarnings(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
		},
	}

	outDir := filepath.Join(t.TempDir(), "warnings-out")
	stdout, stderr, err := runCLI(t, opts, "get", fx.bareURL, "submod", "links/dangling.txt", "assets/model.bin", "-o", outDir)
	if err != nil {
		t.Fatalf("seegit get with warnings failed: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("expected clean stdout, got %q", stdout)
	}
	if !strings.Contains(stderr, "submodule") {
		t.Errorf("expected submodule warning on stderr, got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "dangling symlink") {
		t.Errorf("expected dangling symlink warning on stderr, got:\n%s", stderr)
	}
	if !strings.Contains(stderr, "Git LFS") {
		t.Errorf("expected Git LFS warning on stderr, got:\n%s", stderr)
	}
}

func TestCLI_VersionAndPreflightError(t *testing.T) {
	opts := RootOptions{
		BinName: "seegit",
		BuildInfo: BuildInfo{
			Version: "0.1.0-test",
			Commit:  "abc1234",
			Date:    "2026-12-01",
		},
		EngineOptions: engine.Options{
			NonInteractive: true,
		},
	}

	stdout, _, err := runCLI(t, opts, "version")
	if err != nil {
		t.Fatalf("seegit version failed: %v", err)
	}
	for _, want := range []string{"seegit 0.1.0-test", "abc1234", "2026-12-01", "git:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("version output missing %q:\n%s", want, stdout)
		}
	}

	// Missing git binary -> exit code 4
	missingOpts := RootOptions{
		EngineOptions: engine.Options{
			GitBinary: "nonexistent-seegit-git-binary-for-test",
		},
	}
	_, _, err = runCLI(t, missingOpts, "version")
	if !errors.Is(err, engine.ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}
	if ExitCode(err) != ExitGitUnavailable {
		t.Fatalf("expected exit code %d, got %d", ExitGitUnavailable, ExitCode(err))
	}
}

func TestCLI_UsageAndMockErrors(t *testing.T) {
	// Usage error (missing required args) -> exit code 1
	_, _, err := runCLI(t, RootOptions{}, "get", "owner/repo")
	if err == nil {
		t.Fatal("expected usage error when paths are missing")
	}
	if ExitCode(err) != ExitGeneral {
		t.Fatalf("expected exit code %d, got %d", ExitGeneral, ExitCode(err))
	}

	// Auth error -> exit code 2
	_, _, err = runCLI(t, RootOptions{Engine: &errEngine{treeErr: engine.ErrAuthFailed}}, "ls", "owner/repo")
	if ExitCode(err) != ExitAuth {
		t.Fatalf("expected exit code %d, got %d (err=%v)", ExitAuth, ExitCode(err), err)
	}

	// Network error -> exit code 3
	_, _, err = runCLI(t, RootOptions{Engine: &errEngine{treeErr: engine.ErrNetworkFailed}}, "ls", "owner/repo")
	if ExitCode(err) != ExitNetwork {
		t.Fatalf("expected exit code %d, got %d (err=%v)", ExitNetwork, ExitCode(err), err)
	}
}

type errEngine struct {
	preflightErr error
	treeErr      error
	fetchErr     error
}

func (e *errEngine) CheckPreflight(_ context.Context) (engine.GitInfo, error) {
	return engine.GitInfo{Binary: "git", Version: "git version 2.43.0", Major: 2, Minor: 43}, e.preflightErr
}

func (e *errEngine) Tree(_ context.Context, _ engine.Source) (*engine.Tree, error) {
	return nil, e.treeErr
}

func (e *errEngine) Fetch(_ context.Context, _ engine.Source, _ selection.Selection, _ string, _ engine.Mode, _ func(engine.Event)) (*engine.Result, error) {
	return nil, e.fetchErr
}

func (e *errEngine) CacheInfo(_ context.Context) (engine.CacheStatus, error) {
	return engine.CacheStatus{}, nil
}

func (e *errEngine) CacheClean(_ context.Context) (engine.CacheStatus, error) {
	return engine.CacheStatus{}, nil
}

func (e *errEngine) ListRefs(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}

func (e *errEngine) PeekFile(_ context.Context, _ engine.Source, _ string, _ int) (*engine.PeekResult, error) {
	return nil, nil
}

func TestCLI_CacheStatusCleanAndNoCache(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "seegit-cache")

	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
			CacheDir:          cacheDir,
		},
	}

	// 1. Empty cache status.
	stdout, _, err := runCLI(t, opts, "cache", "status")
	if err != nil {
		t.Fatalf("seegit cache status failed: %v", err)
	}
	if !strings.Contains(stdout, "dir: "+cacheDir) || !strings.Contains(stdout, "repos: 0") || !strings.Contains(stdout, "size: 0 B") {
		t.Fatalf("unexpected empty cache status:\n%s", stdout)
	}

	// 2. Running ls with --no-cache must NOT populate the cache.
	_, _, err = runCLI(t, opts, "ls", "--no-cache", fx.bareURL)
	if err != nil {
		t.Fatalf("seegit ls --no-cache failed: %v", err)
	}
	stdout, _, err = runCLI(t, opts, "cache", "status")
	if err != nil {
		t.Fatalf("seegit cache status after --no-cache ls failed: %v", err)
	}
	if !strings.Contains(stdout, "repos: 0") {
		t.Fatalf("expected 0 cached repos after ls --no-cache, got:\n%s", stdout)
	}

	// 3. Running get with --no-cache must NOT populate the cache.
	outNoCache := filepath.Join(t.TempDir(), "no-cache-out")
	_, _, err = runCLI(t, opts, "get", "--no-cache", fx.bareURL, "docs/", "-o", outNoCache)
	if err != nil {
		t.Fatalf("seegit get --no-cache failed: %v", err)
	}
	stdout, _, err = runCLI(t, opts, "cache", "status")
	if err != nil {
		t.Fatalf("seegit cache status after --no-cache get failed: %v", err)
	}
	if !strings.Contains(stdout, "repos: 0") {
		t.Fatalf("expected 0 cached repos after get --no-cache, got:\n%s", stdout)
	}

	// 4. Normal ls populates the cache.
	_, _, err = runCLI(t, opts, "ls", fx.bareURL)
	if err != nil {
		t.Fatalf("seegit ls failed: %v", err)
	}
	stdout, _, err = runCLI(t, opts, "cache", "status")
	if err != nil {
		t.Fatalf("seegit cache status after ls failed: %v", err)
	}
	if !strings.Contains(stdout, "repos: 1") {
		t.Fatalf("expected 1 cached repo after ls, got:\n%s", stdout)
	}
	if strings.Contains(stdout, "size: 0 B") {
		t.Fatalf("expected non-zero cache size, got:\n%s", stdout)
	}

	// 5. seegit cache clean removes cached repos and reports reclaimed count/size.
	stdout, _, err = runCLI(t, opts, "cache", "clean")
	if err != nil {
		t.Fatalf("seegit cache clean failed: %v", err)
	}
	if !strings.Contains(stdout, "cleaned 1 repos") || !strings.Contains(stdout, cacheDir) {
		t.Fatalf("unexpected cache clean output:\n%s", stdout)
	}

	// 6. Status after clean is back to 0.
	stdout, _, err = runCLI(t, opts, "cache", "status")
	if err != nil {
		t.Fatalf("seegit cache status after clean failed: %v", err)
	}
	if !strings.Contains(stdout, "repos: 0") || !strings.Contains(stdout, "size: 0 B") {
		t.Fatalf("expected empty cache status after clean, got:\n%s", stdout)
	}
}

func TestCLI_NoCacheFlagPropagatesToEngineFactory(t *testing.T) {
	var captured engine.Options
	opts := RootOptions{
		EngineFactory: func(eo engine.Options) engine.Engine {
			captured = eo
			return &errEngine{
				treeErr:  errors.New("stop"),
				fetchErr: errors.New("stop"),
			}
		},
	}

	_, _, _ = runCLI(t, opts, "ls", "--no-cache", "owner/repo")
	if !captured.NoCache {
		t.Fatalf("expected NoCache=true on ls --no-cache")
	}

	captured = engine.Options{}
	_, _, _ = runCLI(t, opts, "get", "--no-cache", "owner/repo", "src/", "-o", t.TempDir())
	if !captured.NoCache {
		t.Fatalf("expected NoCache=true on get --no-cache")
	}
}

func TestCLI_RootAndBrowseLaunchTUI(t *testing.T) {
	var (
		called      bool
		capturedCfg tui.Config
		capturedEO  engine.Options
	)

	opts := RootOptions{
		BinName: "seegit",
		EngineFactory: func(eo engine.Options) engine.Engine {
			capturedEO = eo
			return &errEngine{}
		},
		RunTUI: func(_ context.Context, cfg tui.Config) error {
			called = true
			capturedCfg = cfg
			return nil
		},
	}

	// 1. Bare `seegit` launches TUI on Open screen.
	if _, _, err := runCLI(t, opts); err != nil {
		t.Fatalf("seegit root command failed: %v", err)
	}
	if !called {
		t.Fatal("expected bare seegit to invoke RunTUI")
	}
	if capturedCfg.BinName != "seegit" || capturedCfg.InitialURL != "" || capturedCfg.Service == nil {
		t.Fatalf("unexpected root TUI config: %+v", capturedCfg)
	}
	if !capturedEO.NonInteractive {
		t.Fatal("expected NonInteractive=true for TUI engine")
	}

	// 2. `seegit browse owner/repo --ref main --theme Nord --no-cache` launches TUI straight into repo.
	called = false
	capturedCfg = tui.Config{}
	capturedEO = engine.Options{}

	if _, _, err := runCLI(t, opts, "browse", "owner/repo", "--ref", "main", "--theme", "Nord", "--no-cache"); err != nil {
		t.Fatalf("seegit browse command failed: %v", err)
	}
	if !called {
		t.Fatal("expected seegit browse to invoke RunTUI")
	}
	if capturedCfg.InitialURL != "owner/repo" || capturedCfg.InitialRef != "main" || capturedCfg.ThemeName != "Nord" || capturedCfg.Service == nil {
		t.Fatalf("unexpected browse TUI config: %+v", capturedCfg)
	}
	if !capturedEO.NoCache || !capturedEO.NonInteractive {
		t.Fatalf("expected NoCache=true and NonInteractive=true on browse --no-cache, got %+v", capturedEO)
	}
}

func runCLIWithStdin(t *testing.T, opts RootOptions, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	cmd := NewRootCmd(opts)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(context.Background())
	return outBuf.String(), errBuf.String(), err
}

func TestCLI_AuthAddStatusRemoveAndUnknownProvider(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITLAB_TOKEN", "")

	store := config.NewMemoryStore()
	opts := RootOptions{
		ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
		SecretStore: store,
		TokenResolver: &engine.DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "", errors.New("not installed") },
			Keyring:  store,
		},
	}

	// 1. Initial status: neither configured.
	stdout, _, err := runCLI(t, opts, "auth", "status")
	if err != nil {
		t.Fatalf("seegit auth status failed: %v", err)
	}
	if !strings.Contains(stdout, "github: not configured") || !strings.Contains(stdout, "gitlab: not configured") {
		t.Fatalf("unexpected initial auth status:\n%s", stdout)
	}

	// 2. Add github token via --token-stdin; token must never be echoed.
	secretToken := "ghp_super_secret_test_token_987654321"
	stdout, stderr, err := runCLIWithStdin(t, opts, secretToken+"\n", "auth", "add", "github", "--token-stdin")
	if err != nil {
		t.Fatalf("seegit auth add github failed: %v (stderr=%s)", err, stderr)
	}
	if !strings.Contains(stdout, "stored token for github") {
		t.Fatalf("expected confirmation on stdout, got %q", stdout)
	}
	if strings.Contains(stdout, secretToken) || strings.Contains(stderr, secretToken) {
		t.Fatalf("token leaked in output: stdout=%q stderr=%q", stdout, stderr)
	}
	got, err := store.Get("github")
	if err != nil || got != secretToken {
		t.Fatalf("stored github token = (%q, %v), want (%q, nil)", got, err, secretToken)
	}

	// 3. Status shows keyring for github and env for gitlab when GITLAB_TOKEN is set; never prints values.
	gitlabSecret := "glpat_super_secret_env_token_123456"
	t.Setenv("GITLAB_TOKEN", gitlabSecret)
	stdout, stderr, err = runCLI(t, opts, "auth", "status")
	if err != nil {
		t.Fatalf("seegit auth status failed: %v", err)
	}
	if !strings.Contains(stdout, "github: keyring") {
		t.Fatalf("expected github: keyring in status:\n%s", stdout)
	}
	if !strings.Contains(stdout, "gitlab: env (GITLAB_TOKEN)") {
		t.Fatalf("expected gitlab: env (GITLAB_TOKEN) in status:\n%s", stdout)
	}
	if strings.Contains(stdout, secretToken) || strings.Contains(stdout, gitlabSecret) || strings.Contains(stderr, secretToken) || strings.Contains(stderr, gitlabSecret) {
		t.Fatalf("secret token leaked in auth status output:\n%s\n%s", stdout, stderr)
	}

	// 4. Remove github token succeeds, and removing again handles ErrSecretNotFound cleanly.
	stdout, _, err = runCLI(t, opts, "auth", "remove", "github")
	if err != nil {
		t.Fatalf("seegit auth remove github failed: %v", err)
	}
	if !strings.Contains(stdout, "removed token for github") {
		t.Fatalf("unexpected remove output: %q", stdout)
	}
	if _, err := store.Get("github"); !errors.Is(err, config.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound after remove, got %v", err)
	}

	stdout, _, err = runCLI(t, opts, "auth", "remove", "github")
	if err != nil {
		t.Fatalf("second seegit auth remove github should succeed cleanly, got %v", err)
	}
	if !strings.Contains(stdout, "no stored token found for github") {
		t.Fatalf("unexpected second remove output: %q", stdout)
	}

	// 5. Unknown provider returns an error.
	if _, _, err := runCLIWithStdin(t, opts, "tok\n", "auth", "add", "bitbucket", "--token-stdin"); err == nil {
		t.Fatal("expected error for unsupported provider on auth add")
	}
	if _, _, err := runCLI(t, opts, "auth", "remove", "bitbucket"); err == nil {
		t.Fatal("expected error for unsupported provider on auth remove")
	}
}

func TestCLI_TOMLConfigLoadingAndPersistenceHooks(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	initialCfg := config.Config{
		Theme:         "Dracula",
		CacheMaxBytes: 512 << 20,
		RecentRepos:   []string{"owner/one", "owner/two"},
	}
	if err := config.Save(cfgPath, initialCfg); err != nil {
		t.Fatalf("config.Save failed: %v", err)
	}

	var capturedCfg tui.Config
	var capturedEO engine.Options

	opts := RootOptions{
		ConfigPath:  cfgPath,
		SecretStore: config.NewMemoryStore(),
		EngineFactory: func(eo engine.Options) engine.Engine {
			capturedEO = eo
			return &errEngine{}
		},
		RunTUI: func(_ context.Context, cfg tui.Config) error {
			capturedCfg = cfg
			return nil
		},
	}

	// 1. Launching bare seegit loads theme, recent repos, cache limit, and providers from TOML.
	if _, _, err := runCLI(t, opts); err != nil {
		t.Fatalf("seegit root failed: %v", err)
	}
	if capturedCfg.ThemeName != "Dracula" {
		t.Fatalf("expected theme from TOML 'Dracula', got %q", capturedCfg.ThemeName)
	}
	if len(capturedCfg.RecentRepos) != 2 || capturedCfg.RecentRepos[0] != "owner/one" {
		t.Fatalf("expected recent repos from TOML, got %v", capturedCfg.RecentRepos)
	}
	if capturedCfg.Providers == nil {
		t.Fatal("expected Providers registry wired into tui.Config")
	}
	if capturedEO.CacheMaxBytes != 512<<20 {
		t.Fatalf("expected CacheMaxBytes=%d from TOML, got %d", int64(512<<20), capturedEO.CacheMaxBytes)
	}

	// 2. Persistence hooks update the TOML config on disk.
	if capturedCfg.OnThemeChange == nil || capturedCfg.OnRepoOpened == nil {
		t.Fatal("expected OnThemeChange and OnRepoOpened callbacks to be wired")
	}
	capturedCfg.OnThemeChange("Nord")
	capturedCfg.OnRepoOpened("owner/three")

	reloaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load after callbacks failed: %v", err)
	}
	if reloaded.Theme != "Nord" {
		t.Fatalf("expected persisted theme 'Nord', got %q", reloaded.Theme)
	}
	if len(reloaded.RecentRepos) != 3 || reloaded.RecentRepos[0] != "owner/three" {
		t.Fatalf("expected persisted recent repos starting with owner/three, got %v", reloaded.RecentRepos)
	}

	// 3. Explicit --theme flag overrides TOML theme.
	capturedCfg = tui.Config{}
	if _, _, err := runCLI(t, opts, "browse", "owner/three", "--theme", "Terminal"); err != nil {
		t.Fatalf("seegit browse --theme failed: %v", err)
	}
	if capturedCfg.ThemeName != "Terminal" {
		t.Fatalf("expected --theme override 'Terminal', got %q", capturedCfg.ThemeName)
	}
}

func TestFormatBytes_AllUnits(t *testing.T) {
	tests := []struct {
		bytes int64
		want  string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{2 * 1024 * 1024 * 1024, "2.0 GiB"},
		{3 * 1024 * 1024 * 1024 * 1024, "3.0 TiB"},
		{1024 * 1024 * 1024 * 1024 * 1024, "1.0 PiB"},
	}
	for _, tc := range tests {
		if got := formatBytes(tc.bytes); got != tc.want {
			t.Errorf("formatBytes(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}

func TestLoadConfig_CorruptTOMLFallback(t *testing.T) {
	corruptPath := filepath.Join(t.TempDir(), "corrupt.toml")
	if err := os.WriteFile(corruptPath, []byte("this is = [not valid toml\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := RootOptions{ConfigPath: corruptPath}
	got := opts.loadConfig()
	def := config.Default()
	if got.Theme != def.Theme || got.CacheMaxBytes != def.CacheMaxBytes {
		t.Fatalf("loadConfig on corrupt TOML = %+v, want default %+v", got, def)
	}

	// Callbacks created by buildTUIConfig should also recover from corrupt TOML on disk.
	tuiCfg := opts.buildTUIConfig("", "", "", false)
	tuiCfg.OnThemeChange("Nord")
	tuiCfg.OnRepoOpened("acme/widgets")
	reloaded, err := config.Load(corruptPath)
	if err != nil {
		t.Fatalf("config.Load after recovery callbacks failed: %v", err)
	}
	if reloaded.Theme != "Nord" || len(reloaded.RecentRepos) != 1 || reloaded.RecentRepos[0] != "acme/widgets" {
		t.Fatalf("unexpected recovered config: %+v", reloaded)
	}
}

func TestCLI_AuthEdgeCases(t *testing.T) {
	store := config.NewMemoryStore()
	opts := RootOptions{
		ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
		SecretStore: store,
		TokenResolver: &engine.DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "", errors.New("not installed") },
			Keyring:  store,
		},
	}

	// Empty and whitespace-only tokens must be rejected.
	for _, input := range []string{"", "   \n", "\t\r\n"} {
		_, _, err := runCLIWithStdin(t, opts, input, "auth", "add", "github", "--token-stdin")
		if err == nil || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("input=%q: expected empty token error, got %v", input, err)
		}
	}

	// Without --token-stdin, prompt is written to stderr and token is still stored.
	stdout, stderr, err := runCLIWithStdin(t, opts, "ghp_prompted_token\n", "auth", "add", "github")
	if err != nil {
		t.Fatalf("auth add without --token-stdin failed: %v", err)
	}
	if !strings.Contains(stderr, "Enter token for github:") {
		t.Errorf("expected prompt on stderr, got %q", stderr)
	}
	if !strings.Contains(stdout, "stored token for github") {
		t.Errorf("expected confirmation on stdout, got %q", stdout)
	}

	// Removing a provider with no stored token succeeds gracefully.
	stdout, _, err = runCLI(t, opts, "auth", "remove", "gitlab")
	if err != nil {
		t.Fatalf("auth remove missing gitlab token failed: %v", err)
	}
	if !strings.Contains(stdout, "no stored token found for gitlab") {
		t.Errorf("expected not found message, got %q", stdout)
	}
}

type stubFullEngine struct {
	info        engine.GitInfo
	tree        *engine.Tree
	lastTreeSrc engine.Source
	lastFetch   struct {
		src  engine.Source
		sel  selection.Selection
		dir  string
		mode engine.Mode
	}
	fetchRes    *engine.Result
	cacheStatus engine.CacheStatus
	cacheErr    error
	cleanErr    error
	preflightEr error
}

func (s *stubFullEngine) CheckPreflight(_ context.Context) (engine.GitInfo, error) {
	return s.info, s.preflightEr
}
func (s *stubFullEngine) Tree(_ context.Context, src engine.Source) (*engine.Tree, error) {
	s.lastTreeSrc = src
	return s.tree, nil
}
func (s *stubFullEngine) Fetch(_ context.Context, src engine.Source, sel selection.Selection, dir string, mode engine.Mode, _ func(engine.Event)) (*engine.Result, error) {
	s.lastFetch.src = src
	s.lastFetch.sel = sel
	s.lastFetch.dir = dir
	s.lastFetch.mode = mode
	if s.fetchRes != nil {
		return s.fetchRes, nil
	}
	return &engine.Result{}, nil
}
func (s *stubFullEngine) ListRefs(_ context.Context, _ string) ([]string, error) {
	return nil, nil
}
func (s *stubFullEngine) PeekFile(_ context.Context, _ engine.Source, _ string, _ int) (*engine.PeekResult, error) {
	return &engine.PeekResult{}, nil
}
func (s *stubFullEngine) CacheInfo(_ context.Context) (engine.CacheStatus, error) {
	return s.cacheStatus, s.cacheErr
}
func (s *stubFullEngine) CacheClean(_ context.Context) (engine.CacheStatus, error) {
	return s.cacheStatus, s.cleanErr
}

func TestCLI_VersionLFS_LsDir_InvalidArgsAndCacheErrors(t *testing.T) {
	// Version with LFS installed vs not installed, and default BuildInfo.
	withLFS := &stubFullEngine{
		info: engine.GitInfo{
			Binary:     "/usr/bin/git",
			Version:    "git version 2.45.0",
			HasLFS:     true,
			LFSVersion: "git-lfs/3.5.1",
		},
		tree: &engine.Tree{
			Entries: []engine.Entry{
				{Path: "pkg", Kind: engine.KindDir},
				{Path: "README.md", Kind: engine.KindFile},
			},
		},
	}
	stdout, _, err := runCLI(t, RootOptions{Engine: withLFS}, "version")
	if err != nil {
		t.Fatalf("version (with LFS) failed: %v", err)
	}
	if !strings.Contains(stdout, "seegit dev (commit: none, built: unknown)") || !strings.Contains(stdout, "git-lfs: git-lfs/3.5.1") {
		t.Fatalf("unexpected version output:\n%s", stdout)
	}

	withoutLFS := &stubFullEngine{
		info: engine.GitInfo{Binary: "/usr/bin/git", Version: "git version 2.45.0", HasLFS: false},
	}
	stdout, _, err = runCLI(t, RootOptions{Engine: withoutLFS}, "version")
	if err != nil {
		t.Fatalf("version (without LFS) failed: %v", err)
	}
	if !strings.Contains(stdout, "git-lfs: not installed") {
		t.Fatalf("expected git-lfs: not installed, got:\n%s", stdout)
	}

	// ls formatting for KindDir entry
	stdout, _, err = runCLI(t, RootOptions{Engine: withLFS}, "ls", "owner/repo")
	if err != nil {
		t.Fatalf("ls with KindDir failed: %v", err)
	}
	if !strings.Contains(stdout, "pkg/\n") {
		t.Fatalf("expected dir trailing slash in ls output:\n%s", stdout)
	}

	// Invalid args and unknown flags for ls & get
	badCmds := [][]string{
		{"ls"},
		{"ls", "owner/repo", "a", "extra"},
		{"ls", "--nonexistent-flag", "owner/repo"},
		{"get"},
		{"get", "owner/repo"},
		{"get", "--nonexistent-flag", "owner/repo", "src/"},
		{"browse", "a", "b"},
		{"version", "extra"},
	}
	for _, args := range badCmds {
		if _, _, err := runCLI(t, RootOptions{Engine: withLFS}, args...); err == nil {
			t.Errorf("expected error for invalid command %v, got nil", args)
		}
	}

	// Cache status / clean error propagation
	errEng := &stubFullEngine{
		cacheErr: errors.New("cache stat failed"),
		cleanErr: errors.New("cache clean failed"),
	}
	if _, _, err := runCLI(t, RootOptions{Engine: errEng}, "cache", "status"); err == nil || !strings.Contains(err.Error(), "cache stat failed") {
		t.Fatalf("expected cache status error, got %v", err)
	}
	if _, _, err := runCLI(t, RootOptions{Engine: errEng}, "cache", "clean"); err == nil || !strings.Contains(err.Error(), "cache clean failed") {
		t.Fatalf("expected cache clean error, got %v", err)
	}
}

func TestCLI_DeepLinkGetLsBrowse(t *testing.T) {
	eng := &stubFullEngine{
		info: engine.GitInfo{Binary: "git", Version: "git version 2.45.0", Major: 2, Minor: 45},
		tree: &engine.Tree{
			Entries: []engine.Entry{
				{Path: "README.md", Kind: engine.KindFile},
				{Path: "src/app/main.go", Kind: engine.KindFile},
				{Path: "docs/guide.md", Kind: engine.KindFile},
			},
		},
	}

	// 1. seegit get <github-tree-url> with 0 path args extracts RepoURL, Ref, and Path.
	_, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "https://github.com/acme/demo/tree/v2.0/src/app", "-o", t.TempDir())
	if err != nil {
		t.Fatalf("seegit get deep-link failed: %v", err)
	}
	if eng.lastFetch.src.URL != "https://github.com/acme/demo.git" || eng.lastFetch.src.Ref != "v2.0" {
		t.Fatalf("unexpected fetch src: %+v", eng.lastFetch.src)
	}
	if len(eng.lastFetch.sel.Paths) != 1 || eng.lastFetch.sel.Paths[0] != "src/app/" {
		t.Fatalf("unexpected fetch sel: %+v", eng.lastFetch.sel.Paths)
	}

	// 2. seegit ls <github-tree-url> uses Ref and Path as prefix.
	stdout, _, err := runCLI(t, RootOptions{Engine: eng}, "ls", "https://github.com/acme/demo/tree/v2.0/src/app")
	if err != nil {
		t.Fatalf("seegit ls deep-link failed: %v", err)
	}
	if eng.lastTreeSrc.URL != "https://github.com/acme/demo.git" || eng.lastTreeSrc.Ref != "v2.0" {
		t.Fatalf("unexpected ls src: %+v", eng.lastTreeSrc)
	}
	if !strings.Contains(stdout, "src/app/main.go") || strings.Contains(stdout, "docs/guide.md") {
		t.Fatalf("unexpected ls deep-link output:\n%s", stdout)
	}

	// 3. seegit browse <gitlab-blob-url> passes RepoURL, Ref, and InitialPath to TUI config.
	var captured tui.Config
	opts := RootOptions{
		Engine: eng,
		RunTUI: func(_ context.Context, cfg tui.Config) error {
			captured = cfg
			return nil
		},
	}
	_, _, err = runCLI(t, opts, "browse", "https://gitlab.com/team/sub/repo/-/blob/release/docs/guide.md")
	if err != nil {
		t.Fatalf("seegit browse deep-link failed: %v", err)
	}
	if captured.InitialURL != "https://gitlab.com/team/sub/repo.git" || captured.InitialRef != "release" || captured.InitialPath != "docs/guide.md" {
		t.Fatalf("unexpected browse deep-link config: url=%q ref=%q path=%q", captured.InitialURL, captured.InitialRef, captured.InitialPath)
	}
}

func TestCLI_GetStripPrefixAndDryRun(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
		},
	}

	// 1. --strip-prefix flattens src/app/ -> main.go directly inside outDir.
	outDir := filepath.Join(t.TempDir(), "strip-out")
	stdout, stderr, err := runCLI(t, opts, "get", fx.bareURL, "src/app/", "--strip-prefix", "-o", outDir)
	if err != nil {
		t.Fatalf("seegit get --strip-prefix failed: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("expected clean stdout on seegit get --strip-prefix, got %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(outDir, "main.go")); err != nil {
		t.Fatalf("expected stripped file main.go at root of outDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "src")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("did not expect src/ directory when --strip-prefix is enabled")
	}

	// 2. --dry-run prints matched paths to stdout, summary to stderr, and writes NO files.
	dryDir := filepath.Join(t.TempDir(), "dry-out")
	stdout, stderr, err = runCLI(t, opts, "get", fx.bareURL, "src/", "--dry-run", "-o", dryDir)
	if err != nil {
		t.Fatalf("seegit get --dry-run failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "src/app/main.go") {
		t.Errorf("expected matched path src/app/main.go on stdout, got:\n%s", stdout)
	}
	if !strings.Contains(stderr, "dry-run (export):") {
		t.Errorf("expected dry-run summary on stderr, got:\n%s", stderr)
	}
	if _, err := os.Stat(dryDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run must not create output directory %s", dryDir)
	}
}

func TestCLI_Doctor(t *testing.T) {
	ghSecret := "fixture-gh"
	t.Setenv("GITHUB_TOKEN", ghSecret)
	t.Setenv("GITLAB_TOKEN", "")

	store := config.NewMemoryStore()
	if err := store.Set("gitlab", "glpat_keyring_never_leak_67890"); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	eng := &stubFullEngine{
		info: engine.GitInfo{
			Binary:     "/usr/bin/git",
			Version:    "git version 2.45.0",
			Major:      2,
			Minor:      45,
			HasLFS:     true,
			LFSVersion: "git-lfs/3.5.1",
		},
		cacheStatus: engine.CacheStatus{
			Dir:        "/tmp/seegit-cache",
			RepoCount:  3,
			TotalBytes: 2048,
		},
	}

	stdout, stderr, err := runCLI(t, RootOptions{
		Engine:      eng,
		ConfigPath:  cfgPath,
		SecretStore: store,
	}, "doctor")
	if err != nil {
		t.Fatalf("seegit doctor failed: %v", err)
	}
	for _, want := range []string{
		"git: ok (git version 2.45.0, /usr/bin/git)",
		"git-lfs: ok (git-lfs/3.5.1)",
		"gh:",
		"glab:",
		"env GITHUB_TOKEN: set",
		"env GITLAB_TOKEN: unset",
		"keyring github: not configured",
		"keyring gitlab: configured",
		"config: " + cfgPath,
		"cache: /tmp/seegit-cache (3 repos, 2.0 KiB)",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("doctor output missing %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, ghSecret) || strings.Contains(stderr, ghSecret) ||
		strings.Contains(stdout, "glpat_keyring_never_leak_67890") {
		t.Fatalf("doctor leaked secret values:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
}

func TestCLI_SmartDefaultOutputDir(t *testing.T) {
	eng := &stubFullEngine{
		info: engine.GitInfo{Binary: "git", Version: "git version 2.45.0", Major: 2, Minor: 45},
	}

	// 1. Single folder selected with omitted -o -> basename of folder.
	if _, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "https://github.com/pbakaus/impeccable.git", "demos/landing-demo/"); err != nil {
		t.Fatalf("seegit get single folder failed: %v", err)
	}
	if eng.lastFetch.dir != "landing-demo" {
		t.Fatalf("default output dir for single folder = %q, want %q", eng.lastFetch.dir, "landing-demo")
	}

	// 2. Multiple paths with omitted -o -> repo name.
	if _, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "https://github.com/pbakaus/impeccable.git", "src/", "docs/"); err != nil {
		t.Fatalf("seegit get multi path failed: %v", err)
	}
	if eng.lastFetch.dir != "impeccable" {
		t.Fatalf("default output dir for multi path = %q, want %q", eng.lastFetch.dir, "impeccable")
	}

	// 3. Single file with omitted -o -> repo name.
	if _, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "owner/my-toolkit", "README.md"); err != nil {
		t.Fatalf("seegit get single file failed: %v", err)
	}
	if eng.lastFetch.dir != "my-toolkit" {
		t.Fatalf("default output dir for single file = %q, want %q", eng.lastFetch.dir, "my-toolkit")
	}

	// 4. Explicit -o . and -o ./custom are honored 100%.
	if _, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "https://github.com/pbakaus/impeccable.git", "demos/landing-demo/", "-o", "."); err != nil {
		t.Fatalf("seegit get -o . failed: %v", err)
	}
	if eng.lastFetch.dir != "." {
		t.Fatalf("explicit -o . got %q, want %q", eng.lastFetch.dir, ".")
	}

	if _, _, err := runCLI(t, RootOptions{Engine: eng}, "get", "https://github.com/pbakaus/impeccable.git", "demos/landing-demo/", "-o", "./custom"); err != nil {
		t.Fatalf("seegit get -o ./custom failed: %v", err)
	}
	if eng.lastFetch.dir != "./custom" {
		t.Fatalf("explicit -o ./custom got %q, want %q", eng.lastFetch.dir, "./custom")
	}
}

func TestCLI_JSONOutputsQuietDryRunMappingAndConflictHint(t *testing.T) {
	fx := buildCLIFixtureRepo(t)
	cacheDir := filepath.Join(t.TempDir(), "json-cache")
	opts := RootOptions{
		EngineOptions: engine.Options{
			AllowFileProtocol: true,
			NonInteractive:    true,
			CacheDir:          cacheDir,
		},
	}

	// 1. seegit ls --json
	stdout, _, err := runCLI(t, opts, "ls", fx.bareURL, "src/", "--json")
	if err != nil {
		t.Fatalf("seegit ls --json failed: %v", err)
	}
	var lsEntries []lsJSONEntry
	if err := json.Unmarshal([]byte(stdout), &lsEntries); err != nil {
		t.Fatalf("invalid JSON from seegit ls --json: %v\n%s", err, stdout)
	}
	if len(lsEntries) == 0 || lsEntries[0].Path != "src/app/main.go" || lsEntries[0].Kind != "file" || lsEntries[0].Mode != "100644" {
		t.Fatalf("unexpected ls --json entries: %+v", lsEntries)
	}

	// 2. seegit get --dry-run --strip-prefix (non-JSON) prints src -> dst mapping.
	stdout, stderr, err := runCLI(t, opts, "get", fx.bareURL, "src/app/", "--dry-run", "--strip-prefix", "-o", filepath.Join(t.TempDir(), "dry-strip"))
	if err != nil {
		t.Fatalf("seegit get --dry-run --strip-prefix failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "src/app/main.go -> main.go") {
		t.Fatalf("expected 'src/app/main.go -> main.go' in dry-run --strip-prefix stdout:\n%s", stdout)
	}

	// 3. seegit get --dry-run --json -q
	stdout, stderr, err = runCLI(t, opts, "get", fx.bareURL, "src/app/", "--dry-run", "--strip-prefix", "--json", "-q")
	if err != nil {
		t.Fatalf("seegit get --dry-run --json -q failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected empty stderr with -q, got:\n%s", stderr)
	}
	var dryRes getJSONResult
	if err := json.Unmarshal([]byte(stdout), &dryRes); err != nil {
		t.Fatalf("invalid JSON from seegit get --dry-run --json: %v\n%s", err, stdout)
	}
	if !dryRes.DryRun || !dryRes.StripPrefix || dryRes.Mode != "export" || dryRes.OutputDir != "app" || len(dryRes.MatchedPaths) != 1 || dryRes.MatchedPaths[0] != "src/app/main.go" {
		t.Fatalf("unexpected dry-run JSON result: %+v", dryRes)
	}

	// 4. seegit get --json -q (real export)
	outDir := filepath.Join(t.TempDir(), "json-export")
	stdout, stderr, err = runCLI(t, opts, "get", fx.bareURL, "src/app/", "--strip-prefix", "-o", outDir, "--json", "-q")
	if err != nil {
		t.Fatalf("seegit get --json -q failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("expected empty stderr with -q on normal fetch, got:\n%s", stderr)
	}
	var fetchRes getJSONResult
	if err := json.Unmarshal([]byte(stdout), &fetchRes); err != nil {
		t.Fatalf("invalid JSON from seegit get --json: %v\n%s", err, stdout)
	}
	if fetchRes.DryRun || !fetchRes.StripPrefix || fetchRes.Mode != "export" || fetchRes.OutputDir != outDir || fetchRes.FilesCopied != 1 || !fetchRes.ConeMode {
		t.Fatalf("unexpected fetch JSON result: %+v", fetchRes)
	}

	// 5. Conflict error includes actionable hint while keeping ExitOutputConflict.
	_, _, err = runCLI(t, opts, "get", fx.bareURL, "docs/", "-o", outDir)
	if !errors.Is(err, engine.ErrOutputConflict) {
		t.Fatalf("expected ErrOutputConflict, got %v", err)
	}
	if ExitCode(err) != ExitOutputConflict {
		t.Fatalf("expected ExitOutputConflict (%d), got %d", ExitOutputConflict, ExitCode(err))
	}
	if !strings.Contains(err.Error(), "target folder is not empty") || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "-o <dir>") {
		t.Fatalf("expected actionable conflict hint in error, got: %q", err.Error())
	}

	// 6. seegit cache status --json
	stdout, _, err = runCLI(t, opts, "cache", "status", "--json")
	if err != nil {
		t.Fatalf("seegit cache status --json failed: %v", err)
	}
	var cacheRes cacheStatusJSON
	if err := json.Unmarshal([]byte(stdout), &cacheRes); err != nil {
		t.Fatalf("invalid JSON from seegit cache status --json: %v\n%s", err, stdout)
	}
	if cacheRes.Dir != cacheDir || cacheRes.RepoCount != 1 || cacheRes.TotalBytes <= 0 {
		t.Fatalf("unexpected cache status JSON: %+v", cacheRes)
	}
}

func TestCLI_DoctorJSONAndAuthStatusGHProbe(t *testing.T) {
	ghSecret := "ghp_doctor_json_never_leak_99999"
	t.Setenv("GITHUB_TOKEN", ghSecret)
	t.Setenv("GITLAB_TOKEN", "")

	store := config.NewMemoryStore()
	if err := store.Set("github", "ghp_keyring_secret_88888"); err != nil {
		t.Fatal(err)
	}

	eng := &stubFullEngine{
		info: engine.GitInfo{
			Binary:     "/usr/bin/git",
			Version:    "git version 2.45.0",
			HasLFS:     true,
			LFSVersion: "git-lfs/3.5.1",
		},
		cacheStatus: engine.CacheStatus{
			Dir:        "/tmp/seegit-cache",
			RepoCount:  2,
			TotalBytes: 4096,
		},
	}

	// 1. Authenticated gh CLI shows in both `seegit doctor --json` and `seegit auth status`.
	authResolver := &engine.DefaultTokenResolver{
		LookPath: func(name string) (string, error) {
			if name == "gh" {
				return "/usr/bin/gh", nil
			}
			return "", errors.New("not found")
		},
		RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "gh" && strings.Join(args, " ") == "auth status --hostname github.com" {
				return "Logged in to github.com\n", nil
			}
			return "", errors.New("unexpected")
		},
		Keyring: store,
	}

	opts := RootOptions{
		Engine:        eng,
		ConfigPath:    filepath.Join(t.TempDir(), "config.toml"),
		SecretStore:   store,
		TokenResolver: authResolver,
	}

	stdout, stderr, err := runCLI(t, opts, "doctor", "--json")
	if err != nil {
		t.Fatalf("seegit doctor --json failed: %v", err)
	}
	if strings.Contains(stdout, ghSecret) || strings.Contains(stdout, "ghp_keyring_secret_88888") || strings.Contains(stderr, ghSecret) {
		t.Fatalf("doctor --json leaked secrets:\n%s", stdout)
	}
	var doc doctorJSON
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("invalid JSON from seegit doctor --json: %v\n%s", err, stdout)
	}
	if !doc.Git.OK || !doc.GH.Installed || !doc.GH.Authenticated || doc.GH.Detail != "authenticated (github.com)" || !doc.Env["GITHUB_TOKEN"] || doc.Env["GITLAB_TOKEN"] || !doc.Keyring["github"] || doc.Cache.RepoCount != 2 {
		t.Fatalf("unexpected doctor --json payload: %+v", doc)
	}

	stdout, _, err = runCLI(t, opts, "auth", "status")
	if err != nil {
		t.Fatalf("seegit auth status failed: %v", err)
	}
	for _, want := range []string{
		"github: env (GITHUB_TOKEN), gh CLI, keyring",
		"gitlab: not configured",
		"gh: authenticated (github.com)",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("auth status missing %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, ghSecret) || strings.Contains(stdout, "ghp_keyring_secret_88888") {
		t.Fatalf("auth status leaked secret:\n%s", stdout)
	}

	// 2. Installed but not logged in gh CLI.
	unauthOpts := opts
	unauthOpts.TokenResolver = &engine.DefaultTokenResolver{
		LookPath: func(name string) (string, error) {
			if name == "gh" {
				return "/usr/bin/gh", nil
			}
			return "", errors.New("not found")
		},
		RunCLI: func(context.Context, string, ...string) (string, error) {
			return "", errors.New("exit status 1")
		},
		Keyring: store,
	}
	stdout, _, err = runCLI(t, unauthOpts, "doctor")
	if err != nil {
		t.Fatalf("seegit doctor (unauth gh) failed: %v", err)
	}
	if !strings.Contains(stdout, "gh: installed, not logged in (run 'gh auth login')") {
		t.Errorf("expected unauthenticated gh detail in doctor output:\n%s", stdout)
	}
}

type stubUpdater struct {
	method    updater.InstallMethod
	checkInfo *updater.ReleaseInfo
	checkErr  error
	applyErr  error

	checkCalls int
	applyCalls int
	lastVer    string
	lastInfo   *updater.ReleaseInfo
}

func (s *stubUpdater) Check(_ context.Context, currentVersion string) (*updater.ReleaseInfo, error) {
	s.checkCalls++
	s.lastVer = currentVersion
	if s.checkErr != nil {
		return nil, s.checkErr
	}
	if s.checkInfo == nil {
		return &updater.ReleaseInfo{
			CurrentVersion: currentVersion,
			LatestVersion:  currentVersion,
			InstallMethod:  s.InstallMethod(),
			SelfUpdatable:  true,
		}, nil
	}
	cp := *s.checkInfo
	if cp.CurrentVersion == "" {
		cp.CurrentVersion = currentVersion
	}
	return &cp, nil
}

func (s *stubUpdater) Apply(_ context.Context, info *updater.ReleaseInfo) error {
	s.applyCalls++
	if info != nil {
		cp := *info
		s.lastInfo = &cp
	}
	return s.applyErr
}

func (s *stubUpdater) InstallMethod() updater.InstallMethod {
	if s.method != "" {
		return s.method
	}
	return updater.InstallStandalone
}

func TestCLI_UpdateCommand(t *testing.T) {
	t.Run("check update available text and records last_update_check", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		upd := &stubUpdater{
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.0.0",
				LatestVersion:   "v1.2.0",
				UpdateAvailable: true,
				ReleaseURL:      "https://github.com/SeeHy-Labs/seegit/releases/tag/v1.2.0",
				InstallMethod:   updater.InstallStandalone,
				SelfUpdatable:   true,
			},
		}
		opts := RootOptions{
			BinName:    "seegit",
			BuildInfo:  BuildInfo{Version: "v1.0.0"},
			ConfigPath: cfgPath,
			Updater:    upd,
		}

		stdout, stderr, err := runCLI(t, opts, "update", "--check")
		if err != nil {
			t.Fatalf("seegit update --check failed: %v (stderr=%s)", err, stderr)
		}
		if upd.checkCalls != 1 || upd.lastVer != "v1.0.0" {
			t.Fatalf("unexpected Check call state: calls=%d ver=%q", upd.checkCalls, upd.lastVer)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called with --check, got %d", upd.applyCalls)
		}
		for _, want := range []string{
			"current: v1.0.0",
			"latest: v1.2.0",
			"install_method: standalone",
			"status: update available (v1.0.0 -> v1.2.0)",
			"release_url: https://github.com/SeeHy-Labs/seegit/releases/tag/v1.2.0",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("update --check output missing %q:\n%s", want, stdout)
			}
		}

		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatalf("config.Load failed: %v", err)
		}
		if _, err := time.Parse(time.RFC3339, cfg.LastUpdateCheck); err != nil {
			t.Fatalf("expected valid RFC3339 LastUpdateCheck persisted, got %q: %v", cfg.LastUpdateCheck, err)
		}
	})

	t.Run("check up to date text", func(t *testing.T) {
		upd := &stubUpdater{
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.2.0",
				LatestVersion:   "v1.2.0",
				UpdateAvailable: false,
				ReleaseURL:      "https://github.com/SeeHy-Labs/seegit/releases/tag/v1.2.0",
				InstallMethod:   updater.InstallStandalone,
				SelfUpdatable:   true,
			},
		}
		opts := RootOptions{
			BuildInfo:  BuildInfo{Version: "v1.2.0"},
			ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
			Updater:    upd,
		}

		stdout, _, err := runCLI(t, opts, "update", "--check")
		if err != nil {
			t.Fatalf("seegit update --check (up to date) failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called, got %d", upd.applyCalls)
		}
		for _, want := range []string{
			"current: v1.2.0",
			"latest: v1.2.0",
			"install_method: standalone",
			"status: up to date",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("output missing %q:\n%s", want, stdout)
			}
		}
	})

	t.Run("check json schema and values", func(t *testing.T) {
		upd := &stubUpdater{
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.0.0",
				LatestVersion:   "v1.3.0",
				UpdateAvailable: true,
				ReleaseURL:      "https://github.com/SeeHy-Labs/seegit/releases/tag/v1.3.0",
				AssetName:       "seegit_1.3.0_linux_amd64.tar.gz",
				AssetURL:        "https://github.com/SeeHy-Labs/seegit/releases/download/v1.3.0/seegit_1.3.0_linux_amd64.tar.gz",
				ChecksumURL:     "https://github.com/SeeHy-Labs/seegit/releases/download/v1.3.0/checksums.txt",
				PublishedAt:     "2026-12-01T12:00:00Z",
				InstallMethod:   updater.InstallStandalone,
				SelfUpdatable:   true,
			},
		}
		opts := RootOptions{
			BuildInfo:  BuildInfo{Version: "v1.0.0"},
			ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
			Updater:    upd,
		}

		stdout, _, err := runCLI(t, opts, "update", "--check", "--json")
		if err != nil {
			t.Fatalf("seegit update --check --json failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called on --check --json, got %d", upd.applyCalls)
		}

		var got updateJSONResult
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("invalid JSON from seegit update --check --json: %v\n%s", err, stdout)
		}
		if got.Applied {
			t.Fatalf("expected applied=false on --check --json")
		}
		if got.CurrentVersion != "v1.0.0" || got.LatestVersion != "v1.3.0" || !got.UpdateAvailable ||
			got.InstallMethod != updater.InstallStandalone || !got.SelfUpdatable ||
			got.AssetName != "seegit_1.3.0_linux_amd64.tar.gz" {
			t.Fatalf("unexpected update --check --json payload: %+v", got)
		}
	})

	t.Run("standalone update applies in text and json modes", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
			json bool
		}{
			{name: "text default", args: []string{"update"}, json: false},
			{name: "text with -y", args: []string{"update", "-y"}, json: false},
			{name: "json with --yes", args: []string{"update", "--yes", "--json"}, json: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				upd := &stubUpdater{
					checkInfo: &updater.ReleaseInfo{
						CurrentVersion:  "v1.0.0",
						LatestVersion:   "v1.4.0",
						UpdateAvailable: true,
						ReleaseURL:      "https://github.com/SeeHy-Labs/seegit/releases/tag/v1.4.0",
						InstallMethod:   updater.InstallAppImage,
						SelfUpdatable:   true,
					},
				}
				opts := RootOptions{
					BinName:    "seegit",
					BuildInfo:  BuildInfo{Version: "v1.0.0"},
					ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
					Updater:    upd,
				}

				stdout, _, err := runCLI(t, opts, tc.args...)
				if err != nil {
					t.Fatalf("seegit %v failed: %v", tc.args, err)
				}
				if upd.applyCalls != 1 {
					t.Fatalf("expected Apply called once, got %d", upd.applyCalls)
				}
				if upd.lastInfo == nil || upd.lastInfo.LatestVersion != "v1.4.0" {
					t.Fatalf("unexpected info passed to Apply: %+v", upd.lastInfo)
				}

				if tc.json {
					var got updateJSONResult
					if err := json.Unmarshal([]byte(stdout), &got); err != nil {
						t.Fatalf("invalid JSON: %v\n%s", err, stdout)
					}
					if !got.Applied || got.LatestVersion != "v1.4.0" || got.InstallMethod != updater.InstallAppImage {
						t.Fatalf("unexpected JSON payload: %+v", got)
					}
				} else {
					if !strings.Contains(stdout, "updated seegit from v1.0.0 to v1.4.0 (restart to use new version)") {
						t.Fatalf("unexpected text output:\n%s", stdout)
					}
				}
			})
		}
	})

	t.Run("already up to date skips Apply", func(t *testing.T) {
		upd := &stubUpdater{
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.4.0",
				LatestVersion:   "v1.4.0",
				UpdateAvailable: false,
				InstallMethod:   updater.InstallStandalone,
				SelfUpdatable:   true,
			},
		}
		opts := RootOptions{
			BinName:    "seegit",
			BuildInfo:  BuildInfo{Version: "v1.4.0"},
			ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
			Updater:    upd,
		}

		stdout, _, err := runCLI(t, opts, "update")
		if err != nil {
			t.Fatalf("seegit update (up to date) failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called when already up to date, got %d", upd.applyCalls)
		}
		if !strings.Contains(stdout, "seegit is already up to date (v1.4.0)") {
			t.Fatalf("unexpected output:\n%s", stdout)
		}

		stdout, _, err = runCLI(t, opts, "update", "--json")
		if err != nil {
			t.Fatalf("seegit update --json (up to date) failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called, got %d", upd.applyCalls)
		}
		var got updateJSONResult
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout)
		}
		if got.Applied || got.UpdateAvailable {
			t.Fatalf("unexpected JSON payload: %+v", got)
		}
	})

	t.Run("managed install prints upgrade hint and skips Apply", func(t *testing.T) {
		upd := &stubUpdater{
			method: updater.InstallHomebrew,
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.0.0",
				LatestVersion:   "v1.5.0",
				UpdateAvailable: true,
				ReleaseURL:      "https://github.com/SeeHy-Labs/seegit/releases/tag/v1.5.0",
				InstallMethod:   updater.InstallHomebrew,
				SelfUpdatable:   false,
				UpgradeHint:     "brew upgrade seegit",
			},
		}
		opts := RootOptions{
			BinName:    "seegit",
			BuildInfo:  BuildInfo{Version: "v1.0.0"},
			ConfigPath: filepath.Join(t.TempDir(), "config.toml"),
			Updater:    upd,
		}

		stdout, _, err := runCLI(t, opts, "update")
		if err != nil {
			t.Fatalf("seegit update (managed) failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called for managed install, got %d", upd.applyCalls)
		}
		if !strings.Contains(stdout, "brew upgrade seegit") || !strings.Contains(stdout, "homebrew") {
			t.Fatalf("expected upgrade hint in managed output:\n%s", stdout)
		}

		stdout, _, err = runCLI(t, opts, "update", "--json")
		if err != nil {
			t.Fatalf("seegit update --json (managed) failed: %v", err)
		}
		if upd.applyCalls != 0 {
			t.Fatalf("Apply must not be called, got %d", upd.applyCalls)
		}
		var got updateJSONResult
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, stdout)
		}
		if got.Applied || got.SelfUpdatable || got.UpgradeHint != "brew upgrade seegit" {
			t.Fatalf("unexpected managed JSON payload: %+v", got)
		}
	})

	t.Run("check and apply error propagation and best-effort config save", func(t *testing.T) {
		checkErr := errors.New("network unreachable")
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		updErr := &stubUpdater{checkErr: checkErr}
		opts := RootOptions{
			BuildInfo:  BuildInfo{Version: "v1.0.0"},
			ConfigPath: cfgPath,
			Updater:    updErr,
		}

		_, _, err := runCLI(t, opts, "update")
		if !errors.Is(err, checkErr) {
			t.Fatalf("expected checkErr, got %v", err)
		}
		if updErr.applyCalls != 0 {
			t.Fatalf("Apply must not be called on Check failure, got %d", updErr.applyCalls)
		}
		if _, statErr := os.Stat(cfgPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("config must not be written when Check fails")
		}

		applyErr := fmt.Errorf("verify: %w", updater.ErrChecksumMismatch)
		updApplyErr := &stubUpdater{
			checkInfo: &updater.ReleaseInfo{
				CurrentVersion:  "v1.0.0",
				LatestVersion:   "v1.5.0",
				UpdateAvailable: true,
				InstallMethod:   updater.InstallStandalone,
				SelfUpdatable:   true,
			},
			applyErr: applyErr,
		}
		opts.Updater = updApplyErr
		_, _, err = runCLI(t, opts, "update")
		if !errors.Is(err, updater.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch, got %v", err)
		}
		if updApplyErr.applyCalls != 1 {
			t.Fatalf("expected Apply called once, got %d", updApplyErr.applyCalls)
		}

		// Best-effort LastUpdateCheck write must not fail update --check when config path is unwritable.
		blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blockerFile, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		unwritableOpts := RootOptions{
			BuildInfo:  BuildInfo{Version: "v1.0.0"},
			ConfigPath: filepath.Join(blockerFile, "config.toml"),
			Updater: &stubUpdater{
				checkInfo: &updater.ReleaseInfo{
					CurrentVersion:  "v1.0.0",
					LatestVersion:   "v1.0.0",
					UpdateAvailable: false,
					InstallMethod:   updater.InstallStandalone,
					SelfUpdatable:   true,
				},
			},
		}
		if _, _, err := runCLI(t, unwritableOpts, "update", "--check"); err != nil {
			t.Fatalf("expected unwritable config path not to fail update --check, got %v", err)
		}

		// Extra positional args must fail.
		if _, _, err := runCLI(t, opts, "update", "extra"); err == nil {
			t.Fatal("expected usage error for extra positional argument")
		}
	})
}

func TestCLI_ResolveUpdater(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	store := config.NewMemoryStore()
	if err := store.Set("github", "ghp_updater_secret_token_123"); err != nil {
		t.Fatal(err)
	}

	opts := RootOptions{
		BinName:     "seegit-custom",
		SecretStore: store,
		TokenResolver: &engine.DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "", errors.New("no gh") },
			Keyring:  store,
		},
	}

	svc := opts.resolveUpdater(config.Config{UpdateRepo: "Acme/Fork"})
	client, ok := svc.(*updater.Client)
	if !ok {
		t.Fatalf("expected *updater.Client, got %T", svc)
	}
	if client.Repo != "Acme/Fork" || client.BinName != "seegit-custom" {
		t.Fatalf("unexpected client Repo/BinName: %q / %q", client.Repo, client.BinName)
	}
	if tok := client.TokenFn(context.Background(), "github.com"); tok != "ghp_updater_secret_token_123" {
		t.Fatalf("expected resolved github token, got %q", tok)
	}
	if tok := client.TokenFn(context.Background(), "gitlab.com"); tok != "" {
		t.Fatalf("expected empty token for non-github host, got %q", tok)
	}

	defClient := opts.resolveUpdater(config.Config{}).(*updater.Client)
	if defClient.Repo != updater.DefaultRepo {
		t.Fatalf("expected default repo %q, got %q", updater.DefaultRepo, defClient.Repo)
	}

	stub := &stubUpdater{}
	opts.Updater = stub
	if got := opts.resolveUpdater(config.Config{}); got != stub {
		t.Fatalf("expected explicit Updater override to be returned")
	}
}

func TestCLI_TUIUpdateSettingsConfigWiring(t *testing.T) {
	t.Run("due check enabled and persists all update/settings hooks", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		staleTime := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
		if err := config.Save(cfgPath, config.Config{
			Theme:           "Dracula",
			CacheMaxBytes:   2 << 30,
			LastUpdateCheck: staleTime,
		}); err != nil {
			t.Fatal(err)
		}

		stub := &stubUpdater{}
		opts := RootOptions{
			BuildInfo:   BuildInfo{Version: "v1.2.3"},
			ConfigPath:  cfgPath,
			SecretStore: config.NewMemoryStore(),
			Updater:     stub,
		}

		tuiCfg := opts.buildTUIConfigWithPath("owner/repo", "main", "src/", "", false)
		if tuiCfg.Version != "v1.2.3" {
			t.Fatalf("Version = %q, want %q", tuiCfg.Version, "v1.2.3")
		}
		if tuiCfg.Updater != stub {
			t.Fatalf("expected stub Updater wired into tui.Config")
		}
		if !tuiCfg.AutoCheckUpdates {
			t.Fatalf("expected AutoCheckUpdates=true when unset in config")
		}
		if !tuiCfg.ShouldAutoCheckNow {
			t.Fatalf("expected ShouldAutoCheckNow=true when last check was 48h ago")
		}
		if tuiCfg.CacheMaxBytes != 2<<30 {
			t.Fatalf("CacheMaxBytes = %d, want %d", tuiCfg.CacheMaxBytes, int64(2<<30))
		}
		if tuiCfg.OnAutoCheckChange == nil || tuiCfg.OnUpdateChecked == nil || tuiCfg.OnCacheMaxChange == nil {
			t.Fatal("expected OnAutoCheckChange, OnUpdateChecked, and OnCacheMaxChange callbacks to be wired")
		}

		checkedAt := time.Date(2026, 12, 2, 4, 30, 0, 0, time.UTC)
		tuiCfg.OnAutoCheckChange(false)
		tuiCfg.OnUpdateChecked(checkedAt)
		tuiCfg.OnCacheMaxChange(5 << 30)
		tuiCfg.OnCacheMaxChange(-1) // ignored

		reloaded, err := config.Load(cfgPath)
		if err != nil {
			t.Fatalf("config.Load failed: %v", err)
		}
		if reloaded.ShouldAutoCheckUpdates() {
			t.Fatalf("expected AutoCheckUpdates=false persisted")
		}
		if reloaded.LastUpdateCheck != "2026-12-02T04:30:00Z" {
			t.Fatalf("LastUpdateCheck = %q, want %q", reloaded.LastUpdateCheck, "2026-12-02T04:30:00Z")
		}
		if reloaded.CacheMaxBytes != 5<<30 {
			t.Fatalf("CacheMaxBytes = %d, want %d", reloaded.CacheMaxBytes, int64(5<<30))
		}
	})

	t.Run("recent check and disabled auto-check suppress ShouldAutoCheckNow", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		recent := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339)
		if err := config.Save(cfgPath, config.Config{
			LastUpdateCheck: recent,
		}); err != nil {
			t.Fatal(err)
		}

		opts := RootOptions{
			ConfigPath:  cfgPath,
			SecretStore: config.NewMemoryStore(),
			Updater:     &stubUpdater{},
		}
		tuiCfg := opts.buildTUIConfigWithPath("", "", "", "", false)
		if !tuiCfg.AutoCheckUpdates || tuiCfg.ShouldAutoCheckNow {
			t.Fatalf("expected AutoCheckUpdates=true and ShouldAutoCheckNow=false for recent check, got auto=%v now=%v", tuiCfg.AutoCheckUpdates, tuiCfg.ShouldAutoCheckNow)
		}

		disabledCfg := config.Config{}
		disabledCfg.SetAutoCheckUpdates(false)
		if err := config.Save(cfgPath, disabledCfg); err != nil {
			t.Fatal(err)
		}
		tuiCfg = opts.buildTUIConfigWithPath("", "", "", "", false)
		if tuiCfg.AutoCheckUpdates || tuiCfg.ShouldAutoCheckNow {
			t.Fatalf("expected AutoCheckUpdates=false and ShouldAutoCheckNow=false when disabled, got auto=%v now=%v", tuiCfg.AutoCheckUpdates, tuiCfg.ShouldAutoCheckNow)
		}
	})
}

func buildLocalGraphTestRepo(t *testing.T) string {
	t.Helper()
	repoDir := filepath.Join(t.TempDir(), "local-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runFixtureGit(t, repoDir, "init", "-b", "main")
	runFixtureGit(t, repoDir, "config", "user.name", "Graph Tester")
	runFixtureGit(t, repoDir, "config", "user.email", "graph@example.invalid")

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Local Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, repoDir, "add", "README.md")
	runFixtureGit(t, repoDir, "commit", "-m", "initial commit")

	// Create a merged branch.
	runFixtureGit(t, repoDir, "checkout", "-b", "feat/merged")
	if err := os.WriteFile(filepath.Join(repoDir, "merged.txt"), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, repoDir, "add", "merged.txt")
	runFixtureGit(t, repoDir, "commit", "-m", "merged work")
	runFixtureGit(t, repoDir, "checkout", "main")
	runFixtureGit(t, repoDir, "merge", "--no-ff", "feat/merged", "-m", "merge feat/merged")

	// Create an unmerged branch.
	runFixtureGit(t, repoDir, "checkout", "-b", "feat/wip")
	if err := os.WriteFile(filepath.Join(repoDir, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, repoDir, "add", "wip.txt")
	runFixtureGit(t, repoDir, "commit", "-m", "wip feature commit")
	runFixtureGit(t, repoDir, "checkout", "main")

	return repoDir
}

func TestCLI_GraphTextAndJSON(t *testing.T) {
	repoDir := buildLocalGraphTestRepo(t)
	opts := RootOptions{
		EngineOptions: engine.Options{
			NonInteractive: true,
		},
	}

	// 1. Text output includes repo root, current branch, branches with * and [merged], Unicode ●, and commits.
	stdout, _, err := runCLI(t, opts, "graph", repoDir, "-n", "10")
	if err != nil {
		t.Fatalf("seegit graph failed: %v", err)
	}
	for _, want := range []string{
		"repo:",
		"branch: main (clean)",
		"* main",
		"feat/merged",
		"[merged]",
		"feat/wip",
		"●",
		"wip feature commit",
		"initial commit",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("seegit graph text output missing %q:\n%s", want, stdout)
		}
	}

	// 2. JSON output decodes into engine.RepoOverview with branches and Unicode commit graph.
	jsonOut, _, err := runCLI(t, opts, "graph", repoDir, "-n", "10", "--json")
	if err != nil {
		t.Fatalf("seegit graph --json failed: %v", err)
	}
	var overview engine.RepoOverview
	if err := json.Unmarshal([]byte(jsonOut), &overview); err != nil {
		t.Fatalf("invalid JSON from seegit graph --json: %v\n%s", err, jsonOut)
	}
	if !overview.IsLocal || overview.CurrentBranch != "main" {
		t.Fatalf("unexpected overview header: %+v", overview)
	}
	if len(overview.Branches) < 3 {
		t.Fatalf("expected at least 3 branches, got %d", len(overview.Branches))
	}
	hasUnicodeBullet := false
	for _, c := range overview.Commits {
		if strings.Contains(c.Graph, "●") {
			hasUnicodeBullet = true
			break
		}
	}
	if !hasUnicodeBullet {
		t.Fatalf("expected Unicode ● in commit graph nodes, got %+v", overview.Commits)
	}

	// 3. Non-Git directory returns an error.
	notGitDir := t.TempDir()
	_, _, err = runCLI(t, opts, "graph", notGitDir)
	if err == nil || !strings.Contains(err.Error(), "not a local Git repository") {
		t.Fatalf("expected not a local Git repository error, got %v", err)
	}
}

func TestCLI_IssuesTextAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/widgets/issues":
			_, _ = w.Write([]byte(`[
				{
					"number": 42,
					"title": "Fix sparse export on Windows",
					"state": "open",
					"html_url": "https://github.com/acme/widgets/issues/42",
					"user": {"login": "alice"},
					"labels": [{"name": "bug"}, {"name": "windows"}],
					"comments": 3
				},
				{
					"number": 43,
					"title": "Add commit graph view",
					"state": "open",
					"draft": false,
					"html_url": "https://github.com/acme/widgets/pull/43",
					"user": {"login": "bob"},
					"labels": [{"name": "enhancement"}],
					"pull_request": {"url": "https://api.github.com/repos/acme/widgets/pulls/43"}
				},
				{
					"number": 44,
					"title": "WIP refactor cache",
					"state": "open",
					"draft": true,
					"html_url": "https://github.com/acme/widgets/pull/44",
					"user": {"login": "carol"},
					"pull_request": {"url": "https://api.github.com/repos/acme/widgets/pulls/44"}
				}
			]`))
		case "/repos/acme/widgets/pulls":
			_, _ = w.Write([]byte(`[
				{"number": 43, "draft": false, "head": {"ref": "feat/graph"}},
				{"number": 44, "draft": true, "head": {"ref": "chore/cache"}}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := providers.NewRegistry(&providers.GitHub{
		Client:  srv.Client(),
		BaseURL: srv.URL,
	})
	opts := RootOptions{
		Providers: reg,
	}

	// 1. Text output formats ISSUE, PR, DRAFT, labels, and URLs.
	stdout, _, err := runCLI(t, opts, "issues", "acme/widgets", "--state", "open", "-n", "10")
	if err != nil {
		t.Fatalf("seegit issues failed: %v", err)
	}
	for _, want := range []string{
		"#42 [ISSUE] Fix sparse export on Windows (bug, windows) https://github.com/acme/widgets/issues/42",
		"#43 [PR] Add commit graph view (enhancement) https://github.com/acme/widgets/pull/43",
		"#44 [DRAFT] WIP refactor cache https://github.com/acme/widgets/pull/44",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("seegit issues output missing %q:\n%s", want, stdout)
		}
	}

	// 2. JSON output decodes into []providers.IssueItem.
	jsonOut, _, err := runCLI(t, opts, "issues", "acme/widgets", "--json")
	if err != nil {
		t.Fatalf("seegit issues --json failed: %v", err)
	}
	var items []providers.IssueItem
	if err := json.Unmarshal([]byte(jsonOut), &items); err != nil {
		t.Fatalf("invalid JSON from seegit issues --json: %v\n%s", err, jsonOut)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 issues/PRs, got %d", len(items))
	}
	if items[0].Number != 42 || items[0].IsPR {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	if items[1].Number != 43 || !items[1].IsPR || items[1].HeadBranch != "feat/graph" {
		t.Fatalf("unexpected second item: %+v", items[1])
	}
	if items[2].Number != 44 || !items[2].IsPR || !items[2].Draft {
		t.Fatalf("unexpected third item: %+v", items[2])
	}

	// 3. Unsupported host returns a clear error.
	_, _, err = runCLI(t, opts, "issues", "https://git.example.com/team/app.git")
	if err == nil || !strings.Contains(err.Error(), "GitHub and GitLab") {
		t.Fatalf("expected unsupported host error, got %v", err)
	}
}

func TestCLI_BrowseLocalRepoDirAutoDetect(t *testing.T) {
	repoDir := buildLocalGraphTestRepo(t)
	runFixtureGit(t, repoDir, "remote", "add", "origin", "https://github.com/acme/widgets.git")

	var capturedCfg tui.Config
	opts := RootOptions{
		EngineOptions: engine.Options{
			NonInteractive: true,
		},
		RunTUI: func(_ context.Context, cfg tui.Config) error {
			capturedCfg = cfg
			return nil
		},
	}

	if _, _, err := runCLI(t, opts, "browse", repoDir); err != nil {
		t.Fatalf("seegit browse <local-dir> failed: %v", err)
	}

	resolvedRepoDir, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		resolvedRepoDir = repoDir
	}
	resolvedGotDir, err := filepath.EvalSymlinks(capturedCfg.LocalRepoDir)
	if err != nil {
		resolvedGotDir = capturedCfg.LocalRepoDir
	}
	if resolvedGotDir != resolvedRepoDir {
		t.Fatalf("LocalRepoDir = %q, want %q", capturedCfg.LocalRepoDir, repoDir)
	}
	if capturedCfg.InitialTab != tui.TabBranches {
		t.Fatalf("InitialTab = %v, want %v", capturedCfg.InitialTab, tui.TabBranches)
	}
	if capturedCfg.InitialURL != "https://github.com/acme/widgets.git" {
		t.Fatalf("InitialURL = %q, want %q", capturedCfg.InitialURL, "https://github.com/acme/widgets.git")
	}
	if capturedCfg.InitialRef != "main" {
		t.Fatalf("InitialRef = %q, want %q", capturedCfg.InitialRef, "main")
	}
}

func TestCLI_Completion(t *testing.T) {
	opts := RootOptions{}

	tests := []struct {
		shell    string
		contains string
	}{
		{shell: "bash", contains: "__start_seegit"},
		{shell: "zsh", contains: "#compdef seegit"},
		{shell: "fish", contains: "complete -c seegit"},
		{shell: "powershell", contains: "Register-ArgumentCompleter"},
	}

	for _, tc := range tests {
		t.Run(tc.shell, func(t *testing.T) {
			stdout, stderr, err := runCLI(t, opts, "completion", tc.shell)
			if err != nil {
				t.Fatalf("completion %s failed: %v (stderr=%s)", tc.shell, err, stderr)
			}
			if strings.TrimSpace(stdout) == "" {
				t.Fatalf("completion %s produced empty output", tc.shell)
			}
			if !strings.Contains(stdout, tc.contains) {
				t.Fatalf("completion %s output missing %q:\n%.300s", tc.shell, tc.contains, stdout)
			}
		})
	}

	if _, _, err := runCLI(t, opts, "completion", "tcsh"); err == nil || !strings.Contains(err.Error(), "unsupported shell") {
		t.Fatalf("expected unsupported shell error, got %v", err)
	}
	if _, _, err := runCLI(t, opts, "completion"); err == nil {
		t.Fatal("expected error when shell argument is missing")
	}
}

func TestCLI_AuthCustomHTTPSHost(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITLAB_TOKEN", "")

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	store := config.NewMemoryStore()
	resolver := &engine.DefaultTokenResolver{
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		Keyring:  store,
	}
	opts := RootOptions{
		ConfigPath:    cfgPath,
		SecretStore:   store,
		TokenResolver: resolver,
	}

	// 1. Add custom hostname via --token-stdin.
	hostSecret := "gitea_secret_token_alpha_12345"
	stdout, stderr, err := runCLIWithStdin(t, opts, hostSecret+"\n", "auth", "add", "GIT.Example.COM", "--token-stdin")
	if err != nil {
		t.Fatalf("auth add custom host failed: %v (stderr=%s)", err, stderr)
	}
	if !strings.Contains(stdout, "stored token for git.example.com") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}
	if strings.Contains(stdout, hostSecret) || strings.Contains(stderr, hostSecret) {
		t.Fatalf("token leaked in output: stdout=%q stderr=%q", stdout, stderr)
	}
	got, err := store.Get("host:git.example.com")
	if err != nil || got != hostSecret {
		t.Fatalf("store.Get(host:git.example.com) = (%q, %v), want (%q, nil)", got, err, hostSecret)
	}

	// 2. Add custom host with non-default HTTPS port via origin URL.
	portSecret := "forgejo_port_secret_67890"
	stdout, stderr, err = runCLIWithStdin(t, opts, portSecret+"\n", "auth", "add", "https://git.example.com:8443", "--token-stdin")
	if err != nil {
		t.Fatalf("auth add custom host:port origin failed: %v (stderr=%s)", err, stderr)
	}
	if !strings.Contains(stdout, "stored token for git.example.com:8443") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}
	if strings.Contains(stdout, portSecret) || strings.Contains(stderr, portSecret) {
		t.Fatalf("token leaked in output: stdout=%q stderr=%q", stdout, stderr)
	}

	// 3. TokenResolver resolves custom host tokens scoped per host/port.
	if tok, ok, err := resolver.ResolveToken(context.Background(), "git.example.com"); err != nil || !ok || tok != hostSecret {
		t.Fatalf("ResolveToken(git.example.com) = (%q, %v, %v), want (%q, true, nil)", tok, ok, err, hostSecret)
	}
	if tok, ok, err := resolver.ResolveToken(context.Background(), "git.example.com:8443"); err != nil || !ok || tok != portSecret {
		t.Fatalf("ResolveToken(git.example.com:8443) = (%q, %v, %v), want (%q, true, nil)", tok, ok, err, portSecret)
	}

	// 4. `auth status <host>...` reports keyring for configured custom hosts without leaking tokens.
	stdout, stderr, err = runCLI(t, opts, "auth", "status", "git.example.com", "https://git.example.com:8443")
	if err != nil {
		t.Fatalf("auth status custom hosts failed: %v", err)
	}
	if !strings.Contains(stdout, "git.example.com: keyring") || !strings.Contains(stdout, "git.example.com:8443: keyring") {
		t.Fatalf("unexpected custom host status output:\n%s", stdout)
	}
	if strings.Contains(stdout, hostSecret) || strings.Contains(stdout, portSecret) || strings.Contains(stderr, hostSecret) || strings.Contains(stderr, portSecret) {
		t.Fatalf("secret leaked in auth status output:\n%s\n%s", stdout, stderr)
	}

	// 5. `auth status` with no args also surfaces configured custom hosts seen in recent repos.
	if err := config.Save(cfgPath, config.Config{RecentRepos: []string{"https://git.example.com/team/app.git"}}); err != nil {
		t.Fatal(err)
	}
	stdout, _, err = runCLI(t, opts, "auth", "status")
	if err != nil {
		t.Fatalf("auth status failed: %v", err)
	}
	if !strings.Contains(stdout, "git.example.com: keyring") {
		t.Fatalf("expected recent custom host in auth status:\n%s", stdout)
	}

	// 6. Remove custom host using https:// origin, verify status flips to not configured, and idempotent re-remove.
	stdout, _, err = runCLI(t, opts, "auth", "remove", "https://git.example.com")
	if err != nil {
		t.Fatalf("auth remove custom host failed: %v", err)
	}
	if !strings.Contains(stdout, "removed token for git.example.com") {
		t.Fatalf("unexpected remove output: %q", stdout)
	}
	stdout, _, err = runCLI(t, opts, "auth", "status", "git.example.com")
	if err != nil {
		t.Fatalf("auth status after remove failed: %v", err)
	}
	if !strings.Contains(stdout, "git.example.com: not configured") {
		t.Fatalf("expected not configured after remove:\n%s", stdout)
	}
	stdout, _, err = runCLI(t, opts, "auth", "remove", "git.example.com")
	if err != nil {
		t.Fatalf("second auth remove custom host failed: %v", err)
	}
	if !strings.Contains(stdout, "no stored token found for git.example.com") {
		t.Fatalf("unexpected second remove output: %q", stdout)
	}

	// 7. Reject non-HTTPS schemes, URL paths, bare unknown names, and leading dashes.
	for _, invalid := range []string{"http://git.example.com", "https://git.example.com/team/app", "bitbucket", "-bad.example.com"} {
		if _, _, err := runCLIWithStdin(t, opts, "tok\n", "auth", "add", invalid, "--token-stdin"); err == nil {
			t.Errorf("auth add %q should fail", invalid)
		}
		if _, _, err := runCLI(t, opts, "auth", "status", invalid); err == nil {
			t.Errorf("auth status %q should fail", invalid)
		}
		if _, _, err := runCLI(t, opts, "auth", "remove", invalid); err == nil {
			t.Errorf("auth remove %q should fail", invalid)
		}
	}
}

func TestCLI_RootOptionsWiresSharedTokenResolverAndEngineDefaults(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := config.Save(cfgPath, config.Config{CacheMaxBytes: 128 << 20}); err != nil {
		t.Fatal(err)
	}
	store := config.NewMemoryStore()
	if err := store.Set("host:git.example.com", "tok-shared-cache"); err != nil {
		t.Fatal(err)
	}

	var (
		capturedEO  engine.Options
		capturedCfg tui.Config
	)
	opts := RootOptions{
		ConfigPath:  cfgPath,
		SecretStore: store,
		EngineFactory: func(eo engine.Options) engine.Engine {
			capturedEO = eo
			return &errEngine{
				treeErr:  errors.New("stop"),
				fetchErr: errors.New("stop"),
			}
		},
		RunTUI: func(_ context.Context, cfg tui.Config) error {
			capturedCfg = cfg
			return nil
		},
	}

	if _, _, err := runCLI(t, opts); err != nil {
		t.Fatalf("seegit root command failed: %v", err)
	}
	if capturedEO.TokenResolver == nil {
		t.Fatal("expected NewRootCmd to wire default TokenResolver into EngineOptions")
	}
	if capturedEO.SecretStore != store {
		t.Fatalf("expected SecretStore propagated to EngineOptions")
	}
	if capturedEO.CacheMaxBytes != 128<<20 {
		t.Fatalf("expected CacheMaxBytes=%d, got %d", int64(128<<20), capturedEO.CacheMaxBytes)
	}
	if !capturedEO.NonInteractive {
		t.Fatal("expected NonInteractive=true for TUI engine")
	}
	if capturedCfg.Updater == nil || capturedCfg.Providers == nil {
		t.Fatal("expected Updater and Providers wired into tui.Config")
	}

	// Verify the engine's TokenResolver and updater TokenFn share the same cached resolver instance:
	// populate cache via engine resolver, remove from backing store, and resolve via updater TokenFn.
	tok, ok, err := capturedEO.TokenResolver.ResolveToken(context.Background(), "git.example.com")
	if err != nil || !ok || tok != "tok-shared-cache" {
		t.Fatalf("capturedEO.TokenResolver.ResolveToken = (%q, %v, %v)", tok, ok, err)
	}
	if err := store.Set("github", "tok-gh-shared"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := capturedEO.TokenResolver.ResolveToken(context.Background(), "github.com"); err != nil || !ok {
		t.Fatalf("capturedEO.TokenResolver.ResolveToken(github.com) failed: ok=%v err=%v", ok, err)
	}
	_ = store.Delete("github")
	if client, ok := capturedCfg.Updater.(*updater.Client); ok && client.TokenFn != nil {
		if got := client.TokenFn(context.Background(), "github.com"); got == "" {
			t.Fatal("expected Updater TokenFn to reuse cached token from shared TokenResolver")
		}
	}

	// Explicit TokenResolver is preserved into EngineFactory for fetch commands too.
	explicit := &engine.DefaultTokenResolver{Keyring: store}
	opts.TokenResolver = explicit
	capturedEO = engine.Options{}
	_, _, _ = runCLI(t, opts, "get", "owner/repo", "README.md", "-o", t.TempDir())
	if capturedEO.TokenResolver != explicit {
		t.Fatalf("expected explicit TokenResolver wired into fetch EngineOptions, got %#v", capturedEO.TokenResolver)
	}
	if capturedEO.CacheMaxBytes != 128<<20 {
		t.Fatalf("expected CacheMaxBytes=%d for fetch engine, got %d", int64(128<<20), capturedEO.CacheMaxBytes)
	}
}
