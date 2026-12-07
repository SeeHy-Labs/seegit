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
	"sync"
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
// and finally an optional SecretStore keyring fallback. Resolved non-empty CLI/keyring
// tokens are cached in memory per host for the lifetime of the resolver.
type DefaultTokenResolver struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
	RunCLI   func(ctx context.Context, name string, args ...string) (string, error)
	Keyring  config.SecretStore

	mu    sync.RWMutex
	cache map[string]string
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

// ResolveToken resolves a token strictly scoped to host (such as "github.com",
// "gitlab.com", or a configured self-hosted HTTPS host like "git.example.com").
// Non-empty resolved CLI/keyring tokens are cached in memory per host so repeated
// calls avoid re-spawning helper CLIs.
func (r *DefaultTokenResolver) ResolveToken(ctx context.Context, host string) (string, bool, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	var envKey, keyringKey string
	switch h {
	case "github.com":
		envKey = "GITHUB_TOKEN"
		keyringKey = "github"
	case "gitlab.com":
		envKey = "GITLAB_TOKEN"
		keyringKey = "gitlab"
	default:
		normHost, err := config.NormalizeHost(h)
		if err != nil {
			return "", false, nil
		}
		h = normHost
		switch h {
		case "github.com":
			envKey = "GITHUB_TOKEN"
			keyringKey = "github"
		case "gitlab.com":
			envKey = "GITLAB_TOKEN"
			keyringKey = "gitlab"
		default:
			keyringKey = config.HostKeyPrefix + h
		}
	}

	if envKey != "" {
		if tok := strings.TrimSpace(r.getenv(envKey)); tok != "" {
			return tok, true, nil
		}
	}

	if r != nil {
		r.mu.RLock()
		tok := r.cache[h]
		r.mu.RUnlock()
		if tok != "" {
			return tok, true, nil
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		if tok := r.cache[h]; tok != "" {
			return tok, true, nil
		}
	}

	var tok string
	switch h {
	case "github.com":
		if _, err := r.lookPath("gh"); err == nil {
			out, err := r.runCLI(ctx, "gh", "auth", "token", "--hostname", "github.com")
			if err == nil {
				tok = firstNonEmptyLine(out)
			}
		}
	case "gitlab.com":
		if _, err := r.lookPath("glab"); err == nil {
			out, err := r.runCLI(ctx, "glab", "auth", "status", "--hostname", "gitlab.com", "-t")
			if err != nil && ctx.Err() == nil {
				out, err = r.runCLI(ctx, "glab", "auth", "status", "-t")
			}
			if err == nil {
				tok = parseGlabTokenForHost(out, "gitlab.com")
			}
		}
	}

	if tok == "" {
		if krTok, ok := r.keyringGet(keyringKey); ok {
			tok = krTok
		}
	}

	if tok == "" {
		return "", false, nil
	}

	if r != nil {
		if r.cache == nil {
			r.cache = make(map[string]string)
		}
		r.cache[h] = tok
	}
	return tok, true, nil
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

// parseGlabToken extracts a token value for gitlab.com from `glab auth status -t`
// output lines such as "  ✓ Token: glpat-xxxx" or "Token: xxxx", ignoring
// tokens belonging to other host sections.
func parseGlabToken(output string) string {
	return parseGlabTokenForHost(output, "gitlab.com")
}

// parseGlabTokenForHost extracts a token value scoped to targetHost from
// `glab auth status -t` output. When host sections are present in output, only
// tokens under the targetHost section are returned. When no host header lines
// appear in output, the first unmasked Token line is returned for backwards
// compatibility with single-host unnamed output.
func parseGlabTokenForHost(output, targetHost string) string {
	target := strings.ToLower(strings.TrimSpace(targetHost))
	if target == "" {
		return ""
	}

	currentHost := ""
	sawAnyHost := false

	for line := range strings.SplitSeq(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		lower := strings.ToLower(trimmed)
		if idx := strings.Index(lower, "token:"); idx >= 0 {
			if !sawAnyHost || currentHost == target {
				rest := strings.TrimSpace(trimmed[idx+len("token:"):])
				if rest != "" && !strings.HasPrefix(rest, "*") {
					fields := strings.Fields(rest)
					if len(fields) > 0 {
						return fields[0]
					}
				}
			}
			continue
		}

		if h, ok := parseGlabHostLine(line); ok {
			currentHost = h
			sawAnyHost = true
		}
	}
	return ""
}

func parseGlabHostLine(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false
	}

	lower := strings.ToLower(trimmed)
	if idx := strings.Index(lower, "logged in to "); idx >= 0 {
		rest := strings.TrimSpace(trimmed[idx+len("logged in to "):])
		fields := strings.Fields(rest)
		if len(fields) > 0 {
			if host, ok := normalizeGlabHostCandidate(fields[0]); ok {
				return host, true
			}
		}
	}

	// Only treat unindented lines as standalone section headers.
	if line[0] == ' ' || line[0] == '\t' {
		return "", false
	}

	// Strip an optional leading status glyph/bullet followed by whitespace (e.g. "✓ gitlab.com").
	fields := strings.Fields(trimmed)
	switch len(fields) {
	case 1:
		return normalizeGlabHostCandidate(fields[0])
	case 2:
		switch fields[0] {
		case "✓", "✔", "✗", "✘", "!", "x", "X", "-", "*":
			return normalizeGlabHostCandidate(fields[1])
		}
	}
	return "", false
}

func normalizeGlabHostCandidate(raw string) (string, bool) {
	cand := strings.TrimSpace(raw)
	cand = strings.TrimRight(cand, ":,;")
	if cand == "" {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(cand), "http://") || strings.HasPrefix(strings.ToLower(cand), "https://") {
		u, err := url.Parse(cand)
		if err != nil || u.Host == "" {
			return "", false
		}
		cand = u.Host
	}
	if strings.ContainsAny(cand, " \t/") {
		return "", false
	}
	cand = strings.ToLower(cand)
	if cand != "localhost" && !strings.Contains(cand, ".") {
		return "", false
	}
	if strings.HasPrefix(cand, ".") || strings.HasSuffix(cand, ".") {
		return "", false
	}
	return cand, true
}

// authOriginForURL returns the canonical lowercase host and HTTPS origin
// (e.g. "github.com", "https://github.com", or "git.example.com:8443", "https://git.example.com:8443")
// if rawURL is an HTTPS URL with a valid host. Non-HTTPS URLs (http://, ssh://, file://)
// and invalid hosts return ok=false so tokens are never sent over non-HTTPS.
func authOriginForURL(rawURL string) (host, origin string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", "", false
	}
	rawHost := strings.ToLower(u.Host)
	if port := u.Port(); port == "" || port == "443" {
		rawHost = strings.ToLower(u.Hostname())
	}
	normHost, err := config.NormalizeHost(rawHost)
	if err != nil {
		return "", "", false
	}
	return normHost, "https://" + strings.ToLower(u.Host), true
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
