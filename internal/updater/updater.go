// Package updater implements secure release checking and self-updating for
// standalone and AppImage installations using Go standard library primitives.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

// DefaultRepo is the default GitHub repository slug for release checks.
const DefaultRepo = "SeeHy-Labs/seegit"

const (
	defaultBaseURL    = "https://api.github.com"
	defaultBinName    = "seegit"
	defaultUserAgent  = "seegit"
	defaultTimeout    = 30 * time.Second
	probeTimeout      = 2 * time.Second
	maxReleaseBytes   = 4 << 20   // 4 MiB cap for GitHub releases JSON
	maxChecksumsBytes = 1 << 20   // 1 MiB cap for checksums.txt
	maxAssetBytes     = 100 << 20 // 100 MiB cap for downloaded/extracted release asset
	maxTarStreamBytes = 256 << 20 // 256 MiB cap for total decompressed tar stream
	maxErrorBodyBytes = 4096
)

var (
	// ErrManagedInstall indicates self-update is disabled because the binary is
	// managed by an external package manager (Homebrew, APT, DNF/RPM, APK, Scoop, Winget).
	ErrManagedInstall = errors.New("self-update is disabled for package-manager installations")

	// ErrChecksumMismatch indicates the downloaded release asset did not match
	// its expected SHA-256 checksum.
	ErrChecksumMismatch = errors.New("release asset checksum mismatch")

	// ErrChecksumNotFound indicates checksums.txt or the asset's entry is missing.
	ErrChecksumNotFound = errors.New("checksum entry not found for release asset")

	// ErrAssetNotFound indicates no release asset matched the current platform.
	ErrAssetNotFound = errors.New("no matching release asset for current platform")

	// ErrInsecureURL indicates a non-HTTPS URL (or cross-scheme downgrade) was rejected.
	ErrInsecureURL = errors.New("insecure non-HTTPS URL rejected")

	// ErrNoRelease indicates no published release was found for the repository.
	ErrNoRelease = errors.New("no published release found")
)

// InstallMethod identifies how the running binary was installed.
type InstallMethod string

const (
	InstallStandalone InstallMethod = "standalone"
	InstallAppImage   InstallMethod = "appimage"
	InstallHomebrew   InstallMethod = "homebrew"
	InstallDeb        InstallMethod = "deb"
	InstallRPM        InstallMethod = "rpm"
	InstallAPK        InstallMethod = "apk"
	InstallScoop      InstallMethod = "scoop"
	InstallWinget     InstallMethod = "winget"
)

// ReleaseInfo describes the latest release status and update actionability.
type ReleaseInfo struct {
	CurrentVersion  string        `json:"current_version"`
	LatestVersion   string        `json:"latest_version"`
	UpdateAvailable bool          `json:"update_available"`
	ReleaseURL      string        `json:"release_url"`
	ReleaseNotes    string        `json:"release_notes,omitempty"`
	AssetName       string        `json:"asset_name,omitempty"`
	AssetURL        string        `json:"asset_url,omitempty"`
	ChecksumURL     string        `json:"checksum_url,omitempty"`
	PublishedAt     string        `json:"published_at,omitempty"`
	InstallMethod   InstallMethod `json:"install_method"`
	SelfUpdatable   bool          `json:"self_updatable"`
	UpgradeHint     string        `json:"upgrade_hint,omitempty"`
}

// Service checks for newer releases and applies verified binary updates.
type Service interface {
	Check(ctx context.Context, currentVersion string) (*ReleaseInfo, error)
	Apply(ctx context.Context, info *ReleaseInfo) error
	InstallMethod() InstallMethod
}

// Client implements Service backed by the GitHub Releases REST API.
type Client struct {
	BaseURL                string
	Repo                   string
	BinName                string
	GOOS                   string
	GOARCH                 string
	HTTPClient             *http.Client
	TokenFn                func(ctx context.Context, host string) string
	ExecPath               string
	Getenv                 func(string) string
	LookPath               func(string) (string, error)
	AllowInsecureLocalhost bool

	probeFn probeFunc
}

var _ Service = (*Client)(nil)

