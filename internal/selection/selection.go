// Package selection models selected repository paths, determines cone vs.
// non-cone sparse-checkout mode, generates escaped sparse-checkout patterns,
// and matches repository paths against a selection.
package selection

import (
	"path"
	"slices"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

// Selection holds a validated, deduplicated, deterministically sorted list of
// repository-relative paths. Folder selections end with "/".
type Selection struct {
	Paths []string
}

// New validates each path via security.ValidateRepoPath, deduplicates, and
// sorts them deterministically.
func New(paths []string) (Selection, error) {
	if len(paths) == 0 {
		return Selection{}, nil
	}

	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		cleaned, err := security.ValidateRepoPath(raw)
		if err != nil {
			return Selection{}, err
		}
		if _, dup := seen[cleaned]; dup {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	slices.Sort(out)
	return Selection{Paths: out}, nil
}

// IsEmpty reports whether no paths are selected.
func (s Selection) IsEmpty() bool {
	return len(s.Paths) == 0
}

// UseCone reports whether Git sparse-checkout cone mode should be used.
// It returns true iff the selection is non-empty and every path ends with "/".
func (s Selection) UseCone() bool {
	if len(s.Paths) == 0 {
		return false
	}
	for _, p := range s.Paths {
		if !strings.HasSuffix(p, "/") {
			return false
		}
	}
	return true
}

// SparsePatterns returns the sparse-checkout mode (cone vs. non-cone) and the
// corresponding patterns ready to pass to `git sparse-checkout set --stdin`.
//
// In cone mode, each folder is returned without its trailing "/".
// In non-cone mode, each path is returned as an anchored gitignore-style
// pattern with a leading "/" and gitignore metacharacters (\, *, ?, [, ], #, !)
// escaped in path segments.
func (s Selection) SparsePatterns() (cone bool, patterns []string) {
	if len(s.Paths) == 0 {
		return false, nil
	}
	if s.UseCone() {
		patterns = make([]string, len(s.Paths))
		for i, p := range s.Paths {
			patterns[i] = strings.TrimSuffix(p, "/")
		}
		return true, patterns
	}

	patterns = make([]string, len(s.Paths))
	for i, p := range s.Paths {
		patterns[i] = "/" + escapeGitignorePath(p)
	}
	return false, patterns
}

// Matches reports whether repoPath (cleaned, without leading "/") equals a
// selected file or falls under a selected folder.
func (s Selection) Matches(repoPath string) bool {
	if len(s.Paths) == 0 || repoPath == "" {
		return false
	}
	trailingSlash := strings.HasSuffix(repoPath, "/")
	cleaned := strings.TrimPrefix(path.Clean("/"+repoPath), "/")
	if cleaned == "" || cleaned == "." {
		return false
	}
	if trailingSlash {
		cleaned += "/"
	}

	for _, p := range s.Paths {
		if strings.HasSuffix(p, "/") {
			if strings.HasPrefix(cleaned, p) {
				return true
			}
		} else if cleaned == p {
			return true
		}
	}
	return false
}

func escapeGitignorePath(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch c {
		case '\\', '*', '?', '[', ']', '#', '!':
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}
