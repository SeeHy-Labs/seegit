package security

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// PathKind classifies what a LinkLookup found at a path.
type PathKind int

const (
	// PathMissing means nothing exists at the path.
	PathMissing PathKind = iota
	// PathDir is a real directory.
	PathDir
	// PathLink is a symlink (or another entry that redirects lookups).
	PathLink
	// PathOther is a regular file or any other non-directory.
	PathOther
)

// LinkLookup reports what exists at a slash-separated path relative to the
// output root, without following a link at the path itself. target is set only
// for PathLink.
type LinkLookup func(rel string) (kind PathKind, target string, err error)

// ErrLinkEscape is returned by ResolveLink for links that must not be created.
var ErrLinkEscape = errors.New("symlink is not safely contained")

// ResolveLink walks the target of a symlink at linkRel one component at a time
// and returns the path it names, relative to baseDir ("." for baseDir itself).
//
// Cleaning a target as text is only correct when no component of it is itself a
// link, so ResolveLink refuses (ErrLinkEscape) a link whose own directory or
// whose target passes through another link, whose target steps up from anything
// but a real directory, or whose target leaves baseDir. A target that ends at
// another link is allowed when that link satisfies the same rules. The final
// path may be missing.
func ResolveLink(baseDir, linkRel, target string, lookup LinkLookup) (string, error) {
	linkRel = path.Clean(linkRel)
	if linkRel == "." || linkRel == ".." || strings.HasPrefix(linkRel, "../") || strings.HasPrefix(linkRel, "/") {
		return "", fmt.Errorf("symlink path %q is not inside the output directory", linkRel)
	}
	if target == "" || strings.ContainsRune(target, 0) {
		return "", fmt.Errorf("invalid symlink target %q", target)
	}
	if baseDir == "" {
		return "", errors.New("base directory must not be empty")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	return resolveLink(filepath.ToSlash(absBase), linkRel, target, lookup, map[string]bool{})
}

func resolveLink(absBase, linkRel, target string, lookup LinkLookup, seen map[string]bool) (string, error) {
	seen[linkRel] = true

	// Every parent of the link must be a real directory, or its target would be
	// resolved from somewhere else.
	var dir []string
	if parent := path.Dir(linkRel); parent != "." {
		dir = strings.Split(parent, "/")
	}
	for i := range dir {
		kind, _, err := lookup(strings.Join(dir[:i+1], "/"))
		if err != nil {
			return "", err
		}
		if kind == PathLink {
			return "", fmt.Errorf("%w: %q is below another link", ErrLinkEscape, linkRel)
		}
	}

	target = filepath.ToSlash(target)
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") || hasWindowsDrivePrefix(target) {
		rest, ok := strings.CutPrefix(target, strings.TrimSuffix(absBase, "/"))
		if !ok || (rest != "" && rest[0] != '/') {
			return "", fmt.Errorf("%w: target %q is outside the output directory", ErrLinkEscape, target)
		}
		dir, target = nil, rest
	}

	steps := strings.FieldsFunc(target, func(r rune) bool { return r == '/' })
	at, kind := dir, PathDir
	var lastTarget string
	for _, step := range steps {
		if step == "." {
			continue
		}
		switch {
		case kind == PathLink:
			return "", fmt.Errorf("%w: target %q passes through another link", ErrLinkEscape, target)
		case step != "..":
			at = append(at[:len(at):len(at)], step)
			var err error
			if kind, lastTarget, err = lookup(strings.Join(at, "/")); err != nil {
				return "", err
			}
		case kind != PathDir:
			return "", fmt.Errorf("%w: target %q steps up from something that is not a directory", ErrLinkEscape, target)
		case len(at) == 0:
			return "", fmt.Errorf("%w: target %q is outside the output directory", ErrLinkEscape, target)
		default:
			// The parent of a real directory is a real directory.
			at = at[:len(at)-1]
		}
	}

	rel := strings.Join(at, "/")
	if rel == "" {
		return ".", nil
	}
	if kind == PathLink && !seen[rel] {
		if _, err := resolveLink(absBase, rel, lastTarget, lookup, seen); err != nil {
			return "", err
		}
	}
	return rel, nil
}
