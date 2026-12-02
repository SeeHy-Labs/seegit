package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/SeeHy-Labs/seegit/internal/engine"
)

func TestGitHubMatchAndParse(t *testing.T) {
	gh := &GitHub{}
	if gh.Name() != "github" {
		t.Fatalf("Name() = %q, want %q", gh.Name(), "github")
	}

	valid := []struct {
		raw       string
		wantOwner string
		wantRepo  string
	}{
		{"https://github.com/owner/repo", "owner", "repo"},
		{"https://github.com/owner/repo.git", "owner", "repo"},
		{"https://GITHUB.COM/Owner-1/Repo.Name.git", "Owner-1", "Repo.Name"},
		{"ssh://git@github.com/owner/repo.git", "owner", "repo"},
		{"ssh://git@github.com:22/owner/repo", "owner", "repo"},
		{"git@github.com:owner/repo.git", "owner", "repo"},
		{"git@github.com:owner/repo", "owner", "repo"},
		{"owner/repo", "owner", "repo"},
		{"owner/repo.git", "owner", "repo"},
		{"github:owner/repo", "owner", "repo"},
		{"github:owner/repo.git", "owner", "repo"},
	}

	for _, tc := range valid {
		if !gh.Match(tc.raw) {
			t.Errorf("GitHub.Match(%q) = false, want true", tc.raw)
		}
		owner, repo, ok := parseGitHubRepo(tc.raw)
		if !ok || owner != tc.wantOwner || repo != tc.wantRepo {
			t.Errorf("parseGitHubRepo(%q) = (%q, %q, %v), want (%q, %q, true)",
				tc.raw, owner, repo, ok, tc.wantOwner, tc.wantRepo)
		}
	}

	invalid := []string{
		"",
		"   ",
		"-owner/repo",
		"owner/-repo",
		"owner/..",
		"../repo",
		"owner",
		"a/b/c",
		"https://github.com/a/b/c",
		"https://gitlab.com/owner/repo",
		"https://github.com.evil.example/owner/repo",
		"http://github.com/owner/repo",
		"file:///tmp/repo",
		"gitlab:owner/repo",
		"git@gitlab.com:owner/repo.git",
		"https://codeberg.org/owner/repo.git",
		"owner/repo with space",
	}

	for _, raw := range invalid {
		if gh.Match(raw) {
			t.Errorf("GitHub.Match(%q) = true, want false", raw)
		}
	}
}

func TestGitLabMatchAndParse(t *testing.T) {
	gl := &GitLab{}
	if gl.Name() != "gitlab" {
		t.Fatalf("Name() = %q, want %q", gl.Name(), "gitlab")
	}

	valid := []struct {
		raw      string
		wantFull string
	}{
		{"https://gitlab.com/group/repo", "group/repo"},
		{"https://gitlab.com/group/repo.git", "group/repo"},
		{"https://gitlab.com/group/sub/repo.git", "group/sub/repo"},
		{"https://GITLAB.COM/group/sub/deep/repo", "group/sub/deep/repo"},
		{"ssh://git@gitlab.com/group/sub/repo.git", "group/sub/repo"},
		{"git@gitlab.com:group/repo.git", "group/repo"},
		{"git@gitlab.com:group/sub/repo.git", "group/sub/repo"},
		{"gitlab:group/repo", "group/repo"},
		{"gitlab:group/sub/repo.git", "group/sub/repo"},
	}

	for _, tc := range valid {
		if !gl.Match(tc.raw) {
			t.Errorf("GitLab.Match(%q) = false, want true", tc.raw)
		}
		got, ok := parseGitLabRepo(tc.raw)
		if !ok || got != tc.wantFull {
			t.Errorf("parseGitLabRepo(%q) = (%q, %v), want (%q, true)",
				tc.raw, got, ok, tc.wantFull)
		}
	}

	invalid := []string{
		"",
		"owner/repo", // bare shorthand belongs to GitHub
		"github:owner/repo",
		"https://github.com/owner/repo",
		"https://gitlab.com/onlygroup",
		"https://gitlab.com/group/../repo",
		"https://gitlab.com.evil.example/group/repo",
		"http://gitlab.com/group/repo",
		"git@github.com:owner/repo.git",
		"gitlab:onlygroup",
		"gitlab:/group/repo",
		"gitlab:group/-repo",
	}

	for _, raw := range invalid {
		if gl.Match(raw) {
			t.Errorf("GitLab.Match(%q) = true, want false", raw)
		}
	}
}

