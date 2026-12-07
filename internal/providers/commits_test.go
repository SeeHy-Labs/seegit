package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGitHubListCommits(t *testing.T) {
	var gotPath string
	var gotQuery string
	var gotAuth string
	var gotAccept string
	var gotUA string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		gotUA = r.Header.Get("User-Agent")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"sha":      "abcdef1234567890abcdef1234567890abcdef12",
				"html_url": "https://github.com/SeeHy-Labs/seegit/commit/abcdef1234567890",
				"commit": map[string]any{
					"message": "feat: add commit preview\n\nIncludes CI checks and diff stats.",
					"author": map[string]any{
						"name": "Alice Dev",
						"date": "2026-12-01T10:00:00Z",
					},
				},
				"author": map[string]any{"login": "alice"},
				"stats":  map[string]any{"additions": 12, "deletions": 3},
				"files":  []map[string]any{{"filename": "commits.go"}, {"filename": "commits_test.go"}},
			},
			{
				"sha":      "12345",
				"html_url": "https://github.com/SeeHy-Labs/seegit/commit/12345",
				"commit": map[string]any{
					"message": "chore: short sha commit",
					"author": map[string]any{
						"name": "Bob",
						"date": "2026-11-30T09:00:00Z",
					},
				},
			},
		})
	}))
	defer srv.Close()

	gh := &GitHub{
		BaseURL: srv.URL,
		Client:  srv.Client(),
		TokenFn: func(_ context.Context, host string) string {
			if host != "github.com" {
				t.Errorf("TokenFn host = %q, want github.com", host)
			}
			return "ghp_test_commit_token"
		},
	}

	items, err := gh.ListCommits(context.Background(), "https://github.com/SeeHy-Labs/seegit.git", "feat/ui", 250)
	if err != nil {
		t.Fatalf("ListCommits() unexpected error: %v", err)
	}
	if gotPath != "/repos/SeeHy-Labs/seegit/commits" {
		t.Errorf("path = %q, want /repos/SeeHy-Labs/seegit/commits", gotPath)
	}
	if gotQuery != "per_page=100&sha=feat%2Fui" {
		t.Errorf("query = %q, want per_page=100&sha=feat%%2Fui", gotQuery)
	}
	if gotAuth != "Bearer ghp_test_commit_token" {
		t.Errorf("Authorization = %q, want Bearer token", gotAuth)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Errorf("Accept = %q, want application/vnd.github+json", gotAccept)
	}
	if gotUA != defaultUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, defaultUserAgent)
	}

	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	first := items[0]
	if first.Hash != "abcdef1234567890abcdef1234567890abcdef12" || first.ShortHash != "abcdef1" {
		t.Errorf("first hash/shortHash = %q / %q", first.Hash, first.ShortHash)
	}
	if first.Subject != "feat: add commit preview" || first.Body != "Includes CI checks and diff stats." {
		t.Errorf("first subject/body = %q / %q", first.Subject, first.Body)
	}
	if first.AuthorName != "Alice Dev" || first.AuthorLogin != "alice" || first.AuthorDate != "2026-12-01T10:00:00Z" {
		t.Errorf("first author = %+v", first)
	}
	if first.Additions != 12 || first.Deletions != 3 || first.FilesChanged != 2 {
		t.Errorf("first stats = +%d/-%d (%d files)", first.Additions, first.Deletions, first.FilesChanged)
	}

	second := items[1]
	if second.ShortHash != "12345" || second.Body != "" || second.AuthorLogin != "" {
		t.Errorf("second commit = %+v", second)
	}

	// Default ref & default limit.
	if _, err := gh.ListCommits(context.Background(), "SeeHy-Labs/seegit", "", 0); err != nil {
		t.Fatalf("ListCommits(default) unexpected error: %v", err)
	}
	if gotQuery != "per_page=30" {
		t.Errorf("default query = %q, want per_page=30", gotQuery)
	}

	// Invalid ref and non-matching URL.
	if _, err := gh.ListCommits(context.Background(), "SeeHy-Labs/seegit", "../bad", 10); err == nil {
		t.Fatal("expected error for invalid ref, got nil")
	}
	if _, err := gh.ListCommits(context.Background(), "https://gitlab.com/group/repo", "main", 10); err == nil {
		t.Fatal("expected error for non-GitHub URL, got nil")
	}
}

