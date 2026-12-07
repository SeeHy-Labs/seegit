package tui

import (
	"errors"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/providers"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

func assertRenderedPaneBox(t *testing.T, rendered string, wantW, wantH int) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) != wantH {
		t.Fatalf("rendered height = %d, want %d\n%s", len(lines), wantH, stripTestANSI(rendered))
	}
	for i, line := range lines {
		assertValidANSIAndWidth(t, line, wantW)
		for j := 0; j < len(line); j++ {
			b := line[j]
			if b == '\x1b' {
				continue
			}
			if b < 0x20 || b == 0x7f {
				t.Fatalf("line %d has raw control byte 0x%02x in %q", i, b, line)
			}
		}
		for _, r := range line {
			if r >= 0x80 && r <= 0x9f {
				t.Fatalf("line %d has C1 control U+%04X in %q", i, r, line)
			}
		}
	}
}

func sampleLocalCommitsState() commitsViewState {
	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"
	sha3 := "3333333333333333333333333333333333333333"

	return commitsViewState{
		isLocal:      true,
		localRepoDir: "/tmp/seegit",
		currentRef:   "main",
		dirtyCount:   2,
		localCommits: []engine.CommitSummary{
			{
				Hash:          sha1,
				ShortHash:     "1111111",
				AuthorName:    "Alice",
				AuthorEmail:   "alice@example.com",
				AuthorDate:    "2026-12-01T10:00:00Z",
				AuthorRel:     "2h ago",
				CommitterName: "Alice",
				CommitterRel:  "2h ago",
				Subject:       "feat: add commit inspector",
				Body:          "## Overview\n\nAdds **rich** commit inspection with `renderMarkdownLines`.",
				Refs:          []string{"HEAD -> main"},
				FilesChanged:  3,
				Additions:     45,
				Deletions:     12,
				PushStatus:    engine.PushSynced,
				UpstreamRef:   "origin/main",
			},
			{
				Hash:          sha2,
				ShortHash:     "2222222",
				AuthorName:    "Bob",
				AuthorEmail:   "bob@example.com",
				AuthorDate:    "2026-12-01T09:00:00Z",
				AuthorRel:     "3h ago",
				CommitterName: "Bob",
				CommitterRel:  "3h ago",
				Subject:       "fix: handle unpushed head",
				Refs:          []string{"feat/wip"},
				FilesChanged:  1,
				Additions:     8,
				Deletions:     2,
				PushStatus:    engine.PushUnpushed,
				UpstreamRef:   "origin/feat/wip",
			},
			{
				Hash:          sha3,
				ShortHash:     "3333333",
				AuthorName:    "Carol",
				AuthorEmail:   "carol@example.com",
				AuthorDate:    "2026-11-30T12:00:00Z",
				AuthorRel:     "1d ago",
				CommitterName: "Carol",
				CommitterRel:  "1d ago",
				Subject:       "chore: local draft notes",
				FilesChanged:  1,
				Additions:     3,
				Deletions:     0,
				PushStatus:    engine.PushLocalOnly,
			},
		},
		extrasBySHA: map[string]*providers.CommitProviderExtras{
			sha1: {OverallCheck: providers.CheckSuccess},
			sha2: {OverallCheck: providers.CheckFailure},
			sha3: {OverallCheck: providers.CheckPending},
		},
	}
}

