// Package updater implements secure release checking and self-updating for
// standalone and AppImage installations using Go standard library primitives.
package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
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
	// managed by an external package manager (Homebrew, APT, DNF/RPM, Scoop, Winget).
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

type probeFunc func(ctx context.Context, bin string, args ...string) bool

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

// InstallMethod returns the detected installation method for the configured executable.
func (c *Client) InstallMethod() InstallMethod {
	execPath := strings.TrimSpace(c.ExecPath)
	if execPath == "" {
		if exe, err := os.Executable(); err == nil {
			execPath = exe
		}
	}
	return detectInstallMethodWithProbe(execPath, c.Getenv, c.LookPath, c.probeFn)
}

// DetectInstallMethod classifies how execPath was installed based on environment
// variables, path conventions, and system package ownership probes.
func DetectInstallMethod(execPath string, getenv func(string) string, lookPath func(string) (string, error)) InstallMethod {
	return detectInstallMethodWithProbe(execPath, getenv, lookPath, nil)
}

func detectInstallMethodWithProbe(
	execPath string,
	getenv func(string) string,
	lookPath func(string) (string, error),
	probe probeFunc,
) InstallMethod {
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if probe == nil {
		probe = runPackageProbe
	}

	if strings.TrimSpace(getenv("APPIMAGE")) != "" {
		return InstallAppImage
	}

	candidates := pathCandidates(execPath)
	for _, p := range candidates {
		norm := normalizeSlashLower(p)
		switch {
		case strings.Contains(norm, "/cellar/") || strings.Contains(norm, "/homebrew/") || strings.Contains(norm, "/linuxbrew/"):
			return InstallHomebrew
		case strings.Contains(norm, "/scoop/apps/"):
			return InstallScoop
		case strings.Contains(norm, "/winget/packages/"):
			return InstallWinget
		}
	}

	for _, p := range candidates {
		norm := normalizeSlashLower(p)
		if !strings.HasPrefix(norm, "/usr/bin/") {
			continue
		}
		if dpkgPath, err := lookPath("dpkg"); err == nil && strings.TrimSpace(dpkgPath) != "" {
			if probe(context.Background(), dpkgPath, "-S", p) {
				return InstallDeb
			}
		}
		if rpmPath, err := lookPath("rpm"); err == nil && strings.TrimSpace(rpmPath) != "" {
			if probe(context.Background(), rpmPath, "-qf", p) {
				return InstallRPM
			}
		}
	}

	return InstallStandalone
}

func pathCandidates(execPath string) []string {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" {
		return nil
	}
	candidates := []string{trimmed}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil && resolved != "" && resolved != trimmed {
		candidates = append(candidates, resolved)
	}
	return candidates
}

func normalizeSlashLower(p string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
}

func runPackageProbe(ctx context.Context, bin string, args ...string) bool {
	if strings.TrimSpace(bin) == "" {
		return false
	}
	tctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

// CompareVersions compares two version strings according to SemVer 2.0.0 rules.
// It returns -1 if current < latest, 0 if equal, and 1 if current > latest.
// Empty strings and "dev" are treated as older than any valid release version.
func CompareVersions(current, latest string) int {
	curTrim := strings.TrimSpace(current)
	latTrim := strings.TrimSpace(latest)

	curDev := isDevVersion(curTrim)
	latDev := isDevVersion(latTrim)
	if curDev && latDev {
		return 0
	}

	cv, curOK := parseSemver(curTrim)
	lv, latOK := parseSemver(latTrim)

	if curDev {
		if latOK {
			return -1
		}
		return 0
	}
	if latDev {
		if curOK {
			return 1
		}
		return 0
	}
	if !curOK || !latOK {
		return 0
	}

	if cv.major != lv.major {
		return cmpUint64(cv.major, lv.major)
	}
	if cv.minor != lv.minor {
		return cmpUint64(cv.minor, lv.minor)
	}
	if cv.patch != lv.patch {
		return cmpUint64(cv.patch, lv.patch)
	}

	if cv.pre == "" && lv.pre == "" {
		return 0
	}
	if cv.pre == "" {
		return 1
	}
	if lv.pre == "" {
		return -1
	}
	return comparePreRelease(cv.pre, lv.pre)
}

type semver struct {
	major uint64
	minor uint64
	patch uint64
	pre   string
}

func isDevVersion(s string) bool {
	return s == "" || strings.EqualFold(s, "dev")
}

func parseSemver(s string) (semver, bool) {
	if s == "" {
		return semver{}, false
	}
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return semver{}, false
	}

	// Strip build metadata (+...).
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}

	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
		if pre == "" {
			return semver{}, false
		}
	}

	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, false
	}

	var nums [3]uint64
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return semver{}, false
		}
		nums[i] = n
	}

	return semver{
		major: nums[0],
		minor: nums[1],
		patch: nums[2],
		pre:   pre,
	}, true
}

