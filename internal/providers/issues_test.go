package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func TestGitHubListIssues_IssuesPRsEnrichmentAndHeaders(t *testing.T) {
	longBody := strings.Repeat("א", 1200) // 2400 bytes of 2-byte UTF-8 runes

	var gotIssuesQuery string
	var gotPullsQuery string
	var gotAuth string
	var gotAccept string
	var gotUA string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		gotUA = r.Header.Get("User-Agent")

		switch r.URL.Path {
		case "/repos/SeeHy-Labs/seegit/issues":
			gotIssuesQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":     42,
					"title":      "Add branch graph view",
					"state":      "open",
					"draft":      true,
					"html_url":   "https://github.com/SeeHy-Labs/seegit/pull/42",
					"body":       longBody,
					"created_at": "2026-12-01T10:00:00Z",
					"comments":   3,
					"user":       map[string]any{"login": "alice"},
					"labels": []map[string]any{
						{"name": "enhancement"},
						{"name": "tui"},
					},
					"pull_request": map[string]any{
						"url": "https://api.github.com/repos/SeeHy-Labs/seegit/pulls/42",
					},
				},
				{
					"number":     41,
					"title":      "Fix nil pointer on empty repo",
					"state":      "open",
					"html_url":   "https://github.com/SeeHy-Labs/seegit/issues/41",
					"body":       "Steps to reproduce",
					"created_at": "2026-11-30T09:00:00Z",
					"comments":   1,
					"user":       map[string]any{"login": "bob"},
					"labels": []map[string]any{
						{"name": "bug"},
					},
				},
				{
					"number":     40,
					"title":      "Merged PR",
					"state":      "closed",
					"html_url":   "https://github.com/SeeHy-Labs/seegit/pull/40",
					"body":       "Done",
					"created_at": "2026-11-29T08:00:00Z",
					"comments":   0,
					"user":       map[string]any{"login": "carol"},
					"pull_request": map[string]any{
						"url":       "https://api.github.com/repos/SeeHy-Labs/seegit/pulls/40",
						"merged_at": "2026-11-29T12:00:00Z",
					},
				},
			})
		case "/repos/SeeHy-Labs/seegit/pulls":
			gotPullsQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number": 42,
					"draft":  true,
					"head":   map[string]any{"ref": "feat/branches-graph-and-issues"},
				},
				{
					"number":    40,
					"merged_at": "2026-11-29T12:00:00Z",
					"head":      map[string]any{"ref": "fix/old-pr"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gh := &GitHub{
		BaseURL: srv.URL,
		Client:  srv.Client(),
		TokenFn: func(_ context.Context, host string) string {
			if host != "github.com" {
				t.Errorf("TokenFn host = %q, want %q", host, "github.com")
			}
			return "ghp_test_token_123"
		},
	}

	items, err := gh.ListIssues(context.Background(), "https://github.com/SeeHy-Labs/seegit.git", "all", 250)
	if err != nil {
		t.Fatalf("ListIssues() unexpected error: %v", err)
	}

	if gotAuth != "Bearer ghp_test_token_123" {
		t.Errorf("Authorization = %q, want Bearer token", gotAuth)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Errorf("Accept = %q, want application/vnd.github+json", gotAccept)
	}
	if gotUA != defaultUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, defaultUserAgent)
	}
	if gotIssuesQuery != "state=all&per_page=100&sort=updated&direction=desc" {
		t.Errorf("issues query = %q, want state=all&per_page=100&sort=updated&direction=desc", gotIssuesQuery)
	}
	if gotPullsQuery != "state=all&per_page=100" {
		t.Errorf("pulls query = %q, want state=all&per_page=100", gotPullsQuery)
	}

	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(items))
	}

	pr := items[0]
	if pr.Number != 42 || !pr.IsPR || !pr.Draft || pr.State != "open" {
		t.Errorf("PR #42 fields = %+v", pr)
	}
	if pr.HeadBranch != "feat/branches-graph-and-issues" {
		t.Errorf("PR #42 HeadBranch = %q, want feat/branches-graph-and-issues", pr.HeadBranch)
	}
	if pr.Author != "alice" || pr.Comments != 3 || !slices.Equal(pr.Labels, []string{"enhancement", "tui"}) {
		t.Errorf("PR #42 metadata = %+v", pr)
	}
	if len(pr.Body) > maxIssueBodyBytes {
		t.Errorf("PR #42 Body length = %d, want <= %d", len(pr.Body), maxIssueBodyBytes)
	}
	if !utf8.ValidString(pr.Body) {
		t.Errorf("PR #42 Body is not valid UTF-8")
	}
	if !strings.HasSuffix(pr.Body, "...") {
		t.Errorf("PR #42 Body should end with ellipsis when truncated")
	}

	issue := items[1]
	if issue.Number != 41 || issue.IsPR || issue.Draft || issue.HeadBranch != "" {
		t.Errorf("Issue #41 fields = %+v", issue)
	}
	if !slices.Equal(issue.Labels, []string{"bug"}) || issue.Author != "bob" || issue.Comments != 1 {
		t.Errorf("Issue #41 metadata = %+v", issue)
	}

	mergedPR := items[2]
	if mergedPR.Number != 40 || !mergedPR.IsPR || mergedPR.State != "merged" || mergedPR.HeadBranch != "fix/old-pr" {
		t.Errorf("Merged PR #40 = %+v", mergedPR)
	}
}

