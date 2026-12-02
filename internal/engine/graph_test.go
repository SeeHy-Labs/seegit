package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test Author",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_ALLOW_PROTOCOL=file",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

type syntheticRepo struct {
	root        string
	bareRemote  string
	subDir      string
	worktreeDir string
}

func buildSyntheticGraphRepo(t *testing.T) syntheticRepo {
	t.Helper()
	base := t.TempDir()
	bareRemote := filepath.Join(base, "remote.git")
	repoDir := filepath.Join(base, "repo")
	peerDir := filepath.Join(base, "peer")
	wtDir := filepath.Join(base, "wt-linked")

	if err := os.MkdirAll(bareRemote, 0o755); err != nil {
		t.Fatalf("mkdir bare remote: %v", err)
	}
	runTestGit(t, bareRemote, "init", "--bare", "--initial-branch=main")

	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	runTestGit(t, repoDir, "init", "--initial-branch=main")
	runTestGit(t, repoDir, "config", "user.name", "Test Author")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")
	runTestGit(t, repoDir, "remote", "add", "origin", bareRemote)

	// Initial commit on main.
	writeTestFile(t, filepath.Join(repoDir, "README.md"), "# SeeGit Test\n")
	subDir := filepath.Join(repoDir, "nested", "sub")
	writeTestFile(t, filepath.Join(subDir, "file.txt"), "hello\n")
	runTestGit(t, repoDir, "add", ".")
	runTestGit(t, repoDir, "commit", "-m", "initial commit")
	runTestGit(t, repoDir, "push", "-u", "origin", "main")
	runTestGit(t, repoDir, "remote", "set-head", "origin", "main")

	// Feature branch that will be merged with --no-ff (creates real fork/merge graph).
	runTestGit(t, repoDir, "checkout", "-b", "feat/merged")
	writeTestFile(t, filepath.Join(repoDir, "feature.txt"), "feature work\n")
	runTestGit(t, repoDir, "add", "feature.txt")
	runTestGit(t, repoDir, "commit", "-m", "add merged feature")

	// Advance main so the merge is a true 2-parent merge commit with / and \ connectors.
	runTestGit(t, repoDir, "checkout", "main")
	writeTestFile(t, filepath.Join(repoDir, "main-step.txt"), "main work\n")
	runTestGit(t, repoDir, "add", "main-step.txt")
	runTestGit(t, repoDir, "commit", "-m", "advance main")
	runTestGit(t, repoDir, "merge", "--no-ff", "feat/merged", "-m", "merge feat/merged")
	runTestGit(t, repoDir, "push", "origin", "main")

	// Diverged branch with ahead=2 and behind=1 relative to origin/feat/diverged.
	runTestGit(t, repoDir, "checkout", "-b", "feat/diverged")
	writeTestFile(t, filepath.Join(repoDir, "div.txt"), "base\n")
	runTestGit(t, repoDir, "add", "div.txt")
	runTestGit(t, repoDir, "commit", "-m", "diverged base")
	runTestGit(t, repoDir, "push", "-u", "origin", "feat/diverged")

	// Clone peer to push 1 remote-only commit onto feat/diverged.
	runTestGit(t, base, "clone", "--branch", "feat/diverged", bareRemote, peerDir)
	runTestGit(t, peerDir, "config", "user.name", "Peer Author")
	runTestGit(t, peerDir, "config", "user.email", "peer@example.com")
	writeTestFile(t, filepath.Join(peerDir, "peer.txt"), "remote commit\n")
	runTestGit(t, peerDir, "add", "peer.txt")
	runTestGit(t, peerDir, "commit", "-m", "remote peer commit")
	runTestGit(t, peerDir, "push", "origin", "feat/diverged")

	// Fetch remote update and add 2 local commits on feat/diverged.
	runTestGit(t, repoDir, "fetch", "origin")
	writeTestFile(t, filepath.Join(repoDir, "local1.txt"), "local 1\n")
	runTestGit(t, repoDir, "add", "local1.txt")
	runTestGit(t, repoDir, "commit", "-m", "local ahead 1")
	writeTestFile(t, filepath.Join(repoDir, "local2.txt"), "local 2\n")
	runTestGit(t, repoDir, "add", "local2.txt")
	runTestGit(t, repoDir, "commit", "-m", "local ahead 2")

	// Unmerged local branch.
	runTestGit(t, repoDir, "checkout", "main")
	runTestGit(t, repoDir, "checkout", "-b", "feat/unmerged")
	writeTestFile(t, filepath.Join(repoDir, "unmerged.txt"), "wip\n")
	runTestGit(t, repoDir, "add", "unmerged.txt")
	runTestGit(t, repoDir, "commit", "-m", "unmerged work")

	// Return to main, add linked worktree, and create 1 dirty untracked file.
	runTestGit(t, repoDir, "checkout", "main")
	runTestGit(t, repoDir, "worktree", "add", wtDir, "-b", "wt/linked")
	writeTestFile(t, filepath.Join(repoDir, "dirty-untracked.txt"), "untracked\n")

	return syntheticRepo{
		root:        repoDir,
		bareRemote:  bareRemote,
		subDir:      subDir,
		worktreeDir: wtDir,
	}
}

