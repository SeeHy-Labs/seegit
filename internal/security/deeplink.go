package security

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// DeepLink represents a parsed repository URL and optional browser deep-link
// target (ref and repository-relative path).
type DeepLink struct {
	RepoURL string
	Ref     string
	Path    string
	IsDir   bool
}

// ParseDeepLink parses GitHub and GitLab browser tree/blob URLs into a
// normalized repository URL, Git ref, and repository-relative path.
//
// Supported browser URLs:
//   - https://github.com/<owner>/<repo>/tree/<ref>[/<path...>]
//   - https://github.com/<owner>/<repo>/blob/<ref>/<path...>
//   - https://gitlab.com/<group...>/<repo>/-/tree/<ref>[/<path...>]
//   - https://gitlab.com/<group...>/<repo>/-/blob/<ref>/<path...>
//
// Query strings and fragments are stripped before parsing, percent-encoded
// segments are decoded, and extracted refs and paths are validated via
// ValidateRef and ValidateRepoPath.
//
// Any non-deep-link input (plain HTTPS, SSH, SCP, shorthand, or file://) is
// delegated directly to NormalizeURL(raw, allowFile).
func ParseDeepLink(raw string, allowFile bool) (DeepLink, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DeepLink{}, errors.New("repository URL must not be empty")
	}
	if strings.HasPrefix(s, "-") {
		return DeepLink{}, fmt.Errorf("repository URL must not start with '-': %q", RedactSecrets(s))
	}
	if err := checkNoControlOrWhitespace(s, "repository URL"); err != nil {
		return DeepLink{}, err
	}

	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err == nil && strings.EqualFold(u.Scheme, "https") && u.User == nil && u.Port() == "" {
			host := strings.ToLower(u.Hostname())
			switch host {
			case "github.com":
				if dl, matched, err := parseGitHubDeepLink(u); matched || err != nil {
					return dl, err
				}
			case "gitlab.com":
				if dl, matched, err := parseGitLabDeepLink(u); matched || err != nil {
					return dl, err
				}
			}
		}
	}

	norm, err := NormalizeURL(s, allowFile)
	if err != nil {
		return DeepLink{}, err
	}
	return DeepLink{RepoURL: norm}, nil
}

func parseGitHubDeepLink(u *url.URL) (DeepLink, bool, error) {
	escaped := strings.TrimPrefix(u.EscapedPath(), "/")
	if escaped == "" {
		return DeepLink{}, false, nil
	}
	segs := strings.Split(escaped, "/")
	if len(segs) < 3 || (segs[2] != "tree" && segs[2] != "blob") {
		return DeepLink{}, false, nil
	}

	owner, err := unescapeSlugSegment(segs[0])
	if err != nil {
		return DeepLink{}, true, fmt.Errorf("invalid GitHub owner in deep link: %w", err)
	}
	repoRaw, err := unescapeSlugSegment(segs[1])
	if err != nil {
		return DeepLink{}, true, fmt.Errorf("invalid GitHub repository in deep link: %w", err)
	}
	repo := strings.TrimSuffix(repoRaw, ".git")
	if !isValidSlugSegment(owner) || !isValidSlugSegment(repo) {
		return DeepLink{}, true, fmt.Errorf("invalid GitHub repository slug %q/%q", owner, repo)
	}

	repoURL := "https://github.com/" + owner + "/" + repo + ".git"
	kind := segs[2]
	if len(segs) < 4 || segs[3] == "" {
		return DeepLink{}, true, fmt.Errorf("GitHub %s deep link is missing a ref", kind)
	}

	return finishDeepLink(repoURL, kind, segs[3], segs[4:])
}

func parseGitLabDeepLink(u *url.URL) (DeepLink, bool, error) {
	escaped := strings.TrimPrefix(u.EscapedPath(), "/")
	if escaped == "" {
		return DeepLink{}, false, nil
	}
	segs := strings.Split(escaped, "/")

	dashIdx := -1
	for i := 0; i < len(segs)-1; i++ {
		if segs[i] == "-" && (segs[i+1] == "tree" || segs[i+1] == "blob") {
			dashIdx = i
			break
		}
	}
	if dashIdx < 0 {
		return DeepLink{}, false, nil
	}
	if dashIdx < 2 {
		return DeepLink{}, true, errors.New("GitLab deep link is missing group or repository name")
	}

	repoSegs := make([]string, dashIdx)
	for i := 0; i < dashIdx; i++ {
		seg, err := unescapeSlugSegment(segs[i])
		if err != nil {
			return DeepLink{}, true, fmt.Errorf("invalid GitLab repository segment: %w", err)
		}
		if i == dashIdx-1 {
			seg = strings.TrimSuffix(seg, ".git")
		}
		if !isValidSlugSegment(seg) {
			return DeepLink{}, true, fmt.Errorf("invalid GitLab repository segment %q", seg)
		}
		repoSegs[i] = seg
	}

	repoURL := "https://gitlab.com/" + strings.Join(repoSegs, "/") + ".git"
	kind := segs[dashIdx+1]
	if len(segs) <= dashIdx+2 || segs[dashIdx+2] == "" {
		return DeepLink{}, true, fmt.Errorf("GitLab %s deep link is missing a ref", kind)
	}

	return finishDeepLink(repoURL, kind, segs[dashIdx+2], segs[dashIdx+3:])
}

func finishDeepLink(repoURL, kind, rawRef string, rawPathSegs []string) (DeepLink, bool, error) {
	ref, err := url.PathUnescape(rawRef)
	if err != nil {
		return DeepLink{}, true, fmt.Errorf("invalid percent-encoding in ref %q: %w", rawRef, err)
	}
	if ref == "" {
		return DeepLink{}, true, fmt.Errorf("%s deep link is missing a ref", kind)
	}
	if err := ValidateRef(ref); err != nil {
		return DeepLink{}, true, err
	}

	isDir := kind == "tree"

	// Trim trailing empty segments caused by a trailing slash on tree URLs.
	trimmedSegs := rawPathSegs
	if isDir {
		for len(trimmedSegs) > 0 && trimmedSegs[len(trimmedSegs)-1] == "" {
			trimmedSegs = trimmedSegs[:len(trimmedSegs)-1]
		}
	}

	if len(trimmedSegs) == 0 {
		if !isDir {
			return DeepLink{}, true, errors.New("blob deep link is missing a file path")
		}
		return DeepLink{
			RepoURL: repoURL,
			Ref:     ref,
			Path:    "",
			IsDir:   true,
		}, true, nil
	}

	decodedSegs := make([]string, len(trimmedSegs))
	for i, seg := range trimmedSegs {
		unescaped, err := url.PathUnescape(seg)
		if err != nil {
			return DeepLink{}, true, fmt.Errorf("invalid percent-encoding in path segment %q: %w", seg, err)
		}
		decodedSegs[i] = unescaped
	}

	joined := strings.Join(decodedSegs, "/")
	if !isDir && strings.HasSuffix(joined, "/") {
		return DeepLink{}, true, fmt.Errorf("blob deep link path must not end with '/': %q", joined)
	}
	if isDir {
		joined += "/"
	}

	cleanPath, err := ValidateRepoPath(joined)
	if err != nil {
		return DeepLink{}, true, err
	}

	return DeepLink{
		RepoURL: repoURL,
		Ref:     ref,
		Path:    cleanPath,
		IsDir:   isDir,
	}, true, nil
}

func unescapeSlugSegment(seg string) (string, error) {
	unescaped, err := url.PathUnescape(seg)
	if err != nil {
		return "", err
	}
	return unescaped, nil
}