func TestGitHubListIssues_StateNormalizationAndBestEffortPulls(t *testing.T) {
	cases := []struct {
		inState   string
		inLimit   int
		wantState string
		wantLimit string
	}{
		{"", 0, "open", "30"},
		{"invalid", -5, "open", "30"},
		{"CLOSED", 10, "closed", "10"},
		{"all", 150, "all", "100"},
	}

	for _, tc := range cases {
		var gotState, gotPerPage string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/owner/repo/issues":
				gotState = r.URL.Query().Get("state")
				gotPerPage = r.URL.Query().Get("per_page")
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"number":       7,
						"title":        "Rate-limited PR enrichment",
						"state":        "open",
						"html_url":     "https://github.com/owner/repo/pull/7",
						"pull_request": map[string]any{"url": "https://api.github.com/repos/owner/repo/pulls/7"},
					},
				})
			case "/repos/owner/repo/pulls":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			default:
				http.NotFound(w, r)
			}
		}))

		gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
		items, err := gh.ListIssues(context.Background(), "owner/repo", tc.inState, tc.inLimit)
		srv.Close()

		if err != nil {
			t.Fatalf("ListIssues(%q, %d) unexpected error when /pulls is 403: %v", tc.inState, tc.inLimit, err)
		}
		if gotState != tc.wantState || gotPerPage != tc.wantLimit {
			t.Errorf("ListIssues(%q, %d) query = (state=%q, per_page=%q), want (%q, %q)",
				tc.inState, tc.inLimit, gotState, gotPerPage, tc.wantState, tc.wantLimit)
		}
		if len(items) != 1 || !items[0].IsPR || items[0].HeadBranch != "" {
			t.Errorf("ListIssues(%q, %d) items = %+v", tc.inState, tc.inLimit, items)
		}
	}
}