func TestBuildAndFilterCommitEntries(t *testing.T) {
	localSt := sampleLocalCommitsState()
	localEntries := buildCommitListEntries(localSt)
	if len(localEntries) != 3 {
		t.Fatalf("got %d local entries, want 3", len(localEntries))
	}
	if localEntries[0].PushStatus != engine.PushSynced || localEntries[0].UpstreamRef != "origin/main" {
		t.Fatalf("unexpected first entry push metadata: %+v", localEntries[0])
	}

	// Filter by full SHA, short SHA, subject, author, and ref.
	if got := filterCommitEntries(localEntries, "2222222222"); len(got) != 1 || got[0].ShortHash != "2222222" {
		t.Fatalf("SHA filter failed: %+v", got)
	}
	if got := filterCommitEntries(localEntries, "3333333"); len(got) != 1 || got[0].Author != "Carol" {
		t.Fatalf("short SHA filter failed: %+v", got)
	}
	if got := filterCommitEntries(localEntries, "INSPECTOR"); len(got) != 1 || got[0].ShortHash != "1111111" {
		t.Fatalf("subject filter failed: %+v", got)
	}
	if got := filterCommitEntries(localEntries, "bob"); len(got) != 1 || got[0].ShortHash != "2222222" {
		t.Fatalf("author filter failed: %+v", got)
	}
	if got := filterCommitEntries(localEntries, "feat/wip"); len(got) != 1 || got[0].ShortHash != "2222222" {
		t.Fatalf("ref filter failed: %+v", got)
	}
	if got := filterCommitEntries(localEntries, "   "); len(got) != 3 {
		t.Fatalf("blank query should return all entries, got %d", len(got))
	}

	// Remote entries fallback (ShortHash + AuthorLogin + RFC3339 date).
	remoteSt := commitsViewState{
		isLocal: false,
		remoteCommits: []providers.RemoteCommitItem{
			{
				Hash:         "abcdef1234567890abcdef1234567890abcdef12",
				Subject:      "remote commit",
				AuthorLogin:  "octocat",
				AuthorDate:   "2026-12-01T15:30:00Z",
				CommitURL:    "https://github.com/org/repo/commit/abcdef1",
				Additions:    10,
				Deletions:    4,
				FilesChanged: 2,
			},
		},
	}
	remoteEntries := buildCommitListEntries(remoteSt)
	if len(remoteEntries) != 1 {
		t.Fatalf("got %d remote entries, want 1", len(remoteEntries))
	}
	r := remoteEntries[0]
	if r.ShortHash != "abcdef1" || r.Author != "octocat" || r.RelDate != "2026-12-01" {
		t.Fatalf("unexpected remote entry normalization: %+v", r)
	}
}

func TestCommitsPaneWidthsAndNarrowToggle(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	for _, w := range []int{80, 100, 120, 160} {
		listW, detailW := commitsPaneWidths(w)
		if listW+detailW != w {
			t.Fatalf("width %d: %d + %d != %d", w, listW, detailW, w)
		}
		if listW < 24 || detailW < 30 {
			t.Fatalf("width %d: listW=%d detailW=%d below minimums", w, listW, detailW)
		}
	}

	st := sampleLocalCommitsState()
	st.localDetail = &engine.CommitDetail{
		Summary: st.localCommits[0],
		Files: []engine.CommitFileStat{
			{Path: "internal/tui/commits.go", Status: "A", Additions: 45, Deletions: 0},
		},
		TotalFiles: 1,
		TotalAdd:   45,
		TotalDel:   0,
	}

	// Narrow (< BreakpointMediumMin) with narrowDetailOpen=false shows list pane only.
	narrowList := renderCommitsTab(st, 70, 22, styles)
	assertRenderedPaneBox(t, narrowList, 70, 22)
	plainList := stripTestANSI(narrowList)
	if !strings.Contains(plainList, "Recent Commits (3/3)") {
		t.Fatalf("expected Recent Commits list in narrow mode:\n%s", plainList)
	}
	if strings.Contains(plainList, "Commit Inspector") {
		t.Fatalf("did not expect Commit Inspector when narrowDetailOpen is false:\n%s", plainList)
	}

	// Narrow with narrowDetailOpen=true shows Commit Inspector full-width.
	st.narrowDetailOpen = true
	narrowDetail := renderCommitsTab(st, 70, 22, styles)
	assertRenderedPaneBox(t, narrowDetail, 70, 22)
	plainDetail := stripTestANSI(narrowDetail)
	if !strings.Contains(plainDetail, "Commit Inspector") || !strings.Contains(plainDetail, "1111111111111111111111111111111111111111") {
		t.Fatalf("expected Commit Inspector detail in narrowDetailOpen mode:\n%s", plainDetail)
	}
}

