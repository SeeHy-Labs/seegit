package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestListLocalCommits_EmptyRepo(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})

	emptyDir := t.TempDir()
	runTestGit(t, emptyDir, "init", "--initial-branch=main")

	commits, err := eng.ListLocalCommits(ctx, emptyDir, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(emptyRepo) error = %v, want nil", err)
	}
	if len(commits) != 0 {
		t.Fatalf("ListLocalCommits(emptyRepo) returned %d commits, want 0", len(commits))
	}

	allCommits, err := eng.ListLocalCommits(ctx, emptyDir, CommitListOptions{AllBranches: true})
	if err != nil {
		t.Fatalf("ListLocalCommits(emptyRepo, AllBranches) error = %v, want nil", err)
	}
	if len(allCommits) != 0 {
		t.Fatalf("ListLocalCommits(emptyRepo, AllBranches) returned %d commits, want 0", len(allCommits))
	}
}

func TestListLocalCommits_LocalOnlyRepo(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})

	repoDir := t.TempDir()
	runTestGit(t, repoDir, "init", "--initial-branch=main")
	runTestGit(t, repoDir, "config", "user.name", "Test Author")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")

	writeTestFile(t, filepath.Join(repoDir, "a.txt"), "one\ntwo\n")
	runTestGit(t, repoDir, "add", "a.txt")
	runTestGit(t, repoDir, "commit", "-m", "first local commit")

	writeTestFile(t, filepath.Join(repoDir, "a.txt"), "one\ntwo\nthree\n")
	runTestGit(t, repoDir, "add", "a.txt")
	runTestGit(t, repoDir, "commit", "-m", "second local commit")

	commits, err := eng.ListLocalCommits(ctx, repoDir, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(localOnly) error: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("len(commits) = %d, want 2", len(commits))
	}
	for _, c := range commits {
		if c.PushStatus != PushLocalOnly {
			t.Errorf("commit %q PushStatus = %q, want %q", c.Subject, c.PushStatus, PushLocalOnly)
		}
		if c.UpstreamRef != "" {
			t.Errorf("commit %q UpstreamRef = %q, want empty", c.Subject, c.UpstreamRef)
		}
	}
	if commits[0].Subject != "second local commit" || commits[0].Additions != 1 || commits[0].Deletions != 0 || commits[0].FilesChanged != 1 {
		t.Errorf("unexpected top commit summary: %+v", commits[0])
	}
	if commits[1].Subject != "first local commit" || commits[1].Additions != 2 || commits[1].FilesChanged != 1 {
		t.Errorf("unexpected initial commit summary: %+v", commits[1])
	}
}