func TestDetectLocalRepo(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	syn := buildSyntheticGraphRepo(t)

	// 1. Inside repo root.
	info, err := eng.DetectLocalRepo(ctx, syn.root)
	if err != nil {
		t.Fatalf("DetectLocalRepo(root) error: %v", err)
	}
	if info == nil {
		t.Fatal("DetectLocalRepo(root) returned nil")
	}
	wantRoot, _ := filepath.EvalSymlinks(syn.root)
	gotRoot, _ := filepath.EvalSymlinks(info.RootPath)
	if gotRoot != wantRoot {
		t.Errorf("RootPath = %q, want %q", gotRoot, wantRoot)
	}
	if info.OriginURL != syn.bareRemote {
		t.Errorf("OriginURL = %q, want %q", info.OriginURL, syn.bareRemote)
	}
	if info.CurrentBranch != "main" {
		t.Errorf("CurrentBranch = %q, want %q", info.CurrentBranch, "main")
	}

	// 2. Inside nested subdirectory resolves to same root.
	subInfo, err := eng.DetectLocalRepo(ctx, syn.subDir)
	if err != nil {
		t.Fatalf("DetectLocalRepo(subdir) error: %v", err)
	}
	if subInfo == nil {
		t.Fatal("DetectLocalRepo(subdir) returned nil")
	}
	gotSubRoot, _ := filepath.EvalSymlinks(subInfo.RootPath)
	if gotSubRoot != wantRoot {
		t.Errorf("subdir RootPath = %q, want %q", gotSubRoot, wantRoot)
	}

	// 3. Non-repo directory returns (nil, nil).
	nonRepo := t.TempDir()
	noInfo, err := eng.DetectLocalRepo(ctx, nonRepo)
	if err != nil {
		t.Fatalf("DetectLocalRepo(nonRepo) error = %v, want nil", err)
	}
	if noInfo != nil {
		t.Fatalf("DetectLocalRepo(nonRepo) = %+v, want nil", noInfo)
	}

	// 4. Secret redaction in OriginURL.
	secretRepo := t.TempDir()
	runTestGit(t, secretRepo, "init", "--initial-branch=main")
	runTestGit(t, secretRepo, "remote", "add", "origin", "https://user:ghp_secretToken123456@github.com/org/repo.git")
	secInfo, err := eng.DetectLocalRepo(ctx, secretRepo)
	if err != nil {
		t.Fatalf("DetectLocalRepo(secretRepo) error: %v", err)
	}
	if secInfo == nil {
		t.Fatal("DetectLocalRepo(secretRepo) returned nil")
	}
	if strings.Contains(secInfo.OriginURL, "ghp_secretToken123456") {
		t.Errorf("OriginURL leaked secret: %q", secInfo.OriginURL)
	}
}

