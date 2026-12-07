package actions

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/selection"
)

type stubEngine struct {
	preflightInfo engine.GitInfo
	preflightErr  error
	preflightHits int

	tree    *engine.Tree
	treeErr error
	treeSrc engine.Source

	fetchRes   *engine.Result
	fetchErr   error
	fetchSrc   engine.Source
	fetchSel   selection.Selection
	fetchDir   string
	fetchMode  engine.Mode
	fetchEvent []engine.Event

	cacheInfoStatus  engine.CacheStatus
	cacheInfoErr     error
	cacheCleanStatus engine.CacheStatus
	cacheCleanErr    error

	refs    []string
	refsErr error
	refsURL string

	peekRes      *engine.PeekResult
	peekErr      error
	peekSrc      engine.Source
	peekPath     string
	peekMaxBytes int
}

func (s *stubEngine) CheckPreflight(_ context.Context) (engine.GitInfo, error) {
	s.preflightHits++
	return s.preflightInfo, s.preflightErr
}

func (s *stubEngine) Tree(_ context.Context, src engine.Source) (*engine.Tree, error) {
	s.treeSrc = src
	return s.tree, s.treeErr
}

func (s *stubEngine) Fetch(_ context.Context, src engine.Source, sel selection.Selection, dir string, mode engine.Mode, progress func(engine.Event)) (*engine.Result, error) {
	s.fetchSrc = src
	s.fetchSel = sel
	s.fetchDir = dir
	s.fetchMode = mode
	for _, ev := range s.fetchEvent {
		if progress != nil {
			progress(ev)
		}
	}
	return s.fetchRes, s.fetchErr
}

func (s *stubEngine) CacheInfo(_ context.Context) (engine.CacheStatus, error) {
	return s.cacheInfoStatus, s.cacheInfoErr
}

func (s *stubEngine) CacheClean(_ context.Context) (engine.CacheStatus, error) {
	return s.cacheCleanStatus, s.cacheCleanErr
}

func (s *stubEngine) ListRefs(_ context.Context, rawURL string) ([]string, error) {
	s.refsURL = rawURL
	return s.refs, s.refsErr
}

func (s *stubEngine) PeekFile(_ context.Context, src engine.Source, repoPath string, maxBytes int) (*engine.PeekResult, error) {
	s.peekSrc = src
	s.peekPath = repoPath
	s.peekMaxBytes = maxBytes
	return s.peekRes, s.peekErr
}

