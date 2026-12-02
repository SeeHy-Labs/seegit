// Package providers implements optional REST metadata providers (GitHub and
// GitLab) for enriching repository browsing with descriptions, default branches,
// and blob sizes without downloading Git blob contents.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/engine"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	// maxResponseBytes caps provider API response reads to prevent excessive memory use
	// when handling untrusted remote JSON payloads.
	maxResponseBytes int64 = 16 << 20 // 16 MiB

	// maxErrorBodyBytes caps error body reads for diagnostic messages.
	maxErrorBodyBytes int64 = 4096

	// defaultUserAgent identifies SeeGit to provider REST APIs.
	defaultUserAgent = "seegit"

	// defaultHTTPTimeout is used when a provider has no custom HTTP client.
	defaultHTTPTimeout = 15 * time.Second
)

// RepoMeta holds optional metadata fetched from a hosting provider's REST API.
type RepoMeta struct {
	Host          string           // "github.com" or "gitlab.com"
	FullName      string           // "owner/repo" or "group/sub/repo"
	Description   string           // repository description
	DefaultBranch string           // default branch name
	Refs          []string         // known refs (e.g. default branch)
	FileSizes     map[string]int64 // optional repo-relative path -> byte size
	Truncated     bool             // true if provider tree API response was truncated
}

// Provider fetches optional repository metadata from a specific Git host.
type Provider interface {
	Name() string
	Match(rawURL string) bool
	Meta(ctx context.Context, src engine.Source) (*RepoMeta, error)
}

// TokenFunc returns an optional API token for the given host (e.g. "github.com").
// Returning an empty string performs an unauthenticated request.
type TokenFunc func(ctx context.Context, host string) string

// Registry dispatches metadata requests to the first matching Provider.
type Registry struct {
	providers []Provider
}

// NewRegistry builds a Registry from the provided providers in priority order.
func NewRegistry(providers ...Provider) *Registry {
	out := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			out = append(out, p)
		}
	}
	return &Registry{providers: out}
}

// NewDefaultRegistry returns a Registry preconfigured with GitHub and GitLab providers.
func NewDefaultRegistry(httpClient *http.Client, tokenFn TokenFunc) *Registry {
	return NewRegistry(
		&GitHub{Client: httpClient, TokenFn: tokenFn},
		&GitLab{Client: httpClient, TokenFn: tokenFn},
	)
}

// Match returns the first Provider matching rawURL, or nil if none match.
func (r *Registry) Match(rawURL string) Provider {
	if r == nil {
		return nil
	}
	for _, p := range r.providers {
		if p.Match(rawURL) {
			return p
		}
	}
	return nil
}

// Meta fetches repository metadata using the first matching provider.
// If no provider matches src.URL, it returns (nil, nil).
func (r *Registry) Meta(ctx context.Context, src engine.Source) (*RepoMeta, error) {
	p := r.Match(src.URL)
	if p == nil {
		return nil, nil
	}
	return p.Meta(ctx, src)
}

func httpClientOrDefault(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: defaultHTTPTimeout}
}

func decodeBoundedJSON(r io.Reader, dst any) error {
	limited := io.LimitReader(r, maxResponseBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}
	if int64(len(data)) > maxResponseBytes {
		return fmt.Errorf("provider response exceeded maximum allowed size (%d bytes)", maxResponseBytes)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode provider JSON: %w", err)
	}
	return nil
}

func readErrorSnippet(r io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	if err != nil || len(data) == 0 {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(data, &payload) == nil {
		if msg := strings.TrimSpace(payload.Message); msg != "" {
			return security.RedactSecrets(msg)
		}
		if msg := strings.TrimSpace(payload.Error); msg != "" {
			return security.RedactSecrets(msg)
		}
	}
	return security.RedactSecrets(strings.TrimSpace(string(data)))
}

func statusError(providerName string, statusCode int, body io.Reader) error {
	snippet := readErrorSnippet(body)
	if snippet != "" {
		return fmt.Errorf("%s API returned HTTP %d: %s", providerName, statusCode, snippet)
	}
	return fmt.Errorf("%s API returned HTTP %d", providerName, statusCode)
}

func isValidPathSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "-") {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func hasControlOrWhitespace(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// errNoMatch is used internally when Meta is called with a non-matching URL.
var errNoMatch = errors.New("URL does not match provider")