func TestCommitsHeaderScopeDirtyAndFiltering(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	st := sampleLocalCommitsState()
	out := renderCommitsTab(st, 120, 24, styles)
	assertRenderedPaneBox(t, out, 120, 24)
	plain := stripTestANSI(out)

	for _, want := range []string{"Recent Commits (3/3)", "[Branch]", "M:2"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "[All]") {
		t.Fatalf("unexpected [All] when allBranches is false:\n%s", plain)
	}

	// Toggle allBranches + clean working tree + active filter input.
	st.allBranches = true
	st.dirtyCount = 0
	st.filtering = true
	st.filterQuery = "bob"
	out2 := renderCommitsTab(st, 120, 24, styles)
	assertRenderedPaneBox(t, out2, 120, 24)
	plain2 := stripTestANSI(out2)
	for _, want := range []string{"Filter: /bob▌ (1/3)", "[All]", "clean", "2222222"} {
		if !strings.Contains(plain2, want) {
			t.Fatalf("missing %q in:\n%s", want, plain2)
		}
	}
}

func TestCommitsPushStatesAndIcons(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	st := sampleLocalCommitsState()
	// Add a 4th commit with no CI extras entry to verify muted '·' icon.
	sha4 := "4444444444444444444444444444444444444444"
	st.localCommits = append(st.localCommits, engine.CommitSummary{
		Hash:       sha4,
		ShortHash:  "4444444",
		AuthorName: "Dave",
		Subject:    "docs: update readme",
		PushStatus: engine.PushLocalOnly,
	})

	out := renderCommitsTab(st, 120, 24, styles)
	assertRenderedPaneBox(t, out, 120, 24)
	plain := stripTestANSI(out)

	// Left pane row indicators + right pane pushed indicator for cursor 0.
	for _, want := range []string{"✓ ✓ 1111111", "✗ ↑ 2222222", "◔ ○ 3333333", "· ○ 4444444", "✓ pushed · origin/main"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}

	// Select unpushed commit without upstream to verify "unpushed (local only)".
	st.cursor = 1
	st.localCommits[1].UpstreamRef = ""
	outUnpushed := renderCommitsTab(st, 120, 24, styles)
	plainUnpushed := stripTestANSI(outUnpushed)
	if !strings.Contains(plainUnpushed, "↑ unpushed (local only)") {
		t.Fatalf("expected unpushed (local only), got:\n%s", plainUnpushed)
	}

	// Select local-only commit to verify "no upstream".
	st.cursor = 2
	outLocalOnly := renderCommitsTab(st, 120, 24, styles)
	plainLocalOnly := stripTestANSI(outLocalOnly)
	if !strings.Contains(plainLocalOnly, "no upstream") {
		t.Fatalf("expected no upstream, got:\n%s", plainLocalOnly)
	}
}

func TestCommitsCIRollupChecksRateLimitAndUnsupported(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	st := sampleLocalCommitsState()
	st.extras = &providers.CommitProviderExtras{
		OverallCheck: providers.CheckFailure,
		LinkedPRs: []providers.CommitLinkedPR{
			{Number: 123, Title: "Add commits view", State: "merged"},
		},
		Checks: []providers.CommitCheckRun{
			{Name: "unit-tests", Status: "completed", Conclusion: "success", State: providers.CheckSuccess, DurationSec: 75, AppName: "GitHub Actions"},
			{Name: "lint", Status: "completed", Conclusion: "failure", State: providers.CheckFailure, DurationSec: 18},
			{Name: "e2e", Status: "in_progress", State: providers.CheckPending},
		},
	}

	out := renderCommitsTab(st, 130, 34, styles)
	assertRenderedPaneBox(t, out, 130, 34)
	plain := stripTestANSI(out)
	for _, want := range []string{
		"#123 (merged)",
		"[✗ failing]",
		"✓ unit-tests",
		"1m15s",
		"✗ lint",
		"18s",
		"◔ e2e",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in CI inspector:\n%s", want, plain)
		}
	}

	// RateLimited state.
	st.extras = &providers.CommitProviderExtras{
		OverallCheck: providers.CheckUnknown,
		RateLimited:  true,
	}
	st.extrasErr = errors.New("API rate limit exceeded")
	outRL := renderCommitsTab(st, 130, 34, styles)
	assertRenderedPaneBox(t, outRL, 130, 34)
	plainRL := stripTestANSI(outRL)
	for _, want := range []string{"[rate-limited]", "Rate limited by provider API", "API rate limit exceeded"} {
		if !strings.Contains(plainRL, want) {
			t.Fatalf("missing %q in rate-limited view:\n%s", want, plainRL)
		}
	}

	// ChecksUnsupported state.
	st.extrasErr = nil
	st.extras = &providers.CommitProviderExtras{
		OverallCheck:      providers.CheckUnknown,
		ChecksUnsupported: true,
	}
	outUnsup := renderCommitsTab(st, 130, 34, styles)
	assertRenderedPaneBox(t, outUnsup, 130, 34)
	plainUnsup := stripTestANSI(outUnsup)
	if !strings.Contains(plainUnsup, "[unsupported]") || !strings.Contains(plainUnsup, "unsupported or unavailable") {
		t.Fatalf("expected unsupported CI note, got:\n%s", plainUnsup)
	}
}

