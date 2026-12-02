package security

import (
	"testing"
)

func TestParseDeepLink(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		allowFile bool
		want      DeepLink
		wantErr   bool
	}{
		// GitHub tree URLs
		{
			name: "github tree with nested path",
			raw:  "https://github.com/SeeHy-Labs/seegit/tree/main/internal/engine",
			want: DeepLink{
				RepoURL: "https://github.com/SeeHy-Labs/seegit.git",
				Ref:     "main",
				Path:    "internal/engine/",
				IsDir:   true,
			},
		},
		{
			name: "github tree with trailing slash",
			raw:  "https://github.com/SeeHy-Labs/seegit/tree/main/demos/landing-demo/",
			want: DeepLink{
				RepoURL: "https://github.com/SeeHy-Labs/seegit.git",
				Ref:     "main",
				Path:    "demos/landing-demo/",
				IsDir:   true,
			},
		},
		{
			name: "github tree ref only",
			raw:  "https://github.com/SeeHy-Labs/seegit/tree/v1.2.3",
			want: DeepLink{
				RepoURL: "https://github.com/SeeHy-Labs/seegit.git",
				Ref:     "v1.2.3",
				Path:    "",
				IsDir:   true,
			},
		},
		{
			name: "github tree ref only with trailing slash",
			raw:  "https://github.com/SeeHy-Labs/seegit/tree/main/",
			want: DeepLink{
				RepoURL: "https://github.com/SeeHy-Labs/seegit.git",
				Ref:     "main",
				Path:    "",
				IsDir:   true,
			},
		},
		{
			name: "github tree with query and fragment and whitespace",
			raw:  "  https://github.com/owner/repo/tree/main/src/app?tab=readme-ov-file#section-1  ",
			want: DeepLink{
				RepoURL: "https://github.com/owner/repo.git",
				Ref:     "main",
				Path:    "src/app/",
				IsDir:   true,
			},
		},
		{
			name: "github tree with percent-encoded spaces and unicode",
			raw:  "https://github.com/owner/repo/tree/main/my%20folder/sub%20dir",
			want: DeepLink{
				RepoURL: "https://github.com/owner/repo.git",
				Ref:     "main",
				Path:    "my folder/sub dir/",
				IsDir:   true,
			},
		},
		{
			name: "github tree with percent-encoded branch slash",
			raw:  "https://github.com/owner/repo/tree/feat%2Fqol-upgrades/internal/security",
			want: DeepLink{
				RepoURL: "https://github.com/owner/repo.git",
				Ref:     "feat/qol-upgrades",
				Path:    "internal/security/",
				IsDir:   true,
			},
		},

		// GitHub blob URLs
		{
			name: "github blob file",
			raw:  "https://github.com/owner/repo/blob/main/cmd/seegit/main.go",
			want: DeepLink{
				RepoURL: "https://github.com/owner/repo.git",
				Ref:     "main",
				Path:    "cmd/seegit/main.go",
				IsDir:   false,
			},
		},
		{
			name: "github blob with line fragment and query",
			raw:  "https://github.com/owner/repo/blob/abc1234/src/my%20file.txt?plain=1#L10-L25",
			want: DeepLink{
				RepoURL: "https://github.com/owner/repo.git",
				Ref:     "abc1234",
				Path:    "src/my file.txt",
				IsDir:   false,
			},
		},
		{
			name: "github blob uppercase host",
			raw:  "HTTPS://GITHUB.COM/Owner/Repo/blob/main/README.md#L1",
			want: DeepLink{
				RepoURL: "https://github.com/Owner/Repo.git",
				Ref:     "main",
				Path:    "README.md",
				IsDir:   false,
			},
		},

		// GitLab tree & blob URLs (including nested subgroups)
		{
			name: "gitlab tree simple group",
			raw:  "https://gitlab.com/group/project/-/tree/main/pkg/api",
			want: DeepLink{
				RepoURL: "https://gitlab.com/group/project.git",
				Ref:     "main",
				Path:    "pkg/api/",
				IsDir:   true,
			},
		},
		{
			name: "gitlab tree nested subgroups",
			raw:  "https://gitlab.com/org/sub1/sub2/project/-/tree/release-1/demos/landing%20demo?ref_type=heads#top",
			want: DeepLink{
				RepoURL: "https://gitlab.com/org/sub1/sub2/project.git",
				Ref:     "release-1",
				Path:    "demos/landing demo/",
				IsDir:   true,
			},
		},
		{
			name: "gitlab tree ref only",
			raw:  "https://gitlab.com/org/sub/project/-/tree/v2.0.0?ref_type=tags",
			want: DeepLink{
				RepoURL: "https://gitlab.com/org/sub/project.git",
				Ref:     "v2.0.0",
				Path:    "",
				IsDir:   true,
			},
		},
		{
			name: "gitlab blob nested subgroups",
			raw:  "https://gitlab.com/org/team/repo/-/blob/main/docs/guide%20v2.md?ref_type=heads#L42",
			want: DeepLink{
				RepoURL: "https://gitlab.com/org/team/repo.git",
				Ref:     "main",
				Path:    "docs/guide v2.md",
				IsDir:   false,
			},
		},

		// Non-deep-link passthroughs
		{
			name: "plain github https url",
			raw:  "https://github.com/owner/repo.git",
			want: DeepLink{RepoURL: "https://github.com/owner/repo.git"},
		},
		{
			name: "plain github repo url without .git",
			raw:  "https://github.com/owner/repo",
			want: DeepLink{RepoURL: "https://github.com/owner/repo"},
		},
		{
			name: "plain gitlab https url",
			raw:  "https://gitlab.com/group/sub/repo.git",
			want: DeepLink{RepoURL: "https://gitlab.com/group/sub/repo.git"},
		},
		{
			name: "ssh url",
			raw:  "ssh://git@github.com/owner/repo.git",
			want: DeepLink{RepoURL: "ssh://git@github.com/owner/repo.git"},
		},
		{
			name: "scp syntax",
			raw:  "git@github.com:owner/repo.git",
			want: DeepLink{RepoURL: "git@github.com:owner/repo.git"},
		},
		{
			name: "bare owner/repo shorthand",
			raw:  "owner/repo",
			want: DeepLink{RepoURL: "https://github.com/owner/repo.git"},
		},
		{
			name: "github shorthand",
			raw:  "github:owner/repo",
			want: DeepLink{RepoURL: "https://github.com/owner/repo.git"},
		},
		{
			name: "gitlab shorthand with subgroup",
			raw:  "gitlab:org/sub/repo",
			want: DeepLink{RepoURL: "https://gitlab.com/org/sub/repo.git"},
		},
		{
			name:      "file url allowed",
			raw:       "file:///tmp/repo.git",
			allowFile: true,
			want:      DeepLink{RepoURL: "file:///tmp/repo.git"},
		},

		// Error cases
		{
			name:      "file url disallowed",
			raw:       "file:///tmp/repo.git",
			allowFile: false,
			wantErr:   true,
		},
		{
			name:    "empty input",
			raw:     "   ",
			wantErr: true,
		},
		{
			name:    "leading dash",
			raw:     "-https://github.com/owner/repo",
			wantErr: true,
		},
		{
			name:    "github blob missing path",
			raw:     "https://github.com/owner/repo/blob/main",
			wantErr: true,
		},
		{
			name:    "github blob trailing slash",
			raw:     "https://github.com/owner/repo/blob/main/dir/",
			wantErr: true,
		},
		{
			name:    "github tree missing ref",
			raw:     "https://github.com/owner/repo/tree/",
			wantErr: true,
		},
		{
			name:    "gitlab blob missing path",
			raw:     "https://gitlab.com/group/repo/-/blob/main",
			wantErr: true,
		},
		{
			name:    "gitlab tree missing group",
			raw:     "https://gitlab.com/onlyone/-/tree/main/dir",
			wantErr: true,
		},
		{
			name:    "traversal literal dot-dot in github tree",
			raw:     "https://github.com/owner/repo/tree/main/a/../b",
			wantErr: true,
		},
		{
			name:    "traversal percent-encoded dot-dot in github blob",
			raw:     "https://github.com/owner/repo/blob/main/%2e%2e/secret.txt",
			wantErr: true,
		},
		{
			name:    "traversal percent-encoded slash and dot-dot in gitlab",
			raw:     "https://gitlab.com/org/repo/-/blob/main/sub%2F..%2F..%2Fetc%2Fpasswd",
			wantErr: true,
		},
		{
			name:    "invalid ref with leading dash",
			raw:     "https://github.com/owner/repo/tree/-evil/src",
			wantErr: true,
		},
		{
			name:    "invalid ref with dot-dot",
			raw:     "https://github.com/owner/repo/tree/a..b/src",
			wantErr: true,
		},
		{
			name:    "invalid path with leading dash",
			raw:     "https://github.com/owner/repo/blob/main/-flag.txt",
			wantErr: true,
		},
		{
			name:    "invalid path with percent-encoded backslash",
			raw:     "https://github.com/owner/repo/blob/main/a%5Cb.txt",
			wantErr: true,
		},
		{
			name:    "invalid path with percent-encoded NUL",
			raw:     "https://github.com/owner/repo/blob/main/a%00b.txt",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDeepLink(tc.raw, tc.allowFile)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseDeepLink(%q) = %+v, want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDeepLink(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("ParseDeepLink(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}