func TestGitHubListIssues_Errors(t *testing.T) {
	const fixture = "ghp_" + "secret123456789012345678901234567890"
	for _, code := range []int{http.StatusForbidden, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"message":"denied for ` + fixture + `"}`))
		}))

		gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
		_, err := gh.ListIssues(context.Background(), "owner/repo", "open", 10)
		srv.Close()

		if err == nil {
			t.Fatalf("expected error for HTTP %d, got nil", code)
		}
		if strings.Contains(err.Error(), fixture) {
			t.Errorf("error leaked secret token: %v", err)
		}
	}

	gh := &GitHub{}
	if _, err := gh.ListIssues(context.Background(), "https://gitlab.com/group/repo", "open", 10); err == nil {
		t.Fatal("expected error for non-GitHub URL, got nil")
	}
}

func TestGitLabListIssues_SubgroupEscapingMergeRequestsAndSorting(t *testing.T) {
	var gotIssuesRawPath string
	var gotMRsRawPath string
	var gotIssuesState string
	var gotMRsState string
	var gotToken string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		if r.Header.Get("User-Agent") != defaultUserAgent {
			t.Errorf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), defaultUserAgent)
		}

		rawPath := r.URL.EscapedPath()
		switch {
		case strings.HasSuffix(rawPath, "/issues"):
			gotIssuesRawPath = rawPath
			gotIssuesState = r.URL.Query().Get("state")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"iid":              10,
					"title":            "Older issue",
					"state":            "opened",
					"labels":           []string{"backend"},
					"web_url":          "https://gitlab.com/org/sub/repo/-/issues/10",
					"description":      "Issue body",
					"created_at":       "2026-11-28T10:00:00Z",
					"user_notes_count": 2,
					"author":           map[string]any{"username": "dana"},
				},
				{
					"iid":              12,
					"title":            "Newest issue",
					"state":            "opened",
					"labels":           []string{"urgent", "bug"},
					"web_url":          "https://gitlab.com/org/sub/repo/-/issues/12",
					"description":      "Crash details",
					"created_at":       "2026-12-01T15:00:00Z",
					"user_notes_count": 5,
					"author":           map[string]any{"username": "eli"},
				},
			})
		case strings.HasSuffix(rawPath, "/merge_requests"):
			gotMRsRawPath = rawPath
			gotMRsState = r.URL.Query().Get("state")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"iid":              15,
					"title":            "Draft: Add MR support",
					"state":            "opened",
					"draft":            true,
					"labels":           []string{"feature"},
					"web_url":          "https://gitlab.com/org/sub/repo/-/merge_requests/15",
					"description":      "MR description",
					"source_branch":    "feat/gitlab-mr",
					"created_at":       "2026-12-01T12:00:00Z",
					"user_notes_count": 4,
					"author":           map[string]any{"username": "frank"},
				},
				{
					"iid":              9,
					"title":            "Merged cleanup",
					"state":            "merged",
					"draft":            false,
					"web_url":          "https://gitlab.com/org/sub/repo/-/merge_requests/9",
					"description":      "Cleanup",
					"source_branch":    "chore/cleanup",
					"created_at":       "2026-11-27T08:00:00Z",
					"user_notes_count": 1,
					"author":           map[string]any{"username": "grace"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gl := &GitLab{
		BaseURL: srv.URL + "/api/v4",
		Client:  srv.Client(),
		TokenFn: func(_ context.Context, host string) string {
			if host != "gitlab.com" {
				t.Errorf("TokenFn host = %q, want %q", host, "gitlab.com")
			}
			return "glpat_test_secret_456"
		},
	}

	items, err := gl.ListIssues(context.Background(), "https://gitlab.com/org/sub/repo.git", "open", 20)
	if err != nil {
		t.Fatalf("ListIssues() unexpected error: %v", err)
	}

	if gotToken != "glpat_test_secret_456" {
		t.Errorf("PRIVATE-TOKEN = %q, want glpat_test_secret_456", gotToken)
	}
	wantIssuesPath := "/api/v4/projects/org%2Fsub%2Frepo/issues"
	wantMRsPath := "/api/v4/projects/org%2Fsub%2Frepo/merge_requests"
	if gotIssuesRawPath != wantIssuesPath {
		t.Errorf("issues path = %q, want %q", gotIssuesRawPath, wantIssuesPath)
	}
	if gotMRsRawPath != wantMRsPath {
		t.Errorf("merge_requests path = %q, want %q", gotMRsRawPath, wantMRsPath)
	}
	if gotIssuesState != "opened" || gotMRsState != "opened" {
		t.Errorf("mapped states = (%q, %q), want (opened, opened)", gotIssuesState, gotMRsState)
	}

	if len(items) != 4 {
		t.Fatalf("len(items) = %d, want 4", len(items))
	}

	// Verify deterministic newest-first order: #12 (Dec 1 15:00), MR #15 (Dec 1 12:00), #10 (Nov 28), MR #9 (Nov 27)
	wantOrder := []int{12, 15, 10, 9}
	for i, wantNum := range wantOrder {
		if items[i].Number != wantNum {
			t.Errorf("items[%d].Number = %d, want %d (full order: %+v)", i, items[i].Number, wantNum, items)
		}
	}

	if items[0].IsPR || items[0].State != "open" || items[0].Author != "eli" || items[0].Comments != 5 {
		t.Errorf("items[0] (issue #12) = %+v", items[0])
	}
	if !items[1].IsPR || !items[1].Draft || items[1].HeadBranch != "feat/gitlab-mr" || items[1].State != "open" {
		t.Errorf("items[1] (MR #15) = %+v", items[1])
	}
	if !items[3].IsPR || items[3].State != "merged" || items[3].HeadBranch != "chore/cleanup" {
		t.Errorf("items[3] (MR #9) = %+v", items[3])
	}
}

func TestGitLabListIssues_StateMappingAndErrors(t *testing.T) {
	if got := mapGitLabState("closed"); got != "closed" {
		t.Errorf("mapGitLabState(closed) = %q, want closed", got)
	}
	if got := mapGitLabState("all"); got != "all" {
		t.Errorf("mapGitLabState(all) = %q, want all", got)
	}
	if got := mapGitLabState(""); got != "opened" {
		t.Errorf("mapGitLabState('') = %q, want opened", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"404 Project Not Found"}`))
	}))
	defer srv.Close()

	gl := &GitLab{BaseURL: srv.URL, Client: srv.Client()}
	if _, err := gl.ListIssues(context.Background(), "gitlab:group/repo", "all", 10); err == nil {
		t.Fatal("expected error for 404 from GitLab, got nil")
	}
}

