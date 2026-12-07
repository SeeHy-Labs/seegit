package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SeeHy-Labs/seegit/internal/config"
)

func TestAuthOriginForURL_HostScoping(t *testing.T) {
	tests := []struct {
		url        string
		wantHost   string
		wantOrigin string
		wantOK     bool
	}{
		{
			url:        "https://github.com/owner/repo.git",
			wantHost:   "github.com",
			wantOrigin: "https://github.com",
			wantOK:     true,
		},
		{
			url:        "HTTPS://GitHub.COM/owner/repo.git",
			wantHost:   "github.com",
			wantOrigin: "https://github.com",
			wantOK:     true,
		},
		{
			url:        "https://gitlab.com/group/subgroup/repo.git",
			wantHost:   "gitlab.com",
			wantOrigin: "https://gitlab.com",
			wantOK:     true,
		},
		{
			url:        "https://codeberg.org/owner/repo.git",
			wantHost:   "codeberg.org",
			wantOrigin: "https://codeberg.org",
			wantOK:     true,
		},
		{
			url:        "https://git.example.com:8443/team/repo.git",
			wantHost:   "git.example.com:8443",
			wantOrigin: "https://git.example.com:8443",
			wantOK:     true,
		},
		{
			url:        "https://[::1]/org/repo.git",
			wantHost:   "[::1]",
			wantOrigin: "https://[::1]",
			wantOK:     true,
		},
		{
			url:        "https://[::1]:443/org/repo.git",
			wantHost:   "[::1]",
			wantOrigin: "https://[::1]:443",
			wantOK:     true,
		},
		{
			url:        "https://[::1]:8443/org/repo.git",
			wantHost:   "[::1]:8443",
			wantOrigin: "https://[::1]:8443",
			wantOK:     true,
		},
		{
			url:        "https://evil-github.com/owner/repo.git",
			wantHost:   "evil-github.com",
			wantOrigin: "https://evil-github.com",
			wantOK:     true,
		},
		{
			url:        "https://github.com.evil.example/owner/repo.git",
			wantHost:   "github.com.evil.example",
			wantOrigin: "https://github.com.evil.example",
			wantOK:     true,
		},
		{
			url:    "http://git.example.com/owner/repo.git",
			wantOK: false,
		},
		{
			url:    "https://-bad.example.com/owner/repo.git",
			wantOK: false,
		},
		{
			url:    "ssh://git@github.com/owner/repo.git",
			wantOK: false,
		},
		{
			url:    "git@github.com:owner/repo.git",
			wantOK: false,
		},
		{
			url:    "file:///tmp/repo.git",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			host, origin, ok := authOriginForURL(tc.url)
			if ok != tc.wantOK || host != tc.wantHost || origin != tc.wantOrigin {
				t.Fatalf("authOriginForURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.url, host, origin, ok, tc.wantHost, tc.wantOrigin, tc.wantOK)
			}
		})
	}
}

func TestDefaultTokenResolver_EnvPriorityAndHostScoping(t *testing.T) {
	cliCalled := false
	resolver := &DefaultTokenResolver{
		Getenv: func(k string) string {
			switch k {
			case "GITHUB_TOKEN":
				return "gh-env-tok-123"
			case "GITLAB_TOKEN":
				return "gl-env-tok-456"
			default:
				return ""
			}
		},
		LookPath: func(string) (string, error) {
			return "/usr/bin/fake", nil
		},
		RunCLI: func(context.Context, string, ...string) (string, error) {
			cliCalled = true
			return "cli-tok-should-not-win\n", nil
		},
	}

	tok, ok, err := resolver.ResolveToken(context.Background(), "github.com")
	if err != nil || !ok || tok != "gh-env-tok-123" {
		t.Fatalf("github.com env resolve = (%q, %v, %v), want (gh-env-tok-123, true, nil)", tok, ok, err)
	}
	if cliCalled {
		t.Fatal("expected GITHUB_TOKEN env to take priority over gh CLI")
	}

	tok, ok, err = resolver.ResolveToken(context.Background(), "gitlab.com")
	if err != nil || !ok || tok != "gl-env-tok-456" {
		t.Fatalf("gitlab.com env resolve = (%q, %v, %v), want (gl-env-tok-456, true, nil)", tok, ok, err)
	}
	if cliCalled {
		t.Fatal("expected GITLAB_TOKEN env to take priority over glab CLI")
	}

	// Unsupported host must never receive any token.
	tok, ok, err = resolver.ResolveToken(context.Background(), "codeberg.org")
	if err != nil || ok || tok != "" {
		t.Fatalf("codeberg.org resolve = (%q, %v, %v), want ('', false, nil)", tok, ok, err)
	}
}