func TestListLocalCommits_SyncedUnpushedAndAllBranches(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	syn := buildSyntheticGraphRepo(t)

	// 1. On synced main branch: all commits should be pushed with upstream origin/main.
	mainCommits, err := eng.ListLocalCommits(ctx, syn.subDir, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(main) error: %v", err)
	}
	if len(mainCommits) != 4 {
		t.Fatalf("len(mainCommits) = %d, want 4", len(mainCommits))
	}
	for _, c := range mainCommits {
		if c.PushStatus != PushSynced {
			t.Errorf("main commit %q PushStatus = %q, want %q", c.Subject, c.PushStatus, PushSynced)
		}
		if c.UpstreamRef != "origin/main" {
			t.Errorf("main commit %q UpstreamRef = %q, want origin/main", c.Subject, c.UpstreamRef)
		}
	}
	// Verify merge commit metadata and stats on main HEAD.
	mergeCommit := mainCommits[0]
	if mergeCommit.Subject != "merge feat/merged" {
		t.Fatalf("main HEAD subject = %q, want %q", mergeCommit.Subject, "merge feat/merged")
	}
	if len(mergeCommit.Parents) != 2 {
		t.Errorf("merge commit len(Parents) = %d, want 2", len(mergeCommit.Parents))
	}
	if mergeCommit.FilesChanged != 1 || mergeCommit.Additions != 1 || mergeCommit.Deletions != 0 {
		t.Errorf("merge commit stats = files:%d +%d/-%d, want files:1 +1/-0",
			mergeCommit.FilesChanged, mergeCommit.Additions, mergeCommit.Deletions)
	}

	// 2. Switch to feat/diverged: 2 ahead commits are unpushed, older commits are pushed.
	if err := eng.CheckoutBranch(ctx, syn.root, "feat/diverged"); err != nil {
		t.Fatalf("CheckoutBranch(feat/diverged) error: %v", err)
	}
	divCommits, err := eng.ListLocalCommits(ctx, syn.root, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(feat/diverged) error: %v", err)
	}
	bySubject := make(map[string]CommitSummary, len(divCommits))
	for _, c := range divCommits {
		bySubject[c.Subject] = c
	}
	for _, subj := range []string{"local ahead 2", "local ahead 1"} {
		c, ok := bySubject[subj]
		if !ok {
			t.Fatalf("missing commit %q", subj)
		}
		if c.PushStatus != PushUnpushed {
			t.Errorf("commit %q PushStatus = %q, want %q", subj, c.PushStatus, PushUnpushed)
		}
		if c.UpstreamRef != "origin/feat/diverged" {
			t.Errorf("commit %q UpstreamRef = %q, want origin/feat/diverged", subj, c.UpstreamRef)
		}
	}
	if c := bySubject["diverged base"]; c.PushStatus != PushSynced {
		t.Errorf("commit %q PushStatus = %q, want %q", c.Subject, c.PushStatus, PushSynced)
	}

	// 3. Switch to feat/unmerged (no remote tracking): unique commit is local-only, ancestors are pushed.
	if err := eng.CheckoutBranch(ctx, syn.root, "feat/unmerged"); err != nil {
		t.Fatalf("CheckoutBranch(feat/unmerged) error: %v", err)
	}
	unmergedCommits, err := eng.ListLocalCommits(ctx, syn.root, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(feat/unmerged) error: %v", err)
	}
	if unmergedCommits[0].Subject != "unmerged work" {
		t.Fatalf("feat/unmerged HEAD = %q, want %q", unmergedCommits[0].Subject, "unmerged work")
	}
	if unmergedCommits[0].PushStatus != PushLocalOnly {
		t.Errorf("unmerged work PushStatus = %q, want %q", unmergedCommits[0].PushStatus, PushLocalOnly)
	}
	if unmergedCommits[1].PushStatus != PushSynced {
		t.Errorf("ancestor commit %q PushStatus = %q, want %q", unmergedCommits[1].Subject, unmergedCommits[1].PushStatus, PushSynced)
	}

	// 4. AllBranches: verify pushed, unpushed, and local-only all coexist accurately.
	allCommits, err := eng.ListLocalCommits(ctx, syn.root, CommitListOptions{AllBranches: true})
	if err != nil {
		t.Fatalf("ListLocalCommits(AllBranches) error: %v", err)
	}
	allBySubj := make(map[string]CommitSummary, len(allCommits))
	for _, c := range allCommits {
		allBySubj[c.Subject] = c
	}
	if c := allBySubj["remote peer commit"]; c.PushStatus != PushSynced {
		t.Errorf("remote peer commit PushStatus = %q, want %q", c.PushStatus, PushSynced)
	}
	if c := allBySubj["local ahead 2"]; c.PushStatus != PushUnpushed {
		t.Errorf("local ahead 2 PushStatus = %q, want %q", c.PushStatus, PushUnpushed)
	}
	if c := allBySubj["local ahead 1"]; c.PushStatus != PushUnpushed {
		t.Errorf("local ahead 1 PushStatus = %q, want %q", c.PushStatus, PushUnpushed)
	}
	if c := allBySubj["unmerged work"]; c.PushStatus != PushLocalOnly {
		t.Errorf("unmerged work PushStatus = %q, want %q", c.PushStatus, PushLocalOnly)
	}
	if c := allBySubj["merge feat/merged"]; c.PushStatus != PushSynced {
		t.Errorf("merge feat/merged PushStatus = %q, want %q", c.PushStatus, PushSynced)
	}
}

