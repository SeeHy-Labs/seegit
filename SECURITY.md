# Security Policy — SeeGit (`seegit`)

## Reporting a Vulnerability

If you discover a security vulnerability in this repository, **do not open a public GitHub issue**.

Report it privately to **`security@seehy.com`** with:

- A clear description of the vulnerability and affected files or commands.
- Reproduction steps using synthetic/redacted inputs only (no real secrets or customer data).
- Suggested remediation, if known.

We will acknowledge receipt and coordinate remediation before any disclosure.

## Secrets & Privacy Hygiene

- **Zero Secrets / Zero PII:** Never commit API tokens, SSH keys, credentials, `.env*` files, personal email addresses, personal Git handles, or real customer/private repository data into Git history, issues, logs, or test fixtures.
- **Test Fixtures:** All integration tests must use synthetic fixture repositories generated locally in temporary directories.
- **Token Handling & Redaction:**
  - Never embed tokens in Git remote URLs (so `.git/config` stays clean in `--clone` mode).
  - When falling back to environment tokens (`GITHUB_TOKEN`, `GITLAB_TOKEN`), CLI helpers (`gh`/`glab`), or OS keyring tokens, inject credentials ephemerally (e.g., `GIT_ASKPASS` or `-c http.extraHeader=...`).
  - Redact tokens and credentials from URLs, error messages, and logs.
- **Automated Scanning:** Run `gitleaks` locally before commits/pushes and via CI (`gitleaks`), and run `govulncheck` to audit Go dependencies.

## Application Security Controls

All remote repository metadata, filenames, ref names, and provider API responses are treated strictly as **untrusted data**.

### Git Argument-Injection & Subprocess Safety

- Invoke `git` exclusively via `os/exec.Command` / `exec.CommandContext` with explicit argument slices — **never** via `sh -c` or shell interpolation.
- Reject URLs, refs, and paths starting with `-` (flag injection).
- Always pass `--` before positional URLs, refs, and paths.
- Pass sparse-checkout path rules via `--stdin` (`git sparse-checkout set --stdin` / `--no-cone --stdin`) to avoid argv limits and flag injection.
- Restrict allowed remote protocols to `https://`, `ssh://`, and `git@host:path` via `GIT_ALLOW_PROTOCOL=https:ssh` (allowing `file` only behind an explicit test-only flag in integration tests).
- Disable repository hooks on temporary/export clones with `-c core.hooksPath=/dev/null` (`NUL` on Windows) and never execute fetched files.
- Prevent `/dev/tty` hangs in non-interactive/TUI runs via `GIT_TERMINAL_PROMPT=0` and non-interactive SSH flags (`BatchMode=yes` / `SSH_ASKPASS_REQUIRE=never`).

### Export Path & Symlink-Escape Protections

- Resolve every destination path before writing and refuse any path that escapes the target output root (including `..` traversal and absolute paths).
- Write, create directories and links, remove, and change modes below the output root only through Go's `os.Root`, including with `--force`.
- Preserve safe relative symlinks within the exported selection, but **refuse** any symlink whose resolved target escapes the output root or passes through another symlink. Links already present in the output directory count too.
- Warn clearly on dangling relative symlinks pointing outside the selected paths.
- Create temporary and cache directories with private permissions (`0700`) and clean up temporary directories on exit and `SIGINT`/`SIGTERM` cancellation.