func comparePreRelease(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	n := len(aParts)
	if len(bParts) < n {
		n = len(bParts)
	}
	for i := 0; i < n; i++ {
		ap, bp := aParts[i], bParts[i]
		if ap == bp {
			continue
		}
		aNum, aIsNum := parseDigits(ap)
		bNum, bIsNum := parseDigits(bp)
		switch {
		case aIsNum && bIsNum:
			return cmpUint64(aNum, bNum)
		case aIsNum && !bIsNum:
			return -1
		case !aIsNum && bIsNum:
			return 1
		default:
			if ap < bp {
				return -1
			}
			return 1
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

func parseDigits(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func cmpUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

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

// Apply downloads, SHA-256 verifies, extracts, and atomically replaces the
// target binary using the release information from Check.
func (c *Client) Apply(ctx context.Context, info *ReleaseInfo) error {
	if info == nil {
		return errors.New("release info must not be nil")
	}
	if !info.SelfUpdatable || (info.InstallMethod != "" && !isSelfUpdatable(info.InstallMethod)) {
		return ErrManagedInstall
	}
	if strings.TrimSpace(info.AssetName) == "" || strings.TrimSpace(info.AssetURL) == "" {
		return ErrAssetNotFound
	}
	if strings.TrimSpace(info.ChecksumURL) == "" {
		return ErrChecksumNotFound
	}
	if err := validateURL(info.AssetURL, c.AllowInsecureLocalhost); err != nil {
		return err
	}
	if err := validateURL(info.ChecksumURL, c.AllowInsecureLocalhost); err != nil {
		return err
	}

	baseURL := c.baseURL()
	token := c.resolveToken(ctx, baseURL)
	client := c.effectiveHTTPClient()

	checksumsData, err := c.fetchChecksums(ctx, client, info.ChecksumURL, token, baseURL)
	if err != nil {
		return err
	}
	expectedSum, err := lookupChecksum(checksumsData, info.AssetName)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "seegit-update-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	_ = os.Chmod(tmpDir, 0o700)

	assetPath := filepath.Join(tmpDir, "asset.download")
	actualSum, err := c.downloadToFile(ctx, client, info.AssetURL, token, baseURL, assetPath)
	if err != nil {
		return err
	}
	if !hmac.Equal(actualSum, expectedSum) {
		return fmt.Errorf("%w: got %x, want %x", ErrChecksumMismatch, actualSum, expectedSum)
	}

	targetPath, err := resolveTargetPath(c.ExecPath, info.InstallMethod, c.Getenv)
	if err != nil {
		return err
	}

	stagedPath, err := stageBinary(assetPath, info.AssetName, c.binName(), info.InstallMethod, filepath.Dir(targetPath))
	if err != nil {
		return err
	}
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	if err := atomicReplaceBinary(stagedPath, targetPath); err != nil {
		return err
	}
	cleanupStaged = false
	return nil
}

// CleanupOldBinary removes any leftover "<execPath>.old" backup file created
// during an earlier update (for example when Windows locked a running binary).
func CleanupOldBinary(execPath string) error {
	target := strings.TrimSpace(execPath)
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		target = exe
	}

	var firstErr error
	for _, p := range pathCandidates(target) {
		if err := os.Remove(p + ".old"); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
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

func (c *Client) fetchChecksums(ctx context.Context, client *http.Client, checksumURL, token, baseURL string) ([]byte, error) {
	req, err := newDownloadRequest(ctx, checksumURL, token, baseURL)
	if err != nil {
		return nil, fmt.Errorf("download checksums: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, wrapHTTPError("download checksums", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError("download checksums", resp.StatusCode, resp.Body)
	}
	data, err := readBounded(resp.Body, maxChecksumsBytes)
	if err != nil {
		return nil, fmt.Errorf("download checksums: %w", err)
	}
	return data, nil
}

func (c *Client) downloadToFile(ctx context.Context, client *http.Client, assetURL, token, baseURL, dstPath string) ([]byte, error) {
	req, err := newDownloadRequest(ctx, assetURL, token, baseURL)
	if err != nil {
		return nil, fmt.Errorf("download asset: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, wrapHTTPError("download asset", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError("download asset", resp.StatusCode, resp.Body)
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create temp download file: %w", err)
	}
	defer f.Close()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxAssetBytes+1)
	n, err := io.Copy(f, io.TeeReader(limited, hasher))
	if err != nil {
		return nil, fmt.Errorf("download asset: %w", err)
	}
	if n > maxAssetBytes {
		return nil, fmt.Errorf("download asset: response exceeded maximum allowed size (%d bytes)", maxAssetBytes)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close temp download file: %w", err)
	}
	return hasher.Sum(nil), nil
}

func newDownloadRequest(ctx context.Context, targetURL, token, baseURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %s", security.RedactSecrets(err.Error()))
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" && sameOriginHost(targetURL, baseURL) {
		req.Header.Set("Accept", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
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

func isSelfUpdatable(method InstallMethod) bool {
	return method == InstallStandalone || method == InstallAppImage
}

func upgradeHint(method InstallMethod, bin string) string {
	switch method {
	case InstallHomebrew:
		return "brew upgrade " + bin
	case InstallDeb:
		return fmt.Sprintf("sudo apt update && sudo apt install --only-upgrade %s", bin)
	case InstallRPM:
		return "sudo dnf upgrade " + bin
	case InstallScoop:
		return "scoop update " + bin
	case InstallWinget:
		return "winget upgrade SeeHy." + bin
	default:
		return ""
	}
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

func lookupChecksum(data []byte, assetName string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sep := strings.IndexAny(line, " \t")
		if sep <= 0 {
			continue
		}
		hashHex := line[:sep]
		if len(hashHex) != 64 {
			continue
		}
		digest, err := hex.DecodeString(hashHex)
		if err != nil || len(digest) != sha256.Size {
			continue
		}

		filePart := strings.TrimLeft(line[sep:], " \t")
		filePart = strings.TrimPrefix(filePart, "*")
		filePart = strings.TrimPrefix(filePart, "./")
		if filePart == assetName {
			return digest, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse checksums: %w", err)
	}
	return nil, fmt.Errorf("%w: %s", ErrChecksumNotFound, assetName)
}

func resolveTargetPath(execPath string, method InstallMethod, getenv func(string) string) (string, error) {
	target := strings.TrimSpace(execPath)
	if target == "" && method == InstallAppImage {
		if getenv == nil {
			getenv = os.Getenv
		}
		if appImage := strings.TrimSpace(getenv("APPIMAGE")); appImage != "" {
			target = appImage
		}
	}
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve executable path: %w", err)
		}
		target = exe
	}
	if resolved, err := filepath.EvalSymlinks(target); err == nil && resolved != "" {
		target = resolved
	}
	return target, nil
}

func stageBinary(assetPath, assetName, bin string, method InstallMethod, targetDir string) (string, error) {
	lower := strings.ToLower(assetName)
	switch {
	case method == InstallAppImage || strings.HasSuffix(lower, ".appimage"):
		return copyVerifiedAppImage(assetPath, targetDir)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(assetPath, bin, targetDir)
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(assetPath, bin, targetDir)
	default:
		return "", fmt.Errorf("%w: unsupported archive format %q", ErrAssetNotFound, assetName)
	}
}

func copyVerifiedAppImage(assetPath, targetDir string) (string, error) {
	src, err := os.Open(assetPath)
	if err != nil {
		return "", fmt.Errorf("open downloaded AppImage: %w", err)
	}
	defer src.Close()

	staged, stagedPath, err := createStagedFile(targetDir)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = staged.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	if err := copyBounded(staged, src, maxAssetBytes); err != nil {
		return "", fmt.Errorf("stage AppImage: %w", err)
	}
	if err := finalizeStagedFile(staged, stagedPath); err != nil {
		return "", err
	}
	cleanup = false
	return stagedPath, nil
}

func extractFromTarGz(archivePath, bin, targetDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(io.LimitReader(gz, maxTarStreamBytes))

	var stagedPath string
	var found bool
	var foundRoot bool
	cleanupOnErr := func() {
		if stagedPath != "" {
			_ = os.Remove(stagedPath)
		}
	}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanupOnErr()
			return "", fmt.Errorf("read tar entry: %w", err)
		}

		clean, base, err := validateArchivePath(hdr.Name)
		if err != nil {
			cleanupOnErr()
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if !matchesBinaryName(base, bin) {
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxAssetBytes {
			cleanupOnErr()
			return "", fmt.Errorf("archive binary %q exceeds maximum allowed size (%d bytes)", clean, maxAssetBytes)
		}

		isRoot := clean == base
		// Keep the first root-level match; only replace a nested match with a root match.
		if foundRoot || (found && !isRoot) {
			continue
		}
		if found {
			_ = os.Remove(stagedPath)
			stagedPath = ""
		}

		staged, p, err := createStagedFile(targetDir)
		if err != nil {
			cleanupOnErr()
			return "", err
		}
		if err := copyBounded(staged, tr, maxAssetBytes); err != nil {
			_ = staged.Close()
			_ = os.Remove(p)
			cleanupOnErr()
			return "", fmt.Errorf("extract %q: %w", clean, err)
		}
		if err := finalizeStagedFile(staged, p); err != nil {
			_ = os.Remove(p)
			cleanupOnErr()
			return "", err
		}
		stagedPath = p
		found = true
		foundRoot = isRoot
	}

	if !found {
		return "", fmt.Errorf("%w: binary %q not found in archive", ErrAssetNotFound, bin)
	}
	return stagedPath, nil
}

func extractFromZip(archivePath, bin, targetDir string) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open zip archive: %w", err)
	}
	defer zr.Close()

	var match *zip.File
	var matchClean string
	for _, zf := range zr.File {
		clean, base, err := validateArchivePath(zf.Name)
		if err != nil {
			return "", err
		}
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !matchesBinaryName(base, bin) {
			continue
		}
		if match == nil || (clean == base && matchClean != path.Base(matchClean)) {
			match = zf
			matchClean = clean
		}
	}

	if match == nil {
		return "", fmt.Errorf("%w: binary %q not found in archive", ErrAssetNotFound, bin)
	}
	if match.UncompressedSize64 > uint64(maxAssetBytes) {
		return "", fmt.Errorf("archive binary %q exceeds maximum allowed size (%d bytes)", matchClean, maxAssetBytes)
	}

	rc, err := match.Open()
	if err != nil {
		return "", fmt.Errorf("open zip entry %q: %w", matchClean, err)
	}
	defer rc.Close()

	staged, stagedPath, err := createStagedFile(targetDir)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = staged.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	if err := copyBounded(staged, rc, maxAssetBytes); err != nil {
		return "", fmt.Errorf("extract %q: %w", matchClean, err)
	}
	if err := finalizeStagedFile(staged, stagedPath); err != nil {
		return "", err
	}
	cleanup = false
	return stagedPath, nil
}

func validateArchivePath(rawName string) (clean, base string, err error) {
	if rawName == "" || strings.ContainsRune(rawName, 0) {
		return "", "", fmt.Errorf("invalid archive entry path %q", rawName)
	}
	if strings.HasPrefix(rawName, "/") || strings.HasPrefix(rawName, "\\") || hasDrivePrefix(rawName) {
		return "", "", fmt.Errorf("archive entry %q uses absolute path", rawName)
	}

	norm := strings.ReplaceAll(rawName, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", "", fmt.Errorf("archive entry %q contains path traversal", rawName)
		}
	}

	cleaned := strings.TrimPrefix(path.Clean(norm), "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", "", fmt.Errorf("invalid archive entry path %q", rawName)
	}
	return cleaned, path.Base(cleaned), nil
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 {
		return false
	}
	c := p[0]
	return ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) && p[1] == ':'
}

func matchesBinaryName(base, bin string) bool {
	return base == bin || base == bin+".exe"
}

func createStagedFile(targetDir string) (*os.File, string, error) {
	f, err := os.CreateTemp(targetDir, ".seegit-update-*")
	if err != nil {
		return nil, "", fmt.Errorf("create staged binary: %w", err)
	}
	return f, f.Name(), nil
}

func copyBounded(dst io.Writer, src io.Reader, limit int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("size exceeded maximum allowed (%d bytes)", limit)
	}
	return nil
}

func finalizeStagedFile(f *os.File, stagedPath string) error {
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync staged binary: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close staged binary: %w", err)
	}
	if err := os.Chmod(stagedPath, 0o755); err != nil {
		return fmt.Errorf("chmod staged binary: %w", err)
	}
	return nil
}

func atomicReplaceBinary(stagedPath, targetPath string) error {
	if _, err := os.Stat(targetPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(stagedPath, targetPath); err != nil {
				return fmt.Errorf("install binary: %w", err)
			}
			return nil
		}
		return fmt.Errorf("stat target binary: %w", err)
	}

	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)

	if err := os.Rename(targetPath, oldPath); err != nil {
		return fmt.Errorf("backup existing binary: %w", err)
	}
	if err := os.Rename(stagedPath, targetPath); err != nil {
		_ = os.Rename(oldPath, targetPath)
		return fmt.Errorf("replace binary: %w", err)
	}
	// Best-effort cleanup; Windows locks running binaries moved to .old until next launch.
	_ = os.Remove(oldPath)
	return nil
}