func TestGitHubMetaSuccessAndHeaders(t *testing.T) {
	var seenAuth []string
	var seenAccept []string
	var seenUA []string
	var seenPaths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		seenAccept = append(seenAccept, r.Header.Get("Accept"))
		seenUA = append(seenUA, r.Header.Get("User-Agent"))
		seenPaths = append(seenPaths, r.URL.RequestURI())

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/widgets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"description":    "Synthetic widget repo",
				"default_branch": "main",
			})
		case "/repos/acme/widgets/git/trees/main":
			if r.URL.Query().Get("recursive") != "1" {
				t.Errorf("recursive query = %q, want 1", r.URL.Query().Get("recursive"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": true,
				"tree": []map[string]any{
					{"path": "README.md", "type": "blob", "size": 512},
					{"path": "src", "type": "tree", "size": 0},
					{"path": "src/main.go", "type": "blob", "size": 2048},
					{"path": "vendor/sub", "type": "commit", "size": 0},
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
				t.Errorf("TokenFn host = %q, want github.com", host)
			}
			return "test-token-value"
		},
	}

	meta, err := gh.Meta(context.Background(), engine.Source{URL: "acme/widgets"})
	if err != nil {
		t.Fatalf("GitHub.Meta() error = %v", err)
	}
	if meta.Host != "github.com" {
		t.Errorf("Host = %q, want github.com", meta.Host)
	}
	if meta.FullName != "acme/widgets" {
		t.Errorf("FullName = %q, want acme/widgets", meta.FullName)
	}
	if meta.Description != "Synthetic widget repo" {
		t.Errorf("Description = %q, want %q", meta.Description, "Synthetic widget repo")
	}
	if meta.DefaultBranch != "main" {
		t.Errorf("DefaultBranch = %q, want main", meta.DefaultBranch)
	}
	if !slices.Equal(meta.Refs, []string{"main"}) {
		t.Errorf("Refs = %v, want [main]", meta.Refs)
	}
	if !meta.Truncated {
		t.Errorf("Truncated = false, want true")
	}
	if len(meta.FileSizes) != 2 {
		t.Fatalf("len(FileSizes) = %d, want 2 (%v)", len(meta.FileSizes), meta.FileSizes)
	}
	if meta.FileSizes["README.md"] != 512 || meta.FileSizes["src/main.go"] != 2048 {
		t.Errorf("FileSizes = %v, unexpected values", meta.FileSizes)
	}

	if len(seenPaths) != 2 {
		t.Fatalf("request count = %d, want 2", len(seenPaths))
	}
	for i := range seenPaths {
		if seenAuth[i] != "Bearer test-token-value" {
			t.Errorf("req[%d] Authorization = %q, want Bearer test-token-value", i, seenAuth[i])
		}
		if seenAccept[i] != "application/vnd.github+json" {
			t.Errorf("req[%d] Accept = %q, want application/vnd.github+json", i, seenAccept[i])
		}
		if seenUA[i] != "seegit" {
			t.Errorf("req[%d] User-Agent = %q, want seegit", i, seenUA[i])
		}
	}
}

func TestGitHubMetaExplicitRefAndNoToken(t *testing.T) {
	var treePath string
	var gotAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/repos/acme/widgets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"description":    "Repo",
				"default_branch": "main",
			})
		case strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/git/trees/"):
			treePath = r.URL.EscapedPath()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{"path": "v2.txt", "type": "blob", "size": 42},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
	meta, err := gh.Meta(context.Background(), engine.Source{
		URL: "https://github.com/acme/widgets.git",
		Ref: "release/v2",
	})
	if err != nil {
		t.Fatalf("GitHub.Meta() error = %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization header = %q, want empty", gotAuth)
	}
	if treePath != "/repos/acme/widgets/git/trees/release%2Fv2" {
		t.Errorf("tree EscapedPath = %q, want /repos/acme/widgets/git/trees/release%%2Fv2", treePath)
	}
	if meta.Truncated {
		t.Errorf("Truncated = true, want false")
	}
	if meta.FileSizes["v2.txt"] != 42 {
		t.Errorf("FileSizes[v2.txt] = %d, want 42", meta.FileSizes["v2.txt"])
	}
}

func TestGitHubMetaErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantSubstr string
	}{
		{
			name:       "not found",
			status:     http.StatusNotFound,
			body:       `{"message":"Not Found"}`,
			wantSubstr: "HTTP 404: Not Found",
		},
		{
			name:       "rate limited",
			status:     http.StatusForbidden,
			body:       `{"message":"API rate limit exceeded"}`,
			wantSubstr: "HTTP 403: API rate limit exceeded",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			gh := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
			_, err := gh.Meta(context.Background(), engine.Source{URL: "acme/private"})
			if err == nil {
				t.Fatalf("expected error for HTTP %d, got nil", tc.status)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}

func TestGitLabMetaSubgroupAndToken(t *testing.T) {
	var gotEscapedPath string
	var gotToken string
	var gotUA string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEscapedPath = r.URL.EscapedPath()
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		gotUA = r.Header.Get("User-Agent")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"description":    "Subgroup service",
			"default_branch": "develop",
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
			return "gl-secret-token"
		},
	}

	meta, err := gl.Meta(context.Background(), engine.Source{
		URL: "https://gitlab.com/org/platform/api-service.git",
	})
	if err != nil {
		t.Fatalf("GitLab.Meta() error = %v", err)
	}
	if gotEscapedPath != "/api/v4/projects/org%2Fplatform%2Fapi-service" {
		t.Errorf("EscapedPath = %q, want /api/v4/projects/org%%2Fplatform%%2Fapi-service", gotEscapedPath)
	}
	if gotToken != "gl-secret-token" {
		t.Errorf("PRIVATE-TOKEN = %q, want gl-secret-token", gotToken)
	}
	if gotUA != "seegit" {
		t.Errorf("User-Agent = %q, want seegit", gotUA)
	}
	if meta.Host != "gitlab.com" {
		t.Errorf("Host = %q, want gitlab.com", meta.Host)
	}
	if meta.FullName != "org/platform/api-service" {
		t.Errorf("FullName = %q, want org/platform/api-service", meta.FullName)
	}
	if meta.Description != "Subgroup service" {
		t.Errorf("Description = %q, want %q", meta.Description, "Subgroup service")
	}
	if meta.DefaultBranch != "develop" {
		t.Errorf("DefaultBranch = %q, want develop", meta.DefaultBranch)
	}
	if !slices.Equal(meta.Refs, []string{"develop"}) {
		t.Errorf("Refs = %v, want [develop]", meta.Refs)
	}
}

func TestGitLabMetaErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"403 Forbidden"}`))
	}))
	defer srv.Close()

	gl := &GitLab{BaseURL: srv.URL + "/api/v4", Client: srv.Client()}
	_, err := gl.Meta(context.Background(), engine.Source{URL: "gitlab:org/sub/private"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("error = %q, want HTTP 403", err.Error())
	}
}

func TestRegistryDispatch(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/repos/acme/app" {
			_ = json.NewEncoder(w).Encode(map[string]any{"description": "GH app", "default_branch": "main"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"truncated": false, "tree": []any{}})
	}))
	defer ghSrv.Close()

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"description": "GL app", "default_branch": "main"})
	}))
	defer glSrv.Close()

	reg := NewRegistry(
		&GitHub{BaseURL: ghSrv.URL, Client: ghSrv.Client()},
		&GitLab{BaseURL: glSrv.URL + "/api/v4", Client: glSrv.Client()},
	)

	// GitHub match
	ghMeta, err := reg.Meta(context.Background(), engine.Source{URL: "github:acme/app"})
	if err != nil {
		t.Fatalf("Registry.Meta(github) error = %v", err)
	}
	if ghMeta == nil || ghMeta.Host != "github.com" || ghMeta.Description != "GH app" {
		t.Fatalf("unexpected GitHub meta: %+v", ghMeta)
	}

	// GitLab match
	glMeta, err := reg.Meta(context.Background(), engine.Source{URL: "gitlab:team/sub/app"})
	if err != nil {
		t.Fatalf("Registry.Meta(gitlab) error = %v", err)
	}
	if glMeta == nil || glMeta.Host != "gitlab.com" || glMeta.Description != "GL app" {
		t.Fatalf("unexpected GitLab meta: %+v", glMeta)
	}

	// Non-matching host returns (nil, nil)
	noneMeta, err := reg.Meta(context.Background(), engine.Source{URL: "https://codeberg.org/team/app.git"})
	if err != nil {
		t.Fatalf("Registry.Meta(codeberg) error = %v, want nil", err)
	}
	if noneMeta != nil {
		t.Fatalf("Registry.Meta(codeberg) = %+v, want nil", noneMeta)
	}

	// Default registry matches GitHub and GitLab, ignores others.
	defReg := NewDefaultRegistry(nil, nil)
	if p := defReg.Match("owner/repo"); p == nil || p.Name() != "github" {
		t.Errorf("NewDefaultRegistry.Match(owner/repo) = %v, want github", p)
	}
	if p := defReg.Match("gitlab:team/repo"); p == nil || p.Name() != "gitlab" {
		t.Errorf("NewDefaultRegistry.Match(gitlab:team/repo) = %v, want gitlab", p)
	}
	if p := defReg.Match("https://codeberg.org/team/repo.git"); p != nil {
		t.Errorf("NewDefaultRegistry.Match(codeberg) = %v, want nil", p)
	}

	// Nil registry safely returns nil.
	var nilReg *Registry
	if got := nilReg.Match("owner/repo"); got != nil {
		t.Errorf("nil Registry.Match() = %v, want nil", got)
	}
	if meta, err := nilReg.Meta(context.Background(), engine.Source{URL: "owner/repo"}); meta != nil || err != nil {
		t.Errorf("nil Registry.Meta() = (%v, %v), want (nil, nil)", meta, err)
	}
}

type errReader struct{}

func (errReader) Read(_ []byte) (int, error) {
	return 0, errors.New("simulated read error")
}

func TestProviderHelpers_HTTPClientJSONAndErrorSnippets(t *testing.T) {
	// httpClientOrDefault returns a default client with timeout when nil.
	defClient := httpClientOrDefault(nil)
	if defClient == nil || defClient.Timeout != defaultHTTPTimeout {
		t.Fatalf("httpClientOrDefault(nil) = %+v, want timeout %v", defClient, defaultHTTPTimeout)
	}
	custom := &http.Client{}
	if got := httpClientOrDefault(custom); got != custom {
		t.Fatal("httpClientOrDefault(custom) did not return custom client")
	}

	// decodeBoundedJSON edge cases: empty, truncated, read error, oversized.
	var dst map[string]any
	if err := decodeBoundedJSON(strings.NewReader(""), &dst); err == nil {
		t.Fatal("expected error for empty JSON body")
	}
	if err := decodeBoundedJSON(strings.NewReader(`{"description":"unterminated`), &dst); err == nil {
		t.Fatal("expected error for truncated JSON body")
	}
	if err := decodeBoundedJSON(errReader{}, &dst); err == nil || !strings.Contains(err.Error(), "read response body") {
		t.Fatalf("expected read error, got %v", err)
	}
	oversized := io.LimitReader(strings.NewReader(strings.Repeat("a", int(maxResponseBytes)+10)), maxResponseBytes+5)
	if err := decodeBoundedJSON(oversized, &dst); err == nil || !strings.Contains(err.Error(), "exceeded maximum allowed size") {
		t.Fatalf("expected oversized error, got %v", err)
	}

	// readErrorSnippet & statusError edge cases.
	if got := readErrorSnippet(strings.NewReader("")); got != "" {
		t.Errorf("readErrorSnippet(empty) = %q, want empty", got)
	}
	if got := readErrorSnippet(errReader{}); got != "" {
		t.Errorf("readErrorSnippet(errReader) = %q, want empty", got)
	}
	if got := readErrorSnippet(strings.NewReader(`{"error":"invalid_token"}`)); got != "invalid_token" {
		t.Errorf("readErrorSnippet(error json) = %q, want invalid_token", got)
	}
	if got := readErrorSnippet(strings.NewReader("  plain text failure  ")); got != "plain text failure" {
		t.Errorf("readErrorSnippet(plain) = %q, want 'plain text failure'", got)
	}
	if err := statusError("github", http.StatusBadGateway, strings.NewReader("")); err.Error() != "github API returned HTTP 502" {
		t.Errorf("statusError(empty) = %q, want 'github API returned HTTP 502'", err.Error())
	}
}

