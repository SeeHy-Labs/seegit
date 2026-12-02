package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/SeeHy-Labs/seegit/internal/config"
	"github.com/SeeHy-Labs/seegit/internal/security"
)

const cliAuthProbeTimeout = 5 * time.Second

// TokenResolver resolves an ephemeral HTTPS fallback token for a supported Git host
// (such as "github.com" or "gitlab.com"). Implementations must return ("", false, nil)
// when no token is configured for the requested host.
type TokenResolver interface {
	ResolveToken(ctx context.Context, host string) (token string, ok bool, err error)
}

// DefaultTokenResolver resolves host-scoped HTTPS fallback tokens using environment
// variables first, then optional local CLI helpers (`gh` for GitHub, `glab` for GitLab),
// and finally an optional SecretStore keyring fallback.
type DefaultTokenResolver struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
	RunCLI   func(ctx context.Context, name string, args ...string) (string, error)
	Keyring  config.SecretStore
}

func (r *DefaultTokenResolver) getenv(key string) string {
	if r != nil && r.Getenv != nil {
		return r.Getenv(key)
	}
	return os.Getenv(key)
}

func (r *DefaultTokenResolver) lookPath(file string) (string, error) {
	if r != nil && r.LookPath != nil {
		return r.LookPath(file)
	}
	return exec.LookPath(file)
}