func TestCommitsMarkdownBodyCommentsFilesAndDiffMode(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	st := sampleLocalCommitsState()
	st.localDetail = &engine.CommitDetail{
		Summary:     st.localCommits[0],
		Trailers:    []string{"Signed-off-by: Alice <alice@example.com>", "Reviewed-by: Bob <bob@example.com>"},
		ContainedIn: []string{"main", "origin/main"},
		Files: []engine.CommitFileStat{
			{Path: "internal/tui/commits.go", Status: "A", Additions: 40, Deletions: 0},
			{Path: "internal/tui/new.go", OldPath: "internal/tui/old.go", Status: "R", Additions: 5, Deletions: 2},
			{Path: "assets/logo.png", Status: "M", IsBinary: true},
		},
		Patch: strings.Join([]string{
			"diff --git a/internal/tui/commits.go b/internal/tui/commits.go",
			"index 0000000..1111111 100644",
			"--- a/internal/tui/commits.go",
			"+++ b/internal/tui/commits.go",
			"@@ -1,2 +1,4 @@",
			" package tui",
			"+// added line",
			"-// removed line",
		}, "\n"),
		PatchTruncated: true,
		TotalFiles:     3,
		TotalAdd:       45,
		TotalDel:       2,
	}
	st.extras = &providers.CommitProviderExtras{
		OverallCheck: providers.CheckSuccess,
		Comments: []providers.CommitComment{
			{
				Author:    "reviewer",
				Path:      "internal/tui/commits.go",
				Line:      12,
				CreatedAt: "2026-12-01T11:00:00Z",
				Body:      "Looks **great**! Consider adding `tests`.",
			},
		},
	}

	// Changed Files mode (showDiff=false).
	outFiles := renderCommitsTab(st, 130, 50, styles)
	assertRenderedPaneBox(t, outFiles, 130, 50)
	plainFiles := stripTestANSI(outFiles)
	for _, want := range []string{
		"3 files · +45 -2",
		"Overview",
		"Signed-off-by: Alice",
		"Changed Files (3)",
		"A internal/tui/commits.go",
		"R internal/tui/old.go -> internal/tui/new.go",
		"M assets/logo.png [bin]",
		"Comments (1)",
		"@reviewer · internal/tui/commits.go:12 · 2026-12-01",
		"Looks great! Consider adding tests.",
	} {
		if !strings.Contains(plainFiles, want) {
			t.Fatalf("missing %q in files mode:\n%s", want, plainFiles)
		}
	}

	// Patch Diff mode (showDiff=true).
	st.showDiff = true
	outDiff := renderCommitsTab(st, 130, 50, styles)
	assertRenderedPaneBox(t, outDiff, 130, 50)
	plainDiff := stripTestANSI(outDiff)
	for _, want := range []string{
		"Commit Inspector [Diff]",
		"Patch Diff",
		"[diff truncated",
		"diff --git a/internal/tui/commits.go b/internal/tui/commits.go",
		"@@ -1,2 +1,4 @@",
		"+// added line",
		"-// removed line",
	} {
		if !strings.Contains(plainDiff, want) {
			t.Fatalf("missing %q in diff mode:\n%s", want, plainDiff)
		}
	}

	// Verify styleDiffLine gives distinct ANSI output for +, -, @@, and diff --git in colored mode.
	plusStyled := styleDiffLine("+// added", 40, styles)
	minusStyled := styleDiffLine("-// removed", 40, styles)
	hunkStyled := styleDiffLine("@@ -1,2 +1,4 @@", 40, styles)
	headerStyled := styleDiffLine("diff --git a/x b/x", 40, styles)
	if plusStyled == "+// added" || minusStyled == "-// removed" || hunkStyled == "@@ -1,2 +1,4 @@" || headerStyled == "diff --git a/x b/x" {
		t.Fatalf("expected colored diff lines to carry ANSI styling")
	}
	if plusStyled == minusStyled {
		t.Fatalf("expected + and - diff lines to use distinct styles")
	}
}