func TestListLocalCommits_OriginFallbackWithoutUpstreamConfig(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	base := t.TempDir()
	bareRemote := filepath.Join(base, "remote.git")
	repoDir := filepath.Join(base, "repo")

	if err := os.MkdirAll(bareRemote, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, bareRemote, "init", "--bare", "--initial-branch=main")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoDir, "init", "--initial-branch=main")
	runTestGit(t, repoDir, "config", "user.name", "Test Author")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")
	runTestGit(t, repoDir, "remote", "add", "origin", bareRemote)

	writeTestFile(t, filepath.Join(repoDir, "a.txt"), "base\n")
	runTestGit(t, repoDir, "add", "a.txt")
	runTestGit(t, repoDir, "commit", "-m", "pushed without -u")
	// Push WITHOUT -u and fetch so refs/remotes/origin/main exists without branch.main.merge.
	runTestGit(t, repoDir, "push", "origin", "main")
	runTestGit(t, repoDir, "fetch", "origin")

	writeTestFile(t, filepath.Join(repoDir, "b.txt"), "ahead\n")
	runTestGit(t, repoDir, "add", "b.txt")
	runTestGit(t, repoDir, "commit", "-m", "ahead without -u")

	commits, err := eng.ListLocalCommits(ctx, repoDir, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits error: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("len(commits) = %d, want 2", len(commits))
	}
	if commits[0].PushStatus != PushUnpushed || commits[0].UpstreamRef != "origin/main" {
		t.Errorf("ahead commit = %+v, want unpushed with origin/main", commits[0])
	}
	if commits[1].PushStatus != PushSynced || commits[1].UpstreamRef != "origin/main" {
		t.Errorf("pushed commit = %+v, want pushed with origin/main", commits[1])
	}
}

func TestListLocalCommits_DetachedHEAD(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	syn := buildSyntheticGraphRepo(t)

	// Detach at a pushed commit (main~1).
	runTestGit(t, syn.root, "checkout", "--detach", "main~1")
	commits, err := eng.ListLocalCommits(ctx, syn.root, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(detached pushed) error: %v", err)
	}
	if len(commits) == 0 {
		t.Fatal("expected non-empty commits on detached HEAD")
	}
	for _, c := range commits {
		if c.PushStatus != PushSynced {
			t.Errorf("detached pushed commit %q PushStatus = %q, want %q", c.Subject, c.PushStatus, PushSynced)
		}
	}

	// Make a commit directly on detached HEAD -> detached commit is local-only, ancestors are pushed.
	writeTestFile(t, filepath.Join(syn.root, "detached.txt"), "detached\n")
	runTestGit(t, syn.root, "add", "detached.txt")
	runTestGit(t, syn.root, "commit", "-m", "detached local commit")

	commits, err = eng.ListLocalCommits(ctx, syn.root, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits(detached with local commit) error: %v", err)
	}
	if commits[0].Subject != "detached local commit" || commits[0].PushStatus != PushLocalOnly {
		t.Errorf("detached top commit = %+v, want local-only", commits[0])
	}
	if commits[1].PushStatus != PushSynced {
		t.Errorf("detached ancestor commit = %+v, want pushed", commits[1])
	}
}