func (r *DefaultTokenResolver) runCLI(ctx context.Context, name string, args ...string) (string, error) {
	if r != nil && r.RunCLI != nil {
		return r.RunCLI(ctx, name, args...)
	}
	probeCtx, cancel := context.WithTimeout(ctx, cliAuthProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// CLIAuthStatus summarizes the local installation and authentication state of a
// CLI auth helper (such as `gh`) without ever exposing token material.
type CLIAuthStatus struct {
	Installed     bool   `json:"installed"`
	Path          string `json:"path,omitempty"`
	Authenticated bool   `json:"authenticated"`
	Detail        string `json:"detail"`
}

// ProbeGHAuthStatus checks whether the `gh` CLI is installed and authenticated
// for github.com using `gh auth status --hostname github.com`. It uses the
// injectable LookPath/RunCLI hooks on resolver so tests stay offline, and never
// includes any token material in the returned Detail string.
func ProbeGHAuthStatus(ctx context.Context, resolver *DefaultTokenResolver) CLIAuthStatus {
	p, err := resolver.lookPath("gh")
	if err != nil {
		return CLIAuthStatus{
			Installed:     false,
			Authenticated: false,
			Detail:        "not found",
		}
	}
	if _, err := resolver.runCLI(ctx, "gh", "auth", "status", "--hostname", "github.com"); err != nil {
		return CLIAuthStatus{
			Installed:     true,
			Path:          p,
			Authenticated: false,
			Detail:        "installed, not logged in (run 'gh auth login')",
		}
	}
	return CLIAuthStatus{
		Installed:     true,
		Path:          p,
		Authenticated: true,
		Detail:        "authenticated (github.com)",
	}
}

// ResolveToken resolves a token strictly scoped to host ("github.com" or "gitlab.com").
// It never returns a token for any other host.
func (r *DefaultTokenResolver) ResolveToken(ctx context.Context, host string) (string, bool, error) {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "github.com":
		if tok := strings.TrimSpace(r.getenv("GITHUB_TOKEN")); tok != "" {
			return tok, true, nil
		}
		if _, err := r.lookPath("gh"); err == nil {
			out, err := r.runCLI(ctx, "gh", "auth", "token", "--hostname", "github.com")
			if err == nil {
				if tok := firstNonEmptyLine(out); tok != "" {
					return tok, true, nil
				}
			}
		}
		if tok, ok := r.keyringGet("github"); ok {
			return tok, true, nil
		}
		return "", false, nil

	case "gitlab.com":
		if tok := strings.TrimSpace(r.getenv("GITLAB_TOKEN")); tok != "" {
			return tok, true, nil
		}
		if _, err := r.lookPath("glab"); err == nil {
			out, err := r.runCLI(ctx, "glab", "auth", "status", "-t")
			if err == nil {
				if tok := parseGlabToken(out); tok != "" {
					return tok, true, nil
				}
			}
		}
		if tok, ok := r.keyringGet("gitlab"); ok {
			return tok, true, nil
		}
		return "", false, nil

	default:
		return "", false, nil
	}
}

func (r *DefaultTokenResolver) keyringGet(provider string) (string, bool) {
	if r == nil || r.Keyring == nil {
		return "", false
	}
	tok, err := r.Keyring.Get(provider)
	if err != nil {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", false
	}
	return tok, true
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// parseGlabToken extracts a token value from `glab auth status -t` output lines
// such as "  ✓ Token: glpat-xxxx" or "Token: xxxx".
func parseGlabToken(output string) string {
	for line := range strings.SplitSeq(output, "\n") {
		idx := strings.Index(strings.ToLower(line), "token:")
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len("token:"):])
		if rest == "" || strings.HasPrefix(rest, "*") {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

// authOriginForURL returns the canonical lowercase host and HTTPS origin
// (e.g. "github.com", "https://github.com") if rawURL is an HTTPS URL targeting
// a supported fallback host. Non-HTTPS URLs (SSH, file://) and other hosts
// return ok=false so tokens are never leaked cross-host or over non-HTTPS.
func authOriginForURL(rawURL string) (host, origin string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", "", false
	}
	h := strings.ToLower(u.Hostname())
	switch h {
	case "github.com", "gitlab.com":
		return h, "https://" + strings.ToLower(u.Host), true
	default:
		return "", "", false
	}
}

// authUsernameForHost returns the standard HTTPS Basic Auth username for host.
func authUsernameForHost(host string) string {
	switch strings.ToLower(host) {
	case "gitlab.com":
		return "oauth2"
	default:
		return "x-access-token"
	}
}

// ephemeralAuthEnv builds Git 2.31+ GIT_CONFIG_* environment variables that
// inject an HTTP Basic Authorization header scoped exclusively to origin.
// This keeps tokens out of command-line argv, temp files, and .git/config.
func ephemeralAuthEnv(host, origin, token string) []string {
	user := authUsernameForHost(host)
	encoded := base64.StdEncoding.EncodeToString([]byte(user + ":" + token))
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http." + origin + ".extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + encoded,
	}
}

func (e *GitEngine) tokenResolver() TokenResolver {
	if e.opts.TokenResolver != nil {
		return e.opts.TokenResolver
	}
	return &DefaultTokenResolver{Keyring: e.opts.SecretStore}
}

// withAuthRetry runs fn first with Git's own credentials/SSH (authEnv == nil).
// If fn fails with ErrAuthFailed for an HTTPS GitHub/GitLab URL and a host-scoped
// fallback token is available, it retries fn once with ephemeral GIT_CONFIG_*
// environment variables and scrubs any token material from errors.
func (e *GitEngine) withAuthRetry(ctx context.Context, normURL string, fn func(authEnv []string) ([]byte, []byte, error)) ([]byte, []byte, []string, error) {
	stdout, stderr, err := fn(nil)
	if err == nil || !errors.Is(err, ErrAuthFailed) {
		return stdout, stderr, nil, err
	}

	host, origin, ok := authOriginForURL(normURL)
	if !ok {
		return stdout, stderr, nil, err
	}

	token, found, resolveErr := e.tokenResolver().ResolveToken(ctx, host)
	if resolveErr != nil || !found || strings.TrimSpace(token) == "" {
		return stdout, stderr, nil, err
	}

	authEnv := ephemeralAuthEnv(host, origin, token)
	retryOut, retryErrOut, retryErr := fn(authEnv)
	if retryErr != nil {
		return retryOut, retryErrOut, nil, scrubTokenError(retryErr, host, token)
	}
	return retryOut, retryErrOut, authEnv, nil
}

type redactedError struct {
	msg    string
	target error
}

func (e *redactedError) Error() string { return e.msg }

func (e *redactedError) Is(target error) bool {
	return errors.Is(e.target, target)
}

func scrubTokenError(err error, host, token string) error {
	if err == nil {
		return nil
	}
	msg := security.RedactSecrets(err.Error())
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "***")
		encoded := base64.StdEncoding.EncodeToString([]byte(authUsernameForHost(host) + ":" + token))
		msg = strings.ReplaceAll(msg, encoded, "***")
	}
	if msg == err.Error() {
		return err
	}
	return &redactedError{msg: msg, target: err}
}

func mergeEnv(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	if len(base) == 0 {
		return extra
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}
