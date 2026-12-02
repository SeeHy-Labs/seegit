package selection

import (
	"slices"
	"testing"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{
			name: "empty slice",
			in:   nil,
			want: nil,
		},
		{
			name: "deduplicates, normalizes, and sorts deterministically",
			in:   []string{"src/", "README.md", "docs//api/", "src/", "docs/api/"},
			want: []string{"README.md", "docs/api/", "src/"},
		},
		{
			name:    "rejects traversal path",
			in:      []string{"src/", "../etc/passwd"},
			wantErr: true,
		},
		{
			name:    "rejects leading dash path",
			in:      []string{"--no-cone"},
			wantErr: true,
		},
		{
			name:    "rejects absolute path",
			in:      []string{"/src/"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := New(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("New(%v) = %v, nil; want error", tc.in, sel)
				}
				return
			}
			if err != nil {
				t.Fatalf("New(%v) unexpected error: %v", tc.in, err)
			}
			if !slices.Equal(sel.Paths, tc.want) {
				t.Errorf("New(%v).Paths = %v; want %v", tc.in, sel.Paths, tc.want)
			}
		})
	}
}

func TestIsEmptyAndUseCone(t *testing.T) {
	tests := []struct {
		name      string
		paths     []string
		wantEmpty bool
		wantCone  bool
	}{
		{
			name:      "empty selection",
			paths:     nil,
			wantEmpty: true,
			wantCone:  false,
		},
		{
			name:      "single folder uses cone",
			paths:     []string{"src/"},
			wantEmpty: false,
			wantCone:  true,
		},
		{
			name:      "multiple folders use cone",
			paths:     []string{"src/", "docs/api/"},
			wantEmpty: false,
			wantCone:  true,
		},
		{
			name:      "single file uses non-cone",
			paths:     []string{"README.md"},
			wantEmpty: false,
			wantCone:  false,
		},
		{
			name:      "mixed folders and files uses non-cone",
			paths:     []string{"src/", "README.md"},
			wantEmpty: false,
			wantCone:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := New(tc.paths)
			if err != nil {
				t.Fatalf("New(%v) unexpected error: %v", tc.paths, err)
			}
			if got := sel.IsEmpty(); got != tc.wantEmpty {
				t.Errorf("IsEmpty() = %v; want %v", got, tc.wantEmpty)
			}
			if got := sel.UseCone(); got != tc.wantCone {
				t.Errorf("UseCone() = %v; want %v", got, tc.wantCone)
			}
		})
	}
}

func TestSparsePatterns(t *testing.T) {
	tests := []struct {
		name         string
		sel          Selection
		wantCone     bool
		wantPatterns []string
	}{
		{
			name:         "empty selection",
			sel:          Selection{},
			wantCone:     false,
			wantPatterns: nil,
		},
		{
			name:         "cone mode strips trailing slashes",
			sel:          mustNew(t, "docs/api/", "src/"),
			wantCone:     true,
			wantPatterns: []string{"docs/api", "src"},
		},
		{
			name:         "non-cone mixed folder and file anchored with leading slash",
			sel:          mustNew(t, "src/", "README.md"),
			wantCone:     false,
			wantPatterns: []string{"/README.md", "/src/"},
		},
		{
			name:         "non-cone escapes gitignore metacharacters",
			sel:          mustNew(t, "foo*bar", "[test].go", "#notes.md", "!important.txt", "q?mark.txt"),
			wantCone:     false,
			wantPatterns: []string{`/\!important.txt`, `/\#notes.md`, `/\[test\].go`, `/foo\*bar`, `/q\?mark.txt`},
		},
		{
			name:         "non-cone escapes metacharacters in nested folders and files",
			sel:          mustNew(t, "dir/sub*/", "dir/[a]/!file#1.txt"),
			wantCone:     false,
			wantPatterns: []string{`/dir/\[a\]/\!file\#1.txt`, `/dir/sub\*/`},
		},
		{
			name:         "non-cone escapes literal backslash if struct constructed directly",
			sel:          Selection{Paths: []string{`a\b.txt`}},
			wantCone:     false,
			wantPatterns: []string{`/a\\b.txt`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotCone, gotPatterns := tc.sel.SparsePatterns()
			if gotCone != tc.wantCone {
				t.Errorf("SparsePatterns() cone = %v; want %v", gotCone, tc.wantCone)
			}
			if !slices.Equal(gotPatterns, tc.wantPatterns) {
				t.Errorf("SparsePatterns() patterns = %q; want %q", gotPatterns, tc.wantPatterns)
			}
		})
	}
}

func TestMatches(t *testing.T) {
	sel := mustNew(t, "src/", "docs/api/", "README.md")

	tests := []struct {
		name     string
		sel      Selection
		repoPath string
		want     bool
	}{
		{name: "exact file match", sel: sel, repoPath: "README.md", want: true},
		{name: "exact file match with leading slash", sel: sel, repoPath: "/README.md", want: true},
		{name: "file under selected folder", sel: sel, repoPath: "src/main.go", want: true},
		{name: "deeply nested file under selected folder", sel: sel, repoPath: "docs/api/v1/spec.yaml", want: true},
		{name: "redundant slashes cleaned", sel: sel, repoPath: "/src//pkg/util.go", want: true},
		{name: "folder itself with trailing slash", sel: sel, repoPath: "src/", want: true},
		{name: "prefix collision folder not matched", sel: sel, repoPath: "src2/main.go", want: false},
		{name: "prefix collision file not matched", sel: sel, repoPath: "README.md.bak", want: false},
		{name: "sibling folder not matched", sel: sel, repoPath: "docs/guide/intro.md", want: false},
		{name: "empty repoPath", sel: sel, repoPath: "", want: false},
		{name: "root slash repoPath", sel: sel, repoPath: "/", want: false},
		{name: "empty selection never matches", sel: Selection{}, repoPath: "README.md", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sel.Matches(tc.repoPath); got != tc.want {
				t.Errorf("Matches(%q) = %v; want %v", tc.repoPath, got, tc.want)
			}
		})
	}
}

func mustNew(t *testing.T, paths ...string) Selection {
	t.Helper()
	sel, err := New(paths)
	if err != nil {
		t.Fatalf("New(%v) unexpected error: %v", paths, err)
	}
	return sel
}
