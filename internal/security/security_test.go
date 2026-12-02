package security

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeURL(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		allowFile bool
		want      string
		wantErr   bool
	}{
		// Valid shorthands
		{
			name: "bare owner/repo shorthand",
			raw:  "owner/repo",
			want: "https://github.com/owner/repo.git",
		},
		{
			name: "bare owner/repo with .git suffix",
			raw:  "owner/repo.git",
			want: "https://github.com/owner/repo.git",
		},
		{
			name: "bare owner/repo with surrounding whitespace",
			raw:  "  SeeHy-Labs/seegit  ",
			want: "https://github.com/SeeHy-Labs/seegit.git",
		},
		{
			name: "github shorthand",
			raw:  "github:owner/repo",
			want: "https://github.com/owner/repo.git",
		},
		{
			name: "github shorthand with .git",
			raw:  "github:owner/repo.git",
			want: "https://github.com/owner/repo.git",
		},
		{
			name: "gitlab shorthand",
			raw:  "gitlab:owner/repo",
			want: "https://gitlab.com/owner/repo.git",
		},
		{
			name: "gitlab subgroup shorthand",
			raw:  "gitlab:group/subgroup/repo",
			want: "https://gitlab.com/group/subgroup/repo.git",
		},

		// Valid standard URLs
		{
			name: "https URL",
			raw:  "https://github.com/owner/repo.git",
			want: "https://github.com/owner/repo.git",
		},
		{
			name: "https URL with custom port and nested path",
			raw:  "https://git.example.com:8443/team/sub/app.git",
			want: "https://git.example.com:8443/team/sub/app.git",
		},
		{
			name: "ssh URL",
			raw:  "ssh://git@github.com/owner/repo.git",
			want: "ssh://git@github.com/owner/repo.git",
		},
		{
			name: "SCP-style git@host:path",
			raw:  "git@github.com:owner/repo.git",
			want: "git@github.com:owner/repo.git",
		},
		{
			name: "SCP-style custom host and user",
			raw:  "deploy@git.internal.example:team/app",
			want: "deploy@git.internal.example:team/app",
		},

		// file:// allow vs deny
		{
			name:      "file URL denied by default",
			raw:       "file:///tmp/fixture-repo",
			allowFile: false,
			wantErr:   true,
		},
		{
			name:      "file URL allowed when allowFile=true",
			raw:       "file:///tmp/fixture-repo",
			allowFile: true,
			want:      "file:///tmp/fixture-repo",
		},
		{
			name:      "file URL missing path rejected even when allowFile=true",
			raw:       "file://",
			allowFile: true,
			wantErr:   true,
		},

		// Argument injection
		{
			name:    "argument injection --upload-pack",
			raw:     "--upload-pack=touch /tmp/pwned",
			wantErr: true,
		},
		{
			name:    "argument injection --upload-pack without space",
			raw:     "--upload-pack=evil",
			wantErr: true,
		},
		{
			name:    "argument injection -u flag",
			raw:     "-uorigin",
			wantErr: true,
		},
		{
			name:    "argument injection SCP host leading dash",
			raw:     "git@-oProxyCommand=evil:owner/repo.git",
			wantErr: true,
		},
		{
			name:    "argument injection SCP path leading dash",
			raw:     "git@github.com:-evil/repo.git",
			wantErr: true,
		},
		{
			name:    "argument injection https host leading dash",
			raw:     "https://-evil.com/owner/repo.git",
			wantErr: true,
		},
		{
			name:    "argument injection ssh user leading dash",
			raw:     "ssh://-oProxyCommand@github.com/owner/repo.git",
			wantErr: true,
		},

		// Forbidden schemes & protocols
		{
			name:    "ext:: protocol rejected",
			raw:     "ext::sh -c evil",
			wantErr: true,
		},
		{
			name:    "ext:: protocol without spaces rejected",
			raw:     "ext::git-upload-pack",
			wantErr: true,
		},
		{
			name:    "EXT:: uppercase rejected",
			raw:     "EXT::evil",
			wantErr: true,
		},
		{
			name:    "http scheme rejected",
			raw:     "http://github.com/owner/repo.git",
			wantErr: true,
		},
		{
			name:    "git scheme rejected",
			raw:     "git://github.com/owner/repo.git",
			wantErr: true,
		},
		{
			name:    "ftp scheme rejected",
			raw:     "ftp://example.com/repo.git",
			wantErr: true,
		},
		{
			name:    "javascript scheme rejected",
			raw:     "javascript:alert(1)",
			wantErr: true,
		},

		// Empty, whitespace, control characters
		{
			name:    "empty string",
			raw:     "",
			wantErr: true,
		},
		{
			name:    "whitespace only",
			raw:     "   \t\n  ",
			wantErr: true,
		},
		{
			name:    "embedded space",
			raw:     "https://github.com/owner/my repo.git",
			wantErr: true,
		},
		{
			name:    "embedded newline",
			raw:     "https://github.com/owner/repo\n.git",
			wantErr: true,
		},
		{
			name:    "NUL byte",
			raw:     "https://github.com/owner/repo\x00.git",
			wantErr: true,
		},
		{
			name:    "DEL control char",
			raw:     "owner/repo\x7f",
			wantErr: true,
		},

		// Malformed inputs
		{
			name:    "https missing path",
			raw:     "https://github.com",
			wantErr: true,
		},
		{
			name:    "https root slash only",
			raw:     "https://github.com/",
			wantErr: true,
		},
		{
			name:    "single word not shorthand",
			raw:     "justarepo",
			wantErr: true,
		},
		{
			name:    "bare shorthand too many segments",
			raw:     "a/b/c",
			wantErr: true,
		},
		{
			name:    "bare shorthand traversal",
			raw:     "../etc",
			wantErr: true,
		},
		{
			name:    "SCP double colon rejected",
			raw:     "git@github.com::owner/repo",
			wantErr: true,
		},
		{
			name:    "SCP path traversal rejected",
			raw:     "git@github.com:owner/../../etc/passwd",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeURL(tc.raw, tc.allowFile)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeURL(%q, %v) = %q, nil; want error", tc.raw, tc.allowFile, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeURL(%q, %v) unexpected error: %v", tc.raw, tc.allowFile, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeURL(%q, %v) = %q; want %q", tc.raw, tc.allowFile, got, tc.want)
			}
		})
	}
}