func TestList_FiltersAndSortsEntries(t *testing.T) {
	eng := &stubEngine{
		preflightInfo: engine.GitInfo{Binary: "/usr/bin/git", Version: "git version 2.43.0", Major: 2, Minor: 43},
		tree: &engine.Tree{
			Entries: []engine.Entry{
				{Path: "src/z.go", Kind: engine.KindFile},
				{Path: "docs/readme.md", Kind: engine.KindFile},
				{Path: "src/a.go", Kind: engine.KindFile},
				{Path: "src/sub", Kind: engine.KindSubmodule},
			},
		},
	}

	svc := New(eng)
	resp, err := svc.List(context.Background(), ListRequest{
		URL:    "owner/repo",
		Ref:    "main",
		Prefix: "src/",
	})
	if err != nil {
		t.Fatalf("List returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	if eng.treeSrc != (engine.Source{URL: "owner/repo", Ref: "main"}) {
		t.Fatalf("unexpected tree source: %+v", eng.treeSrc)
	}

	wantPaths := []string{"src/a.go", "src/sub", "src/z.go"}
	gotPaths := make([]string, len(resp.Entries))
	for i, e := range resp.Entries {
		gotPaths[i] = e.Path
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("entries = %v, want %v", gotPaths, wantPaths)
	}
	if resp.GitInfo.Version != "git version 2.43.0" {
		t.Fatalf("unexpected GitInfo: %+v", resp.GitInfo)
	}
}

func TestList_PreflightFailureStopsBeforeTree(t *testing.T) {
	eng := &stubEngine{
		preflightErr: fmt.Errorf("%w: found 2.30.0", engine.ErrGitTooOld),
	}

	svc := New(eng)
	_, err := svc.List(context.Background(), ListRequest{URL: "owner/repo"})
	if !errors.Is(err, engine.ErrGitTooOld) {
		t.Fatalf("expected ErrGitTooOld, got %v", err)
	}
	if eng.treeSrc.URL != "" {
		t.Fatalf("Tree should not be called when preflight fails")
	}
}

func TestList_RejectsInvalidPrefix(t *testing.T) {
	eng := &stubEngine{}
	svc := New(eng)

	for _, badPrefix := range []string{"../etc", "-flag", "/abs/path"} {
		_, err := svc.List(context.Background(), ListRequest{
			URL:    "owner/repo",
			Prefix: badPrefix,
		})
		if err == nil {
			t.Errorf("expected error for invalid prefix %q, got nil", badPrefix)
		}
	}
}

func TestFetch_BuildsSelectionAndForwardsProgress(t *testing.T) {
	eng := &stubEngine{
		fetchRes: &engine.Result{
			OutputDir:   "./out",
			FilesCopied: 3,
			ConeMode:    false,
		},
		fetchEvent: []engine.Event{
			{Stage: "clone", Percent: -1, Message: "cloning"},
			{Stage: "copy", Percent: 100, Message: "done"},
		},
	}

	var gotEvents []engine.Event
	svc := New(eng)
	res, err := svc.Fetch(context.Background(), FetchRequest{
		URL:       "owner/repo",
		Ref:       "v1.0.0",
		Paths:     []string{"README.md", "src/", "src/"},
		OutputDir: "./out",
		Mode:      engine.Export,
	}, func(ev engine.Event) {
		gotEvents = append(gotEvents, ev)
	})
	if err != nil {
		t.Fatalf("Fetch returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	wantPaths := []string{"README.md", "src/"}
	if !reflect.DeepEqual(eng.fetchSel.Paths, wantPaths) {
		t.Fatalf("selection paths = %v, want %v", eng.fetchSel.Paths, wantPaths)
	}
	if eng.fetchMode != engine.Export || eng.fetchDir != "./out" {
		t.Fatalf("unexpected fetch args: mode=%v dir=%q", eng.fetchMode, eng.fetchDir)
	}
	if len(gotEvents) != 2 {
		t.Fatalf("expected 2 progress events, got %d", len(gotEvents))
	}
	if res.FilesCopied != 3 {
		t.Fatalf("FilesCopied = %d, want 3", res.FilesCopied)
	}
}

func TestFetch_EmptyAndInvalidSelections(t *testing.T) {
	eng := &stubEngine{}
	svc := New(eng)

	_, err := svc.Fetch(context.Background(), FetchRequest{
		URL:       "owner/repo",
		Paths:     nil,
		OutputDir: "./out",
	}, nil)
	if !errors.Is(err, engine.ErrEmptySelection) {
		t.Fatalf("expected ErrEmptySelection, got %v", err)
	}

	_, err = svc.Fetch(context.Background(), FetchRequest{
		URL:       "owner/repo",
		Paths:     []string{"../escape"},
		OutputDir: "./out",
	}, nil)
	if err == nil {
		t.Fatalf("expected validation error for path traversal")
	}
}

func TestNilEngineRejected(t *testing.T) {
	svc := New(nil)
	if _, err := svc.Preflight(context.Background()); err == nil {
		t.Fatal("expected error for nil engine on Preflight")
	}
	if _, err := svc.List(context.Background(), ListRequest{URL: "owner/repo"}); err == nil {
		t.Fatal("expected error for nil engine on List")
	}
	if _, err := svc.Fetch(context.Background(), FetchRequest{URL: "owner/repo", Paths: []string{"a"}}, nil); err == nil {
		t.Fatal("expected error for nil engine on Fetch")
	}
	if _, err := svc.CacheInfo(context.Background()); err == nil {
		t.Fatal("expected error for nil engine on CacheInfo")
	}
	if _, err := svc.CacheClean(context.Background()); err == nil {
		t.Fatal("expected error for nil engine on CacheClean")
	}
	if _, err := svc.ListRefs(context.Background(), "owner/repo"); err == nil {
		t.Fatal("expected error for nil engine on ListRefs")
	}
	if _, err := svc.PeekFile(context.Background(), engine.Source{URL: "owner/repo"}, "README.md", 1024); err == nil {
		t.Fatal("expected error for nil engine on PeekFile")
	}
}

func TestCacheInfoAndClean(t *testing.T) {
	eng := &stubEngine{
		cacheInfoStatus: engine.CacheStatus{
			Dir:        "/tmp/cache",
			RepoCount:  2,
			TotalBytes: 4096,
		},
		cacheCleanStatus: engine.CacheStatus{
			Dir:        "/tmp/cache",
			RepoCount:  2,
			TotalBytes: 4096,
		},
	}

	svc := New(eng)
	info, err := svc.CacheInfo(context.Background())
	if err != nil {
		t.Fatalf("CacheInfo returned unexpected error: %v", err)
	}
	if info.RepoCount != 2 || info.TotalBytes != 4096 {
		t.Fatalf("unexpected CacheInfo: %+v", info)
	}

	cleaned, err := svc.CacheClean(context.Background())
	if err != nil {
		t.Fatalf("CacheClean returned unexpected error: %v", err)
	}
	if cleaned.RepoCount != 2 || cleaned.TotalBytes != 4096 {
		t.Fatalf("unexpected CacheClean: %+v", cleaned)
	}
}

func TestPreflight_ValidAndError(t *testing.T) {
	eng := &stubEngine{
		preflightInfo: engine.GitInfo{
			Binary:  "/usr/bin/git",
			Version: "git version 2.45.0",
			Major:   2,
			Minor:   45,
			HasLFS:  true,
		},
	}
	svc := New(eng)
	info, err := svc.Preflight(context.Background())
	if err != nil {
		t.Fatalf("Preflight returned unexpected error: %v", err)
	}
	if info.Version != "git version 2.45.0" || !info.HasLFS {
		t.Fatalf("unexpected GitInfo: %+v", info)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight hit, got %d", eng.preflightHits)
	}

	// Error propagation from underlying engine
	errEng := &stubEngine{preflightErr: engine.ErrGitNotFound}
	if _, err := New(errEng).Preflight(context.Background()); !errors.Is(err, engine.ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}

	// Nil *Service receiver
	var nilSvc *Service
	if _, err := nilSvc.Preflight(context.Background()); err == nil {
		t.Fatal("expected error for nil *Service on Preflight")
	}
}

func TestListAndFetch_EngineErrors(t *testing.T) {
	treeErrEng := &stubEngine{treeErr: engine.ErrNetworkFailed}
	if _, err := New(treeErrEng).List(context.Background(), ListRequest{URL: "owner/repo"}); !errors.Is(err, engine.ErrNetworkFailed) {
		t.Fatalf("expected ErrNetworkFailed from List, got %v", err)
	}

	preflightErrEng := &stubEngine{preflightErr: engine.ErrGitTooOld}
	if _, err := New(preflightErrEng).Fetch(context.Background(), FetchRequest{URL: "owner/repo", Paths: []string{"a.go"}}, nil); !errors.Is(err, engine.ErrGitTooOld) {
		t.Fatalf("expected ErrGitTooOld from Fetch, got %v", err)
	}
}

func TestListRefs_ChecksPreflightAndDelegates(t *testing.T) {
	eng := &stubEngine{
		refs: []string{"main", "dev", "v1.0.0"},
	}
	svc := New(eng)
	got, err := svc.ListRefs(context.Background(), "owner/repo")
	if err != nil {
		t.Fatalf("ListRefs returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	if eng.refsURL != "owner/repo" {
		t.Fatalf("refsURL = %q, want owner/repo", eng.refsURL)
	}
	if !reflect.DeepEqual(got, []string{"main", "dev", "v1.0.0"}) {
		t.Fatalf("refs = %v, want [main dev v1.0.0]", got)
	}

	// Preflight failure stops before ListRefs.
	errEng := &stubEngine{preflightErr: engine.ErrGitNotFound}
	if _, err := New(errEng).ListRefs(context.Background(), "owner/repo"); !errors.Is(err, engine.ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}
	if errEng.refsURL != "" {
		t.Fatal("ListRefs should not be called when preflight fails")
	}
}

func TestPeekFile_ChecksPreflightValidatesPathAndDelegates(t *testing.T) {
	eng := &stubEngine{
		peekRes: &engine.PeekResult{
			Path:      "src/main.go",
			Content:   []byte("package main\n"),
			IsBinary:  false,
			Truncated: false,
		},
	}
	svc := New(eng)
	src := engine.Source{URL: "owner/repo", Ref: "main"}
	res, err := svc.PeekFile(context.Background(), src, "src/main.go", 4096)
	if err != nil {
		t.Fatalf("PeekFile returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	if eng.peekSrc != src || eng.peekPath != "src/main.go" || eng.peekMaxBytes != 4096 {
		t.Fatalf("unexpected PeekFile delegation: src=%+v path=%q max=%d", eng.peekSrc, eng.peekPath, eng.peekMaxBytes)
	}
	if string(res.Content) != "package main\n" {
		t.Fatalf("unexpected peek content: %q", string(res.Content))
	}

	// Invalid path rejected before calling engine.PeekFile.
	badEng := &stubEngine{}
	if _, err := New(badEng).PeekFile(context.Background(), src, "../secret", 1024); err == nil {
		t.Fatal("expected error for invalid repoPath on PeekFile")
	}
	if badEng.peekPath != "" {
		t.Fatal("PeekFile should not be called when path validation fails")
	}

	// Preflight failure stops before PeekFile.
	preflightErrEng := &stubEngine{preflightErr: engine.ErrGitTooOld}
	if _, err := New(preflightErrEng).PeekFile(context.Background(), src, "README.md", 1024); !errors.Is(err, engine.ErrGitTooOld) {
		t.Fatalf("expected ErrGitTooOld, got %v", err)
	}
	if preflightErrEng.peekPath != "" {
		t.Fatal("PeekFile should not be called when preflight fails")
	}
}

type localStubEngine struct {
	stubEngine
	overview       *engine.RepoOverview
	inspectErr     error
	inspectDir     string
	inspectMax     int
	checkoutErr    error
	checkoutDir    string
	checkoutBranch string
	localPeekRes   *engine.PeekResult
	localPeekErr   error
	localPeekDir   string
	localPeekRef   string
	localPeekPath  string
	localPeekMax   int
}

func (s *localStubEngine) InspectLocalRepo(_ context.Context, dir string, maxCommits int) (*engine.RepoOverview, error) {
	s.inspectDir = dir
	s.inspectMax = maxCommits
	return s.overview, s.inspectErr
}

func (s *localStubEngine) CheckoutBranch(_ context.Context, dir, branch string) error {
	s.checkoutDir = dir
	s.checkoutBranch = branch
	return s.checkoutErr
}

func (s *localStubEngine) PeekLocalFile(_ context.Context, dir, ref, repoPath string, maxBytes int) (*engine.PeekResult, error) {
	s.localPeekDir = dir
	s.localPeekRef = ref
	s.localPeekPath = repoPath
	s.localPeekMax = maxBytes
	return s.localPeekRes, s.localPeekErr
}

// Compile-time checks that *engine.GitEngine satisfies local optional interfaces.
var (
	_ localRepoEngine = (*engine.GitEngine)(nil)
	_ localPeekEngine = (*engine.GitEngine)(nil)
)

func TestInspectLocalRepo_And_CheckoutBranch(t *testing.T) {
	// Nil service / nil engine rejected.
	var nilSvc *Service
	if _, err := nilSvc.InspectLocalRepo(context.Background(), "/repo", 50); err == nil {
		t.Fatal("expected error for nil service on InspectLocalRepo")
	}
	if err := nilSvc.CheckoutBranch(context.Background(), "/repo", "main"); err == nil {
		t.Fatal("expected error for nil service on CheckoutBranch")
	}
	if _, err := New(nil).InspectLocalRepo(context.Background(), "/repo", 50); err == nil {
		t.Fatal("expected error for nil engine on InspectLocalRepo")
	}
	if err := New(nil).CheckoutBranch(context.Background(), "/repo", "main"); err == nil {
		t.Fatal("expected error for nil engine on CheckoutBranch")
	}

	// Engine without localRepoEngine returns clear unsupported error.
	basic := &stubEngine{}
	if _, err := New(basic).InspectLocalRepo(context.Background(), "/repo", 50); err == nil {
		t.Fatal("expected unsupported error for stubEngine on InspectLocalRepo")
	}
	if err := New(basic).CheckoutBranch(context.Background(), "/repo", "main"); err == nil {
		t.Fatal("expected unsupported error for stubEngine on CheckoutBranch")
	}

	// Engine with localRepoEngine checks preflight and delegates.
	eng := &localStubEngine{
		overview: &engine.RepoOverview{
			IsLocal:       true,
			RootPath:      "/repo",
			CurrentBranch: "main",
			DirtyCount:    2,
		},
	}
	svc := New(eng)

	ov, err := svc.InspectLocalRepo(context.Background(), "/repo", 40)
	if err != nil {
		t.Fatalf("InspectLocalRepo returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	if eng.inspectDir != "/repo" || eng.inspectMax != 40 {
		t.Fatalf("unexpected inspect args: dir=%q max=%d", eng.inspectDir, eng.inspectMax)
	}
	if ov == nil || ov.CurrentBranch != "main" || ov.DirtyCount != 2 {
		t.Fatalf("unexpected overview: %+v", ov)
	}

	if err := svc.CheckoutBranch(context.Background(), "/repo", "feat/ui"); err != nil {
		t.Fatalf("CheckoutBranch returned unexpected error: %v", err)
	}
	if eng.preflightHits != 2 {
		t.Fatalf("expected 2 preflight checks, got %d", eng.preflightHits)
	}
	if eng.checkoutDir != "/repo" || eng.checkoutBranch != "feat/ui" {
		t.Fatalf("unexpected checkout args: dir=%q branch=%q", eng.checkoutDir, eng.checkoutBranch)
	}

	// Empty or invalid branch name rejected before calling engine.
	badEng := &localStubEngine{}
	if err := New(badEng).CheckoutBranch(context.Background(), "/repo", "  "); err == nil {
		t.Fatal("expected error for empty branch")
	}
	if err := New(badEng).CheckoutBranch(context.Background(), "/repo", "-flag"); err == nil {
		t.Fatal("expected error for invalid branch ref")
	}
	if badEng.checkoutBranch != "" {
		t.Fatal("CheckoutBranch should not be called for invalid branch")
	}

	// Preflight failure stops before delegation.
	preflightFail := &localStubEngine{stubEngine: stubEngine{preflightErr: engine.ErrGitNotFound}}
	if _, err := New(preflightFail).InspectLocalRepo(context.Background(), "/repo", 20); !errors.Is(err, engine.ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}
	if preflightFail.inspectDir != "" {
		t.Fatal("InspectLocalRepo should not be called when preflight fails")
	}
	if err := New(preflightFail).CheckoutBranch(context.Background(), "/repo", "main"); !errors.Is(err, engine.ErrGitNotFound) {
		t.Fatalf("expected ErrGitNotFound, got %v", err)
	}
	if preflightFail.checkoutBranch != "" {
		t.Fatal("CheckoutBranch should not be called when preflight fails")
	}
}

func TestPeekLocalFile(t *testing.T) {
	// Nil service / nil engine rejected.
	var nilSvc *Service
	if _, err := nilSvc.PeekLocalFile(context.Background(), "/repo", "HEAD", "README.md", 1024); err == nil {
		t.Fatal("expected error for nil service on PeekLocalFile")
	}
	if _, err := New(nil).PeekLocalFile(context.Background(), "/repo", "HEAD", "README.md", 1024); err == nil {
		t.Fatal("expected error for nil engine on PeekLocalFile")
	}

	// Engine without localPeekEngine returns unsupported error.
	if _, err := New(&stubEngine{}).PeekLocalFile(context.Background(), "/repo", "HEAD", "README.md", 1024); err == nil {
		t.Fatal("expected unsupported error for stubEngine on PeekLocalFile")
	}

	// Engine with localPeekEngine checks preflight, cleans path, and delegates.
	eng := &localStubEngine{
		localPeekRes: &engine.PeekResult{
			Path:    "src/main.go",
			Content: []byte("package main\n"),
		},
	}
	svc := New(eng)
	res, err := svc.PeekLocalFile(context.Background(), "/repo", "HEAD", "src//main.go", engine.DefaultImagePeekMaxBytes)
	if err != nil {
		t.Fatalf("PeekLocalFile returned unexpected error: %v", err)
	}
	if eng.preflightHits != 1 {
		t.Fatalf("expected 1 preflight check, got %d", eng.preflightHits)
	}
	if eng.localPeekDir != "/repo" || eng.localPeekRef != "HEAD" || eng.localPeekPath != "src/main.go" || eng.localPeekMax != engine.DefaultImagePeekMaxBytes {
		t.Fatalf("unexpected PeekLocalFile delegation: dir=%q ref=%q path=%q max=%d",
			eng.localPeekDir, eng.localPeekRef, eng.localPeekPath, eng.localPeekMax)
	}
	if string(res.Content) != "package main\n" {
		t.Fatalf("unexpected content: %q", string(res.Content))
	}

	// Empty ref (working-tree peek) also delegates cleanly.
	if _, err := svc.PeekLocalFile(context.Background(), "/repo", "", "README.md", 0); err != nil {
		t.Fatalf("PeekLocalFile with empty ref failed: %v", err)
	}
	if eng.localPeekRef != "" || eng.localPeekPath != "README.md" {
		t.Fatalf("unexpected working-tree delegation: ref=%q path=%q", eng.localPeekRef, eng.localPeekPath)
	}

	// Invalid inputs rejected before calling engine.
	badCases := []struct {
		name string
		dir  string
		ref  string
		path string
	}{
		{"empty dir", "   ", "HEAD", "README.md"},
		{"invalid ref", "/repo", "-flag", "README.md"},
		{"traversal path", "/repo", "HEAD", "../secret"},
		{"absolute path", "/repo", "", "/etc/passwd"},
		{"directory trailing slash", "/repo", "", "src/"},
	}
	for _, tc := range badCases {
		badEng := &localStubEngine{}
		if _, err := New(badEng).PeekLocalFile(context.Background(), tc.dir, tc.ref, tc.path, 1024); err == nil {
			t.Errorf("expected error for %s, got nil", tc.name)
		}
		if badEng.localPeekPath != "" {
			t.Errorf("%s: engine PeekLocalFile should not be called when validation fails", tc.name)
		}
	}

	// Preflight failure stops before delegation.
	preflightFail := &localStubEngine{stubEngine: stubEngine{preflightErr: engine.ErrGitTooOld}}
	if _, err := New(preflightFail).PeekLocalFile(context.Background(), "/repo", "HEAD", "README.md", 1024); !errors.Is(err, engine.ErrGitTooOld) {
		t.Fatalf("expected ErrGitTooOld, got %v", err)
	}
	if preflightFail.localPeekPath != "" {
		t.Fatal("PeekLocalFile should not be called when preflight fails")
	}
}