// Check queries GitHub Releases for the latest release and returns update metadata.
func (c *Client) Check(ctx context.Context, currentVersion string) (*ReleaseInfo, error) {
	baseURL := c.baseURL()
	owner, repo, err := splitRepo(c.repo())
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", baseURL, url.PathEscape(owner), url.PathEscape(repo))
	if err := validateURL(endpoint, c.AllowInsecureLocalhost); err != nil {
		return nil, err
	}

	token := c.resolveToken(ctx, baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("check release: build request: %s", security.RedactSecrets(err.Error()))
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.effectiveHTTPClient().Do(req)
	if err != nil {
		return nil, wrapHTTPError("check release", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s/%s", ErrNoRelease, owner, repo)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError("check release", resp.StatusCode, resp.Body)
	}

	data, err := readBounded(resp.Body, maxReleaseBytes)
	if err != nil {
		return nil, fmt.Errorf("check release: %w", err)
	}

	var rel githubRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, fmt.Errorf("check release: decode response JSON: %w", err)
	}

	latestVersion := strings.TrimSpace(rel.TagName)
	if latestVersion == "" {
		return nil, fmt.Errorf("%w: missing tag_name", ErrNoRelease)
	}

	method := c.InstallMethod()
	bin := c.binName()
	assetName, assetURL, checksumURL := matchAssets(
		rel.Assets,
		bin,
		latestVersion,
		method,
		c.goos(),
		c.goarch(),
		token,
		baseURL,
	)

	return &ReleaseInfo{
		CurrentVersion:  currentVersion,
		LatestVersion:   latestVersion,
		UpdateAvailable: CompareVersions(currentVersion, latestVersion) < 0,
		ReleaseURL:      strings.TrimSpace(rel.HTMLURL),
		ReleaseNotes:    strings.TrimSpace(rel.Body),
		AssetName:       assetName,
		AssetURL:        assetURL,
		ChecksumURL:     checksumURL,
		PublishedAt:     strings.TrimSpace(rel.PublishedAt),
		InstallMethod:   method,
		SelfUpdatable:   isSelfUpdatable(method),
		UpgradeHint:     upgradeHint(method, bin),
	}, nil
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	Body        string        `json:"body"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	URL                string `json:"url"`
}

func (c *Client) baseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		return defaultBaseURL
	}
	return b
}

func (c *Client) repo() string {
	r := strings.Trim(strings.TrimSpace(c.Repo), "/")
	if r == "" {
		return DefaultRepo
	}
	return r
}

func (c *Client) binName() string {
	b := strings.TrimSpace(c.BinName)
	if b == "" {
		return defaultBinName
	}
	return b
}

func (c *Client) goos() string {
	g := strings.TrimSpace(c.GOOS)
	if g == "" {
		return runtime.GOOS
	}
	return g
}

func (c *Client) goarch() string {
	a := strings.TrimSpace(c.GOARCH)
	if a == "" {
		return runtime.GOARCH
	}
	return a
}

func (c *Client) resolveToken(ctx context.Context, baseURL string) string {
	if c.TokenFn == nil {
		return ""
	}
	return strings.TrimSpace(c.TokenFn(ctx, tokenHostForBase(baseURL)))
}

func (c *Client) effectiveHTTPClient() *http.Client {
	var cli http.Client
	if c.HTTPClient != nil {
		cli = *c.HTTPClient
	} else {
		cli.Timeout = defaultTimeout
	}

	origCheck := cli.CheckRedirect
	allowLocal := c.AllowInsecureLocalhost
	cli.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := validateURL(req.URL.String(), allowLocal); err != nil {
			return err
		}
		for _, prev := range via {
			if strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("%w: cross-scheme redirect from %s to %s refused", ErrInsecureURL, prev.URL.Scheme, req.URL.Scheme)
			}
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cli
}

func splitRepo(repo string) (owner, name string, err error) {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid repository %q: expected owner/repo", repo)
	}
	owner, name = parts[0], parts[1]
	if !isSafeRepoSegment(owner) || !isSafeRepoSegment(name) {
		return "", "", fmt.Errorf("invalid repository %q", repo)
	}
	return owner, name, nil
}

func isSafeRepoSegment(seg string) bool {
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

func validateURL(raw string, allowInsecureLocalhost bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%w: empty URL", ErrInsecureURL)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("%w: URL contains control or whitespace character", ErrInsecureURL)
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: invalid URL: %v", ErrInsecureURL, err)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: URL missing host: %s", ErrInsecureURL, security.RedactSecrets(trimmed))
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowInsecureLocalhost && isLoopbackHost(host) {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrInsecureURL, security.RedactSecrets(trimmed))
	default:
		return fmt.Errorf("%w: unsupported scheme %q", ErrInsecureURL, u.Scheme)
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func tokenHostForBase(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "github.com"
	}
	h := strings.ToLower(u.Hostname())
	if h == "" || h == "api.github.com" || h == "github.com" || isLoopbackHost(h) {
		return "github.com"
	}
	return h
}

func sameOriginHost(rawURL, baseURL string) bool {
	u1, err1 := url.Parse(rawURL)
	u2, err2 := url.Parse(baseURL)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(u1.Scheme, u2.Scheme) && strings.EqualFold(u1.Host, u2.Host)
}

func wrapHTTPError(prefix string, err error) error {
	if errors.Is(err, ErrInsecureURL) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return fmt.Errorf("%s: %s", prefix, security.RedactSecrets(err.Error()))
}

func statusError(prefix string, statusCode int, body io.Reader) error {
	snippet := readErrorSnippet(body)
	if snippet != "" {
		return fmt.Errorf("%s: HTTP %d: %s", prefix, statusCode, snippet)
	}
	return fmt.Errorf("%s: HTTP %d", prefix, statusCode)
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

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded maximum allowed size (%d bytes)", limit)
	}
	return data, nil
}

func matchAssets(
	assets []githubAsset,
	bin, version string,
	method InstallMethod,
	goos, goarch, token, baseURL string,
) (assetName, assetURL, checksumURL string) {
	for _, a := range assets {
		if strings.EqualFold(strings.TrimSpace(a.Name), "checksums.txt") {
			if u := pickAssetURL(a, token, baseURL); u != "" {
				checksumURL = u
				break
			}
		}
	}

	candidates := candidateAssetNames(bin, version, method, goos, goarch)
	for _, cand := range candidates {
		for _, a := range assets {
			name := strings.TrimSpace(a.Name)
			if strings.EqualFold(name, cand) {
				if u := pickAssetURL(a, token, baseURL); u != "" {
					return name, u, checksumURL
				}
			}
		}
	}

	return "", "", checksumURL
}

func pickAssetURL(a githubAsset, token, baseURL string) string {
	browser := strings.TrimSpace(a.BrowserDownloadURL)
	api := strings.TrimSpace(a.URL)
	if token != "" && api != "" && (browser == "" || sameOriginHost(api, baseURL)) {
		return api
	}
	if browser != "" {
		return browser
	}
	return api
}

func candidateAssetNames(bin, version string, method InstallMethod, goos, goarch string) []string {
	goos = strings.ToLower(strings.TrimSpace(goos))
	goarch = strings.ToLower(strings.TrimSpace(goarch))

	verNoV := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	var versions []string
	if verNoV != "" {
		versions = []string{verNoV, "v" + verNoV}
	}

	if method == InstallAppImage {
		arches := appImageArchAliases(goarch)
		var out []string
		for _, arch := range arches {
			for _, v := range versions {
				out = append(out, fmt.Sprintf("%s_%s_linux_%s.AppImage", bin, v, arch))
			}
		}
		for _, arch := range arches {
			out = append(out, fmt.Sprintf("%s_linux_%s.AppImage", bin, arch))
		}
		return out
	}

	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	var out []string
	for _, v := range versions {
		out = append(out, fmt.Sprintf("%s_%s_%s_%s%s", bin, v, goos, goarch, ext))
	}
	out = append(out, fmt.Sprintf("%s_%s_%s%s", bin, goos, goarch, ext))
	return out
}

func appImageArchAliases(goarch string) []string {
	switch goarch {
	case "amd64":
		return []string{"amd64", "x86_64"}
	case "arm64":
		return []string{"arm64", "aarch64"}
	default:
		return []string{goarch}
	}
}
