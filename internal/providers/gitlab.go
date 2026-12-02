package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

const defaultGitLabBaseURL = "https://gitlab.com/api/v4"

// GitLab fetches optional repository metadata from the GitLab REST API v4.
type GitLab struct {
	BaseURL string
	Client  *http.Client
	TokenFn TokenFunc
}

// Name returns the provider identifier.
func (g *GitLab) Name() string {
	return "gitlab"
}

// Match reports whether rawURL refers to a GitLab repository.
func (g *GitLab) Match(rawURL string) bool {
	_, ok := parseGitLabRepo(rawURL)
	return ok
}

// Meta fetches repository description and default branch from the GitLab REST API.
func (g *GitLab) Meta(ctx context.Context, src engine.Source) (*RepoMeta, error) {
	fullPath, ok := parseGitLabRepo(src.URL)
	if !ok {
		return nil, fmt.Errorf("gitlab: %w: %q", errNoMatch, security.RedactSecrets(src.URL))
	}

	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultGitLabBaseURL
	}

	var token string
	if g.TokenFn != nil {
		token = strings.TrimSpace(g.TokenFn(ctx, "gitlab.com"))
	}

	client := httpClientOrDefault(g.Client)

	endpoint := fmt.Sprintf("%s/projects/%s", baseURL, url.PathEscape(fullPath))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("gitlab: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError("gitlab", resp.StatusCode, resp.Body)
	}

	var projResp struct {
		Description   string `json:"description"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := decodeBoundedJSON(resp.Body, &projResp); err != nil {
		return nil, fmt.Errorf("gitlab: %w", err)
	}

	meta := &RepoMeta{
		Host:          "gitlab.com",
		FullName:      fullPath,
		Description:   strings.TrimSpace(projResp.Description),
		DefaultBranch: strings.TrimSpace(projResp.DefaultBranch),
	}
	if meta.DefaultBranch != "" {
		meta.Refs = []string{meta.DefaultBranch}
	}
	return meta, nil
}

// parseGitLabRepo extracts the project path ("group/repo" or "group/sub/repo")
// from GitLab HTTPS, SSH, SCP, or shorthand inputs:
//   - https://gitlab.com/group/repo(.git)
//   - https://gitlab.com/group/sub/repo(.git)
//   - ssh://git@gitlab.com/group/sub/repo(.git)
//   - git@gitlab.com:group/sub/repo(.git)
//   - gitlab:group/repo(.git)
//   - gitlab:group/sub/repo(.git)
func parseGitLabRepo(rawURL string) (string, bool) {
	s := strings.TrimSpace(rawURL)
	if s == "" || strings.HasPrefix(s, "-") || hasControlOrWhitespace(s) {
		return "", false
	}

	var repoPath string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", false
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "https" && scheme != "ssh" {
			return "", false
		}
		if !strings.EqualFold(u.Hostname(), "gitlab.com") {
			return "", false
		}
		repoPath = strings.Trim(u.Path, "/")
	case strings.HasPrefix(s, "gitlab:"):
		repoPath = strings.TrimPrefix(s, "gitlab:")
		if strings.HasPrefix(repoPath, "/") || strings.HasSuffix(repoPath, "/") {
			return "", false
		}
	case strings.Contains(s, "@") && strings.Contains(s, ":"):
		atIdx := strings.IndexByte(s, '@')
		colonIdx := strings.IndexByte(s, ':')
		if colonIdx <= atIdx || strings.Contains(s[:colonIdx], "/") {
			return "", false
		}
		host := s[atIdx+1 : colonIdx]
		if !strings.EqualFold(host, "gitlab.com") {
			return "", false
		}
		repoPath = strings.Trim(s[colonIdx+1:], "/")
	default:
		return "", false
	}

	parts := strings.Split(repoPath, "/")
	if len(parts) < 2 {
		return "", false
	}
	last := len(parts) - 1
	parts[last] = strings.TrimSuffix(parts[last], ".git")
	for _, seg := range parts {
		if !isValidPathSegment(seg) {
			return "", false
		}
	}
	return strings.Join(parts, "/"), true
}