func TestValidateRef(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		wantErr bool
	}{
		{name: "empty means default branch", ref: "", wantErr: false},
		{name: "main branch", ref: "main", wantErr: false},
		{name: "semver tag", ref: "v2.1.0-rc.1", wantErr: false},
		{name: "nested branch", ref: "feat/sparse-checkout", wantErr: false},
		{name: "full ref path", ref: "refs/heads/main", wantErr: false},
		{name: "commit SHA", ref: "0123456789abcdef0123456789abcdef01234567", wantErr: false},

		// Rejected cases
		{name: "leading dash flag", ref: "--upload-pack=evil", wantErr: true},
		{name: "short flag", ref: "-b", wantErr: true},
		{name: "NUL byte", ref: "main\x00", wantErr: true},
		{name: "control char", ref: "main\x1b[31m", wantErr: true},
		{name: "space", ref: "my branch", wantErr: true},
		{name: "tab", ref: "my\tbranch", wantErr: true},
		{name: "double dot", ref: "v1..v2", wantErr: true},
		{name: "reflog syntax", ref: "HEAD@{1}", wantErr: true},
		{name: "tilde", ref: "HEAD~1", wantErr: true},
		{name: "caret", ref: "HEAD^2", wantErr: true},
		{name: "colon", ref: "main:README.md", wantErr: true},
		{name: "question mark", ref: "v1.?", wantErr: true},
		{name: "asterisk", ref: "refs/heads/*", wantErr: true},
		{name: "open bracket", ref: "feat/[wip]", wantErr: true},
		{name: "backslash", ref: `feat\branch`, wantErr: true},
		{name: "trailing dot", ref: "release.", wantErr: true},
		{name: "trailing .lock", ref: "main.lock", wantErr: true},
		{name: "component .lock", ref: "feat/foo.lock/bar", wantErr: true},
		{name: "leading slash", ref: "/main", wantErr: true},
		{name: "trailing slash", ref: "main/", wantErr: true},
		{name: "double slash", ref: "feat//branch", wantErr: true},
		{name: "bare @", ref: "@", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRef(tc.ref)
			if tc.wantErr && err == nil {
				t.Errorf("ValidateRef(%q) = nil; want error", tc.ref)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("ValidateRef(%q) unexpected error: %v", tc.ref, err)
			}
		})
	}
}