func TestDefaultTokenResolver_CLIFallbackAndNoCrossHostLeak(t *testing.T) {
	resolver := &DefaultTokenResolver{
		Getenv: func(k string) string {
			if k == "GITHUB_TOKEN" {
				return "gh-only-tok"
			}
			return ""
		},
		LookPath: func(name string) (string, error) {
			if name == "gh" || name == "glab" {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "glab" {
				return "gitlab.com\n  ✓ Logged in to gitlab.com\n  ✓ Token: gl-cli-tok-789\n", nil
			}
			return "", errors.New("unexpected cli")
		},
	}

	// Asking for gitlab.com when only GITHUB_TOKEN is set must NOT return GITHUB_TOKEN;
	// it should fall back to glab CLI instead.
	tok, ok, err := resolver.ResolveToken(context.Background(), "gitlab.com")
	if err != nil || !ok || tok != "gl-cli-tok-789" {
		t.Fatalf("gitlab.com CLI fallback = (%q, %v, %v), want (gl-cli-tok-789, true, nil)", tok, ok, err)
	}

	// Asking for github.com when GITHUB_TOKEN is unset falls back to gh auth token --hostname github.com.
	ghCLIResolver := &DefaultTokenResolver{
		Getenv:   func(string) string { return "" },
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "gh" && len(args) == 4 && args[0] == "auth" && args[1] == "token" && args[2] == "--hostname" && args[3] == "github.com" {
				return "gh-cli-tok-999\n", nil
			}
			return "", fmt.Errorf("unexpected cli call: %s %v", name, args)
		},
	}
	tok, ok, err = ghCLIResolver.ResolveToken(context.Background(), "github.com")
	if err != nil || !ok || tok != "gh-cli-tok-999" {
		t.Fatalf("github.com gh fallback = (%q, %v, %v), want (gh-cli-tok-999, true, nil)", tok, ok, err)
	}
}

func TestProbeGHAuthStatus(t *testing.T) {
	ctx := context.Background()

	t.Run("not found", func(t *testing.T) {
		res := &DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "", errors.New("not in PATH") },
		}
		got := ProbeGHAuthStatus(ctx, res)
		if got.Installed || got.Authenticated || got.Detail != "not found" {
			t.Fatalf("ProbeGHAuthStatus(not found) = %+v", got)
		}
	})

	t.Run("installed not logged in", func(t *testing.T) {
		var gotArgs []string
		res := &DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "/usr/bin/gh", nil },
			RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
				gotArgs = append([]string{name}, args...)
				return "ghp_should_never_appear_in_detail", errors.New("exit status 1")
			},
		}
		got := ProbeGHAuthStatus(ctx, res)
		if !got.Installed || got.Authenticated || got.Path != "/usr/bin/gh" {
			t.Fatalf("ProbeGHAuthStatus(not logged in) = %+v", got)
		}
		if got.Detail != "installed, not logged in (run 'gh auth login')" {
			t.Fatalf("unexpected Detail = %q", got.Detail)
		}
		if strings.Contains(got.Detail, "ghp_should_never_appear_in_detail") {
			t.Fatalf("token leaked into Detail: %q", got.Detail)
		}
		wantArgs := "gh auth status --hostname github.com"
		if strings.Join(gotArgs, " ") != wantArgs {
			t.Fatalf("RunCLI args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
		}
	})

	t.Run("authenticated", func(t *testing.T) {
		var gotArgs []string
		res := &DefaultTokenResolver{
			LookPath: func(string) (string, error) { return "/usr/bin/gh", nil },
			RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
				gotArgs = append([]string{name}, args...)
				return "github.com\n  ✓ Logged in to github.com\n  - Token: gho_secret_token_value\n", nil
			},
		}
		got := ProbeGHAuthStatus(ctx, res)
		if !got.Installed || !got.Authenticated || got.Path != "/usr/bin/gh" {
			t.Fatalf("ProbeGHAuthStatus(authenticated) = %+v", got)
		}
		if got.Detail != "authenticated (github.com)" {
			t.Fatalf("unexpected Detail = %q", got.Detail)
		}
		if strings.Contains(got.Detail, "gho_secret_token_value") {
			t.Fatalf("token leaked into Detail: %q", got.Detail)
		}
		wantArgs := "gh auth status --hostname github.com"
		if strings.Join(gotArgs, " ") != wantArgs {
			t.Fatalf("RunCLI args = %q, want %q", strings.Join(gotArgs, " "), wantArgs)
		}
	})
}

func TestEphemeralAuthEnv_Format(t *testing.T) {
	ghEnv := ephemeralAuthEnv("github.com", "https://github.com", "test-secret-token")
	wantGHVal := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:test-secret-token"))
	wantGH := []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com.extraHeader",
		"GIT_CONFIG_VALUE_0=" + wantGHVal,
	}
	if len(ghEnv) != len(wantGH) {
		t.Fatalf("ghEnv len = %d, want %d", len(ghEnv), len(wantGH))
	}
	for i := range wantGH {
		if ghEnv[i] != wantGH[i] {
			t.Fatalf("ghEnv[%d] = %q, want %q", i, ghEnv[i], wantGH[i])
		}
	}

	glEnv := ephemeralAuthEnv("gitlab.com", "https://gitlab.com", "gl-secret-token")
	wantGLVal := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:gl-secret-token"))
	if glEnv[1] != "GIT_CONFIG_KEY_0=http.https://gitlab.com.extraHeader" {
		t.Fatalf("glEnv key = %q", glEnv[1])
	}
	if glEnv[2] != "GIT_CONFIG_VALUE_0="+wantGLVal {
		t.Fatalf("glEnv val = %q, want %q", glEnv[2], "GIT_CONFIG_VALUE_0="+wantGLVal)
	}
}

