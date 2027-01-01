package security

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestResolveLink(t *testing.T) {
	base := t.TempDir()
	// Paths mapped to a non-empty string are links with that target.
	dirs := map[string]bool{"a": true, "a/b": true, "a/c": true}
	files := map[string]bool{"a/file": true, "top": true}
	links := map[string]string{
		"a/b/up":  "../..",
		"ok":      "a/file",
		"ok2":     "ok",
		"outside": "../elsewhere",
		"through": "a/b/up/top",
		"loop1":   "loop2",
		"loop2":   "loop1",
	}
	lookup := func(rel string) (PathKind, string, error) {
		switch {
		case dirs[rel]:
			return PathDir, "", nil
		case files[rel]:
			return PathOther, "", nil
		case links[rel] != "":
			return PathLink, links[rel], nil
		}
		return PathMissing, "", nil
	}

	tests := []struct {
		name, link, target string
		want               string // empty means the link is refused
		otherErr           bool
	}{
		{name: "sibling", link: "a/link", target: "sibling.txt", want: "a/sibling.txt"},
		{name: "parent step", link: "a/b/link", target: "../c/file.txt", want: "a/c/file.txt"},
		{name: "directory", link: "link", target: "a/b/", want: "a/b"},
		{name: "output root", link: "a/link", target: "..", want: "."},
		{name: "step through real directory", link: "link", target: "a/b/../file", want: "a/file"},
		{name: "ends at a link", link: "link", target: "ok2", want: "ok2"},
		{name: "ends at a loop", link: "link", target: "loop1", want: "loop1"},
		{name: "missing target", link: "link", target: "none/file", want: "none/file"},
		{name: "absolute inside", link: "link", target: filepath.Join(base, "a", "file"), want: "a/file"},

		{name: "relative escape", link: "a/link", target: "../../etc/passwd"},
		{name: "escape and return", link: "link", target: "../" + filepath.Base(base) + "/a"},
		{name: "sibling prefix collision", link: "link", target: "../" + filepath.Base(base) + "-other/secret"},
		{name: "absolute outside", link: "link", target: "/etc/passwd"},
		{name: "absolute prefix collision", link: "link", target: base + "-other"},
		{name: "absolute with parent step", link: "link", target: base + "/../other"},
		{name: "drive prefix", link: "link", target: "Z:/other"},
		{name: "through a link", link: "link", target: "a/b/up/top"},
		{name: "parent step after a link", link: "link", target: "a/b/up/../top"},
		{name: "absolute through a link", link: "link", target: base + "/a/b/up/../top"},
		{name: "parent step after missing", link: "link", target: "none/../top"},
		{name: "parent step after file", link: "link", target: "a/file/../top"},
		{name: "below a link", link: "a/b/up/link", target: "top"},
		{name: "ends at an outside link", link: "link", target: "outside"},
		{name: "ends at a link through a link", link: "link", target: "through"},

		{name: "link path outside", link: "../link", target: "top", otherErr: true},
		{name: "empty target", link: "link", target: "", otherErr: true},
		{name: "NUL in target", link: "link", target: "foo\x00bar", otherErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveLink(base, tc.link, tc.target, lookup)
			if tc.want != "" {
				if err != nil || got != tc.want {
					t.Fatalf("ResolveLink(%q, %q) = %q, %v; want %q", tc.link, tc.target, got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("ResolveLink(%q, %q) = %q, nil; want error", tc.link, tc.target, got)
			}
			if errors.Is(err, ErrLinkEscape) == tc.otherErr {
				t.Fatalf("ResolveLink(%q, %q) unexpected error kind: %v", tc.link, tc.target, err)
			}
		})
	}
}

func TestResolveLinkPropagatesLookupError(t *testing.T) {
	want := errors.New("lookup failed")
	_, err := ResolveLink(t.TempDir(), "link", "target", func(string) (PathKind, string, error) {
		return PathMissing, "", want
	})
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
