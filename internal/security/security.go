// Package security provides input validation, path containment, symlink escape
// detection, and secret redaction for Git URLs, refs, repository paths, and
// filesystem export targets.
package security

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	// httpURLCredsRe matches userinfo in http/https URLs (both user:pass@ and token@).
	httpURLCredsRe = regexp.MustCompile(`(?i)\b(https?://)([^/\s@]+)@`)
	// otherURLCredsRe matches user:pass@ in non-HTTP URLs (preserves ssh://git@host).
	otherURLCredsRe = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)([^/\s@:]+:[^/\s@]+)@`)
	// authHeaderRe matches HTTP Authorization headers (with optional auth scheme).
	authHeaderRe = regexp.MustCompile(`(?i)(Authorization:\s*)(?:(?:Bearer|Basic|Token|Digest|Negotiate|OAuth|AWS4-HMAC-SHA256)\s+)?\S+`)
	// bearerRe matches standalone Bearer tokens.
	bearerRe = regexp.MustCompile(`(?i)\b(Bearer\s+)\S+`)
	// githubTokenRe matches GitHub classic and fine-grained personal access / OAuth / app tokens.
	githubTokenRe = regexp.MustCompile(`\b(?:(?:ghp|gho|ghu|ghs)_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+)\b`)
	// gitlabTokenRe matches GitLab personal access tokens.
	gitlabTokenRe = regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]+\b`)
)

// NormalizeURL validates and normalizes a Git repository URL or shorthand.
//
// Supported forms:
//   - owner/repo           -> https://github.com/owner/repo.git
//   - github:owner/repo    -> https://github.com/owner/repo.git
//   - gitlab:owner/repo    -> https://gitlab.com/owner/repo.git (subgroups supported)
//   - https://...
//   - ssh://...
//   - git@host:path (SCP-style)
//   - file://... (only when allowFile is true)
//
// All other schemes (http://, git://, ext::, ftp://, etc.), leading dashes,
// NUL/control characters, and embedded whitespace are rejected.
func NormalizeURL(raw string, allowFile bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("repository URL must not be empty")
	}
	if strings.HasPrefix(s, "-") {
		return "", fmt.Errorf("repository URL must not start with '-': %q", RedactSecrets(s))
	}
	if err := checkNoControlOrWhitespace(s, "repository URL"); err != nil {
		return "", err
	}
	if strings.HasPrefix(strings.ToLower(s), "ext::") {
		return "", errors.New("ext:: protocol is not allowed")
	}

	// Standard scheme:// URLs.
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("invalid repository URL: %w", err)
		}
		scheme := strings.ToLower(u.Scheme)
		switch scheme {
		case "https", "ssh":
			host := u.Hostname()
			if host == "" {
				return "", fmt.Errorf("repository URL %q is missing a host", RedactSecrets(s))
			}
			if strings.HasPrefix(host, "-") {
				return "", fmt.Errorf("repository URL host must not start with '-': %q", host)
			}
			if u.User != nil && strings.HasPrefix(u.User.Username(), "-") {
				return "", errors.New("repository URL username must not start with '-'")
			}
			if u.Path == "" || u.Path == "/" {
				return "", fmt.Errorf("repository URL %q is missing a repository path", RedactSecrets(s))
			}
			return s, nil
		case "file":
			if !allowFile {
				return "", errors.New("file:// URLs are not allowed")
			}
			if strings.HasPrefix(u.Hostname(), "-") {
				return "", fmt.Errorf("file URL host must not start with '-': %q", u.Hostname())
			}
			if u.Path == "" {
				return "", errors.New("file:// URL is missing a path")
			}
			return s, nil
		default:
			return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
		}
	}

	// Shorthand with explicit provider prefix: github:owner/repo, gitlab:owner/repo.
	if rest, ok := strings.CutPrefix(s, "github:"); ok {
		return normalizeShorthand("https://github.com", rest, false)
	}
	if rest, ok := strings.CutPrefix(s, "gitlab:"); ok {
		return normalizeShorthand("https://gitlab.com", rest, true)
	}

	// SCP-style syntax: user@host:path (no '/' before ':').
	if atIdx := strings.IndexByte(s, '@'); atIdx >= 0 {
		colonIdx := strings.IndexByte(s, ':')
		if colonIdx > atIdx && !strings.Contains(s[:colonIdx], "/") {
			user := s[:atIdx]
			host := s[atIdx+1 : colonIdx]
			repoPath := s[colonIdx+1:]
			if err := validateSCP(user, host, repoPath); err != nil {
				return "", err
			}
			return s, nil
		}
	}

	// Any remaining colon indicates an unsupported scheme or malformed URL.
	if strings.ContainsRune(s, ':') {
		return "", fmt.Errorf("unsupported or malformed repository URL: %q", RedactSecrets(s))
	}

	// Bare shorthand: owner/repo -> https://github.com/owner/repo.git.
	return normalizeShorthand("https://github.com", s, false)
}

