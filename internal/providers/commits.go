package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	defaultCommitsLimit = 30
	maxCommitsLimit     = 100
)

// CheckState represents the normalized CI/CD check outcome for a commit or check run.
type CheckState string

const (
	CheckSuccess CheckState = "success"
	CheckFailure CheckState = "failure"
	CheckPending CheckState = "pending"
	CheckNeutral CheckState = "neutral"
	CheckUnknown CheckState = "unknown"
)

// CommitCheckRun represents a normalized CI/CD check run or commit status.
type CommitCheckRun struct {
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  string     `json:"conclusion,omitempty"`
	State       CheckState `json:"state"`
	DetailsURL  string     `json:"details_url,omitempty"`
	AppName     string     `json:"app_name,omitempty"`
	DurationSec int        `json:"duration_sec,omitempty"`
}

// CommitComment represents a comment attached to a remote commit.
type CommitComment struct {
	ID        string `json:"id,omitempty"`
	Author    string `json:"author,omitempty"`
	Body      string `json:"body"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

// CommitLinkedPR represents a pull request or merge request associated with a commit.
type CommitLinkedPR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	URL    string `json:"url"`
}

// CommitRemoteFile represents per-file diff statistics for a remote commit.
type CommitRemoteFile struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// CommitProviderExtras holds remote CI checks, comments, linked PRs/MRs, and
// file diff statistics for a specific commit.
type CommitProviderExtras struct {
	CommitURL         string             `json:"commit_url,omitempty"`
	OverallCheck      CheckState         `json:"overall_check"`
	Checks            []CommitCheckRun   `json:"checks,omitempty"`
	Comments          []CommitComment    `json:"comments,omitempty"`
	LinkedPRs         []CommitLinkedPR   `json:"linked_prs,omitempty"`
	Files             []CommitRemoteFile `json:"files,omitempty"`
	TotalAdd          int                `json:"total_add"`
	TotalDel          int                `json:"total_del"`
	ChecksUnsupported bool               `json:"checks_unsupported,omitempty"`
	RateLimited       bool               `json:"rate_limited,omitempty"`
}

// RemoteCommitItem represents a normalized commit returned by a hosting provider.
type RemoteCommitItem struct {
	Hash         string `json:"hash"`
	ShortHash    string `json:"short_hash"`
	Subject      string `json:"subject"`
	Body         string `json:"body,omitempty"`
	AuthorName   string `json:"author_name,omitempty"`
	AuthorLogin  string `json:"author_login,omitempty"`
	AuthorDate   string `json:"author_date,omitempty"`
	CommitURL    string `json:"commit_url,omitempty"`
	Additions    int    `json:"additions,omitempty"`
	Deletions    int    `json:"deletions,omitempty"`
	FilesChanged int    `json:"files_changed,omitempty"`
}

// CommitProvider is implemented by hosting providers that can list remote
// commits and fetch per-commit CI checks, comments, linked PRs/MRs, and file stats.
type CommitProvider interface {
	Provider
	ListCommits(ctx context.Context, rawURL string, ref string, limit int) ([]RemoteCommitItem, error)
	GetCommitExtras(ctx context.Context, rawURL string, sha string) (*CommitProviderExtras, error)
}

var (
	_ CommitProvider = (*GitHub)(nil)
	_ CommitProvider = (*GitLab)(nil)
)

func (r *Registry) matchCommitProvider(rawURL string) CommitProvider {
	if r == nil {
		return nil
	}
	for _, p := range r.providers {
		if !p.Match(rawURL) {
			continue
		}
		if cp, ok := p.(CommitProvider); ok {
			return cp
		}
	}
	return nil
}

// CanProvideCommits reports whether any provider in the registry matches rawURL
// and implements CommitProvider.
func (r *Registry) CanProvideCommits(rawURL string) bool {
	return r.matchCommitProvider(rawURL) != nil
}

// ListCommits dispatches to the first matching CommitProvider in the registry.
// If no CommitProvider matches rawURL, it returns (nil, nil).
func (r *Registry) ListCommits(ctx context.Context, rawURL string, ref string, limit int) ([]RemoteCommitItem, error) {
	cp := r.matchCommitProvider(rawURL)
	if cp == nil {
		return nil, nil
	}
	return cp.ListCommits(ctx, rawURL, ref, limit)
}

// GetCommitExtras dispatches to the first matching CommitProvider in the registry.
// If no CommitProvider matches rawURL, it returns (nil, nil).
func (r *Registry) GetCommitExtras(ctx context.Context, rawURL string, sha string) (*CommitProviderExtras, error) {
	cp := r.matchCommitProvider(rawURL)
	if cp == nil {
		return nil, nil
	}
	return cp.GetCommitExtras(ctx, rawURL, sha)
}

// ListCommits fetches commits from the GitHub REST API for the given repository and ref.
func (g *GitHub) ListCommits(ctx context.Context, rawURL string, ref string, limit int) ([]RemoteCommitItem, error) {
	if g == nil {
		return nil, errors.New("github: provider is nil")
	}
	owner, repo, ok := parseGitHubRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("github: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	cleanRef := strings.TrimSpace(ref)
	if err := security.ValidateRef(cleanRef); err != nil {
		return nil, fmt.Errorf("github: invalid ref: %w", err)
	}

	normLimit := normalizeCommitsLimit(limit)
	baseURL := g.resolvedBaseURL()
	token := g.resolvedToken(ctx)
	client := httpClientOrDefault(g.Client)

	endpoint := fmt.Sprintf(
		"%s/repos/%s/%s/commits?per_page=%d",
		baseURL,
		url.PathEscape(owner),
		url.PathEscape(repo),
		normLimit,
	)
	if cleanRef != "" {
		endpoint += "&sha=" + url.QueryEscape(cleanRef)
	}

	var ghCommits []struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
		Commit  struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
				Date string `json:"date"`
			} `json:"author"`
		} `json:"commit"`
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
		Stats *struct {
			Additions int `json:"additions"`
			Deletions int `json:"deletions"`
		} `json:"stats"`
		Files []struct {
			Filename string `json:"filename"`
		} `json:"files"`
	}

	if err := g.getCommitJSON(ctx, client, endpoint, token, &ghCommits); err != nil {
		return nil, redactProviderErr(err.err)
	}

	items := make([]RemoteCommitItem, 0, len(ghCommits))
	for _, raw := range ghCommits {
		hash := strings.TrimSpace(raw.SHA)
		subject, body := splitCommitMessage(raw.Commit.Message)
		var authorLogin string
		if raw.Author != nil {
			authorLogin = strings.TrimSpace(raw.Author.Login)
		}
		var additions, deletions int
		if raw.Stats != nil {
			additions = raw.Stats.Additions
			deletions = raw.Stats.Deletions
		}
		items = append(items, RemoteCommitItem{
			Hash:         hash,
			ShortHash:    shortCommitHash(hash),
			Subject:      subject,
			Body:         body,
			AuthorName:   strings.TrimSpace(raw.Commit.Author.Name),
			AuthorLogin:  authorLogin,
			AuthorDate:   strings.TrimSpace(raw.Commit.Author.Date),
			CommitURL:    strings.TrimSpace(raw.HTMLURL),
			Additions:    additions,
			Deletions:    deletions,
			FilesChanged: len(raw.Files),
		})
	}

	return items, nil
}

// GetCommitExtras fetches CI check runs, commit statuses, commit comments,
// linked pull requests, and file diff statistics for a commit on GitHub.
func (g *GitHub) GetCommitExtras(ctx context.Context, rawURL string, sha string) (*CommitProviderExtras, error) {
	if g == nil {
		return nil, errors.New("github: provider is nil")
	}
	owner, repo, ok := parseGitHubRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("github: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	cleanSHA, err := validateCommitSHA("github", sha)
	if err != nil {
		return nil, err
	}

	baseURL := g.resolvedBaseURL()
	token := g.resolvedToken(ctx)
	client := httpClientOrDefault(g.Client)
	commitBase := fmt.Sprintf(
		"%s/repos/%s/%s/commits/%s",
		baseURL,
		url.PathEscape(owner),
		url.PathEscape(repo),
		url.PathEscape(cleanSHA),
	)

	var commitResp struct {
		HTMLURL string `json:"html_url"`
		Stats   *struct {
			Additions int `json:"additions"`
			Deletions int `json:"deletions"`
		} `json:"stats"`
		Files []struct {
			Filename  string `json:"filename"`
			Status    string `json:"status"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"files"`
	}

	extras := &CommitProviderExtras{
		OverallCheck: CheckUnknown,
	}

	if httpErr := g.getCommitJSON(ctx, client, commitBase, token, &commitResp); httpErr != nil {
		if httpErr.rateLimit {
			extras.RateLimited = true
			return extras, redactProviderErr(httpErr.err)
		}
		return nil, redactProviderErr(httpErr.err)
	}

	extras.CommitURL = strings.TrimSpace(commitResp.HTMLURL)
	if len(commitResp.Files) > 0 {
		extras.Files = make([]CommitRemoteFile, 0, len(commitResp.Files))
		for _, f := range commitResp.Files {
			extras.Files = append(extras.Files, CommitRemoteFile{
				Path:      strings.TrimSpace(f.Filename),
				Status:    strings.TrimSpace(f.Status),
				Additions: f.Additions,
				Deletions: f.Deletions,
			})
			extras.TotalAdd += f.Additions
			extras.TotalDel += f.Deletions
		}
	}
	if commitResp.Stats != nil {
		extras.TotalAdd = commitResp.Stats.Additions
		extras.TotalDel = commitResp.Stats.Deletions
	}

	checkRunsUnsupported := false
	var checkRunsResp struct {
		CheckRuns []struct {
			Name        string `json:"name"`
			Status      string `json:"status"`
			Conclusion  string `json:"conclusion"`
			HTMLURL     string `json:"html_url"`
			DetailsURL  string `json:"details_url"`
			StartedAt   string `json:"started_at"`
			CompletedAt string `json:"completed_at"`
			App         *struct {
				Name string `json:"name"`
				Slug string `json:"slug"`
			} `json:"app"`
		} `json:"check_runs"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/check-runs", token, &checkRunsResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, &checkRunsUnsupported); handledErr != nil {
			return extras, handledErr
		}
	} else {
		for _, cr := range checkRunsResp.CheckRuns {
			detailsURL := strings.TrimSpace(cr.DetailsURL)
			if detailsURL == "" {
				detailsURL = strings.TrimSpace(cr.HTMLURL)
			}
			var appName string
			if cr.App != nil {
				appName = strings.TrimSpace(cr.App.Name)
				if appName == "" {
					appName = strings.TrimSpace(cr.App.Slug)
				}
			}
			extras.Checks = append(extras.Checks, CommitCheckRun{
				Name:        strings.TrimSpace(cr.Name),
				Status:      strings.TrimSpace(cr.Status),
				Conclusion:  strings.TrimSpace(cr.Conclusion),
				State:       normalizeGitHubCheckRunState(cr.Status, cr.Conclusion),
				DetailsURL:  detailsURL,
				AppName:     appName,
				DurationSec: computeDurationSec(cr.StartedAt, cr.CompletedAt),
			})
		}
	}

	var statusResp struct {
		Statuses []struct {
			Context   string `json:"context"`
			State     string `json:"state"`
			TargetURL string `json:"target_url"`
		} `json:"statuses"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/status", token, &statusResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else {
		for _, st := range statusResp.Statuses {
			normState := normalizeSimpleCheckState(st.State)
			status := strings.ToLower(strings.TrimSpace(st.State))
			conclusion := ""
			if normState != CheckPending {
				conclusion = status
				status = "completed"
			}
			extras.Checks = append(extras.Checks, CommitCheckRun{
				Name:       strings.TrimSpace(st.Context),
				Status:     status,
				Conclusion: conclusion,
				State:      normState,
				DetailsURL: strings.TrimSpace(st.TargetURL),
			})
		}
	}

	if checkRunsUnsupported && len(extras.Checks) == 0 {
		extras.ChecksUnsupported = true
	}
	extras.OverallCheck = combineCheckStates(extras.Checks)

	var commentsResp []struct {
		ID        flexID `json:"id"`
		HTMLURL   string `json:"html_url"`
		Body      string `json:"body"`
		Path      string `json:"path"`
		Line      int    `json:"line"`
		CreatedAt string `json:"created_at"`
		User      *struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/comments", token, &commentsResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else if len(commentsResp) > 0 {
		extras.Comments = make([]CommitComment, 0, len(commentsResp))
		for _, c := range commentsResp {
			var author string
			if c.User != nil {
				author = strings.TrimSpace(c.User.Login)
			}
			extras.Comments = append(extras.Comments, CommitComment{
				ID:        string(c.ID),
				Author:    author,
				Body:      truncateIssueBody(c.Body),
				Path:      strings.TrimSpace(c.Path),
				Line:      c.Line,
				CreatedAt: strings.TrimSpace(c.CreatedAt),
				URL:       strings.TrimSpace(c.HTMLURL),
			})
		}
	}

	var pullsResp []struct {
		Number   int    `json:"number"`
		Title    string `json:"title"`
		State    string `json:"state"`
		MergedAt string `json:"merged_at"`
		HTMLURL  string `json:"html_url"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/pulls", token, &pullsResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else if len(pullsResp) > 0 {
		extras.LinkedPRs = make([]CommitLinkedPR, 0, len(pullsResp))
		for _, pr := range pullsResp {
			state := normalizeReturnedState(pr.State)
			if strings.TrimSpace(pr.MergedAt) != "" {
				state = "merged"
			}
			extras.LinkedPRs = append(extras.LinkedPRs, CommitLinkedPR{
				Number: pr.Number,
				Title:  strings.TrimSpace(pr.Title),
				State:  state,
				URL:    strings.TrimSpace(pr.HTMLURL),
			})
		}
	}

	return extras, nil
}

