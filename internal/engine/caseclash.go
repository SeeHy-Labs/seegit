package engine

import (
	"fmt"
	"slices"
	"strings"
)

// CaseClash represents two or more repository paths (or directory prefixes)
// that differ only in letter case and will collide on case-insensitive
// filesystems such as Windows (NTFS) or default macOS (APFS).
type CaseClash struct {
	Lower string
	Paths []string
}

// DetectCaseClashes inspects a list of repository paths and returns a
// deterministic, sorted list of case-insensitive collisions. Both file-level
// collisions (e.g. "docs/README.md" vs "docs/readme.md") and directory-level
// collisions (e.g. "Src/a.go" vs "src/b.go") are detected.
func DetectCaseClashes(paths []string) []CaseClash {
	if len(paths) == 0 {
		return nil
	}

	groups := make(map[string]map[string]struct{})
	add := func(p string) {
		lower := strings.ToLower(p)
		set, ok := groups[lower]
		if !ok {
			set = make(map[string]struct{})
			groups[lower] = set
		}
		set[p] = struct{}{}
	}

	for _, raw := range paths {
		norm := normalizeCasePath(raw)
		if norm == "" {
			continue
		}
		add(norm)

		// Also check ancestor directory prefixes so "Src/a.go" and "src/b.go"
		// surface a directory-level clash on "src".
		for i := 0; i < len(norm); i++ {
			if norm[i] == '/' {
				add(norm[:i])
			}
		}
	}

	var clashes []CaseClash
	for lower, set := range groups {
		if len(set) <= 1 {
			continue
		}
		variants := make([]string, 0, len(set))
		for p := range set {
			variants = append(variants, p)
		}
		slices.Sort(variants)
		clashes = append(clashes, CaseClash{
			Lower: lower,
			Paths: variants,
		})
	}

	slices.SortFunc(clashes, func(a, b CaseClash) int {
		return strings.Compare(a.Lower, b.Lower)
	})
	return clashes
}

// FormatCaseClashWarnings formats detected case clashes into human-readable
// warnings explaining the Windows/macOS case-insensitive filesystem risk.
func FormatCaseClashWarnings(clashes []CaseClash) []string {
	if len(clashes) == 0 {
		return nil
	}
	warnings := make([]string, 0, len(clashes))
	for _, c := range clashes {
		warnings = append(warnings, fmt.Sprintf(
			"case-insensitive filesystem conflict (Windows/macOS): %s collide as %q and may overwrite each other",
			strings.Join(c.Paths, ", "),
			c.Lower,
		))
	}
	return warnings
}

func normalizeCasePath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	s = strings.Trim(s, "/")
	if s == "" || s == "." {
		return ""
	}
	return s
}