func TestGitHubGetCommitExtras_CheckStatesCommentsPRsAndFiles(t *testing.T) {
	longBody := strings.Repeat("א", 1200) // 2400 bytes of 2-byte UTF-8

	tests := []struct {
		name        string
		checkRuns   []map[string]any
		statuses    []map[string]any
		wantOverall CheckState
	}{
		{
			name: "passing combined",
			checkRuns: []map[string]any{
				{
					"name":         "unit-tests",
					"status":       "completed",
					"conclusion":   "success",
					"html_url":     "https://github.com/owner/repo/runs/1",
					"started_at":   "2026-12-01T10:00:00Z",
					"completed_at": "2026-12-01T10:01:30Z",
					"app":          map[string]any{"name": "GitHub Actions"},
				},
				{
					"name":       "optional-lint",
					"status":     "completed",
					"conclusion": "skipped",
					"app":        map[string]any{"slug": "lint-app"},
				},
			},
			statuses: []map[string]any{
				{
					"context":    "ci/external",
					"state":      "success",
					"target_url": "https://ci.example.com/1",
				},
			},
			wantOverall: CheckSuccess,
		},
		{
			name: "failing beats pending and passing",
			checkRuns: []map[string]any{
				{"name": "build", "status": "completed", "conclusion": "success"},
				{"name": "lint", "status": "in_progress"},
			},
			statuses: []map[string]any{
				{"context": "ci/deploy", "state": "failure"},
			},
			wantOverall: CheckFailure,
		},
		{
			name: "pending beats passing",
			checkRuns: []map[string]any{
				{"name": "build", "status": "completed", "conclusion": "success"},
				{"name": "e2e", "status": "queued"},
			},
			wantOverall: CheckPending,
		},
		{
			name: "neutral only",
			checkRuns: []map[string]any{
				{"name": "docs-only", "status": "completed", "conclusion": "neutral"},
			},
			wantOverall: CheckNeutral,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const sha = "deadbeef1234567890"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/repos/owner/repo/commits/" + sha:
					_ = json.NewEncoder(w).Encode(map[string]any{
						"html_url": "https://github.com/owner/repo/commit/" + sha,
						"stats":    map[string]any{"additions": 25, "deletions": 7},
						"files": []map[string]any{
							{"filename": "main.go", "status": "modified", "additions": 20, "deletions": 7},
							{"filename": "new.go", "status": "added", "additions": 5, "deletions": 0},
						},
					})
				case "/repos/owner/repo/commits/" + sha + "/check-runs":
					_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": tc.checkRuns})
				case "/repos/owner/repo/commits/" + sha + "/status":
					_ = json.NewEncoder(w).Encode(map[string]any{"state": "pending", "statuses": tc.statuses})
				case "/repos/owner/repo/commits/" + sha + "/comments":
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"id":         987,
							"html_url":   "https://github.com/owner/repo/commit/" + sha + "#commitcomment-987",
							"body":       longBody,
							"path":       "main.go",
							"line":       14,
							"created_at": "2026-12-01T12:00:00Z",
							"user":       map[string]any{"login": "reviewer"},
						},
					})
				case "/repos/owner/repo/commits/" + sha + "/pulls":
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"number":   42,
							"title":    "Open PR",
							"state":    "open",
							"html_url": "https://github.com/owner/repo/pull/42",
						},
						{
							"number":    39,
							"title":     "Merged PR",
							"state":     "closed",
							"merged_at": "2026-11-30T15:00:00Z",
							"html_url":  "https://github.com/owner/repo/pull/39",
						},
					})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
			extras, err := gh.GetCommitExtras(context.Background(), "owner/repo", sha)
			if err != nil {
				t.Fatalf("GetCommitExtras() unexpected error: %v", err)
			}
			if extras.OverallCheck != tc.wantOverall {
				t.Errorf("OverallCheck = %q, want %q", extras.OverallCheck, tc.wantOverall)
			}
			if extras.CommitURL != "https://github.com/owner/repo/commit/"+sha {
				t.Errorf("CommitURL = %q", extras.CommitURL)
			}
			if extras.TotalAdd != 25 || extras.TotalDel != 7 || len(extras.Files) != 2 {
				t.Errorf("file stats = +%d/-%d, files=%+v", extras.TotalAdd, extras.TotalDel, extras.Files)
			}
			if extras.Files[0].Path != "main.go" || extras.Files[1].Status != "added" {
				t.Errorf("files = %+v", extras.Files)
			}
			if len(extras.Comments) != 1 {
				t.Fatalf("len(Comments) = %d, want 1", len(extras.Comments))
			}
			c := extras.Comments[0]
			if c.ID != "987" || c.Author != "reviewer" || c.Path != "main.go" || c.Line != 14 {
				t.Errorf("comment = %+v", c)
			}
			if len(c.Body) > maxIssueBodyBytes || !utf8.ValidString(c.Body) || !strings.HasSuffix(c.Body, "...") {
				t.Errorf("truncated comment body invalid: len=%d valid=%v", len(c.Body), utf8.ValidString(c.Body))
			}
			if len(extras.LinkedPRs) != 2 || extras.LinkedPRs[0].State != "open" || extras.LinkedPRs[1].State != "merged" {
				t.Errorf("LinkedPRs = %+v", extras.LinkedPRs)
			}
			if tc.name == "passing combined" {
				if extras.Checks[0].DurationSec != 90 || extras.Checks[0].AppName != "GitHub Actions" || extras.Checks[0].DetailsURL != "https://github.com/owner/repo/runs/1" {
					t.Errorf("first check = %+v", extras.Checks[0])
				}
				if extras.Checks[1].AppName != "lint-app" || extras.Checks[1].State != CheckNeutral {
					t.Errorf("second check = %+v", extras.Checks[1])
				}
			}
		})
	}
}

