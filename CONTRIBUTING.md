# Contributing to SeeGit

Thank you for your interest in contributing to **SeeGit** (`github.com/SeeHy-Labs/seegit`)!

## Prerequisites

- **Go** (see [`go.mod`](go.mod) for the toolchain version)
- **Git `>= 2.37`** on `PATH` (required for `--filter=blob:none` and `--no-cone` sparse-checkout)
- **Just** (optional, for convenience recipes in [`justfile`](justfile))

## Development & Verification

Run the local test suite before opening a pull request:

```bash
go vet ./...
go test ./...
go test -race ./...
gofmt -s -w .
```

If you have `just`, `golangci-lint`, or `govulncheck` installed:

```bash
just test
just test-race
just vet
just fmt
just lint
just vuln
```

## Coding & Security Guidelines

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability disclosure policy. Every change should preserve these invariants:

1. **System `git` via explicit arguments:** Invoke `git` through `exec.CommandContext` with explicit argument slices — never via shell interpolation (`sh -c`).
2. **Argument-injection defense:** Validate remote URLs, refs, and paths in `internal/security`; reject leading `-`; always pass `--` before positional arguments; pass sparse-checkout rules via `--stdin`.
3. **Export path & symlink safety:** Resolve all export paths relative to the destination root, reject path traversal and escaping symlinks, and disable repository hooks (`-c core.hooksPath=/dev/null`, `NUL` on Windows) on temporary clones.
4. **Blobless integrity:** Avoid commands that trigger full blob downloads when browsing (e.g., use `git ls-tree -r -z HEAD`, never `git ls-tree -l`).
5. **Credential hygiene:** Never persist API tokens to `.git/config`, logs, or error output; use synthetic temporary repositories for all integration tests (no real tokens, SSH keys, or personal data).

## Reporting Security Issues

**Do not open a public GitHub issue for security vulnerabilities.** Report vulnerabilities privately to `security@seehy.com` as described in [SECURITY.md](SECURITY.md).

## License

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in SeeGit shall be licensed under the **Apache License, Version 2.0** ([LICENSE](LICENSE) and [NOTICE](NOTICE)), without any additional terms or conditions.