type metaOnlyProvider struct {
	match bool
}

func (m metaOnlyProvider) Name() string             { return "meta-only" }
func (m metaOnlyProvider) Match(rawURL string) bool { return m.match }
func (m metaOnlyProvider) Meta(_ context.Context, _ engine.Source) (*RepoMeta, error) {
	return nil, nil
}

func TestRegistryListIssues_DispatchAndNoMatch(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/app/issues" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":   1,
					"title":    "First issue",
					"state":    "open",
					"html_url": "https://github.com/acme/app/issues/1",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer ghSrv.Close()

	reg := NewRegistry(
		metaOnlyProvider{match: true},
		&GitHub{BaseURL: ghSrv.URL, Client: ghSrv.Client()},
		&GitLab{},
	)

	// Dispatches to GitHub even when an earlier provider matches but does not implement IssueProvider.
	items, err := reg.ListIssues(context.Background(), "https://github.com/acme/app", "open", 10)
	if err != nil {
		t.Fatalf("Registry.ListIssues(github) unexpected error: %v", err)
	}
	if len(items) != 1 || items[0].Number != 1 || items[0].Title != "First issue" {
		t.Fatalf("Registry.ListIssues(github) = %+v", items)
	}

	// Non-matching URL returns (nil, nil).
	items, err = reg.ListIssues(context.Background(), "https://codeberg.org/acme/app", "open", 10)
	if err != nil || items != nil {
		t.Fatalf("Registry.ListIssues(unmatched) = (%+v, %v), want (nil, nil)", items, err)
	}

	// Nil registry returns (nil, nil).
	var nilReg *Registry
	items, err = nilReg.ListIssues(context.Background(), "https://github.com/acme/app", "open", 10)
	if err != nil || items != nil {
		t.Fatalf("nil Registry.ListIssues() = (%+v, %v), want (nil, nil)", items, err)
	}
}
