package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

const defaultGitHubBaseURL = "https://api.github.com"

// GitHub fetches optional repository metadata from the GitHub REST API.
type GitHub struct {
	BaseURL string
	Client  *http.Client
	TokenFn TokenFunc
}

// Name returns the provider identifier.
func (g *GitHub) Name() string {
	return "github"
}

// Match reports whether rawURL refers to a GitHub repository.
func (g *GitHub) Match(rawURL string) bool {
	_, _, ok := parseGitHubRepo(rawURL)
	return ok
}

// Meta fetches repository description, default branch, and recursive blob sizes
// from the GitHub REST API.
func (g *GitHub) Meta(ctx context.Context, src engine.Source) (*RepoMeta, error) {
	owner, repo, ok := parseGitHubRepo(src.URL)
	if !ok {
		return nil, fmt.Errorf("github: %w: %q", errNoMatch, security.RedactSecrets(src.URL))
	}

	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultGitHubBaseURL
	}

	var token string
	if g.TokenFn != nil {
		token = strings.TrimSpace(g.TokenFn(ctx, "github.com"))
	}

	client := httpClientOrDefault(g.Client)

	repoEndpoint := fmt.Sprintf("%s/repos/%s/%s", baseURL, url.PathEscape(owner), url.PathEscape(repo))
	var repoResp struct {
		Description   string `json:"description"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := g.getJSON(ctx, client, repoEndpoint, token, &repoResp); err != nil {
		return nil, err
	}

	meta := &RepoMeta{
		Host:          "github.com",
		FullName:      owner + "/" + repo,
		Description:   strings.TrimSpace(repoResp.Description),
		DefaultBranch: strings.TrimSpace(repoResp.DefaultBranch),
	}
	if meta.DefaultBranch != "" {
		meta.Refs = []string{meta.DefaultBranch}
	}

	ref := strings.TrimSpace(src.Ref)
	if ref == "" {
		ref = meta.DefaultBranch
	}
	if ref != "" {
		treeEndpoint := fmt.Sprintf(
			"%s/repos/%s/%s/git/trees/%s?recursive=1",
			baseURL,
			url.PathEscape(owner),
			url.PathEscape(repo),
			url.PathEscape(ref),
		)
		var treeResp struct {
			Truncated bool `json:"truncated"`
			Tree      []struct {
				Path string `json:"path"`
				Type string `json:"type"`
				Size int64  `json:"size"`
			} `json:"tree"`
		}
		if err := g.getJSON(ctx, client, treeEndpoint, token, &treeResp); err != nil {
			return nil, err
		}

		meta.Truncated = treeResp.Truncated
		sizes := make(map[string]int64, len(treeResp.Tree))
		for _, item := range treeResp.Tree {
			if item.Type != "blob" || item.Size < 0 {
				continue
			}
			cleanPath := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(item.Path, "\\", "/")), "/")
			if cleanPath == "" || cleanPath == "." {
				continue
			}
			sizes[cleanPath] = item.Size
		}
		meta.FileSizes = sizes
	}

	return meta, nil
}

func (g *GitHub) getJSON(ctx context.Context, client *http.Client, endpoint, token string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("github: build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("github: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return statusError("github", resp.StatusCode, resp.Body)
	}
	if err := decodeBoundedJSON(resp.Body, dst); err != nil {
		return fmt.Errorf("github: %w", err)
	}
	return nil
}

// parseGitHubRepo extracts (owner, repo) from GitHub HTTPS, SSH, SCP, or
// shorthand inputs:
//   - https://github.com/owner/repo(.git)
//   - ssh://git@github.com/owner/repo(.git)
//   - git@github.com:owner/repo(.git)
//   - github:owner/repo(.git)
//   - owner/repo(.git)
func parseGitHubRepo(rawURL string) (owner, repo string, ok bool) {
	s := strings.TrimSpace(rawURL)
	if s == "" || strings.HasPrefix(s, "-") || hasControlOrWhitespace(s) {
		return "", "", false
	}

	var repoPath string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", "", false
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "https" && scheme != "ssh" {
			return "", "", false
		}
		if !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", false
		}
		repoPath = strings.Trim(u.Path, "/")
	case strings.HasPrefix(s, "github:"):
		repoPath = strings.TrimPrefix(s, "github:")
		if strings.HasPrefix(repoPath, "/") || strings.HasSuffix(repoPath, "/") {
			return "", "", false
		}
	case strings.Contains(s, "@") && strings.Contains(s, ":"):
		atIdx := strings.IndexByte(s, '@')
		colonIdx := strings.IndexByte(s, ':')
		if colonIdx <= atIdx || strings.Contains(s[:colonIdx], "/") {
			return "", "", false
		}
		host := s[atIdx+1 : colonIdx]
		if !strings.EqualFold(host, "github.com") {
			return "", "", false
		}
		repoPath = strings.Trim(s[colonIdx+1:], "/")
	case strings.Contains(s, ":"):
		return "", "", false
	default:
		if strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") {
			return "", "", false
		}
		repoPath = s
	}

	parts := strings.Split(repoPath, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	owner = parts[0]
	repo = strings.TrimSuffix(parts[1], ".git")
	if !isValidPathSegment(owner) || !isValidPathSegment(repo) {
		return "", "", false
	}
	return owner, repo, true
}
