# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.0.5] - 2027-01-01

### Security

- Write all exported output through `os.Root`, and refuse symlinks whose target passes through another symlink.
- Build with Go 1.27.5, which includes standard library security fixes.

## Earlier versions

### Added

- Open-source licensing and contributor documentation: **Apache License 2.0** ([LICENSE](LICENSE) and [NOTICE](NOTICE)), [SECURITY.md](SECURITY.md), [CONTRIBUTING.md](CONTRIBUTING.md), GitHub issue/PR templates, and cross-platform CI workflows.
- Core Git engine and CLI commands (`seegit`, `browse`, `get`, `ls`, `graph`, `issues`, `cache`, `auth`, `doctor`, `update`) using system `git >= 2.37` with blobless partial clones (`--filter=blob:none`), sparse-checkout `--stdin` rules, and Git LFS support.
- Dual delivery modes: unversioned plain-file **Export** (with `--strip-prefix` flattening and `--dry-run` mapping preview) and self-contained **Sparse Clone** (`--clone`), plus case-insensitive collision warnings, path-traversal guards, and symlink-escape protections.
- Per-URL locked blobless clone cache (`seegit cache status`, `seegit cache clean`, and `--no-cache` bypass).
- Interactive Bubble Tea v2 TUI workspace with three primary tabs:
  - `1:Files` — collapsible multi-repo sidebar, virtualized checkbox tree, fuzzy filter (`/`), live Branch/Tag Picker (`b`), on-demand file peek (`v`), selection controls (`Space`, `a`, `c`, `S`, `e`/`C`), equivalent CLI copy (`y`), and Review/Fetch flow (`Enter`).
  - `2:Branches` — local/remote branch status (`*`, `↑N`/`↓M`, `[merged]`), linked worktrees, and colorized Unicode commit graph (`seegit browse .` opens here automatically).
  - `3:Issues` — filterable GitHub and GitLab issues and pull/merge requests with detail previews and PR branch switching.
- Browser deep-link URL parsing (`https://github.com/<owner>/<repo>/{tree,blob}/<ref>[/<path>]` and GitLab `/-/{tree,blob}/...`) across CLI commands and the TUI Open modal.
- Ephemeral HTTPS credential fallback (`GITHUB_TOKEN` / `GITLAB_TOKEN`, `gh`/`glab` CLI helpers, and optional OS keyring via `seegit auth add|remove|status`) without writing tokens into `.git/config`.
- TOML configuration persistence (`$XDG_CONFIG_HOME/seegit/config.toml`), 6 built-in TUI themes (`Catppuccin Mocha`, etc.), and an interactive Settings menu (`,` / `⚙`).
- Multi-platform release packaging (GoReleaser `.tar.gz`, `.zip`, `.deb`, `.rpm`, `.apk`, plus `scripts/build-appimage.sh`) and SHA-256-verified self-updater (`seegit update`) with package-manager guardrails.

### Fixed

- Preserve existing sparse-clone destinations when checkout delivery fails or is cancelled.
- Stabilize the Windows and macOS tests, keep secret scanning active, and verify release packages in CI.
