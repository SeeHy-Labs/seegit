package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

const (
	// MinGitMajor, MinGitMinor, and MinGitPatch define the minimum supported Git version (2.37.0).
	MinGitMajor = 2
	MinGitMinor = 37
	MinGitPatch = 0
)

// ParseGitVersion parses the output of `git --version` into major, minor, and patch numbers.
// It handles standard outputs such as:
//   - "git version 2.43.0"
//   - "git version 2.39.3 (Apple Git-146)"
//   - "git version 2.44.0.windows.1"
//   - "git version 2.37.0-rc0"
func ParseGitVersion(output string) (major, minor, patch int, err error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return 0, 0, 0, errors.New("empty git version output")
	}

	fields := strings.Fields(trimmed)
	var verToken string
	for i, f := range fields {
		if strings.EqualFold(f, "version") && i+1 < len(fields) {
			verToken = fields[i+1]
			break
		}
	}
	if verToken == "" {
		for _, f := range fields {
			if len(f) > 0 && f[0] >= '0' && f[0] <= '9' {
				verToken = f
				break
			}
		}
	}
	if verToken == "" {
		return 0, 0, 0, fmt.Errorf("could not parse git version from %q", trimmed)
	}

	parts := strings.Split(verToken, ".")
	if len(parts) < 2 {
		return 0, 0, 0, fmt.Errorf("incomplete git version %q", verToken)
	}

	major, err = parseLeadingInt(parts[0])
	if err != nil {
		return 0, 0, 0, fmt.Errorf("invalid git major version in %q: %w", verToken, err)
	}
	minor, err = parseLeadingInt(parts[1])
	if err != nil {
		return 0, 0, 0, fmt.Errorf("invalid git minor version in %q: %w", verToken, err)
	}
	if len(parts) >= 3 {
		patch, err = parseLeadingInt(parts[2])
		if err != nil {
			return 0, 0, 0, fmt.Errorf("invalid git patch version in %q: %w", verToken, err)
		}
	}

	return major, minor, patch, nil
}

func parseLeadingInt(s string) (int, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, fmt.Errorf("expected digits in %q", s)
	}
	return strconv.Atoi(s[:i])
}

// IsGitVersionSupported reports whether major.minor.patch meets the minimum required Git version (2.37.0).
func IsGitVersionSupported(major, minor, patch int) bool {
	if major != MinGitMajor {
		return major > MinGitMajor
	}
	if minor != MinGitMinor {
		return minor > MinGitMinor
	}
	return patch >= MinGitPatch
}

func (e *GitEngine) gitBinary() string {
	if strings.TrimSpace(e.opts.GitBinary) != "" {
		return e.opts.GitBinary
	}
	return "git"
}

func nullDevice() string {
	if runtime.GOOS == "windows" {
		return "NUL"
	}
	return "/dev/null"
}