// ListCommits fetches commits from the GitLab REST API v4 for the given repository and ref.
func (g *GitLab) ListCommits(ctx context.Context, rawURL string, ref string, limit int) ([]RemoteCommitItem, error) {
	if g == nil {
		return nil, errors.New("gitlab: provider is nil")
	}
	fullPath, ok := parseGitLabRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("gitlab: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	cleanRef := strings.TrimSpace(ref)
	if err := security.ValidateRef(cleanRef); err != nil {
		return nil, fmt.Errorf("gitlab: invalid ref: %w", err)
	}

	normLimit := normalizeCommitsLimit(limit)
	baseURL := g.resolvedBaseURL()
	token := g.resolvedToken(ctx)
	client := httpClientOrDefault(g.Client)

	endpoint := fmt.Sprintf(
		"%s/projects/%s/repository/commits?per_page=%d&with_stats=true",
		baseURL,
		url.PathEscape(fullPath),
		normLimit,
	)
	if cleanRef != "" {
		endpoint += "&ref_name=" + url.QueryEscape(cleanRef)
	}

	var glCommits []struct {
		ID           string `json:"id"`
		ShortID      string `json:"short_id"`
		Title        string `json:"title"`
		Message      string `json:"message"`
		AuthorName   string `json:"author_name"`
		AuthoredDate string `json:"authored_date"`
		CreatedAt    string `json:"created_at"`
		WebURL       string `json:"web_url"`
		Stats        *struct {
			Additions int `json:"additions"`
			Deletions int `json:"deletions"`
		} `json:"stats"`
	}

	if err := g.getCommitJSON(ctx, client, endpoint, token, &glCommits); err != nil {
		return nil, redactProviderErr(err.err)
	}

	items := make([]RemoteCommitItem, 0, len(glCommits))
	for _, raw := range glCommits {
		hash := strings.TrimSpace(raw.ID)
		shortHash := strings.TrimSpace(raw.ShortID)
		if shortHash == "" {
			shortHash = shortCommitHash(hash)
		}
		subject, body := splitCommitMessage(raw.Message)
		if subject == "" {
			subject = strings.TrimSpace(raw.Title)
		}
		authorDate := strings.TrimSpace(raw.AuthoredDate)
		if authorDate == "" {
			authorDate = strings.TrimSpace(raw.CreatedAt)
		}
		var additions, deletions int
		if raw.Stats != nil {
			additions = raw.Stats.Additions
			deletions = raw.Stats.Deletions
		}
		items = append(items, RemoteCommitItem{
			Hash:       hash,
			ShortHash:  shortHash,
			Subject:    subject,
			Body:       body,
			AuthorName: strings.TrimSpace(raw.AuthorName),
			AuthorDate: authorDate,
			CommitURL:  strings.TrimSpace(raw.WebURL),
			Additions:  additions,
			Deletions:  deletions,
		})
	}

	return items, nil
}

// GetCommitExtras fetches CI statuses, commit comments, linked merge requests,
// and file diff statistics for a commit on GitLab.
func (g *GitLab) GetCommitExtras(ctx context.Context, rawURL string, sha string) (*CommitProviderExtras, error) {
	if g == nil {
		return nil, errors.New("gitlab: provider is nil")
	}
	fullPath, ok := parseGitLabRepo(rawURL)
	if !ok {
		return nil, fmt.Errorf("gitlab: %w: %q", errNoMatch, security.RedactSecrets(rawURL))
	}

	cleanSHA, err := validateCommitSHA("gitlab", sha)
	if err != nil {
		return nil, err
	}

	baseURL := g.resolvedBaseURL()
	token := g.resolvedToken(ctx)
	client := httpClientOrDefault(g.Client)
	commitBase := fmt.Sprintf(
		"%s/projects/%s/repository/commits/%s",
		baseURL,
		url.PathEscape(fullPath),
		url.PathEscape(cleanSHA),
	)

	var commitResp struct {
		WebURL string `json:"web_url"`
		Stats  *struct {
			Additions int `json:"additions"`
			Deletions int `json:"deletions"`
		} `json:"stats"`
	}

	extras := &CommitProviderExtras{
		OverallCheck: CheckUnknown,
	}

	if httpErr := g.getCommitJSON(ctx, client, commitBase, token, &commitResp); httpErr != nil {
		if httpErr.rateLimit {
			extras.RateLimited = true
			return extras, redactProviderErr(httpErr.err)
		}
		return nil, redactProviderErr(httpErr.err)
	}

	extras.CommitURL = strings.TrimSpace(commitResp.WebURL)
	if commitResp.Stats != nil {
		extras.TotalAdd = commitResp.Stats.Additions
		extras.TotalDel = commitResp.Stats.Deletions
	}

	var diffResp []struct {
		OldPath     string `json:"old_path"`
		NewPath     string `json:"new_path"`
		NewFile     bool   `json:"new_file"`
		RenamedFile bool   `json:"renamed_file"`
		DeletedFile bool   `json:"deleted_file"`
		Diff        string `json:"diff"`
		Additions   int    `json:"additions"`
		Deletions   int    `json:"deletions"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/diff", token, &diffResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else if len(diffResp) > 0 {
		extras.Files = make([]CommitRemoteFile, 0, len(diffResp))
		var sumAdd, sumDel int
		for _, d := range diffResp {
			filePath := strings.TrimSpace(d.NewPath)
			if filePath == "" {
				filePath = strings.TrimSpace(d.OldPath)
			}
			status := "modified"
			switch {
			case d.NewFile:
				status = "added"
			case d.DeletedFile:
				status = "removed"
			case d.RenamedFile:
				status = "renamed"
			}
			add, del := d.Additions, d.Deletions
			if d.Diff != "" {
				add, del = countDiffLineStats(d.Diff)
			}
			sumAdd += add
			sumDel += del
			extras.Files = append(extras.Files, CommitRemoteFile{
				Path:      filePath,
				Status:    status,
				Additions: add,
				Deletions: del,
			})
		}
		if commitResp.Stats == nil {
			extras.TotalAdd = sumAdd
			extras.TotalDel = sumDel
		}
	}

	statusesUnsupported := false
	var statusesResp []struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		TargetURL  string `json:"target_url"`
		StartedAt  string `json:"started_at"`
		FinishedAt string `json:"finished_at"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/statuses", token, &statusesResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, &statusesUnsupported); handledErr != nil {
			return extras, handledErr
		}
	} else if len(statusesResp) > 0 {
		extras.Checks = make([]CommitCheckRun, 0, len(statusesResp))
		for _, st := range statusesResp {
			normState := normalizeSimpleCheckState(st.Status)
			rawStatus := strings.TrimSpace(st.Status)
			conclusion := ""
			if normState != CheckPending {
				conclusion = strings.ToLower(rawStatus)
			}
			extras.Checks = append(extras.Checks, CommitCheckRun{
				Name:        strings.TrimSpace(st.Name),
				Status:      rawStatus,
				Conclusion:  conclusion,
				State:       normState,
				DetailsURL:  strings.TrimSpace(st.TargetURL),
				DurationSec: computeDurationSec(st.StartedAt, st.FinishedAt),
			})
		}
	}
	if statusesUnsupported && len(extras.Checks) == 0 {
		extras.ChecksUnsupported = true
	}
	extras.OverallCheck = combineCheckStates(extras.Checks)

	var commentsResp []struct {
		ID        flexID `json:"id"`
		Note      string `json:"note"`
		Path      string `json:"path"`
		Line      int    `json:"line"`
		CreatedAt string `json:"created_at"`
		WebURL    string `json:"web_url"`
		Author    *struct {
			Username string `json:"username"`
			Name     string `json:"name"`
		} `json:"author"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/comments", token, &commentsResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else if len(commentsResp) > 0 {
		extras.Comments = make([]CommitComment, 0, len(commentsResp))
		for _, c := range commentsResp {
			var author string
			if c.Author != nil {
				author = strings.TrimSpace(c.Author.Username)
				if author == "" {
					author = strings.TrimSpace(c.Author.Name)
				}
			}
			extras.Comments = append(extras.Comments, CommitComment{
				ID:        string(c.ID),
				Author:    author,
				Body:      truncateIssueBody(c.Note),
				Path:      strings.TrimSpace(c.Path),
				Line:      c.Line,
				CreatedAt: strings.TrimSpace(c.CreatedAt),
				URL:       strings.TrimSpace(c.WebURL),
			})
		}
	}

	var mrsResp []struct {
		IID    int    `json:"iid"`
		Title  string `json:"title"`
		State  string `json:"state"`
		WebURL string `json:"web_url"`
	}
	if httpErr := g.getCommitJSON(ctx, client, commitBase+"/merge_requests", token, &mrsResp); httpErr != nil {
		if handledErr := handleOptionalEndpointErr(extras, httpErr, nil); handledErr != nil {
			return extras, handledErr
		}
	} else if len(mrsResp) > 0 {
		extras.LinkedPRs = make([]CommitLinkedPR, 0, len(mrsResp))
		for _, mr := range mrsResp {
			extras.LinkedPRs = append(extras.LinkedPRs, CommitLinkedPR{
				Number: mr.IID,
				Title:  strings.TrimSpace(mr.Title),
				State:  normalizeReturnedState(mr.State),
				URL:    strings.TrimSpace(mr.WebURL),
			})
		}
	}

	return extras, nil
}

type providerHTTPError struct {
	statusCode int
	rateLimit  bool
	err        error
}

func (g *GitHub) resolvedBaseURL() string {
	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		return defaultGitHubBaseURL
	}
	return baseURL
}

func (g *GitHub) resolvedToken(ctx context.Context) string {
	if g.TokenFn == nil {
		return ""
	}
	return strings.TrimSpace(g.TokenFn(ctx, "github.com"))
}

func (g *GitHub) getCommitJSON(ctx context.Context, client *http.Client, endpoint, token string, dst any) *providerHTTPError {
	headers := map[string]string{
		"Accept":     "application/vnd.github+json",
		"User-Agent": defaultUserAgent,
	}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	return fetchProviderJSON(ctx, client, "github", endpoint, headers, dst)
}

func (g *GitLab) resolvedBaseURL() string {
	baseURL := strings.TrimRight(strings.TrimSpace(g.BaseURL), "/")
	if baseURL == "" {
		return defaultGitLabBaseURL
	}
	return baseURL
}

func (g *GitLab) resolvedToken(ctx context.Context) string {
	if g.TokenFn == nil {
		return ""
	}
	return strings.TrimSpace(g.TokenFn(ctx, "gitlab.com"))
}

func (g *GitLab) getCommitJSON(ctx context.Context, client *http.Client, endpoint, token string, dst any) *providerHTTPError {
	headers := map[string]string{
		"Accept":     "application/json",
		"User-Agent": defaultUserAgent,
	}
	if token != "" {
		headers["PRIVATE-TOKEN"] = token
	}
	return fetchProviderJSON(ctx, client, "gitlab", endpoint, headers, dst)
}

func fetchProviderJSON(ctx context.Context, client *http.Client, providerName, endpoint string, headers map[string]string, dst any) *providerHTTPError {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return &providerHTTPError{err: fmt.Errorf("%s: build request: %w", providerName, err)}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return &providerHTTPError{err: fmt.Errorf("%s: request failed: %w", providerName, err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		sErr := statusError(providerName, resp.StatusCode, bytes.NewReader(bodyBytes))
		return &providerHTTPError{
			statusCode: resp.StatusCode,
			rateLimit:  isRateLimitedResponse(resp, sErr.Error()),
			err:        sErr,
		}
	}

	if err := decodeBoundedJSON(resp.Body, dst); err != nil {
		return &providerHTTPError{
			statusCode: resp.StatusCode,
			err:        fmt.Errorf("%s: %w", providerName, err),
		}
	}
	return nil
}

func isRateLimitedResponse(resp *http.Response, errMsg string) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	if strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" ||
		strings.TrimSpace(resp.Header.Get("RateLimit-Remaining")) == "0" ||
		strings.TrimSpace(resp.Header.Get("Retry-After")) != "" {
		return true
	}
	return strings.Contains(strings.ToLower(errMsg), "rate limit")
}

func handleOptionalEndpointErr(extras *CommitProviderExtras, httpErr *providerHTTPError, unsupportedFlag *bool) error {
	if httpErr == nil {
		return nil
	}
	if httpErr.rateLimit {
		extras.RateLimited = true
		return redactProviderErr(httpErr.err)
	}
	if httpErr.statusCode == http.StatusNotFound || httpErr.statusCode == http.StatusForbidden {
		if unsupportedFlag != nil {
			*unsupportedFlag = true
		}
		return nil
	}
	return redactProviderErr(httpErr.err)
}

func validateCommitSHA(providerName, sha string) (string, error) {
	cleanSHA := strings.TrimSpace(sha)
	if cleanSHA == "" {
		return "", fmt.Errorf("%s: commit sha must not be empty", providerName)
	}
	if err := security.ValidateRef(cleanSHA); err != nil {
		return "", fmt.Errorf("%s: invalid commit sha: %w", providerName, err)
	}
	return cleanSHA, nil
}

func normalizeCommitsLimit(limit int) int {
	if limit <= 0 {
		return defaultCommitsLimit
	}
	if limit > maxCommitsLimit {
		return maxCommitsLimit
	}
	return limit
}

func shortCommitHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func splitCommitMessage(msg string) (subject, body string) {
	normalized := strings.ReplaceAll(msg, "\r\n", "\n")
	first, rest, hasRest := strings.Cut(normalized, "\n")
	subject = strings.TrimSpace(first)
	if hasRest {
		body = truncateIssueBody(rest)
	}
	return subject, body
}

func normalizeGitHubCheckRunState(status, conclusion string) CheckState {
	st := strings.ToLower(strings.TrimSpace(status))
	conc := strings.ToLower(strings.TrimSpace(conclusion))
	if conc == "" {
		switch st {
		case "queued", "in_progress", "waiting", "pending", "requested":
			return CheckPending
		default:
			return CheckUnknown
		}
	}
	return normalizeSimpleCheckState(conc)
}

func normalizeSimpleCheckState(raw string) CheckState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "success", "passed":
		return CheckSuccess
	case "failure", "failed", "error", "timed_out", "cancelled", "canceled", "action_required", "startup_failure":
		return CheckFailure
	case "pending", "queued", "in_progress", "running", "created", "waiting", "waiting_for_resource", "preparing", "requested":
		return CheckPending
	case "neutral", "skipped", "manual", "stale":
		return CheckNeutral
	default:
		return CheckUnknown
	}
}

func combineCheckStates(checks []CommitCheckRun) CheckState {
	if len(checks) == 0 {
		return CheckUnknown
	}
	hasPending := false
	hasSuccess := false
	hasNeutral := false
	for _, c := range checks {
		switch c.State {
		case CheckFailure:
			return CheckFailure
		case CheckPending:
			hasPending = true
		case CheckSuccess:
			hasSuccess = true
		case CheckNeutral:
			hasNeutral = true
		}
	}
	if hasPending {
		return CheckPending
	}
	if hasSuccess {
		return CheckSuccess
	}
	if hasNeutral {
		return CheckNeutral
	}
	return CheckUnknown
}

func computeDurationSec(startRaw, endRaw string) int {
	start, ok1 := parseIssueTimestamp(startRaw)
	end, ok2 := parseIssueTimestamp(endRaw)
	if !ok1 || !ok2 || !end.After(start) {
		return 0
	}
	return int(end.Sub(start).Seconds())
}

func countDiffLineStats(diff string) (add, del int) {
	inHunk := false
	for _, line := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			continue
		}
		if !inHunk && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")) {
			continue
		}
		if strings.HasPrefix(line, "+") {
			add++
		} else if strings.HasPrefix(line, "-") {
			del++
		}
	}
	return add, del
}

// flexID unmarshals either a JSON number or a JSON string into a string ID.
type flexID string

func (f *flexID) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = flexID(strings.TrimSpace(s))
		return nil
	}
	*f = flexID(trimmed)
	return nil
}