func TestCommitsSanitizesUntrustedControlAndEscapeSequences(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	styles := theme.NewStyles(theme.Default(), false)

	evilSHA := "5555555555555555555555555555555555555555"
	st := commitsViewState{
		isLocal:     true,
		filterQuery: "bad\x1b[31mquery\x07",
		showDiff:    true,
		localCommits: []engine.CommitSummary{
			{
				Hash:       evilSHA,
				ShortHash:  "5555555",
				AuthorName: "Mallory\x1b]0;PWNED\x07\r",
				Subject:    "fix:\x1b[2J\x9b31m injected\nnewline",
				Body:       "Body with \x1b[31mCSI\x1b[0m and \x1b]8;;https://evil.test\x07link\x1b]8;;\x07",
				Refs:       []string{"main\x1b[32m"},
				PushStatus: engine.PushSynced,
			},
		},
		localDetail: &engine.CommitDetail{
			Summary: engine.CommitSummary{
				Hash:       evilSHA,
				ShortHash:  "5555555",
				AuthorName: "Mallory\x1b]0;PWNED\x07",
				Subject:    "fix:\x1b[2J injected",
				Body:       "Body with \x1b[31mCSI\x1b[0m",
				PushStatus: engine.PushSynced,
			},
			Trailers: []string{"Signed-off-by: \x1b[31mEvil\x00"},
			Files: []engine.CommitFileStat{
				{Path: "bad\x1b[31mfile.go", Status: "M", Additions: 1, Deletions: 0},
			},
			Patch: "+added \x1b[31mred\x1b[0m\tcol\n-old\x9b2Kline",
		},
		extras: &providers.CommitProviderExtras{
			OverallCheck: providers.CheckFailure,
			Checks: []providers.CommitCheckRun{
				{Name: "ci\x1b[2Jcheck", Conclusion: "fail\x07", State: providers.CheckFailure},
			},
			Comments: []providers.CommitComment{
				{Author: "eve\x1b[31m", Path: "a\x07.go", Line: 3, Body: "Comment \x1b]0;title\x07safe"},
			},
		},
	}

	// Render with filterQuery cleared so the commit is selected and rendered in both panes.
	st.filterQuery = ""
	out := renderCommitsTab(st, 120, 42, styles)
	assertRenderedPaneBox(t, out, 120, 42)
	plain := stripTestANSI(out)
	if strings.Contains(plain, "PWNED") {
		t.Fatalf("OSC payload should have been stripped, got:\n%s", plain)
	}
	if !strings.Contains(plain, "injected") || !strings.Contains(plain, "cicheck") {
		t.Fatalf("expected sanitized text content to remain visible, got:\n%s", plain)
	}

	// Also verify filtering header sanitizes filterQuery.
	st.filtering = true
	st.filterQuery = "foo\x1b]0;evil\x07bar"
	outFilter := renderCommitsTab(st, 120, 20, styles)
	assertRenderedPaneBox(t, outFilter, 120, 20)
	if strings.Contains(stripTestANSI(outFilter), "evil") {
		t.Fatalf("filterQuery OSC payload leaked:\n%s", stripTestANSI(outFilter))
	}
}

