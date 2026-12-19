# AGENTS.md — SeeGit (`seegit`)

Contributor and AI-agent guide for **`github.com/SeeHy-Labs/seegit`**, an Apache-2.0 open-source terminal workspace (TUI) and scriptable CLI for browsing remote Git repositories and exporting or sparse-cloning selected files.

## Prerequisites

- **Go** (see [`go.mod`](go.mod) for the required toolchain version)
- **Git `>= 2.37`** on `PATH` (required for `--filter=blob:none` and `--no-cone` sparse-checkout)
- **Just** (optional, wraps common commands in [`justfile`](justfile))

## Repository Layout

- `cmd/seegit/` — CLI entrypoint
- `internal/` — core packages (including `internal/security/` for URL, ref, and path validation)
- `scripts/` — helper scripts
- `docs/` — public documentation and screenshots
- [`README.md`](README.md), [`CONTRIBUTING.md`](CONTRIBUTING.md), [`SECURITY.md`](SECURITY.md) — user docs, contribution workflow, and threat model
- [`LICENSE`](LICENSE), [`NOTICE`](NOTICE) — Apache-2.0 license

## Verification Commands

Run these before committing or opening a PR:

```bash
just vet && just test && just test-race && just fmt
```

Without `just`:

```bash
go vet ./...
go test ./...
go test -race ./...
gofmt -s -w .
```

Optional checks (when installed on `PATH`):

```bash
just lint    # golangci-lint run ./...
just vuln    # govulncheck ./...
just build   # go build -trimpath -o bin/seegit ./cmd/seegit
```

## Security & Privacy Invariants

All remote repository metadata, filenames, ref names, and provider API responses are **untrusted data**. Preserve every invariant from [`SECURITY.md`](SECURITY.md):

1. **Subprocess safety:** Call `git` exclusively via `exec.Command` / `exec.CommandContext` with explicit argument slices — never via `sh -c` or shell interpolation.
2. **Argument-injection defense:** Validate URLs, refs, and paths in `internal/security`; reject leading `-`; always place `--` before positional URLs, refs, and paths; pass sparse-checkout rules via `--stdin`.
3. **Protocol & hook restrictions:** Restrict remote protocols via `GIT_ALLOW_PROTOCOL=https:ssh` (allow `file` only behind an explicit test-only flag). Disable hooks on temporary/export clones with `-c core.hooksPath=/dev/null` (`NUL` on Windows) and never execute fetched files. Set `GIT_TERMINAL_PROMPT=0` and non-interactive SSH flags (`BatchMode=yes`, `SSH_ASKPASS_REQUIRE=never`).
4. **Export & symlink containment:** Resolve every destination path before writing and refuse paths or symlinks escaping the target output root. Create temporary/cache directories with `0700` permissions and clean them up on exit/cancellation.
5. **Blobless integrity:** Avoid commands that trigger full blob downloads during browsing (e.g., use `git ls-tree -r -z HEAD`, never `git ls-tree -l`).
6. **Credential & fixture hygiene:** Never embed tokens in remote URLs or `.git/config`; inject ephemeral tokens (`GIT_ASKPASS` or `-c http.extraHeader=...`) and redact credentials from errors/logs. Use synthetic temporary repositories for all tests — zero real tokens, SSH keys, or personal data.

## Vulnerability Reporting

**Do not open a public GitHub issue** for security vulnerabilities. Report privately to **`security@seehy.com`** following [`SECURITY.md`](SECURITY.md).