type mockTokenResolver struct {
	tokens map[string]string
	calls  []string
}

func (m *mockTokenResolver) ResolveToken(_ context.Context, host string) (string, bool, error) {
	m.calls = append(m.calls, host)
	tok, ok := m.tokens[host]
	return tok, ok, nil
}

func TestWithAuthRetry_PrefersNativeGitThenRetriesWithScopedToken(t *testing.T) {
	ctx := context.Background()

	// 1. Native Git succeeds on first try -> TokenResolver must NOT be invoked.
	mock1 := &mockTokenResolver{tokens: map[string]string{"github.com": "tok-1"}}
	eng1 := New(Options{TokenResolver: mock1})
	attempts := 0
	_, _, usedAuth, err := eng1.withAuthRetry(ctx, "https://github.com/owner/repo.git", func(authEnv []string) ([]byte, []byte, error) {
		attempts++
		if len(authEnv) != 0 {
			t.Fatalf("first attempt must not inject fallback auth env, got %v", authEnv)
		}
		return []byte("ok"), nil, nil
	})
	if err != nil || attempts != 1 || len(usedAuth) != 0 || len(mock1.calls) != 0 {
		t.Fatalf("unexpected native-success behavior: err=%v attempts=%d usedAuth=%v calls=%v", err, attempts, usedAuth, mock1.calls)
	}

	// 2. First attempt fails with ErrAuthFailed on github.com -> retries with GIT_CONFIG_* env.
	mock2 := &mockTokenResolver{tokens: map[string]string{"github.com": "tok-gh-retry"}}
	eng2 := New(Options{TokenResolver: mock2})
	attempts = 0
	var retryEnv []string
	_, _, usedAuth, err = eng2.withAuthRetry(ctx, "https://github.com/owner/private.git", func(authEnv []string) ([]byte, []byte, error) {
		attempts++
		if attempts == 1 {
			return nil, []byte("Authentication failed"), fmt.Errorf("%w: git clone", ErrAuthFailed)
		}
		retryEnv = authEnv
		return []byte("cloned"), nil, nil
	})
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
	if len(mock2.calls) != 1 || mock2.calls[0] != "github.com" {
		t.Fatalf("expected ResolveToken called once for github.com, got %v", mock2.calls)
	}
	if len(retryEnv) != 3 || retryEnv[0] != "GIT_CONFIG_COUNT=1" || retryEnv[1] != "GIT_CONFIG_KEY_0=http.https://github.com.extraHeader" {
		t.Fatalf("unexpected retryEnv: %v", retryEnv)
	}
	if len(usedAuth) != 3 {
		t.Fatalf("expected usedAuth returned on retry success, got %v", usedAuth)
	}

	// 3. First attempt fails with ErrAuthFailed on unconfigured custom host -> resolves host-scoped
	// (no GitHub/GitLab leak) and performs NO retry.
	mock3 := &mockTokenResolver{tokens: map[string]string{"github.com": "tok-gh", "gitlab.com": "tok-gl"}}
	eng3 := New(Options{TokenResolver: mock3})
	attempts = 0
	_, _, _, err = eng3.withAuthRetry(ctx, "https://codeberg.org/owner/private.git", func(authEnv []string) ([]byte, []byte, error) {
		attempts++
		return nil, nil, fmt.Errorf("%w: git clone", ErrAuthFailed)
	})
	if !errors.Is(err, ErrAuthFailed) || attempts != 1 || len(mock3.calls) != 1 || mock3.calls[0] != "codeberg.org" {
		t.Fatalf("expected no retry/no cross-host leak for codeberg.org: err=%v attempts=%d calls=%v", err, attempts, mock3.calls)
	}

	// 3b. Configured custom host (e.g. Gitea/Forgejo) retries with its own scoped header.
	mockCustom := &mockTokenResolver{tokens: map[string]string{"github.com": "tok-gh", "git.example.com:8443": "tok-custom"}}
	engCustom := New(Options{TokenResolver: mockCustom})
	attempts = 0
	var customRetryEnv []string
	_, _, usedCustomAuth, err := engCustom.withAuthRetry(ctx, "https://git.example.com:8443/team/private.git", func(authEnv []string) ([]byte, []byte, error) {
		attempts++
		if attempts == 1 {
			return nil, nil, fmt.Errorf("%w: git clone", ErrAuthFailed)
		}
		customRetryEnv = authEnv
		return []byte("cloned"), nil, nil
	})
	if err != nil || attempts != 2 || len(usedCustomAuth) != 3 {
		t.Fatalf("expected custom host retry to succeed: err=%v attempts=%d usedAuth=%v", err, attempts, usedCustomAuth)
	}
	if customRetryEnv[1] != "GIT_CONFIG_KEY_0=http.https://git.example.com:8443.extraHeader" {
		t.Fatalf("unexpected custom host extraHeader key: %v", customRetryEnv)
	}

	// 3c. Non-HTTPS URL never resolves any token and never retries.
	mockNonHTTPS := &mockTokenResolver{tokens: map[string]string{"git.example.com": "tok-custom"}}
	engNonHTTPS := New(Options{TokenResolver: mockNonHTTPS})
	attempts = 0
	_, _, _, err = engNonHTTPS.withAuthRetry(ctx, "http://git.example.com/team/private.git", func([]string) ([]byte, []byte, error) {
		attempts++
		return nil, nil, fmt.Errorf("%w: git clone", ErrAuthFailed)
	})
	if !errors.Is(err, ErrAuthFailed) || attempts != 1 || len(mockNonHTTPS.calls) != 0 {
		t.Fatalf("expected no token resolution over non-HTTPS: err=%v attempts=%d calls=%v", err, attempts, mockNonHTTPS.calls)
	}

	// 4. Retry also fails with token in error text -> token and base64 are redacted while preserving ErrAuthFailed.
	secretTok := "my-unique-nonstandard-secret-token-xyz"
	encodedSecret := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + secretTok))
	mock4 := &mockTokenResolver{tokens: map[string]string{"github.com": secretTok}}
	eng4 := New(Options{TokenResolver: mock4})
	_, _, _, err = eng4.withAuthRetry(ctx, "https://github.com/owner/private.git", func(authEnv []string) ([]byte, []byte, error) {
		if len(authEnv) == 0 {
			return nil, nil, fmt.Errorf("%w: initial", ErrAuthFailed)
		}
		return nil, nil, fmt.Errorf("%w: echoed %s and %s", ErrAuthFailed, secretTok, encodedSecret)
	})
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed preserved after redaction, got %v", err)
	}
	if strings.Contains(err.Error(), secretTok) || strings.Contains(err.Error(), encodedSecret) {
		t.Fatalf("secret leaked in error message: %q", err.Error())
	}
}