func TestValidateRepoPath(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "simple file", in: "README.md", want: "README.md"},
		{name: "nested file", in: "src/main.go", want: "src/main.go"},
		{name: "folder with trailing slash", in: "src/", want: "src/"},
		{name: "nested folder with trailing slash", in: "docs/api/", want: "docs/api/"},
		{name: "redundant slashes collapsed", in: "a//b///c", want: "a/b/c"},
		{name: "redundant slashes with trailing slash", in: "a//b//", want: "a/b/"},
		{name: "spaces and unicode allowed", in: "docs/שלום עולם/file 1.md", want: "docs/שלום עולם/file 1.md"},
		{name: "gitignore metachars allowed", in: "dir/foo*bar/[test].go", want: "dir/foo*bar/[test].go"},
		{name: "hash and bang allowed", in: "!important/#notes.md", want: "!important/#notes.md"},

		// Rejected cases
		{name: "empty", in: "", wantErr: true},
		{name: "leading dash", in: "-foo", wantErr: true},
		{name: "double dash flag", in: "--no-cone", wantErr: true},
		{name: "absolute unix path", in: "/etc/passwd", wantErr: true},
		{name: "root slash only", in: "/", wantErr: true},
		{name: "windows drive path", in: "C:/Windows/System32", wantErr: true},
		{name: "lowercase windows drive", in: "c:/foo", wantErr: true},
		{name: "backslash rejected", in: `src\main.go`, wantErr: true},
		{name: "NUL byte rejected", in: "src/main\x00.go", wantErr: true},
		{name: "newline control char rejected", in: "src/\nmain.go", wantErr: true},
		{name: "dot segment", in: ".", wantErr: true},
		{name: "dot slash prefix", in: "./src/main.go", wantErr: true},
		{name: "dot inside path", in: "src/./main.go", wantErr: true},
		{name: "dotdot segment", in: "..", wantErr: true},
		{name: "dotdot prefix", in: "../secret", wantErr: true},
		{name: "dotdot inside path", in: "src/../secret", wantErr: true},
		{name: "dotdot trailing", in: "src/..", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateRepoPath(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ValidateRepoPath(%q) = %q, nil; want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateRepoPath(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("ValidateRepoPath(%q) = %q; want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSafeJoin(t *testing.T) {
	base := t.TempDir()

	tests := []struct {
		name    string
		baseDir string
		relPath string
		want    string
		wantErr bool
	}{
		{
			name:    "simple relative file",
			baseDir: base,
			relPath: "README.md",
			want:    filepath.Join(base, "README.md"),
		},
		{
			name:    "nested relative path",
			baseDir: base,
			relPath: "src/pkg/file.go",
			want:    filepath.Join(base, "src", "pkg", "file.go"),
		},
		{
			name:    "traversal escaping parent",
			baseDir: base,
			relPath: "../../etc/passwd",
			wantErr: true,
		},
		{
			name:    "sibling prefix collision attack",
			baseDir: base,
			relPath: "../" + filepath.Base(base) + "-evil/file.txt",
			wantErr: true,
		},
		{
			name:    "absolute unix path rejected",
			baseDir: base,
			relPath: "/etc/passwd",
			wantErr: true,
		},
		{
			name:    "windows drive path rejected",
			baseDir: base,
			relPath: "C:/Windows/win.ini",
			wantErr: true,
		},
		{
			name:    "NUL byte rejected",
			baseDir: base,
			relPath: "a\x00b",
			wantErr: true,
		},
		{
			name:    "empty baseDir rejected",
			baseDir: "",
			relPath: "file.txt",
			wantErr: true,
		},
		{
			name:    "empty relPath rejected",
			baseDir: base,
			relPath: "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SafeJoin(tc.baseDir, tc.relPath)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SafeJoin(%q, %q) = %q, nil; want error", tc.baseDir, tc.relPath, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SafeJoin(%q, %q) unexpected error: %v", tc.baseDir, tc.relPath, err)
			}
			if got != tc.want {
				t.Errorf("SafeJoin(%q, %q) = %q; want %q", tc.baseDir, tc.relPath, got, tc.want)
			}
		})
	}
}

func TestValidateSymlinkTarget(t *testing.T) {
	base := t.TempDir()

	tests := []struct {
		name        string
		linkPath    string
		target      string
		wantEscapes bool
		wantErr     bool
	}{
		{
			name:        "safe sibling symlink",
			linkPath:    filepath.Join(base, "dir", "link"),
			target:      "sibling.txt",
			wantEscapes: false,
		},
		{
			name:        "safe relative parent within base",
			linkPath:    filepath.Join(base, "a", "b", "link"),
			target:      "../c/file.txt",
			wantEscapes: false,
		},
		{
			name:        "safe relative linkPath within base",
			linkPath:    "a/link",
			target:      "../b/file.txt",
			wantEscapes: false,
		},
		{
			name:        "safe absolute target inside base",
			linkPath:    filepath.Join(base, "link"),
			target:      filepath.Join(base, "sub", "file.txt"),
			wantEscapes: false,
		},
		{
			name:        "escaping relative target",
			linkPath:    filepath.Join(base, "a", "link"),
			target:      "../../etc/passwd",
			wantEscapes: true,
		},
		{
			name:        "escaping sibling prefix collision",
			linkPath:    filepath.Join(base, "link"),
			target:      "../" + filepath.Base(base) + "-other/secret",
			wantEscapes: true,
		},
		{
			name:        "escaping absolute target",
			linkPath:    filepath.Join(base, "link"),
			target:      "/etc/passwd",
			wantEscapes: true,
		},
		{
			name:        "linkPath itself outside base returns error",
			linkPath:    filepath.Join(filepath.Dir(base), "outside", "link"),
			target:      "passwd",
			wantEscapes: true,
			wantErr:     true,
		},
		{
			name:        "NUL byte in target returns error",
			linkPath:    filepath.Join(base, "link"),
			target:      "foo\x00bar",
			wantEscapes: true,
			wantErr:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			escapes, err := ValidateSymlinkTarget(base, tc.linkPath, tc.target)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ValidateSymlinkTarget(%q, %q, %q) err = nil; want error", base, tc.linkPath, tc.target)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateSymlinkTarget(%q, %q, %q) unexpected error: %v", base, tc.linkPath, tc.target, err)
			}
			if escapes != tc.wantEscapes {
				t.Errorf("ValidateSymlinkTarget(%q, %q, %q) escapes = %v; want %v", base, tc.linkPath, tc.target, escapes, tc.wantEscapes)
			}
		})
	}
}