func TestCommitsEmptyLoadingErrorAndScrollBoundsAcrossThemes(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	// Loading / Error / Empty states.
	defaultStyles := theme.NewStyles(theme.Default(), false)
	for _, tc := range []struct {
		name string
		st   commitsViewState
		want string
	}{
		{
			name: "loading",
			st:   commitsViewState{isLocal: true, loading: true, spinnerView: "*"},
			want: "Loading commits...",
		},
		{
			name: "error",
			st:   commitsViewState{isLocal: true, err: errors.New("git log failed")},
			want: "Error: git log failed",
		},
		{
			name: "empty local",
			st:   commitsViewState{isLocal: true},
			want: "No commits in repository yet.",
		},
		{
			name: "empty remote no url",
			st:   commitsViewState{isLocal: false},
			want: "Open a local Git repository",
		},
		{
			name: "empty filter match",
			st: func() commitsViewState {
				s := sampleLocalCommitsState()
				s.filterQuery = "does-not-exist"
				return s
			}(),
			want: `No commits match "does-not-exist"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderCommitsTab(tc.st, 100, 20, defaultStyles)
			assertRenderedPaneBox(t, out, 100, 20)
			if !strings.Contains(stripTestANSI(out), tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, stripTestANSI(out))
			}
		})
	}

	// Scroll bounds across wide, narrow closed, narrow open, and clamped scrolling.
	scrollSt := sampleLocalCommitsState()
	var patchLines []string
	patchLines = append(patchLines, "diff --git a/main.go b/main.go", "@@ -1,1 +1,40 @@")
	for i := 0; i < 40; i++ {
		patchLines = append(patchLines, "+line added for scrolling check")
	}
	scrollSt.showDiff = true
	scrollSt.localDetail = &engine.CommitDetail{
		Summary:    scrollSt.localCommits[0],
		Patch:      strings.Join(patchLines, "\n"),
		TotalFiles: 1,
		TotalAdd:   40,
	}

	if avail, maxS := commitDetailScrollBounds(scrollSt, 60, 20, defaultStyles); avail != 0 || maxS != 0 {
		t.Fatalf("narrow closed should return (0, 0), got (%d, %d)", avail, maxS)
	}
	scrollSt.narrowDetailOpen = true
	if avail, maxS := commitDetailScrollBounds(scrollSt, 60, 20, defaultStyles); avail <= 0 || maxS <= 0 {
		t.Fatalf("narrow open with long diff should scroll, got avail=%d maxS=%d", avail, maxS)
	}

	avail, maxS := commitDetailScrollBounds(scrollSt, 110, 20, defaultStyles)
	if avail <= 0 || maxS <= 0 {
		t.Fatalf("wide mode with long diff should scroll, got avail=%d maxS=%d", avail, maxS)
	}

	// Test every theme palette + NoColor=true.
	scrollSt.detailScroll = maxS + 50 // clamped safely
	for _, name := range theme.Names() {
		styles := theme.NewStyles(theme.ByName(name), false)
		rendered := renderCommitsTab(scrollSt, 110, 20, styles)
		assertRenderedPaneBox(t, rendered, 110, 20)
		plain := stripTestANSI(rendered)
		if !strings.Contains(plain, "┃") {
			t.Fatalf("theme %s: expected scrollbar thumb in overflowed inspector:\n%s", name, plain)
		}
	}

	noColorStyles := theme.NewStyles(theme.Default(), true)
	noColorOut := renderCommitsTab(scrollSt, 110, 20, noColorStyles)
	assertRenderedPaneBox(t, noColorOut, 110, 20)
	if lipgloss.Width(strings.Split(noColorOut, "\n")[0]) != 110 {
		t.Fatalf("unexpected NoColor rendered width")
	}
}