type failingSecretStore struct{}

func (failingSecretStore) Set(string, string) error   { return errors.New("keyring locked") }
func (failingSecretStore) Get(string) (string, error) { return "", errors.New("keyring locked") }
func (failingSecretStore) Delete(string) error        { return errors.New("keyring locked") }

func TestDefaultTokenResolver_KeyringFallbackPriority(t *testing.T) {
	ctx := context.Background()
	store := config.NewMemoryStore()
	if err := store.Set("github", "gh-keyring-tok"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("gitlab", "gl-keyring-tok"); err != nil {
		t.Fatal(err)
	}

	// 1. Neither env nor CLI available -> falls back to keyring.
	keyringOnly := &DefaultTokenResolver{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		Keyring:  store,
	}
	tok, ok, err := keyringOnly.ResolveToken(ctx, "github.com")
	if err != nil || !ok || tok != "gh-keyring-tok" {
		t.Fatalf("github.com keyring fallback = (%q, %v, %v), want (gh-keyring-tok, true, nil)", tok, ok, err)
	}
	tok, ok, err = keyringOnly.ResolveToken(ctx, "gitlab.com")
	if err != nil || !ok || tok != "gl-keyring-tok" {
		t.Fatalf("gitlab.com keyring fallback = (%q, %v, %v), want (gl-keyring-tok, true, nil)", tok, ok, err)
	}
	// Unsupported host never reads keyring.
	tok, ok, err = keyringOnly.ResolveToken(ctx, "codeberg.org")
	if err != nil || ok || tok != "" {
		t.Fatalf("codeberg.org keyring resolve = (%q, %v, %v), want ('', false, nil)", tok, ok, err)
	}

	// 2. CLI takes priority over keyring.
	cliOverKeyring := &DefaultTokenResolver{
		Getenv:   func(string) string { return "" },
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		RunCLI: func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "gh" {
				return "gh-cli-wins\n", nil
			}
			return "  ✓ Token: gl-cli-wins\n", nil
		},
		Keyring: store,
	}
	if tok, ok, err := cliOverKeyring.ResolveToken(ctx, "github.com"); err != nil || !ok || tok != "gh-cli-wins" {
		t.Fatalf("expected CLI to win over keyring for github.com, got (%q, %v, %v)", tok, ok, err)
	}
	if tok, ok, err := cliOverKeyring.ResolveToken(ctx, "gitlab.com"); err != nil || !ok || tok != "gl-cli-wins" {
		t.Fatalf("expected CLI to win over keyring for gitlab.com, got (%q, %v, %v)", tok, ok, err)
	}

	// 3. Env takes priority over both CLI and keyring.
	envOverAll := &DefaultTokenResolver{
		Getenv: func(k string) string {
			if k == "GITHUB_TOKEN" {
				return "gh-env-wins"
			}
			return ""
		},
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		RunCLI:   func(context.Context, string, ...string) (string, error) { return "gh-cli-loses\n", nil },
		Keyring:  store,
	}
	if tok, ok, err := envOverAll.ResolveToken(ctx, "github.com"); err != nil || !ok || tok != "gh-env-wins" {
		t.Fatalf("expected env to win over CLI and keyring, got (%q, %v, %v)", tok, ok, err)
	}

	// 4. Empty keyring or keyring errors are ignored gracefully.
	emptyRes := &DefaultTokenResolver{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		Keyring:  config.NewMemoryStore(),
	}
	if tok, ok, err := emptyRes.ResolveToken(ctx, "github.com"); err != nil || ok || tok != "" {
		t.Fatalf("expected empty keyring to return ('', false, nil), got (%q, %v, %v)", tok, ok, err)
	}

	errRes := &DefaultTokenResolver{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		Keyring:  failingSecretStore{},
	}
	if tok, ok, err := errRes.ResolveToken(ctx, "gitlab.com"); err != nil || ok || tok != "" {
		t.Fatalf("expected failing keyring to be ignored gracefully, got (%q, %v, %v)", tok, ok, err)
	}
}