func buildGitEnv(opts Options, extra []string) []string {
	allowProto := "https:ssh"
	if opts.AllowFileProtocol {
		allowProto = "https:ssh:file"
	}

	baseEnv := os.Environ()
	overrides := map[string]string{
		"GIT_ALLOW_PROTOCOL": allowProto,
	}

	hasCustomSSH := envHasNonEmpty(baseEnv, "GIT_SSH_COMMAND") || envHasNonEmpty(extra, "GIT_SSH_COMMAND")

	if opts.NonInteractive {
		overrides["GIT_TERMINAL_PROMPT"] = "0"
		overrides["SSH_ASKPASS_REQUIRE"] = "never"
		if !hasCustomSSH {
			overrides["GIT_SSH_COMMAND"] = "ssh -o BatchMode=yes"
		}
	}

	for _, kv := range extra {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		// Never allow callers to weaken GIT_ALLOW_PROTOCOL via extra env.
		if strings.EqualFold(k, "GIT_ALLOW_PROTOCOL") {
			continue
		}
		overrides[k] = v
	}

	out := make([]string, 0, len(baseEnv)+len(overrides))
	for _, kv := range baseEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if _, replaced := overrides[k]; replaced {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func envHasNonEmpty(env []string, key string) bool {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// runGit executes git with hardened defaults (hooks disabled, longpaths enabled, protocol allowlist,
// optional non-interactive env, and secret redaction on errors).
func (e *GitEngine) runGit(ctx context.Context, dir string, stdin []byte, extraEnv []string, args ...string) ([]byte, []byte, error) {
	bin := e.gitBinary()
	fullArgs := make([]string, 0, len(args)+4)
	fullArgs = append(fullArgs,
		"-c", "core.hooksPath="+nullDevice(),
		"-c", "core.longpaths=true",
	)
	fullArgs = append(fullArgs, args...)

	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = buildGitEnv(e.opts, extraEnv)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		return stdout.Bytes(), stderr.Bytes(), classifyGitError(err, stderr.String(), args)
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

// runGitRaw executes git without prepending -c config flags (used for `--version` and `lfs version`).
func (e *GitEngine) runGitRaw(ctx context.Context, args ...string) ([]byte, []byte, error) {
	bin := e.gitBinary()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = buildGitEnv(e.opts, nil)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		return stdout.Bytes(), stderr.Bytes(), classifyGitError(err, stderr.String(), args)
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

func classifyGitError(runErr error, stderr string, args []string) error {
	if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
		return runErr
	}
	redactedStderr := strings.TrimSpace(security.RedactSecrets(stderr))
	redactedErr := security.RedactSecrets(runErr.Error())

	subcmd := ""
	if len(args) > 0 {
		subcmd = args[0]
	}

	detail := redactedStderr
	if detail == "" {
		detail = redactedErr
	}

	lower := strings.ToLower(redactedStderr)
	switch {
	case strings.Contains(lower, "authentication failed"),
		strings.Contains(lower, "could not read username"),
		strings.Contains(lower, "terminal prompts disabled"),
		strings.Contains(lower, "permission denied (publickey)"),
		strings.Contains(lower, "host key verification failed"),
		strings.Contains(lower, "repository not found"),
		strings.Contains(lower, "401"),
		strings.Contains(lower, "403"):
		return fmt.Errorf("%w: git %s: %s", ErrAuthFailed, subcmd, detail)

	case strings.Contains(lower, "not our ref"),
		strings.Contains(lower, "unadvertised object"),
		strings.Contains(lower, "server does not allow request for unadvertised"):
		return fmt.Errorf("%w: git %s: %s", ErrUnsupportedSHA, subcmd, detail)

	case strings.Contains(lower, "could not resolve host"),
		strings.Contains(lower, "unable to access"),
		strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "connection timed out"),
		strings.Contains(lower, "network is unreachable"),
		strings.Contains(lower, "failed to connect"):
		return fmt.Errorf("%w: git %s: %s", ErrNetworkFailed, subcmd, detail)

	default:
		return fmt.Errorf("git %s failed: %s", subcmd, detail)
	}
}

// CheckPreflight verifies that git is installed, meets the minimum version (2.37.0),
// and probes for optional git-lfs availability.
func (e *GitEngine) CheckPreflight(ctx context.Context) (GitInfo, error) {
	bin := e.gitBinary()
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return GitInfo{}, fmt.Errorf("%w: %s", ErrGitNotFound, bin)
	}

	out, _, err := e.runGitRaw(ctx, "--version")
	if err != nil {
		return GitInfo{Binary: resolved}, fmt.Errorf("checking git version: %w", err)
	}

	verStr := strings.TrimSpace(string(out))
	major, minor, patch, err := ParseGitVersion(verStr)
	if err != nil {
		return GitInfo{Binary: resolved, Version: verStr}, err
	}

	info := GitInfo{
		Binary:  resolved,
		Version: verStr,
		Major:   major,
		Minor:   minor,
		Patch:   patch,
	}

	if !IsGitVersionSupported(major, minor, patch) {
		return info, fmt.Errorf("%w: found %d.%d.%d", ErrGitTooOld, major, minor, patch)
	}

	if lfsOut, _, lfsErr := e.runGitRaw(ctx, "lfs", "version"); lfsErr == nil {
		info.HasLFS = true
		info.LFSVersion = strings.TrimSpace(string(lfsOut))
	}

	return info, nil
}