func TestGitHubGetCommitExtras_Optional403And404Ignored(t *testing.T) {
	const sha = "abc1234"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/commits/" + sha:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"html_url": "https://github.com/owner/repo/commit/" + sha,
				"files": []map[string]any{
					{"filename": "a.go", "status": "modified", "additions": 3, "deletions": 1},
				},
			})
		case "/repos/owner/repo/commits/" + sha + "/check-runs":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Resource not accessible by integration"}`))
		case "/repos/owner/repo/commits/" + sha + "/status":
			w.WriteHeader(http.StatusNotFound)
		case "/repos/owner/repo/commits/" + sha + "/comments":
			w.WriteHeader(http.StatusNotFound)
		case "/repos/owner/repo/commits/" + sha + "/pulls":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Must have pull request permission"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
	extras, err := gh.GetCommitExtras(context.Background(), "owner/repo", sha)
	if err != nil {
		t.Fatalf("expected optional 403/404 to be ignored, got err: %v", err)
	}
	if !extras.ChecksUnsupported || extras.RateLimited {
		t.Errorf("ChecksUnsupported=%v RateLimited=%v, want true/false", extras.ChecksUnsupported, extras.RateLimited)
	}
	if extras.OverallCheck != CheckUnknown {
		t.Errorf("OverallCheck = %q, want %q", extras.OverallCheck, CheckUnknown)
	}
	if extras.TotalAdd != 3 || extras.TotalDel != 1 {
		t.Errorf("fallback summed stats = +%d/-%d, want +3/-1", extras.TotalAdd, extras.TotalDel)
	}
}