type staticSecretStore struct {
	val string
}

func (s staticSecretStore) Set(string, string) error   { return nil }
func (s staticSecretStore) Get(string) (string, error) { return s.val, nil }
func (s staticSecretStore) Delete(string) error        { return nil }

type errTokenResolver struct {
	tok string
	ok  bool
	err error
}

func (r errTokenResolver) ResolveToken(context.Context, string) (string, bool, error) {
	return r.tok, r.ok, r.err
}

func TestAuthHelpersEdgeCases(t *testing.T) {
	t.Run("firstNonEmptyLine", func(t *testing.T) {
		if got := firstNonEmptyLine(""); got != "" {
			t.Errorf("firstNonEmptyLine(\"\") = %q, want empty", got)
		}
		if got := firstNonEmptyLine("  \n\t\n   "); got != "" {
			t.Errorf("firstNonEmptyLine(blank) = %q, want empty", got)
		}
		if got := firstNonEmptyLine("\n  \n  tok-abc  \nsecond\n"); got != "tok-abc" {
			t.Errorf("firstNonEmptyLine(multiline) = %q, want tok-abc", got)
		}
	})

	t.Run("parseGlabToken", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
			want string
		}{
			{name: "empty", in: "", want: ""},
			{name: "no token line", in: "Logged in to gitlab.com\nProtocol: https\n", want: ""},
			{name: "masked asterisks", in: "  ✓ Token: **************************\n", want: ""},
			{name: "empty value after colon", in: "  ✓ Token:   \n", want: ""},
			{name: "masked then valid", in: "Token: ****\n  ✓ Token: fixture (active)\n", want: "fixture"},
			{name: "lowercase label", in: "token: gl-lower-999\n", want: "gl-lower-999"},
		}
		for _, tc := range tests {
			if got := parseGlabToken(tc.in); got != tc.want {
				t.Errorf("%s: parseGlabToken() = %q, want %q", tc.name, got, tc.want)
			}
		}
	})

	t.Run("scrubTokenError", func(t *testing.T) {
		if err := scrubTokenError(nil, "github.com", "tok"); err != nil {
			t.Fatalf("scrubTokenError(nil) = %v, want nil", err)
		}

		plainErr := fmt.Errorf("%w: plain message", ErrAuthFailed)
		if got := scrubTokenError(plainErr, "github.com", "unused-secret"); got != plainErr {
			t.Fatalf("expected unchanged error when no secret present, got %v", got)
		}

		glTok := "gitlab-unique-secret-42"
		glEnc := base64.StdEncoding.EncodeToString([]byte("oauth2:" + glTok))
		leaked := fmt.Errorf("%w: raw=%s enc=%s", ErrAuthFailed, glTok, glEnc)
		scrubbed := scrubTokenError(leaked, "gitlab.com", glTok)
		if !errors.Is(scrubbed, ErrAuthFailed) {
			t.Fatalf("expected ErrAuthFailed preserved, got %v", scrubbed)
		}
		if strings.Contains(scrubbed.Error(), glTok) || strings.Contains(scrubbed.Error(), glEnc) {
			t.Fatalf("secret leaked in scrubbed error: %q", scrubbed.Error())
		}
	})

	t.Run("mergeEnv", func(t *testing.T) {
		base := []string{"A=1", "B=2"}
		extra := []string{"C=3"}

		if got := mergeEnv(base, nil); len(got) != 2 || got[0] != "A=1" || got[1] != "B=2" {
			t.Fatalf("mergeEnv(base, nil) = %v", got)
		}
		if got := mergeEnv(nil, extra); len(got) != 1 || got[0] != "C=3" {
			t.Fatalf("mergeEnv(nil, extra) = %v", got)
		}
		merged := mergeEnv(base, extra)
		if len(merged) != 3 || merged[0] != "A=1" || merged[1] != "B=2" || merged[2] != "C=3" {
			t.Fatalf("mergeEnv(base, extra) = %v", merged)
		}
		// Mutating merged must not affect base.
		merged[0] = "MUTATED=1"
		if base[0] != "A=1" {
			t.Fatalf("mergeEnv aliased base slice: base[0] = %q", base[0])
		}
	})

	t.Run("DefaultTokenResolver default fallbacks and keyringGet", func(t *testing.T) {
		t.Setenv("SEEGIT_TEST_AUTH_ENV", "synthetic-val")
		var nilRes *DefaultTokenResolver
		if got := nilRes.getenv("SEEGIT_TEST_AUTH_ENV"); got != "synthetic-val" {
			t.Fatalf("nil.getenv() = %q, want synthetic-val", got)
		}
		if _, err := nilRes.lookPath("git"); err != nil {
			t.Fatalf("nil.lookPath(git) failed: %v", err)
		}
		out, err := nilRes.runCLI(context.Background(), "git", "--version")
		if err != nil || !strings.Contains(strings.ToLower(out), "git") {
			t.Fatalf("nil.runCLI(git --version) = (%q, %v)", out, err)
		}
		if _, err := nilRes.runCLI(context.Background(), "definitely-not-a-real-cli-binary-xyz"); err == nil {
			t.Fatal("expected error for nonexistent binary in runCLI")
		}

		if tok, ok := nilRes.keyringGet("github"); ok || tok != "" {
			t.Fatalf("nil.keyringGet = (%q, %v), want ('', false)", tok, ok)
		}
		blankKR := &DefaultTokenResolver{Keyring: staticSecretStore{val: "   \t "}}
		if tok, ok := blankKR.keyringGet("github"); ok || tok != "" {
			t.Fatalf("blank keyringGet = (%q, %v), want ('', false)", tok, ok)
		}
	})

	t.Run("tokenResolver default and withAuthRetry no-token paths", func(t *testing.T) {
		store := config.NewMemoryStore()
		eng := New(Options{SecretStore: store})
		res := eng.tokenResolver()
		dtr, ok := res.(*DefaultTokenResolver)
		if !ok || dtr.Keyring != store {
			t.Fatalf("expected DefaultTokenResolver with SecretStore, got %#v", res)
		}

		for _, tc := range []struct {
			name string
			res  TokenResolver
		}{
			{name: "resolver error", res: errTokenResolver{err: errors.New("boom")}},
			{name: "not found", res: errTokenResolver{ok: false}},
			{name: "blank token", res: errTokenResolver{tok: "   ", ok: true}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := New(Options{TokenResolver: tc.res})
				calls := 0
				_, _, authEnv, err := e.withAuthRetry(context.Background(), "https://github.com/o/r.git", func([]string) ([]byte, []byte, error) {
					calls++
					return nil, nil, fmt.Errorf("%w: denied", ErrAuthFailed)
				})
				if !errors.Is(err, ErrAuthFailed) || calls != 1 || len(authEnv) != 0 {
					t.Fatalf("got (calls=%d, authEnv=%v, err=%v), want 1 call and ErrAuthFailed", calls, authEnv, err)
				}
			})
		}
	})
}