func TestGitHubAndGitLab_ErrorPathsAndEdgeCases(t *testing.T) {
	// 1. Non-matching URLs return errNoMatch.
	gh := &GitHub{}
	if _, err := gh.Meta(context.Background(), engine.Source{URL: "https://codeberg.org/a/b"}); !errors.Is(err, errNoMatch) {
		t.Fatalf("GitHub.Meta(non-match) err = %v, want errNoMatch", err)
	}
	gl := &GitLab{}
	if _, err := gl.Meta(context.Background(), engine.Source{URL: "https://github.com/a/b"}); !errors.Is(err, errNoMatch) {
		t.Fatalf("GitLab.Meta(non-match) err = %v, want errNoMatch", err)
	}

	// 2. Invalid BaseURL triggers http.NewRequestWithContext error.
	badGH := &GitHub{BaseURL: "http://[::1]:namedport"}
	if _, err := badGH.Meta(context.Background(), engine.Source{URL: "acme/repo"}); err == nil || !strings.Contains(err.Error(), "build request") {
		t.Fatalf("GitHub.Meta(bad BaseURL) err = %v, want build request error", err)
	}
	badGL := &GitLab{BaseURL: "http://[::1]:namedport"}
	if _, err := badGL.Meta(context.Background(), engine.Source{URL: "gitlab:acme/repo"}); err == nil || !strings.Contains(err.Error(), "build request") {
		t.Fatalf("GitLab.Meta(bad BaseURL) err = %v, want build request error", err)
	}

	// 3. GitHub: tree endpoint error, empty/truncated JSON, nil Client default, and invalid blob paths.
	t.Run("github tree 403 rate limit", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/acme/widgets" {
				_ = json.NewEncoder(w).Encode(map[string]any{"description": "ok", "default_branch": "main"})
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"secondary rate limit"}`))
		}))
		defer srv.Close()

		// Nil Client exercises httpClientOrDefault(nil).
		p := &GitHub{BaseURL: srv.URL, Client: nil}
		_, err := p.Meta(context.Background(), engine.Source{URL: "acme/widgets"})
		if err == nil || !strings.Contains(err.Error(), "HTTP 403: secondary rate limit") {
			t.Fatalf("expected 403 rate limit error, got %v", err)
		}
	})

	t.Run("github truncated JSON and empty body", func(t *testing.T) {
		for _, body := range []string{"", `{"description": "cut off`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(body))
			}))
			p := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
			_, err := p.Meta(context.Background(), engine.Source{URL: "acme/widgets"})
			srv.Close()
			if err == nil || !strings.Contains(err.Error(), "decode provider JSON") {
				t.Fatalf("body=%q: expected JSON decode error, got %v", body, err)
			}
		}
	})

	t.Run("github skips empty/dot/negative-size blobs", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/acme/widgets" {
				_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tree": []map[string]any{
					{"path": ".", "type": "blob", "size": 10},
					{"path": "/", "type": "blob", "size": 10},
					{"path": "neg.bin", "type": "blob", "size": -1},
					{"path": "ok.txt", "type": "blob", "size": 7},
				},
			})
		}))
		defer srv.Close()

		p := &GitHub{BaseURL: srv.URL, Client: srv.Client()}
		meta, err := p.Meta(context.Background(), engine.Source{URL: "acme/widgets"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(meta.FileSizes) != 1 || meta.FileSizes["ok.txt"] != 7 {
			t.Fatalf("unexpected FileSizes: %v", meta.FileSizes)
		}
	})

	// 4. GitLab: truncated/empty JSON, nil Client default, network failure.
	t.Run("gitlab truncated JSON and empty body", func(t *testing.T) {
		for _, body := range []string{"", `{"description":`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(body))
			}))
			p := &GitLab{BaseURL: srv.URL, Client: nil}
			_, err := p.Meta(context.Background(), engine.Source{URL: "gitlab:org/repo"})
			srv.Close()
			if err == nil || !strings.Contains(err.Error(), "decode provider JSON") {
				t.Fatalf("body=%q: expected JSON decode error, got %v", body, err)
			}
		}
	})

	t.Run("network failure on closed server", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
		closedURL := srv.URL
		srv.Close()

		if _, err := (&GitHub{BaseURL: closedURL}).Meta(context.Background(), engine.Source{URL: "acme/widgets"}); err == nil || !strings.Contains(err.Error(), "request failed") {
			t.Fatalf("expected GitHub request failed error, got %v", err)
		}
		if _, err := (&GitLab{BaseURL: closedURL}).Meta(context.Background(), engine.Source{URL: "gitlab:acme/widgets"}); err == nil || !strings.Contains(err.Error(), "request failed") {
			t.Fatalf("expected GitLab request failed error, got %v", err)
		}
	})

	// 5. Additional parse edge cases for GitHub & GitLab.
	badGitHub := []string{
		"https://%zz/owner/repo",
		"github:/owner/repo",
		"github:owner/repo/",
		"git@github.com/bad:owner/repo",
		"/owner/repo",
		"owner/repo/",
		"owner/re$po",
		"bad:colon",
	}
	for _, raw := range badGitHub {
		if gh.Match(raw) {
			t.Errorf("GitHub.Match(%q) = true, want false", raw)
		}
	}

	badGitLab := []string{
		"https://%zz/group/repo",
		"git@gitlab.com/bad:group/repo",
		"gitlab:group/repo/",
		"gitlab:group/re$po",
	}
	for _, raw := range badGitLab {
		if gl.Match(raw) {
			t.Errorf("GitLab.Match(%q) = true, want false", raw)
		}
	}
}
