# Packaging and Auto-Update Design (`seegit`)

Licensed under the **Apache License, Version 2.0** ([LICENSE](../LICENSE) + [NOTICE](../NOTICE)).

---

## 1. Multi-Platform Packaging Matrix

Release artifacts are defined in [.goreleaser.yaml](../.goreleaser.yaml), [scripts/build-completions.sh](../scripts/build-completions.sh), [scripts/build-appimage.sh](../scripts/build-appimage.sh), [scripts/install.sh](../scripts/install.sh), and [scripts/install.ps1](../scripts/install.ps1), orchestrated by [.github/workflows/release.yml](../.github/workflows/release.yml).

| Platform | Channel / Format | Architectures | Artifact / Template | Status | Notes |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Linux** | `.deb` (Debian / Ubuntu) | `amd64`, `arm64` | GoReleaser `nfpms` (`/usr/bin/seegit`) | Configured | `depends: git`, `recommends: git-lfs`; installs bash/zsh/fish completions |
| **Linux** | `.rpm` (Fedora / RHEL) | `amd64`, `arm64` | GoReleaser `nfpms` (`/usr/bin/seegit`) | Configured | `requires: git`, `recommends: git-lfs`; installs bash/zsh/fish completions |
| **Linux** | `.apk` (Alpine) | `amd64`, `arm64` | GoReleaser `nfpms` (`/usr/bin/seegit`) | Configured | `depends: git`; installs bash/zsh/fish completions |
| **Linux** | `.AppImage` (Portable) | `x86_64`, `aarch64` | `seegit_<version>_linux_<arch>.AppImage` | Configured | Built via `scripts/build-appimage.sh` (`Terminal=true`) on `v*` tag releases and optional `build_appimage` dispatch |
| **Linux** | `.tar.gz` & raw binary | `amd64`, `arm64` | `seegit_<version>_linux_<arch>(.tar.gz)` | Configured | Static binary (`CGO_ENABLED=0`); archive includes `LICENSE`, `NOTICE`, docs, `completions/`; `install.sh` verifies SHA-256 |
| **Windows** | `.zip` & standalone `.exe` | `amd64`, `arm64` | `seegit_<version>_windows_<arch>.(zip\|exe)` | Configured | Direct `.exe` + `.zip` (`LICENSE`, `NOTICE`, docs, `completions/`); `install.ps1` verifies SHA-256 and updates User `PATH` |
| **Windows** | Scoop (`scoops`) | `amd64`, `arm64` | Commented template in `.goreleaser.yaml` | Optional / Disabled | `Apache-2.0` configured; optional future Scoop bucket repository |
| **Windows** | WinGet (`winget`) | `amd64`, `arm64` | Commented template in `.goreleaser.yaml` | Optional / Disabled | `Apache-2.0` configured; optional future WinGet submission |
| **macOS** | `.tar.gz` & raw binary | `amd64`, `arm64` | `seegit_<version>_darwin_<arch>(.tar.gz)` | Configured | Direct binary + `.tar.gz` (`completions/`); `install.sh` avoids browser quarantine; unsigned manual downloads trigger Gatekeeper (see below) |
| **macOS** | Homebrew (`brews`) | `amd64`, `arm64` | Commented template in `.goreleaser.yaml` | Optional / Disabled | `Apache-2.0` configured; optional future Homebrew tap repository |
| **All** | Checksums | All | `checksums.txt` (`sha256`) | Configured | `scripts/build-appimage.sh` also writes `.sha256` and updates `checksums.txt` |

### Release workflow

- CI builds an unpublished package snapshot on pull requests and pushes to `main` and verifies its SHA-256 checksums.
- Publish from an approved commit using a `vMAJOR.MINOR.PATCH` tag. The Release workflow runs the full CI matrix, secret scan, and `govulncheck` at the tagged revision, runs GoReleaser to publish the six platform archives and six Linux packages (`.deb`, `.rpm`, `.apk`), builds the Linux `x86_64` and `aarch64` AppImages with checksum-verified `appimagetool` and `type2-runtime`, verifies `checksums.txt` and `.AppImage.sha256` files, and uploads `.AppImage`, `.AppImage.sha256`, and the updated `checksums.txt` (`gh release upload --clobber`) to the GitHub Release.
- Confirm each tagged GitHub Release contains the six platform archives, six Linux packages, two Linux AppImages (with `.AppImage.sha256` sidecars), and the updated `checksums.txt`.
- To preview packages, dispatch the Release workflow on a branch and download the `seegit-packages` artifact from the workflow run. Select `build_appimage` to include the Linux AppImages in the workflow artifact.