func normalizeShorthand(baseURL, slug string, allowSubgroups bool) (string, error) {
	if slug == "" {
		return "", errors.New("repository shorthand must not be empty")
	}
	if strings.HasPrefix(slug, "-") || strings.HasPrefix(slug, "/") || strings.HasSuffix(slug, "/") {
		return "", fmt.Errorf("invalid repository shorthand %q", slug)
	}
	parts := strings.Split(slug, "/")
	if allowSubgroups {
		if len(parts) < 2 {
			return "", fmt.Errorf("invalid repository shorthand %q: expected owner/repo", slug)
		}
	} else if len(parts) != 2 {
		return "", fmt.Errorf("invalid repository shorthand %q: expected owner/repo", slug)
	}

	last := len(parts) - 1
	parts[last] = strings.TrimSuffix(parts[last], ".git")

	for _, seg := range parts {
		if !isValidSlugSegment(seg) {
			return "", fmt.Errorf("invalid repository shorthand segment %q", seg)
		}
	}
	return baseURL + "/" + strings.Join(parts, "/") + ".git", nil
}

func isValidSlugSegment(seg string) bool {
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

func validateSCP(user, host, repoPath string) error {
	if user == "" || strings.HasPrefix(user, "-") || strings.ContainsAny(user, "/:@") {
		return fmt.Errorf("invalid SCP username %q", user)
	}
	if host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, "/:@") {
		return fmt.Errorf("invalid SCP host %q", host)
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return fmt.Errorf("invalid character in SCP host %q", host)
		}
	}
	if repoPath == "" || strings.HasPrefix(repoPath, "-") || strings.HasPrefix(repoPath, ":") {
		return fmt.Errorf("invalid SCP repository path %q", repoPath)
	}
	for seg := range strings.SplitSeq(repoPath, "/") {
		if seg == ".." {
			return fmt.Errorf("SCP repository path must not contain '..': %q", repoPath)
		}
	}
	return nil
}

// ValidateRef validates a Git branch, tag, or commit SHA reference.
// An empty string is valid and represents the repository's default branch.
func ValidateRef(ref string) error {
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("git ref must not start with '-': %q", ref)
	}
	if err := checkNoControlOrWhitespace(ref, "git ref"); err != nil {
		return err
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("git ref must not contain '..': %q", ref)
	}
	if strings.Contains(ref, "@{") {
		return fmt.Errorf("git ref must not contain '@{': %q", ref)
	}
	if strings.ContainsAny(ref, "~^:?*[\\") {
		return fmt.Errorf("git ref contains forbidden characters: %q", ref)
	}
	if strings.HasSuffix(ref, ".") {
		return fmt.Errorf("git ref must not end with '.': %q", ref)
	}
	if strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("git ref must not end with '.lock': %q", ref)
	}
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "//") {
		return fmt.Errorf("git ref has invalid slash placement: %q", ref)
	}
	if ref == "@" {
		return errors.New("git ref must not be '@'")
	}
	for seg := range strings.SplitSeq(ref, "/") {
		if strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return fmt.Errorf("git ref has invalid component %q", seg)
		}
	}
	return nil
}

// ValidateRepoPath validates and cleans a repository-relative path.
//
// It rejects empty strings, backslashes, NUL/control characters, leading '-',
// absolute paths (Unix or Windows drive-letter), and '.' or '..' segments.
// Redundant slashes are collapsed (e.g. "a//b" -> "a/b"), and a single
// trailing '/' is preserved if the input ended with '/' (indicating a folder).
func ValidateRepoPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("repository path must not be empty")
	}
	if strings.HasPrefix(p, "-") {
		return "", fmt.Errorf("repository path must not start with '-': %q", p)
	}
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("repository path must be relative: %q", p)
	}
	if hasWindowsDrivePrefix(p) {
		return "", fmt.Errorf("repository path must not contain a drive prefix: %q", p)
	}
	for _, r := range p {
		if r == '\\' {
			return "", fmt.Errorf("repository path must not contain backslashes: %q", p)
		}
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("repository path contains control character: %q", p)
		}
	}

	trailingSlash := strings.HasSuffix(p, "/")
	rawSegs := strings.Split(p, "/")
	cleaned := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("repository path must not contain %q segment: %q", seg, p)
		}
		cleaned = append(cleaned, seg)
	}
	if len(cleaned) == 0 {
		return "", fmt.Errorf("repository path must not be empty: %q", p)
	}

	result := strings.Join(cleaned, "/")
	if trailingSlash {
		result += "/"
	}
	return result, nil
}