func TestGitHubGetCommitExtras_RateLimitAndSecretRedactionAndInvalidSHA(t *testing.T) {
	const secret = "ghp_" + "secret123456789012345678901234567890"
	const sha = "abc1234"

	cases := []struct {
		name       string
		statusPath string
		statusCode int
		headerKey  string
		headerVal  string
		body       string
	}{
		{
			name:       "403 rate limit on check-runs",
			statusPath: "/repos/owner/repo/commits/" + sha + "/check-runs",
			statusCode: http.StatusForbidden,
			headerKey:  "X-RateLimit-Remaining",
			headerVal:  "0",
			body:       `{"message":"API rate limit exceeded for ` + secret + `"}`,
		},
		{
			name:       "429 rate limit on pulls",
			statusPath: "/repos/owner/repo/commits/" + sha + "/pulls",
			statusCode: http.StatusTooManyRequests,
			body:       `{"message":"Too many requests for ` + secret + `"}`,
		},
		{
			name:       "403 rate limit on primary commit",
			statusPath: "/repos/owner/repo/commits/" + sha,
			statusCode: http.StatusForbidden,
			body:       `{"message":"You have exceeded a secondary rate limit (` + secret + `)"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.statusPath {
					if tc.headerKey != "" {
						w.Header().Set(tc.headerKey, tc.headerVal)
					}
					w.WriteHeader(tc.statusCode)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/repos/owner/repo/commits/" + sha:
					_ = json.NewEncoder(w).Encode(map[string]any{"html_url": "https://github.com/owner/repo/commit/" + sha})
				case "/repos/owner/repo/commits/" + sha + "/check-runs":
					_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": []any{}})
				case "/repos/owner/repo/commits/" + sha + "/status":
					_ = json.NewEncoder(w).Encode(map[string]any{"statuses": []any{}})
				case "/repos/owner/repo/commits/" + sha + "/comments":
					_ = json.NewEncoder(w).Encode([]any{})
				case "/repos/owner/repo/commits/" + sha + "/pulls":
					_ = json.NewEncoder(w).Encode([]any{})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
			extras, err := gh.GetCommitExtras(context.Background(), "owner/repo", sha)
			if err == nil {
				t.Fatal("expected rate limit error, got nil")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaked secret: %v", err)
			}
			if extras == nil || !extras.RateLimited {
				t.Errorf("extras = %+v, want RateLimited=true", extras)
			}
		})
	}

	gh := &GitHub{}
	for _, badSHA := range []string{"", "   ", "-flag", "abc..def", "abc@{0}", "bad sha"} {
		if _, err := gh.GetCommitExtras(context.Background(), "owner/repo", badSHA); err == nil {
			t.Errorf("expected invalid sha error for %q, got nil", badSHA)
		}
	}
}

func TestGitLabListCommits(t *testing.T) {
	var gotEscapedPath string
	var gotQuery string
	var gotToken string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEscapedPath = r.URL.EscapedPath()
		gotQuery = r.URL.RawQuery
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":            "9876543210abcdef9876543210abcdef98765432",
				"short_id":      "98765432",
				"title":         "Add GitLab commit provider",
				"message":       "Add GitLab commit provider\n\nSupports subgroups.",
				"author_name":   "Dana",
				"authored_date": "2026-12-02T08:30:00Z",
				"web_url":       "https://gitlab.com/org/sub/repo/-/commit/98765432",
				"stats":         map[string]any{"additions": 40, "deletions": 10},
			},
			{
				"id":          "fedcba987654",
				"title":       "Fallback title",
				"message":     "",
				"author_name": "Eli",
				"created_at":  "2026-12-01T07:00:00Z",
				"web_url":     "https://gitlab.com/org/sub/repo/-/commit/fedcba987654",
			},
		})
	}))
	defer srv.Close()

	gl := &GitLab{
		BaseURL: srv.URL + "/api/v4",
		Client:  srv.Client(),
		TokenFn: func(_ context.Context, host string) string {
			if host != "gitlab.com" {
				t.Errorf("TokenFn host = %q, want gitlab.com", host)
			}
			return "glpat_test_commit_token"
		},
	}

	items, err := gl.ListCommits(context.Background(), "https://gitlab.com/org/sub/repo.git", "main", 15)
	if err != nil {
		t.Fatalf("ListCommits() unexpected error: %v", err)
	}
	if gotEscapedPath != "/api/v4/projects/org%2Fsub%2Frepo/repository/commits" {
		t.Errorf("escaped path = %q", gotEscapedPath)
	}
	if gotQuery != "per_page=15&with_stats=true&ref_name=main" {
		t.Errorf("query = %q, want per_page=15&with_stats=true&ref_name=main", gotQuery)
	}
	if gotToken != "glpat_test_commit_token" {
		t.Errorf("PRIVATE-TOKEN = %q", gotToken)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	if items[0].ShortHash != "98765432" || items[0].Subject != "Add GitLab commit provider" || items[0].Body != "Supports subgroups." {
		t.Errorf("items[0] = %+v", items[0])
	}
	if items[0].Additions != 40 || items[0].Deletions != 10 {
		t.Errorf("items[0] stats = +%d/-%d", items[0].Additions, items[0].Deletions)
	}
	if items[1].ShortHash != "fedcba9" || items[1].Subject != "Fallback title" || items[1].AuthorDate != "2026-12-01T07:00:00Z" {
		t.Errorf("items[1] = %+v", items[1])
	}

	if _, err := gl.ListCommits(context.Background(), "gitlab:org/repo", "bad..ref", 10); err == nil {
		t.Fatal("expected error for invalid ref, got nil")
	}
}

func TestGitLabGetCommitExtras_ChecksDiffCommentsMRsAndErrors(t *testing.T) {
	longNote := strings.Repeat("ב", 1200)
	const sha = "9876543210"

	tests := []struct {
		name        string
		statuses    []map[string]any
		wantOverall CheckState
	}{
		{
			name: "passing",
			statuses: []map[string]any{
				{
					"name":        "test",
					"status":      "success",
					"target_url":  "https://gitlab.com/org/sub/repo/-/jobs/1",
					"started_at":  "2026-12-01T10:00:00Z",
					"finished_at": "2026-12-01T10:00:45Z",
				},
			},
			wantOverall: CheckSuccess,
		},
		{
			name: "mixed failing",
			statuses: []map[string]any{
				{"name": "build", "status": "success"},
				{"name": "lint", "status": "failed"},
				{"name": "deploy", "status": "running"},
			},
			wantOverall: CheckFailure,
		},
		{
			name: "mixed pending",
			statuses: []map[string]any{
				{"name": "build", "status": "success"},
				{"name": "deploy", "status": "pending"},
			},
			wantOverall: CheckPending,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				ep := r.URL.EscapedPath()
				base := "/api/v4/projects/org%2Fsub%2Frepo/repository/commits/" + sha
				switch ep {
				case base:
					_ = json.NewEncoder(w).Encode(map[string]any{
						"web_url": "https://gitlab.com/org/sub/repo/-/commit/" + sha,
					})
				case base + "/diff":
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"old_path": "a.go",
							"new_path": "a.go",
							"diff":     "@@ -1,2 +1,3 @@\n ctx\n-old\n+new1\n+new2\n",
						},
						{
							"old_path":     "old.go",
							"new_path":     "new.go",
							"renamed_file": true,
							"diff":         "",
						},
						{
							"old_path":     "dead.go",
							"new_path":     "dead.go",
							"deleted_file": true,
							"diff":         "@@ -1 +0,0 @@\n-bye\n",
						},
					})
				case base + "/statuses":
					_ = json.NewEncoder(w).Encode(tc.statuses)
				case base + "/comments":
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"id":         55,
							"note":       longNote,
							"path":       "a.go",
							"line":       2,
							"created_at": "2026-12-01T11:00:00Z",
							"author":     map[string]any{"username": "dana"},
						},
					})
				case base + "/merge_requests":
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"iid":     15,
							"title":   "MR title",
							"state":   "opened",
							"web_url": "https://gitlab.com/org/sub/repo/-/merge_requests/15",
						},
						{
							"iid":     14,
							"title":   "Merged MR",
							"state":   "merged",
							"web_url": "https://gitlab.com/org/sub/repo/-/merge_requests/14",
						},
					})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			gl := &GitLab{BaseURL: srv.URL + "/api/v4", Client: srv.Client()}
			extras, err := gl.GetCommitExtras(context.Background(), "gitlab:org/sub/repo", sha)
			if err != nil {
				t.Fatalf("GetCommitExtras() unexpected error: %v", err)
			}
			if extras.OverallCheck != tc.wantOverall {
				t.Errorf("OverallCheck = %q, want %q", extras.OverallCheck, tc.wantOverall)
			}
			if extras.TotalAdd != 2 || extras.TotalDel != 2 {
				t.Errorf("TotalAdd/Del = +%d/-%d, want +2/-2", extras.TotalAdd, extras.TotalDel)
			}
			if len(extras.Files) != 3 || extras.Files[1].Status != "renamed" || extras.Files[2].Status != "removed" {
				t.Errorf("Files = %+v", extras.Files)
			}
			if len(extras.Comments) != 1 || extras.Comments[0].Author != "dana" || len(extras.Comments[0].Body) > maxIssueBodyBytes || !utf8.ValidString(extras.Comments[0].Body) {
				t.Errorf("Comments = %+v", extras.Comments)
			}
			if len(extras.LinkedPRs) != 2 || extras.LinkedPRs[0].State != "open" || extras.LinkedPRs[1].State != "merged" {
				t.Errorf("LinkedPRs = %+v", extras.LinkedPRs)
			}
			if tc.name == "passing" && extras.Checks[0].DurationSec != 45 {
				t.Errorf("DurationSec = %d, want 45", extras.Checks[0].DurationSec)
			}
		})
	}

	// Test GitLab 429 rate limit + secret redaction + invalid SHA.
	glSecret := "glpat-" + strings.Repeat("x", 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/statuses") {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"rate limited ` + glSecret + `"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.EscapedPath(), "/"+sha) {
			_ = json.NewEncoder(w).Encode(map[string]any{"web_url": "https://gitlab.com/org/repo/-/commit/" + sha})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	defer srv.Close()

	gl := &GitLab{BaseURL: srv.URL + "/api/v4", Client: srv.Client()}
	extras, err := gl.GetCommitExtras(context.Background(), "gitlab:org/repo", sha)
	if err == nil {
		t.Fatal("expected 429 rate-limit error, got nil")
	}
	if strings.Contains(err.Error(), glSecret) {
		t.Errorf("error leaked GitLab secret: %v", err)
	}
	if extras == nil || !extras.RateLimited {
		t.Errorf("extras = %+v, want RateLimited=true", extras)
	}
	if _, err := gl.GetCommitExtras(context.Background(), "gitlab:org/repo", ""); err == nil {
		t.Fatal("expected error for empty sha, got nil")
	}
}

func TestRegistryCommits_DispatchAndNoMatch(t *testing.T) {
	const sha = "abc1234"
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/app/commits":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"sha":      sha + "567890",
					"html_url": "https://github.com/acme/app/commit/" + sha,
					"commit": map[string]any{
						"message": "Initial commit",
						"author":  map[string]any{"name": "Alice"},
					},
				},
			})
		case "/repos/acme/app/commits/" + sha:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"html_url": "https://github.com/acme/app/commit/" + sha,
			})
		case "/repos/acme/app/commits/" + sha + "/check-runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": []any{}})
		case "/repos/acme/app/commits/" + sha + "/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"statuses": []any{}})
		case "/repos/acme/app/commits/" + sha + "/comments":
			_ = json.NewEncoder(w).Encode([]any{})
		case "/repos/acme/app/commits/" + sha + "/pulls":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	reg := NewRegistry(
		metaOnlyProvider{match: true},
		&GitHub{BaseURL: ghSrv.URL, Client: ghSrv.Client()},
		&GitLab{},
	)

	if !reg.CanProvideCommits("https://github.com/acme/app") {
		t.Fatal("CanProvideCommits(github) = false, want true")
	}
	if reg.CanProvideCommits("https://codeberg.org/acme/app") {
		t.Fatal("CanProvideCommits(unmatched) = true, want false")
	}

	commits, err := reg.ListCommits(context.Background(), "https://github.com/acme/app", "main", 10)
	if err != nil {
		t.Fatalf("Registry.ListCommits(github) unexpected error: %v", err)
	}
	if len(commits) != 1 || commits[0].ShortHash != sha {
		t.Fatalf("Registry.ListCommits(github) = %+v", commits)
	}

	extras, err := reg.GetCommitExtras(context.Background(), "https://github.com/acme/app", sha)
	if err != nil {
		t.Fatalf("Registry.GetCommitExtras(github) unexpected error: %v", err)
	}
	if extras == nil || extras.CommitURL != "https://github.com/acme/app/commit/"+sha {
		t.Fatalf("Registry.GetCommitExtras(github) = %+v", extras)
	}

	// Unmatched URL returns (nil, nil).
	if items, err := reg.ListCommits(context.Background(), "https://codeberg.org/acme/app", "main", 10); err != nil || items != nil {
		t.Fatalf("Registry.ListCommits(unmatched) = (%+v, %v), want (nil, nil)", items, err)
	}
	if ext, err := reg.GetCommitExtras(context.Background(), "https://codeberg.org/acme/app", sha); err != nil || ext != nil {
		t.Fatalf("Registry.GetCommitExtras(unmatched) = (%+v, %v), want (nil, nil)", ext, err)
	}

	// Nil registry returns false / (nil, nil).
	var nilReg *Registry
	if nilReg.CanProvideCommits("https://github.com/acme/app") {
		t.Fatal("nil Registry.CanProvideCommits = true, want false")
	}
	if items, err := nilReg.ListCommits(context.Background(), "https://github.com/acme/app", "main", 10); err != nil || items != nil {
		t.Fatalf("nil Registry.ListCommits = (%+v, %v), want (nil, nil)", items, err)
	}
	if ext, err := nilReg.GetCommitExtras(context.Background(), "https://github.com/acme/app", sha); err != nil || ext != nil {
		t.Fatalf("nil Registry.GetCommitExtras = (%+v, %v), want (nil, nil)", ext, err)
	}
}

func TestCommitProviders_NilReceiver(t *testing.T) {
	var nilGH *GitHub
	if _, err := nilGH.ListCommits(context.Background(), "owner/repo", "main", 10); err == nil {
		t.Fatal("expected error for nil *GitHub.ListCommits, got nil")
	}
	if _, err := nilGH.GetCommitExtras(context.Background(), "owner/repo", "abc1234"); err == nil {
		t.Fatal("expected error for nil *GitHub.GetCommitExtras, got nil")
	}

	var nilGL *GitLab
	if _, err := nilGL.ListCommits(context.Background(), "gitlab:org/repo", "main", 10); err == nil {
		t.Fatal("expected error for nil *GitLab.ListCommits, got nil")
	}
	if _, err := nilGL.GetCommitExtras(context.Background(), "gitlab:org/repo", "abc1234"); err == nil {
		t.Fatal("expected error for nil *GitLab.GetCommitExtras, got nil")
	}
}