func TestParseGlabToken_MultiHostScoping(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "self-hosted before gitlab.com picks gitlab.com",
			in: strings.Join([]string{
				"gitlab.corp.internal",
				"  ✓ Logged in to gitlab.corp.internal as alice (/home/alice/.config/glab-cli/config.yml)",
				"  ✓ Token: glpat-selfhosted-secret",
				"",
				"gitlab.com",
				"  ✓ Logged in to gitlab.com as alice (/home/alice/.config/glab-cli/config.yml)",
				"  ✓ Token: glpat-public-gitlab",
			}, "\n"),
			want: "glpat-public-gitlab",
		},
		{
			name: "only self-hosted configured returns empty",
			in: strings.Join([]string{
				"gitlab.corp.internal",
				"  ✓ Logged in to gitlab.corp.internal as alice",
				"  ✓ Token: glpat-selfhosted-only",
			}, "\n"),
			want: "",
		},
		{
			name: "gitlab.com masked then self-hosted unmasked returns empty",
			in: strings.Join([]string{
				"gitlab.com",
				"  ✓ Logged in to gitlab.com as alice",
				"  ✓ Token: **************************",
				"git.internal.example:8443",
				"  ✓ Logged in to git.internal.example:8443 as alice",
				"  ✓ Token: glpat-internal-port",
			}, "\n"),
			want: "",
		},
		{
			name: "logged-in-to lines without bare headers",
			in: strings.Join([]string{
				"  ✓ Logged in to selfhosted.example.org as alice",
				"  ✓ Token: glpat-wrong-host",
				"  ✓ Logged in to gitlab.com as alice",
				"  ✓ Token: glpat-right-host",
			}, "\n"),
			want: "glpat-right-host",
		},
		{
			name: "scheme and colon headers",
			in: strings.Join([]string{
				"https://gitlab.example.com:",
				"  ✓ Token: glpat-example",
				"gitlab.com:",
				"  ✓ Token: glpat-com-colon",
			}, "\n"),
			want: "glpat-com-colon",
		},
		{
			name: "single unnamed token line preserved for compatibility",
			in:   "  ✓ Token: gl-unnamed-compat\n",
			want: "gl-unnamed-compat",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseGlabToken(tc.in); got != tc.want {
				t.Fatalf("parseGlabToken() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDefaultTokenResolver_GlabHostnameAndFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("passes --hostname gitlab.com to glab", func(t *testing.T) {
		var gotArgs []string
		res := &DefaultTokenResolver{
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
			RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
				if name == "glab" {
					gotArgs = append([]string{name}, args...)
					return "gitlab.com\n  ✓ Logged in to gitlab.com\n  ✓ Token: glpat-scoped\n", nil
				}
				return "", errors.New("unexpected cli")
			},
		}
		tok, ok, err := res.ResolveToken(ctx, "gitlab.com")
		if err != nil || !ok || tok != "glpat-scoped" {
			t.Fatalf("ResolveToken(gitlab.com) = (%q, %v, %v), want (glpat-scoped, true, nil)", tok, ok, err)
		}
		want := "glab auth status --hostname gitlab.com -t"
		if strings.Join(gotArgs, " ") != want {
			t.Fatalf("RunCLI = %q, want %q", strings.Join(gotArgs, " "), want)
		}
	})

	t.Run("falls back to unscoped glab when --hostname fails and filters out self-hosted", func(t *testing.T) {
		var calls []string
		res := &DefaultTokenResolver{
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
			RunCLI: func(_ context.Context, name string, args ...string) (string, error) {
				cmdLine := name + " " + strings.Join(args, " ")
				calls = append(calls, cmdLine)
				if len(args) == 5 && args[2] == "--hostname" {
					return "", errors.New("unknown flag: --hostname")
				}
				return "git.corp.example\n  ✓ Token: glpat-corp-only\n", nil
			},
		}
		tok, ok, err := res.ResolveToken(ctx, "gitlab.com")
		if err != nil || ok || tok != "" {
			t.Fatalf("ResolveToken(gitlab.com) = (%q, %v, %v), want ('', false, nil)", tok, ok, err)
		}
		if len(calls) != 2 {
			t.Fatalf("expected 2 glab calls (hostname then fallback), got %v", calls)
		}
	})
}