// SafeJoin joins relPath onto baseDir and returns the cleaned absolute path,
// refusing any relative path that is absolute, contains NUL/control characters,
// or resolves outside baseDir.
func SafeJoin(baseDir, relPath string) (string, error) {
	if baseDir == "" {
		return "", errors.New("base directory must not be empty")
	}
	if relPath == "" {
		return "", errors.New("relative path must not be empty")
	}
	for _, r := range relPath {
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("path contains control character: %q", relPath)
		}
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") || hasWindowsDrivePrefix(relPath) {
		return "", fmt.Errorf("path must be relative: %q", relPath)
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	absBase = filepath.Clean(absBase)

	joined := filepath.Clean(filepath.Join(absBase, filepath.FromSlash(relPath)))
	if !isWithinBase(absBase, joined) {
		return "", fmt.Errorf("path %q escapes base directory %q", relPath, absBase)
	}
	return joined, nil
}

// ValidateSymlinkTarget checks whether a symlink at linkPath pointing to target
// resolves outside baseDir.
//
// If target is absolute, it escapes unless the cleaned target path is inside
// baseDir. If target is relative, it is resolved against filepath.Dir(linkPath).
// If linkPath is relative, it is resolved against baseDir.
func ValidateSymlinkTarget(baseDir, linkPath, target string) (escapes bool, err error) {
	if baseDir == "" {
		return true, errors.New("base directory must not be empty")
	}
	if linkPath == "" {
		return true, errors.New("symlink path must not be empty")
	}
	if target == "" {
		return true, errors.New("symlink target must not be empty")
	}
	for _, r := range target {
		if r == 0 {
			return true, errors.New("symlink target contains NUL byte")
		}
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return true, fmt.Errorf("resolve base directory: %w", err)
	}
	absBase = filepath.Clean(absBase)

	var absLink string
	if filepath.IsAbs(linkPath) {
		absLink = filepath.Clean(linkPath)
	} else {
		absLink = filepath.Clean(filepath.Join(absBase, filepath.FromSlash(linkPath)))
	}
	if !isWithinBase(absBase, absLink) {
		return true, fmt.Errorf("symlink path %q is outside base directory %q", linkPath, absBase)
	}

	var absTarget string
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") || hasWindowsDrivePrefix(target) {
		absTarget = filepath.Clean(filepath.FromSlash(target))
	} else {
		absTarget = filepath.Clean(filepath.Join(filepath.Dir(absLink), filepath.FromSlash(target)))
	}

	if !isWithinBase(absBase, absTarget) {
		return true, nil
	}
	return false, nil
}

// RedactSecrets scrubs URL credentials, GitHub/GitLab tokens, Bearer tokens,
// and Authorization header values from s.
func RedactSecrets(s string) string {
	if s == "" {
		return ""
	}
	out := httpURLCredsRe.ReplaceAllString(s, "${1}***@")
	out = otherURLCredsRe.ReplaceAllString(out, "${1}***@")
	out = authHeaderRe.ReplaceAllString(out, "${1}***")
	out = bearerRe.ReplaceAllString(out, "${1}***")
	out = githubTokenRe.ReplaceAllString(out, "***")
	out = gitlabTokenRe.ReplaceAllString(out, "***")
	return out
}

func checkNoControlOrWhitespace(s, label string) error {
	for _, r := range s {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains control character", label)
		}
		if unicode.IsSpace(r) {
			return fmt.Errorf("%s must not contain whitespace", label)
		}
	}
	return nil
}

func hasWindowsDrivePrefix(p string) bool {
	if len(p) < 2 {
		return false
	}
	c := p[0]
	return ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) && p[1] == ':'
}

func isWithinBase(absBase, absTarget string) bool {
	if absTarget == absBase {
		return true
	}
	prefix := absBase
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(absTarget, prefix)
}
