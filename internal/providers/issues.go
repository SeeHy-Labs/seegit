package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	defaultIssuesLimit = 30
	maxIssuesLimit     = 100
	maxIssueBodyBytes  = 2048
)

// IssueItem represents a normalized issue or pull/merge request from a Git host.
type IssueItem struct {
	Number     int      `json:"number"`
	Title      string   `json:"title"`
	State      string   `json:"state"`
	IsPR       bool     `json:"is_pr"`
	Draft      bool     `json:"draft,omitempty"`
	Author     string   `json:"author,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	URL        string   `json:"url"`
	Body       string   `json:"body,omitempty"`
	HeadBranch string   `json:"head_branch,omitempty"`
	CreatedAt  string   `json:"created_at,omitempty"`
	Comments   int      `json:"comments"`
}

// IssueProvider is implemented by hosting providers that can list issues and
// pull/merge requests for a repository.
type IssueProvider interface {
	Provider
	ListIssues(ctx context.Context, rawURL string, state string, limit int) ([]IssueItem, error)
}

var (
	_ IssueProvider = (*GitHub)(nil)
	_ IssueProvider = (*GitLab)(nil)
)

// ListIssues dispatches to the first matching IssueProvider in the registry.
// If no IssueProvider matches rawURL, it returns (nil, nil).
func (r *Registry) ListIssues(ctx context.Context, rawURL string, state string, limit int) ([]IssueItem, error) {
	if r == nil {
		return nil, nil
	}
	for _, p := range r.providers {
		if !p.Match(rawURL) {
			continue
		}
		if ip, ok := p.(IssueProvider); ok {
			return ip.ListIssues(ctx, rawURL, state, limit)
		}
	}
	return nil, nil
}

// ListIssues fetches issues and pull requests from the GitHub REST API.
func (g *GitHub) ListIssues(ctx context.Context, rawURL string, state string, limit int) ([]IssueItem, error) {
	owner, repo, ok := parseGitHubRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("github: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	normState := normalizeIssueState(state)
	normLimit := normalizeIssuesLimit(limit)

	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultGitHubBaseURL
	}

	var token string
	if g.TokenFn != nil {
		token = strings.TrimSpace(g.TokenFn(ctx, "github.com"))
	}

	client := httpClientOrDefault(g.Client)

	issuesEndpoint := fmt.Sprintf(
		"%s/repos/%s/%s/issues?state=%s&per_page=%d&sort=updated&direction=desc",
		baseURL,
		url.PathEscape(owner),
		url.PathEscape(repo),
		url.QueryEscape(normState),
		normLimit,
	)

	var ghIssues []struct {
		Number    int    `json:"number"`
		Title     string `json:"title"`
		State     string `json:"state"`
		Draft     bool   `json:"draft"`
		HTMLURL   string `json:"html_url"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		Comments  int    `json:"comments"`
		User      *struct {
			Login string `json:"login"`
		} `json:"user"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		PullRequest *struct {
			URL      string `json:"url"`
			MergedAt string `json:"merged_at"`
		} `json:"pull_request"`
	}

	if err := g.getJSON(ctx, client, issuesEndpoint, token, &ghIssues); err != nil {
		return nil, redactProviderErr(err)
	}

	items := make([]IssueItem, 0, len(ghIssues))
	hasPR := false
	for _, raw := range ghIssues {
		isPR := raw.PullRequest != nil
		if isPR {
			hasPR = true
		}

		itemState := normalizeReturnedState(raw.State)
		if isPR && strings.TrimSpace(raw.PullRequest.MergedAt) != "" {
			itemState = "merged"
		}

		var author string
		if raw.User != nil {
			author = strings.TrimSpace(raw.User.Login)
		}

		var labels []string
		if len(raw.Labels) > 0 {
			labels = make([]string, 0, len(raw.Labels))
			for _, lbl := range raw.Labels {
				if name := strings.TrimSpace(lbl.Name); name != "" {
					labels = append(labels, name)
				}
			}
		}

		items = append(items, IssueItem{
			Number:    raw.Number,
			Title:     strings.TrimSpace(raw.Title),
			State:     itemState,
			IsPR:      isPR,
			Draft:     isPR && raw.Draft,
			Author:    author,
			Labels:    labels,
			URL:       strings.TrimSpace(raw.HTMLURL),
			Body:      truncateIssueBody(raw.Body),
			CreatedAt: strings.TrimSpace(raw.CreatedAt),
			Comments:  raw.Comments,
		})
	}

	if hasPR {
		pullsEndpoint := fmt.Sprintf(
			"%s/repos/%s/%s/pulls?state=%s&per_page=%d",
			baseURL,
			url.PathEscape(owner),
			url.PathEscape(repo),
			url.QueryEscape(normState),
			normLimit,
		)

		var ghPulls []struct {
			Number   int    `json:"number"`
			Draft    bool   `json:"draft"`
			MergedAt string `json:"merged_at"`
			Head     struct {
				Ref string `json:"ref"`
			} `json:"head"`
		}

		// Best-effort enrichment: ignore error if rate-limited or unavailable.
		if err := g.getJSON(ctx, client, pullsEndpoint, token, &ghPulls); err == nil {
			type prMeta struct {
				headRef  string
				draft    bool
				mergedAt string
			}
			byNumber := make(map[int]prMeta, len(ghPulls))
			for _, pr := range ghPulls {
				byNumber[pr.Number] = prMeta{
					headRef:  strings.TrimSpace(pr.Head.Ref),
					draft:    pr.Draft,
					mergedAt: strings.TrimSpace(pr.MergedAt),
				}
			}
			for i := range items {
				if !items[i].IsPR {
					continue
				}
				if meta, found := byNumber[items[i].Number]; found {
					if meta.headRef != "" {
						items[i].HeadBranch = meta.headRef
					}
					if meta.draft {
						items[i].Draft = true
					}
					if meta.mergedAt != "" {
						items[i].State = "merged"
					}
				}
			}
		}
	}

	return items, nil
}

// ListIssues fetches issues and merge requests from the GitLab REST API v4.
func (g *GitLab) ListIssues(ctx context.Context, rawURL string, state string, limit int) ([]IssueItem, error) {
	fullPath, ok := parseGitLabRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("gitlab: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	glState := mapGitLabState(state)
	normLimit := normalizeIssuesLimit(limit)

	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultGitLabBaseURL
	}

	var token string
	if g.TokenFn != nil {
		token = strings.TrimSpace(g.TokenFn(ctx, "gitlab.com"))
	}

	client := httpClientOrDefault(g.Client)
	escaped := url.PathEscape(fullPath)

	issuesEndpoint := fmt.Sprintf(
		"%s/projects/%s/issues?state=%s&per_page=%d",
		baseURL,
		escaped,
		url.QueryEscape(glState),
		normLimit,
	)

	var glIssues []struct {
		IID            int      `json:"iid"`
		Title          string   `json:"title"`
		State          string   `json:"state"`
		Labels         []string `json:"labels"`
		WebURL         string   `json:"web_url"`
		Description    string   `json:"description"`
		CreatedAt      string   `json:"created_at"`
		UserNotesCount int      `json:"user_notes_count"`
		Author         *struct {
			Username string `json:"username"`
		} `json:"author"`
	}
	if err := g.getJSON(ctx, client, issuesEndpoint, token, &glIssues); err != nil {
		return nil, redactProviderErr(err)
	}

	mrsEndpoint := fmt.Sprintf(
		"%s/projects/%s/merge_requests?state=%s&per_page=%d",
		baseURL,
		escaped,
		url.QueryEscape(glState),
		normLimit,
	)

	var glMRs []struct {
		IID            int      `json:"iid"`
		Title          string   `json:"title"`
		State          string   `json:"state"`
		Draft          bool     `json:"draft"`
		WorkInProgress bool     `json:"work_in_progress"`
		Labels         []string `json:"labels"`
		WebURL         string   `json:"web_url"`
		Description    string   `json:"description"`
		SourceBranch   string   `json:"source_branch"`
		CreatedAt      string   `json:"created_at"`
		UserNotesCount int      `json:"user_notes_count"`
		Author         *struct {
			Username string `json:"username"`
		} `json:"author"`
	}
	if err := g.getJSON(ctx, client, mrsEndpoint, token, &glMRs); err != nil {
		return nil, redactProviderErr(err)
	}

	items := make([]IssueItem, 0, len(glIssues)+len(glMRs))
	for _, raw := range glIssues {
		var author string
		if raw.Author != nil {
			author = strings.TrimSpace(raw.Author.Username)
		}
		items = append(items, IssueItem{
			Number:    raw.IID,
			Title:     strings.TrimSpace(raw.Title),
			State:     normalizeReturnedState(raw.State),
			IsPR:      false,
			Author:    author,
			Labels:    cleanStringSlice(raw.Labels),
			URL:       strings.TrimSpace(raw.WebURL),
			Body:      truncateIssueBody(raw.Description),
			CreatedAt: strings.TrimSpace(raw.CreatedAt),
			Comments:  raw.UserNotesCount,
		})
	}

	for _, raw := range glMRs {
		var author string
		if raw.Author != nil {
			author = strings.TrimSpace(raw.Author.Username)
		}
		items = append(items, IssueItem{
			Number:     raw.IID,
			Title:      strings.TrimSpace(raw.Title),
			State:      normalizeReturnedState(raw.State),
			IsPR:       true,
			Draft:      raw.Draft || raw.WorkInProgress,
			Author:     author,
			Labels:     cleanStringSlice(raw.Labels),
			URL:        strings.TrimSpace(raw.WebURL),
			Body:       truncateIssueBody(raw.Description),
			HeadBranch: strings.TrimSpace(raw.SourceBranch),
			CreatedAt:  strings.TrimSpace(raw.CreatedAt),
			Comments:   raw.UserNotesCount,
		})
	}

	sortIssueItemsDesc(items)
	if len(items) > normLimit {
		items = items[:normLimit]
	}

	return items, nil
}

func (g *GitLab) getJSON(ctx context.Context, client *http.Client, endpoint, token string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("gitlab: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return statusError("gitlab", resp.StatusCode, resp.Body)
	}
	if err := decodeBoundedJSON(resp.Body, dst); err != nil {
		return fmt.Errorf("gitlab: %w", err)
	}
	return nil
}

func normalizeIssueState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "closed":
		return "closed"
	case "all":
		return "all"
	default:
		return "open"
	}
}

func mapGitLabState(state string) string {
	switch normalizeIssueState(state) {
	case "closed":
		return "closed"
	case "all":
		return "all"
	default:
		return "opened"
	}
}

func normalizeReturnedState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "opened", "open":
		return "open"
	case "merged":
		return "merged"
	case "closed":
		return "closed"
	default:
		return strings.ToLower(strings.TrimSpace(state))
	}
}

func normalizeIssuesLimit(limit int) int {
	if limit <= 0 {
		return defaultIssuesLimit
	}
	if limit > maxIssuesLimit {
		return maxIssuesLimit
	}
	return limit
}

func truncateIssueBody(body string) string {
	s := strings.TrimSpace(body)
	if len(s) <= maxIssueBodyBytes {
		return s
	}
	const ellipsis = "..."
	cut := maxIssueBodyBytes - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " \t\r\n") + ellipsis
}

func cleanStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseIssueTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func sortIssueItemsDesc(items []IssueItem) {
	slices.SortStableFunc(items, func(a, b IssueItem) int {
		ta, oka := parseIssueTimestamp(a.CreatedAt)
		tb, okb := parseIssueTimestamp(b.CreatedAt)
		if oka && okb && !ta.Equal(tb) {
			if ta.After(tb) {
				return -1
			}
			return 1
		}
		if a.Number != b.Number {
			if a.Number > b.Number {
				return -1
			}
			return 1
		}
		if a.IsPR != b.IsPR {
			if a.IsPR {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Title, b.Title)
	})
}

func redactProviderErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New(security.RedactSecrets(err.Error()))
}