### macOS Gatekeeper & Notarization Note

- Standalone macOS `.tar.gz` binaries are currently unsigned and not notarized, so macOS Gatekeeper will quarantine downloaded binaries on first launch.
- Users who verify the release archive against `checksums.txt` can clear the quarantine attribute locally with:

```bash
xattr -d com.apple.quarantine /path/to/seegit
```

---

## 2. Why Flatpak Is NOT Recommended for `seegit`

Flatpak is designed for sandboxed desktop GUI applications and is a poor fit for `seegit`:

1. **Host `git` & `git-lfs` isolation:** `seegit` intentionally shells out to the user's system `git` (`>= 2.37`) and `git-lfs` binaries (never `go-git`). Inside a Flatpak sandbox, host `/usr/bin/git` and system credential helpers are inaccessible by default.
2. **SSH & CLI credential isolation:** `seegit` relies on the user's existing `~/.ssh` keys, `SSH_AUTH_SOCK` (`ssh-agent`), `~/.gitconfig`, and `gh` / `glab` CLIs for private repository access.
3. **Arbitrary working directory access:** Users invoke `seegit` from any local project directory to export files or create sparse clones (`-o ./path`).
4. **Sandbox defeat required:** Making `seegit` functional inside Flatpak requires punching broad permissions (`--filesystem=host`, `--filesystem=~/.ssh`, `--socket=ssh-auth`, and `--talk-name=org.freedesktop.Flatpak` with `flatpak-spawn --host` wrappers), negating Flatpak's security model while adding fragile host-escaping complexity.

Native `.deb`, `.rpm`, and `.apk` packages, standalone `.tar.gz` archives, portable `AppImage` binaries, and the built-in SHA-256-verified `seegit update` workflow deliver cross-distro installation and straightforward updates without breaking host Git tooling.

---

## 3. Auto-Update Behavior

The self-update subsystem complements native packages without overwriting binaries managed by OS package managers:

### CLI Commands

- **`seegit update --check`**
  - Queries the configured release metadata endpoint, compares the latest release version against the compiled build `version`, and reports whether an update is available without downloading or modifying binaries.
- **`seegit update`**
  - Resolves the current OS/architecture asset (`seegit_<version>_<os>_<arch>.tar.gz` on Linux/macOS, `.zip` on Windows, or `.AppImage` when executed from an AppImage).
  - Downloads `checksums.txt` and the target release artifact into a private temporary directory (`0700`).
  - **Mandatory integrity check:** Computes the downloaded artifact's SHA-256 digest and verifies an exact match against `checksums.txt` before extracting or replacing the running binary.
  - Atomically replaces the standalone executable on success (leaving the existing binary untouched on any network, checksum, or extraction error).

### Passive 24-Hour TUI Check

- Controlled by `auto_check_updates` in the user TOML config (`$XDG_CONFIG_HOME/seegit/config.toml`).
- When enabled, the TUI performs at most one non-blocking version check every 24 hours (recording the last-checked timestamp locally) and shows a subtle update notice when a newer release exists.
- Respects opt-out configuration (`auto_check_updates = false`) and sends zero telemetry or user/repo identifiers.

### Package-Manager Guard (No Blind Overwrites)

When `seegit` detects that the running executable is managed by an OS or third-party package manager, `seegit update` **refuses** to overwrite the binary in place and prints the native upgrade command instead:

| Detected Install Channel | Detection Heuristic (Examples) | Printed Upgrade Guidance |
| :--- | :--- | :--- |
| Debian / Ubuntu (`.deb`) | `/usr/bin/seegit` owned by `dpkg` (`dpkg -S`) | `sudo apt update && sudo apt install --only-upgrade seegit` |
| Fedora / RHEL (`.rpm`) | `/usr/bin/seegit` owned by `rpm` (`rpm -qf`) | `sudo dnf upgrade seegit` |
| Alpine (`.apk`) | `/usr/bin/seegit` owned by `apk` (`apk info --who-owns`) | `sudo apk upgrade seegit` |
| Homebrew (macOS / Linux) | Binary inside Homebrew Cellar / `brew --prefix` | `brew upgrade seegit` |
| Scoop (Windows) | Binary under Scoop `apps\seegit\` | `scoop update seegit` |
| WinGet (Windows) | Installed via WinGet package directory / metadata | `winget upgrade SeeHy.SeeGit` |

Standalone installs (`.tar.gz`, `.zip`, `go install`-style user-writable paths, or `APPIMAGE` self-hosted binaries) are updated directly after SHA-256 verification.
