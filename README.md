# SeeGit (`seegit`)

> Browse any Git repository from your terminal and grab just the parts you need — as plain files or as a self-contained sparse checkout.

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

SeeGit (`github.com/SeeHy-Labs/seegit`) is an Apache-2.0 open-source terminal workspace (TUI) and scriptable CLI built by [SeeHy](https://seehy.com).

## Overview

`seegit` lets you inspect a remote Git repository's file tree without downloading file blobs, peek syntax-highlighted code, rendered Markdown, and terminal images, visualize local branches, worktrees, and commit graphs, inspect commits with diffstats, patches, and CI/CD checks, browse GitHub/GitLab issues and pull requests, select specific files or folders, and deliver them locally as either:

- **Export mode (default):** plain files copied to a target directory with no `.git` metadata.
- **Sparse clone mode (`--clone`):** a real, self-contained Git working copy scoped to your selection.

It uses the system `git` binary (`>= 2.37`) with blobless shallow clones (`--filter=blob:none`) and `--stdin` sparse-checkout rules, working across GitHub, GitLab, and self-hosted Git servers (e.g., Gitea/Forgejo) using your existing Git/SSH credentials.

## Screenshots

![SeeGit interactive walkthrough](docs/screenshots/seegit-demo.gif)

| Files & Grab (`1:Files`) | Branches & Commit Graph (`2:Branches`) |
| --- | --- |
| ![Files & Grab tab](docs/screenshots/seegit-01-files.png) | ![Branches & Commit Graph tab](docs/screenshots/seegit-02-branches.png) |

| Issues & Pull Requests (`3:Issues`) | Settings, Themes & Self-Updater (`,`) |
| --- | --- |
| ![Issues & PRs tab](docs/screenshots/seegit-03-issues.png) | ![Settings modal](docs/screenshots/seegit-04-settings.png) |

| Terminal Image Preview (`1:Files`) | Rendered Markdown Preview (`1:Files`) |
| --- | --- |
| ![Terminal image preview](docs/screenshots/seegit-05-preview-image.png) | ![Rendered Markdown preview](docs/screenshots/seegit-06-preview-markdown.png) |

| Commits, CI/CD & Diff Inspector (`4:Commits`) | |
| --- | --- |
| ![Commits toolbox tab](docs/screenshots/seegit-07-commits.png) | |

## Install

### Quick install scripts (macOS, Linux, Windows)

```bash
# macOS / Linux (verifies SHA-256 checksum and installs to ~/.local/bin)
curl -fsSL https://github.com/SeeHy-Labs/seegit/releases/latest/download/install.sh | bash
```

```powershell
# Windows PowerShell (verifies SHA-256, installs to %LOCALAPPDATA%\seegit\bin, updates User PATH)
irm https://github.com/SeeHy-Labs/seegit/releases/latest/download/install.ps1 | iex
```

### Pre-built executables, archives & packages

Download direct standalone executables (`.exe` for Windows, `darwin`/`linux` binaries), archives (`.tar.gz` / `.zip`), Linux `.deb` / `.rpm` / `.apk` / `.AppImage` packages, and SHA-256 `checksums.txt` from [GitHub Releases](https://github.com/SeeHy-Labs/seegit/releases).

### Install with Go

```bash
go install github.com/SeeHy-Labs/seegit/cmd/seegit@latest
```

### Prerequisites

- **Git `>= 2.37`** on `PATH` (`--no-cone` sparse-checkout support)
- **Go** (only if building from source; see [`go.mod`](go.mod) for the toolchain version)
- **Git LFS** (optional; required only when selected paths contain LFS pointers)

## Usage Examples

```bash
# Open the interactive TUI (Open screen, local Git repo, remote repo, or browser deep-link)
seegit
seegit browse .
seegit browse owner/repo
seegit browse owner/repo --ref main --theme "Catppuccin Mocha"
seegit browse https://github.com/owner/repo/tree/main/src/app

# Inspect local branches, worktrees, and a visual Unicode commit graph
seegit graph
seegit graph ./path/to/repo -n 50
seegit graph --json

# List open issues and pull/merge requests for a GitHub or GitLab repository
seegit issues owner/repo
seegit issues https://gitlab.com/group/project --state all -n 20 --json

# List the remote file tree under a path without fetching blobs (supports browser deep-links and --json)
seegit ls owner/repo src/
seegit ls https://github.com/owner/repo/tree/main/src/app --json

# Export selected folders/files as plain files (no .git); omitting -o defaults to the folder or repo name
seegit get owner/repo src/ docs/ README.md -o ./out
seegit get https://github.com/owner/repo/tree/main/src/app --strip-prefix
seegit get owner/repo src/app/ --dry-run --strip-prefix
seegit get owner/repo src/ --json -q

# Export without reading or writing the local blobless clone cache
seegit get owner/repo src/ --no-cache -o ./out

# Create a self-contained sparse clone (independent of cache)
seegit get owner/repo src/ --clone -o ./repo

# Fetch a specific ref (branch, tag, or commit) from any Git host
seegit get https://git.example.com/team/app.git --ref v2.1 config/

# Inspect local Git, live gh auth status, env/keyring tokens, config, and cache health
seegit doctor
seegit doctor --json

# Inspect or clear the local blobless clone cache
seegit cache status --json
seegit cache clean

# Manage optional GitHub, GitLab, or self-hosted HTTPS Git host tokens in the OS keyring
seegit auth add github
seegit auth add gitlab --token-stdin
seegit auth add git.example.com --token-stdin
seegit auth status git.example.com
seegit auth remove github

# Generate shell completions (bash, zsh, fish, powershell)
source <(seegit completion bash)
seegit completion zsh > "${fpath[1]}/_seegit"

# Check for or apply verified binary updates (standalone / AppImage)
seegit update --check
seegit update --check --json
seegit update -y
```

## Packaging & Updates

- **Multi-platform artifacts:** GoReleaser builds static binaries and archives for Linux/macOS (`.tar.gz`) and Windows (`.zip` / `seegit.exe`), plus native Linux `.deb`, `.rpm`, and `.apk` packages (with `git` dependency). Linux `AppImage` packaging is provided via [`scripts/build-appimage.sh`](scripts/build-appimage.sh).
- **Why no Flatpak:** Flatpak's sandbox isolates apps from host `git`, `~/.ssh` keys, `ssh-agent`, `gh`/`glab` CLIs, and arbitrary host working directories. See [docs/PACKAGING-AND-UPDATES.md](docs/PACKAGING-AND-UPDATES.md) for the full packaging and update design.
- **Verified self-updates & Settings menu:** Standalone and AppImage installs support SHA-256-verified self-updates via `seegit update` or the TUI Settings menu (press `,` or click `⚙` in the top bar) to switch themes live, toggle 24h startup update checks, adjust cache limits, and clean the cache. Package-manager installs print the native upgrade command instead of overwriting managed binaries.

## TUI Shortcuts

- **Workspace Tabs:** `1` (`1:Files`) remote/local file tree & sparse selection, `2` (`2:Branches`) local/remote branches, worktrees, and Unicode commit graph (`seegit browse .` opens here automatically), `3` (`3:Issues`) GitHub/GitLab issues and pull/merge requests with Markdown-rendered descriptions, `4` (`4:Commits`) Recent Commits & Git Toolbox inspector.
- **Navigation & Tree (`1:Files`):** `↑`/`↓` (`j`/`k`) move, `→`/`←` (`l`/`h`) expand/collapse folder, `e` / `C` recursively expand/collapse current subtree, `/` fuzzy-find path.
- **Selection:** `Space` toggle item, `a` select all in folder, `c` clear all selections, `S` toggle selected-only view (`[SELECTED]`).
- **Inspect & Switch (`1:Files`):** `v` peek file contents on-demand in Preview pane (working-tree files with symlink containment or ref blobs via `git show` for local repos; `64 KiB` text cap, `2 MiB` image cap), `m` toggle Markdown (`[md]` rendered ↔ `[raw]` highlighted source) or image/binary metadata (`[hex]` 64-byte header), `J`/`K` or `Tab` + `↑`/`↓`/`PgUp`/`PgDn`/`g`/`G` scroll Preview (`Esc` returns to tree), `b` open live Branch/Tag Picker modal, `O` open another repo (supports GitHub/GitLab browser URLs), `y` copy equivalent `seegit get` command, `p` toggle preview, `[`/`Ctrl-B` collapse sidebar, `t` cycle theme, `,` open Settings (`⚙`), `?` help.
  - **Rich File & Image Previews:** Markdown files render by default (`[md]`), source files are syntax-highlighted, SVG files render as syntax-highlighted source (`[SVG]`), and PNG/JPEG/GIF raster images render in pure Go using truecolor half-blocks (`▀`) with automatic ASCII luminance fallback when `NO_COLOR` is set (guarded to `8192×8192` / `32 MP`).
- **Branches & Graph (`2:Branches`):** `Tab` switch between Branches and Commit Graph panes, `Enter` checkout local branch / open remote ref or browse commit SHA files, `r` refresh.
- **Issues & PRs (`3:Issues`):** Markdown-rendered issue/PR descriptions; `/` filter (`Esc` clear), `f` cycle All/Issues/PRs, `s` cycle Open/Closed/All state, `J`/`K`/`PgUp`/`PgDn` (or mouse wheel) scroll detail body, `o` open URL in browser, `y` copy URL, `Enter` browse PR head branch, `r` refresh.
- **Commits & Git Toolbox (`4:Commits`):** Shows local or remote commits, `+`/`-` diffstats and per-file changes, local push status (`✓` pushed, `↑` unpushed, `○` local-only), and GitHub/GitLab CI/CD checks, commit comments, and linked PRs/MRs. Keys: `j`/`k` (`↑`/`↓`) or `g`/`G` move, `/` filter (`Esc` clear), `a` toggle current branch vs. all branches (local repos), `d` toggle Changed Files vs. Unified Patch Diff (`64 KiB` bounded local patch), `J`/`K` (or `Ctrl+D`/`Ctrl+U`) scroll detail pane, `Enter` browse commit SHA in `1:Files` (or toggle detail view on narrow terminals; `Esc` closes), `y` copy SHA, `o` open commit URL, `r` refresh.
- **Review Screen (`Enter`):** `m`/`Tab` switch Export vs. Sparse Clone, `o` edit output path (with smart default folder name and live non-empty directory warning), `f` toggle `--force`, `x` toggle `--strip-prefix` (Export mode).

## Configuration, Metadata, Caching & Authentication

- **TOML Configuration (`$XDG_CONFIG_HOME/seegit/config.toml`):** `seegit` persists your preferred TUI theme, cache size limit (`cache_max_bytes`), recent repositories (`recent_repos`, MRU capped at 20), and update preferences (`auto_check_updates`, `last_update_check`, `update_repo`) in `$XDG_CONFIG_HOME/seegit/config.toml` (falling back to `os.UserConfigDir()/seegit/config.toml`). Passing `--theme` overrides the saved theme for a single session.
- **Optional GitHub/GitLab Metadata Providers:** When browsing GitHub or GitLab repositories in the TUI, `seegit` asynchronously enriches the Preview pane with repository description, default branch, and human-readable file sizes via optional REST API lookups. Core browsing and fetching remain 100% Git-native and continue seamlessly if metadata lookup is unavailable or rate-limited.
- **Blobless Clone Cache:** `seegit` caches blobless clones per repository URL under the user cache directory with per-URL file locking and automatic `git fetch` refresh on reuse. Use `seegit cache status` to inspect cached entries, `seegit cache clean` to remove them, or `--no-cache` on `ls`/`get`/`browse` to bypass the cache for a single command. `--clone` always produces a self-contained `.git` directory independent of the cache.
- **Private Repositories & Ephemeral Token Fallback:** `seegit` uses your existing Git/SSH credentials first (`GIT_TERMINAL_PROMPT=0` and non-interactive SSH prevent terminal hangs). For HTTPS remotes where Git has no stored credentials, `seegit` supports host-scoped ephemeral token fallback in order: `GITHUB_TOKEN` / `GITLAB_TOKEN` environment variables, local CLI helpers (`gh auth token` / `glab auth status -t`), and optional tokens stored in the OS keyring via `seegit auth add <github|gitlab|host>`. Tokens are injected per-command only and are never written into remote URLs, `.git/config`, or logs.
- **Cross-Platform Safety Warnings:** Exports and sparse checkouts warn when selected paths collide on case-insensitive filesystems (Windows/macOS), contain un-fetched submodules, or include dangling symlinks or Git LFS pointers.

## Development

Common tasks are defined in [`justfile`](justfile):

```bash
just test        # Run unit & integration tests
just test-race   # Run tests with the race detector
just vet         # Run go vet ./...
just fmt         # Format Go sources
just build       # Build local binary
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for prerequisites, testing instructions, and coding guidelines.

## Security

See [SECURITY.md](SECURITY.md) for security controls and vulnerability reporting (`security@seehy.com`).

## License

Licensed under the **Apache License, Version 2.0** — see [LICENSE](LICENSE) and [NOTICE](NOTICE) for full terms and attribution.

In accordance with Section 6 of the Apache License 2.0, this license does not grant permission to use the trade names, trademarks, service marks, or product names of **SeeHy** or **SeeGit**, except as required for reasonable and customary use in describing the origin of the work and reproducing the content of the `NOTICE` file.