func TestRedactSecrets(t *testing.T) {
	// Synthetic tokens constructed dynamically to avoid static secret-scanner false positives.
	ghpTok := "ghp_" + strings.Repeat("a", 20)
	ghoTok := "gho_" + strings.Repeat("b", 20)
	ghuTok := "ghu_" + strings.Repeat("c", 20)
	ghsTok := "ghs_" + strings.Repeat("d", 20)
	ghPat := "github_pat_" + strings.Repeat("e", 24)
	glPat := "glpat-" + strings.Repeat("f", 20)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty string",
			in:   "",
			want: "",
		},
		{
			name: "clean text unchanged",
			in:   "fatal: repository 'https://github.com/SeeHy-Labs/seegit.git' not found",
			want: "fatal: repository 'https://github.com/SeeHy-Labs/seegit.git' not found",
		},
		{
			name: "ssh git user preserved",
			in:   "cloning ssh://git@github.com/owner/repo.git",
			want: "cloning ssh://git@github.com/owner/repo.git",
		},
		{
			name: "https user:pass redacted",
			in:   "fatal: failed to clone https://alice:s3cr3t@github.com/owner/repo.git",
			want: "fatal: failed to clone https://***@github.com/owner/repo.git",
		},
		{
			name: "https token-only userinfo redacted",
			in:   "https://" + ghpTok + "@github.com/owner/repo.git",
			want: "https://***@github.com/owner/repo.git",
		},
		{
			name: "ssh user:pass redacted",
			in:   "ssh://alice:s3cr3t@git.example.com/team/app.git",
			want: "ssh://***@git.example.com/team/app.git",
		},
		{
			name: "GitHub ghp token",
			in:   "token=" + ghpTok + " failed",
			want: "token=*** failed",
		},
		{
			name: "GitHub gho/ghu/ghs tokens",
			in:   ghoTok + " " + ghuTok + " " + ghsTok,
			want: "*** *** ***",
		},
		{
			name: "GitHub fine-grained PAT",
			in:   "using " + ghPat,
			want: "using ***",
		},
		{
			name: "GitLab PAT",
			in:   "using " + glPat + " for fetch",
			want: "using *** for fetch",
		},
		{
			name: "Bearer token",
			in:   "rejected Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig from API",
			want: "rejected Bearer *** from API",
		},
		{
			name: "Authorization Bearer header",
			in:   "Authorization: Bearer synthetic_tok_12345\nHost: api.github.com",
			want: "Authorization: ***\nHost: api.github.com",
		},
		{
			name: "Authorization Basic header",
			in:   "authorization: Basic dXNlcjpwYXNz",
			want: "authorization: ***",
		},
		{
			name: "Authorization raw header",
			in:   "Authorization: rawsecretvalue",
			want: "Authorization: ***",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactSecrets(tc.in)
			if got != tc.want {
				t.Errorf("RedactSecrets(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}