func TestListLocalCommits_BinaryNumstatAndMaxCommits(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})

	repoDir := t.TempDir()
	runTestGit(t, repoDir, "init", "--initial-branch=main")
	runTestGit(t, repoDir, "config", "user.name", "Test Author")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")

	writeTestFile(t, filepath.Join(repoDir, "text.txt"), "line1\nline2\n")
	if err := os.WriteFile(filepath.Join(repoDir, "image.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoDir, "add", ".")
	runTestGit(t, repoDir, "commit", "-m", "add text and binary")

	writeTestFile(t, filepath.Join(repoDir, "text.txt"), "line1\nline2\nline3\n")
	runTestGit(t, repoDir, "add", "text.txt")
	runTestGit(t, repoDir, "commit", "-m", "second")

	commits, err := eng.ListLocalCommits(ctx, repoDir, CommitListOptions{})
	if err != nil {
		t.Fatalf("ListLocalCommits error: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("len(commits) = %d, want 2", len(commits))
	}
	binCommit := commits[1]
	if binCommit.FilesChanged != 2 || binCommit.Additions != 2 || binCommit.Deletions != 0 {
		t.Errorf("binary commit stats = files:%d +%d/-%d, want files:2 +2/-0",
			binCommit.FilesChanged, binCommit.Additions, binCommit.Deletions)
	}

	// Verify MaxCommits cap works.
	limited, err := eng.ListLocalCommits(ctx, repoDir, CommitListOptions{MaxCommits: 1})
	if err != nil {
		t.Fatalf("ListLocalCommits(MaxCommits=1) error: %v", err)
	}
	if len(limited) != 1 || limited[0].Subject != "second" {
		t.Errorf("limited commits = %+v, want [second]", limited)
	}

	if got := normalizeMaxCommits(0); got != defaultMaxCommits {
		t.Errorf("normalizeMaxCommits(0) = %d, want %d", got, defaultMaxCommits)
	}
	if got := normalizeMaxCommits(999); got != maxAllowedCommits {
		t.Errorf("normalizeMaxCommits(999) = %d, want %d", got, maxAllowedCommits)
	}
}

func TestInspectLocalCommit_DetailsFilesTrailersAndPatch(t *testing.T) {
	ctx := context.Background()
	eng := New(Options{NonInteractive: true})
	base := t.TempDir()
	bareRemote := filepath.Join(base, "remote.git")
	repoDir := filepath.Join(base, "repo")

	if err := os.MkdirAll(bareRemote, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, bareRemote, "init", "--bare", "--initial-branch=main")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoDir, "init", "--initial-branch=main")
	runTestGit(t, repoDir, "config", "user.name", "Test Author")
	runTestGit(t, repoDir, "config", "user.email", "test@example.com")
	runTestGit(t, repoDir, "remote", "add", "origin", bareRemote)

	writeTestFile(t, filepath.Join(repoDir, "keep.txt"), "a\nb\nc\nd\n")
	writeTestFile(t, filepath.Join(repoDir, "remove.txt"), "gone\n")
	writeTestFile(t, filepath.Join(repoDir, "rename_me.txt"), "line1\nline2\nline3\nline4\n")
	runTestGit(t, repoDir, "add", ".")
	runTestGit(t, repoDir, "commit", "-m", "initial")
	runTestGit(t, repoDir, "push", "-u", "origin", "main")

	// Commit with A, M, D, R, binary, body, and trailers.
	writeTestFile(t, filepath.Join(repoDir, "added.txt"), "new file\n")
	writeTestFile(t, filepath.Join(repoDir, "keep.txt"), "a\nb-edit\nc\nd\n")
	runTestGit(t, repoDir, "rm", "remove.txt")
	runTestGit(t, repoDir, "mv", "rename_me.txt", "renamed.txt")
	writeTestFile(t, filepath.Join(repoDir, "renamed.txt"), "line1\nline2\nline3\nline4\nline5\n")
	if err := os.WriteFile(filepath.Join(repoDir, "asset.bin"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoDir, "add", ".")
	msg := "feat: multi-op commit\n\nDetailed commit body explaining the change.\n\nSigned-off-by: Test Author <test@example.com>\nReviewed-by: Reviewer <rev@example.com>\n"
	runTestGit(t, repoDir, "commit", "-m", msg)
	sha := runTestGit(t, repoDir, "rev-parse", "HEAD")

	detail, err := eng.InspectLocalCommit(ctx, repoDir, sha)
	if err != nil {
		t.Fatalf("InspectLocalCommit error: %v", err)
	}

	if detail.Summary.Hash != sha {
		t.Errorf("Summary.Hash = %q, want %q", detail.Summary.Hash, sha)
	}
	if detail.Summary.Subject != "feat: multi-op commit" {
		t.Errorf("Summary.Subject = %q", detail.Summary.Subject)
	}
	if !strings.Contains(detail.Summary.Body, "Detailed commit body explaining the change.") {
		t.Errorf("Summary.Body = %q, missing body text", detail.Summary.Body)
	}
	if detail.Summary.PushStatus != PushUnpushed {
		t.Errorf("PushStatus = %q, want %q", detail.Summary.PushStatus, PushUnpushed)
	}
	if detail.Summary.UpstreamRef != "origin/main" {
		t.Errorf("UpstreamRef = %q, want origin/main", detail.Summary.UpstreamRef)
	}

	wantTrailers := []string{
		"Signed-off-by: Test Author <test@example.com>",
		"Reviewed-by: Reviewer <rev@example.com>",
	}
	if !slices.Equal(detail.Trailers, wantTrailers) {
		t.Errorf("Trailers = %v, want %v", detail.Trailers, wantTrailers)
	}

	if !slices.Contains(detail.ContainedIn, "main") {
		t.Errorf("ContainedIn = %v, expected main", detail.ContainedIn)
	}

	if detail.TotalFiles != 5 {
		t.Fatalf("TotalFiles = %d, want 5 (%+v)", detail.TotalFiles, detail.Files)
	}

	byPath := make(map[string]CommitFileStat, len(detail.Files))
	for _, f := range detail.Files {
		byPath[f.Path] = f
	}

	if st, ok := byPath["added.txt"]; !ok || st.Status != "A" || st.Additions != 1 || st.Deletions != 0 {
		t.Errorf("added.txt = %+v", st)
	}
	if st, ok := byPath["keep.txt"]; !ok || st.Status != "M" || st.Additions != 1 || st.Deletions != 1 {
		t.Errorf("keep.txt = %+v", st)
	}
	if st, ok := byPath["remove.txt"]; !ok || st.Status != "D" || st.Additions != 0 || st.Deletions != 1 {
		t.Errorf("remove.txt = %+v", st)
	}
	if st, ok := byPath["renamed.txt"]; !ok || st.Status != "R" || st.OldPath != "rename_me.txt" || st.Additions != 1 {
		t.Errorf("renamed.txt = %+v", st)
	}
	if st, ok := byPath["asset.bin"]; !ok || st.Status != "A" || !st.IsBinary || st.Additions != 0 || st.Deletions != 0 {
		t.Errorf("asset.bin = %+v", st)
	}

	if detail.PatchTruncated {
		t.Errorf("PatchTruncated = true, want false")
	}
	if !strings.Contains(detail.Patch, "diff --git a/added.txt b/added.txt") {
		t.Errorf("Patch missing added.txt diff:\n%s", detail.Patch)
	}

	// Test patch truncation (> 64 KiB patch).
	largeContent := strings.Repeat("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde\n", 1400)
	writeTestFile(t, filepath.Join(repoDir, "large.txt"), largeContent)
	runTestGit(t, repoDir, "add", "large.txt")
	runTestGit(t, repoDir, "commit", "-m", "huge patch")
	hugeSHA := runTestGit(t, repoDir, "rev-parse", "HEAD")

	hugeDetail, err := eng.InspectLocalCommit(ctx, repoDir, hugeSHA)
	if err != nil {
		t.Fatalf("InspectLocalCommit(huge) error: %v", err)
	}
	if !hugeDetail.PatchTruncated {
		t.Errorf("huge commit PatchTruncated = false, want true")
	}
	if len(hugeDetail.Patch) != defaultCommitPatchMaxBytes {
		t.Errorf("len(hugeDetail.Patch) = %d, want %d", len(hugeDetail.Patch), defaultCommitPatchMaxBytes)
	}

	// Invalid / flag-injection SHA inputs must be rejected.
	for _, bad := range []string{"", "   ", "-p", "--stat", "HEAD..main", "bad@{0}"} {
		if _, err := eng.InspectLocalCommit(ctx, repoDir, bad); err == nil {
			t.Errorf("InspectLocalCommit(%q) succeeded, want error", bad)
		}
	}
}