func TestDefaultTokenResolver_CacheAndConcurrency(t *testing.T) {
	ctx := context.Background()

	t.Run("caches non-empty CLI hits and does not re-spawn subprocesses", func(t *testing.T) {
		var ghCalls, glabCalls atomic.Int32
		res := &DefaultTokenResolver{
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
			RunCLI: func(_ context.Context, name string, _ ...string) (string, error) {
				switch name {
				case "gh":
					ghCalls.Add(1)
					return "gh-cached-tok\n", nil
				case "glab":
					glabCalls.Add(1)
					return "gitlab.com\n  ✓ Token: gl-cached-tok\n", nil
				default:
					return "", errors.New("unexpected cli")
				}
			},
		}

		for range 5 {
			tok, ok, err := res.ResolveToken(ctx, "github.com")
			if err != nil || !ok || tok != "gh-cached-tok" {
				t.Fatalf("ResolveToken(github.com) = (%q, %v, %v)", tok, ok, err)
			}
			tok, ok, err = res.ResolveToken(ctx, "GitLab.COM")
			if err != nil || !ok || tok != "gl-cached-tok" {
				t.Fatalf("ResolveToken(GitLab.COM) = (%q, %v, %v)", tok, ok, err)
			}
		}

		if ghCalls.Load() != 1 {
			t.Fatalf("gh RunCLI calls = %d, want 1", ghCalls.Load())
		}
		if glabCalls.Load() != 1 {
			t.Fatalf("glab RunCLI calls = %d, want 1", glabCalls.Load())
		}
	})

	t.Run("does not cache negative results", func(t *testing.T) {
		store := config.NewMemoryStore()
		res := &DefaultTokenResolver{
			Getenv:   func(string) string { return "" },
			LookPath: func(string) (string, error) { return "", errors.New("not installed") },
			Keyring:  store,
		}

		if tok, ok, err := res.ResolveToken(ctx, "github.com"); err != nil || ok || tok != "" {
			t.Fatalf("initial ResolveToken = (%q, %v, %v), want ('', false, nil)", tok, ok, err)
		}
		if err := store.Set("github", "gh-added-later"); err != nil {
			t.Fatal(err)
		}
		if tok, ok, err := res.ResolveToken(ctx, "github.com"); err != nil || !ok || tok != "gh-added-later" {
			t.Fatalf("ResolveToken after Set = (%q, %v, %v), want (gh-added-later, true, nil)", tok, ok, err)
		}
	})

	t.Run("concurrent ResolveToken under -race", func(t *testing.T) {
		var ghCalls, glabCalls atomic.Int32
		res := &DefaultTokenResolver{
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
			RunCLI: func(_ context.Context, name string, _ ...string) (string, error) {
				switch name {
				case "gh":
					ghCalls.Add(1)
					return "gh-race-tok\n", nil
				case "glab":
					glabCalls.Add(1)
					return "gitlab.com\n  ✓ Token: gl-race-tok\n", nil
				default:
					return "", errors.New("unexpected")
				}
			},
		}

		const workers = 16
		var wg sync.WaitGroup
		errs := make(chan error, workers*3)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if tok, ok, err := res.ResolveToken(ctx, "github.com"); err != nil || !ok || tok != "gh-race-tok" {
					errs <- fmt.Errorf("github.com = (%q, %v, %v)", tok, ok, err)
				}
				if tok, ok, err := res.ResolveToken(ctx, "gitlab.com"); err != nil || !ok || tok != "gl-race-tok" {
					errs <- fmt.Errorf("gitlab.com = (%q, %v, %v)", tok, ok, err)
				}
				if tok, ok, err := res.ResolveToken(ctx, "codeberg.org"); err != nil || ok || tok != "" {
					errs <- fmt.Errorf("codeberg.org = (%q, %v, %v)", tok, ok, err)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
		if ghCalls.Load() != 1 || glabCalls.Load() != 1 {
			t.Fatalf("expected 1 CLI probe per host under concurrent access, got gh=%d glab=%d", ghCalls.Load(), glabCalls.Load())
		}
	})

	t.Run("nil DefaultTokenResolver ResolveToken does not panic", func(t *testing.T) {
		t.Setenv("GITHUB_TOKEN", "")
		var nilRes *DefaultTokenResolver
		if tok, ok, err := nilRes.ResolveToken(ctx, "codeberg.org"); err != nil || ok || tok != "" {
			t.Fatalf("nil.ResolveToken(codeberg.org) = (%q, %v, %v)", tok, ok, err)
		}
	})
}

func TestDefaultTokenResolver_CustomHostKeyringScoping(t *testing.T) {
	ctx := context.Background()
	store := config.NewMemoryStore()
	if err := store.Set("github", "gh-tok"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("gitlab", "gl-tok"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("git.example.com", "custom-tok"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("git.example.com:8443", "custom-port-tok"); err != nil {
		t.Fatal(err)
	}

	var cliCalls atomic.Int32
	res := &DefaultTokenResolver{
		Getenv: func(k string) string {
			switch k {
			case "GITHUB_TOKEN":
				return "gh-env-tok"
			case "GITLAB_TOKEN":
				return "gl-env-tok"
			default:
				return ""
			}
		},
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		RunCLI: func(context.Context, string, ...string) (string, error) {
			cliCalls.Add(1)
			return "unexpected-cli-tok", nil
		},
		Keyring: store,
	}

	// Built-in precedence for github.com / gitlab.com remains unchanged.
	if tok, ok, err := res.ResolveToken(ctx, "github.com"); err != nil || !ok || tok != "gh-env-tok" {
		t.Fatalf("github.com = (%q, %v, %v)", tok, ok, err)
	}
	if tok, ok, err := res.ResolveToken(ctx, "gitlab.com"); err != nil || !ok || tok != "gl-env-tok" {
		t.Fatalf("gitlab.com = (%q, %v, %v)", tok, ok, err)
	}

	// Custom host resolves strictly from host:<host> without invoking gh/glab or leaking env tokens.
	if tok, ok, err := res.ResolveToken(ctx, "Git.Example.COM"); err != nil || !ok || tok != "custom-tok" {
		t.Fatalf("Git.Example.COM = (%q, %v, %v), want (custom-tok, true, nil)", tok, ok, err)
	}
	if tok, ok, err := res.ResolveToken(ctx, "git.example.com:8443"); err != nil || !ok || tok != "custom-port-tok" {
		t.Fatalf("git.example.com:8443 = (%q, %v, %v), want (custom-port-tok, true, nil)", tok, ok, err)
	}
	if cliCalls.Load() != 0 {
		t.Fatalf("expected 0 gh/glab CLI calls for custom hosts, got %d", cliCalls.Load())
	}

	// Lookalike / unconfigured hosts never receive github/gitlab/other-host tokens.
	for _, host := range []string{"evil-github.com", "github.com.evil.example", "codeberg.org", "github", "https://git.example.com/repo", "-bad.example.com"} {
		if tok, ok, err := res.ResolveToken(ctx, host); err != nil || ok || tok != "" {
			t.Fatalf("ResolveToken(%q) = (%q, %v, %v), want ('', false, nil)", host, tok, ok, err)
		}
	}
}

type countingSecretStore struct {
	tok  string
	gets atomic.Int32
}

func (s *countingSecretStore) Set(string, string) error { return nil }
func (s *countingSecretStore) Get(string) (string, error) {
	s.gets.Add(1)
	return s.tok, nil
}
func (s *countingSecretStore) Delete(string) error { return nil }

func TestGitEngine_ReusesDefaultTokenResolverAcrossCallsAndCopies(t *testing.T) {
	store := &countingSecretStore{tok: "tok-cached-custom"}
	eng := New(Options{SecretStore: store})

	r1 := eng.tokenResolver()
	r2 := eng.tokenResolver()
	if r1 != r2 {
		t.Fatalf("expected repeated eng.tokenResolver() to return same instance: %p != %p", r1, r2)
	}

	copied, ok := eng.WithFetchOptions(true, false, false).(*GitEngine)
	if !ok {
		t.Fatalf("expected *GitEngine from WithFetchOptions")
	}
	if copied.tokenResolver() != r1 {
		t.Fatalf("expected WithFetchOptions copy to share TokenResolver: %p != %p", copied.tokenResolver(), r1)
	}

	retrySuccess := func(authEnv []string) ([]byte, []byte, error) {
		if len(authEnv) == 0 {
			return nil, nil, fmt.Errorf("%w: auth required", ErrAuthFailed)
		}
		return []byte("ok"), nil, nil
	}

	if _, _, _, err := eng.withAuthRetry(context.Background(), "https://git.example.com/org/repo.git", retrySuccess); err != nil {
		t.Fatalf("first withAuthRetry failed: %v", err)
	}
	if _, _, _, err := copied.withAuthRetry(context.Background(), "https://git.example.com/org/repo.git", retrySuccess); err != nil {
		t.Fatalf("second withAuthRetry failed: %v", err)
	}
	if store.gets.Load() != 1 {
		t.Fatalf("expected keyring Get to be called once across engine and WithFetchOptions copy, got %d", store.gets.Load())
	}
}