func TestInspectLocalRepoGraph(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	syn := buildSyntheticGraphRepo(t)

	// Non-repo directory returns IsLocal=false without error.
	nonOverview, err := eng.InspectLocalRepo(ctx, t.TempDir(), 0)
	if err != nil {
		t.Fatalf("InspectLocalRepo(nonRepo) error: %v", err)
	}
	if nonOverview.IsLocal {
		t.Errorf("InspectLocalRepo(nonRepo).IsLocal = true, want false")
	}

	// Full synthetic repo inspection.
	ov, err := eng.InspectLocalRepo(ctx, syn.subDir, 0)
	if err != nil {
		t.Fatalf("InspectLocalRepo error: %v", err)
	}
	if !ov.IsLocal {
		t.Fatal("IsLocal = false, want true")
	}
	if ov.CurrentBranch != "main" {
		t.Errorf("CurrentBranch = %q, want %q", ov.CurrentBranch, "main")
	}
	if ov.DirtyCount != 1 {
		t.Errorf("DirtyCount = %d, want 1", ov.DirtyCount)
	}

	// Verify branch ordering: current first, then local, then remote; no origin/HEAD.
	if len(ov.Branches) == 0 {
		t.Fatal("expected non-empty Branches")
	}
	if !ov.Branches[0].IsCurrent || ov.Branches[0].Name != "main" {
		t.Errorf("first branch = %+v, want current branch main", ov.Branches[0])
	}

	seenRemote := false
	byName := make(map[string]BranchInfo, len(ov.Branches))
	for _, b := range ov.Branches {
		if strings.HasSuffix(b.Name, "/HEAD") || b.Name == "HEAD" {
			t.Errorf("symref HEAD should be filtered out, found %q", b.Name)
		}
		if b.IsRemote {
			seenRemote = true
		} else if seenRemote {
			t.Errorf("local branch %q appeared after remote branch", b.Name)
		}
		byName[b.Name] = b
	}

	// Verify merged vs unmerged flags.
	mergedBr, ok := byName["feat/merged"]
	if !ok {
		t.Fatal("missing feat/merged branch")
	}
	if !mergedBr.Merged {
		t.Errorf("feat/merged Merged = false, want true")
	}

	unmergedBr, ok := byName["feat/unmerged"]
	if !ok {
		t.Fatal("missing feat/unmerged branch")
	}
	if unmergedBr.Merged {
		t.Errorf("feat/unmerged Merged = true, want false")
	}

	// Verify ahead/behind tracking on feat/diverged.
	divBr, ok := byName["feat/diverged"]
	if !ok {
		t.Fatal("missing feat/diverged branch")
	}
	if divBr.Upstream != "origin/feat/diverged" {
		t.Errorf("feat/diverged Upstream = %q, want %q", divBr.Upstream, "origin/feat/diverged")
	}
	if divBr.Ahead != 2 || divBr.Behind != 1 {
		t.Errorf("feat/diverged Ahead/Behind = %d/%d, want 2/1", divBr.Ahead, divBr.Behind)
	}

	// Verify remote branch presence.
	if rem, ok := byName["origin/main"]; !ok || !rem.IsRemote {
		t.Errorf("expected remote branch origin/main, got %+v (ok=%v)", rem, ok)
	}

	// Verify visual Unicode commit graph.
	if len(ov.Commits) == 0 {
		t.Fatal("expected non-empty Commits")
	}
	var allGraphs strings.Builder
	commitRows := 0
	for _, c := range ov.Commits {
		allGraphs.WriteString(c.Graph)
		if strings.ContainsAny(c.Graph, "*|/\\") {
			t.Errorf("unconverted ASCII graph character in %q", c.Graph)
		}
		if c.Hash != "" {
			commitRows++
			if c.ShortHash == "" || c.Subject == "" || c.Author == "" {
				t.Errorf("incomplete commit node: %+v", c)
			}
		}
	}
	if commitRows < 6 {
		t.Errorf("commitRows = %d, want at least 6", commitRows)
	}
	joinedGraph := allGraphs.String()
	for _, sym := range []string{"●", "│", "╱", "╲"} {
		if !strings.Contains(joinedGraph, sym) {
			t.Errorf("expected Unicode graph symbol %q in commit graph:\n%s", sym, joinedGraph)
		}
	}

	// Verify worktrees.
	if len(ov.Worktrees) != 2 {
		t.Fatalf("len(Worktrees) = %d, want 2 (%+v)", len(ov.Worktrees), ov.Worktrees)
	}
	if !ov.Worktrees[0].IsMain {
		t.Errorf("Worktrees[0].IsMain = false, want true")
	}
	if ov.Worktrees[1].IsMain {
		t.Errorf("Worktrees[1].IsMain = true, want false")
	}
	if ov.Worktrees[1].Branch != "wt/linked" {
		t.Errorf("Worktrees[1].Branch = %q, want %q", ov.Worktrees[1].Branch, "wt/linked")
	}
}

func TestCheckoutBranch(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	syn := buildSyntheticGraphRepo(t)

	// Valid branch switch.
	if err := eng.CheckoutBranch(ctx, syn.root, "feat/unmerged"); err != nil {
		t.Fatalf("CheckoutBranch(feat/unmerged) error: %v", err)
	}
	info, err := eng.DetectLocalRepo(ctx, syn.root)
	if err != nil {
		t.Fatalf("DetectLocalRepo after checkout error: %v", err)
	}
	if info.CurrentBranch != "feat/unmerged" {
		t.Errorf("CurrentBranch = %q, want %q", info.CurrentBranch, "feat/unmerged")
	}

	// Switch back to main.
	if err := eng.CheckoutBranch(ctx, syn.root, "main"); err != nil {
		t.Fatalf("CheckoutBranch(main) error: %v", err)
	}

	// Invalid / flag-injection branch names must be rejected.
	invalidRefs := []string{
		"",
		"   ",
		"-b",
		"--orphan",
		"-",
		"feat..bad",
		"bad@{0}",
	}
	for _, ref := range invalidRefs {
		if err := eng.CheckoutBranch(ctx, syn.root, ref); err == nil {
			t.Errorf("CheckoutBranch(%q) succeeded, want error", ref)
		}
	}
}
