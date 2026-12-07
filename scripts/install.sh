#!/usr/bin/env bash
# Install `seegit` from GitHub Releases with mandatory SHA-256 verification.
set -euo pipefail

DEFAULT_REPO="SeeHy-Labs/seegit"
DEFAULT_BIN_NAME="seegit"
DEFAULT_GITHUB_BASE_URL="https://github.com"
DEFAULT_API_BASE_URL="https://api.github.com"

usage() {
  cat <<'EOF'
Usage: install.sh [OPTIONS]

Download and verify the latest (or specified) standalone `seegit` binary
for macOS or Linux from GitHub Releases and install it onto your PATH.

Options:
  -v, --version VERSION   Release version to install (e.g. 0.0.3 or v0.0.3; default: latest)
  -d, --dir DIR           Target install directory (default: ~/.local/bin)
  -r, --repo OWNER/REPO   GitHub repository slug (default: SeeHy-Labs/seegit)
  -h, --help              Show this help message and exit

Environment overrides:
  SEEGIT_VERSION, SEEGIT_INSTALL_DIR, SEEGIT_REPO,
  SEEGIT_GITHUB_BASE_URL, SEEGIT_API_BASE_URL
EOF
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "required command not found on PATH: $1"
}

detect_os() {
  local raw_os
  raw_os="$(uname -s)"
  case "$raw_os" in
    Linux) printf 'linux\n' ;;
    Darwin) printf 'darwin\n' ;;
    *) die "unsupported operating system: $raw_os (use install.ps1 on Windows)" ;;
  esac
}

detect_arch() {
  local raw_arch
  raw_arch="$(uname -m)"
  case "$raw_arch" in
    x86_64 | amd64) printf 'amd64\n' ;;
    arm64 | aarch64) printf 'arm64\n' ;;
    *) die "unsupported CPU architecture: $raw_arch" ;;
  esac
}

compute_sha256() {
  local file_path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file_path" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file_path" | awk '{print $1}'
  else
    die "neither sha256sum nor shasum is installed on PATH"
  fi
}

resolve_latest_tag() {
  local repo="$1"
  local github_base="$2"
  local api_base="$3"
  local effective_url tag

  # Resolve redirect first so unauthenticated installs do not burn GitHub API quota.
  effective_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "${github_base}/${repo}/releases/latest" 2>/dev/null || true)"
  if [[ "$effective_url" =~ /releases/tag/([^/?#]+)$ ]]; then
    tag="${BASH_REMATCH[1]}"
    if [ -n "$tag" ]; then
      printf '%s\n' "$tag"
      return 0
    fi
  fi

  # Fallback to GitHub Releases JSON API (useful for mirrors/local test servers).
  local json
  json="$(curl -fsSL -H "Accept: application/vnd.github+json" -H "User-Agent: seegit-installer" "${api_base}/repos/${repo}/releases/latest")" ||
    die "could not determine latest release version for ${repo}"
  tag="$(printf '%s' "$json" | tr '\n' ' ' | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"
  [ -n "$tag" ] || die "could not parse tag_name from latest release response"
  printf '%s\n' "$tag"
}

validate_version_token() {
  local v="$1"
  case "$v" in
    "" | */* | *[[:space:]]* | *..*)
      die "invalid version string: '$v'"
      ;;
  esac
}

version="${SEEGIT_VERSION:-}"
install_dir="${SEEGIT_INSTALL_DIR:-${HOME}/.local/bin}"
repo="${SEEGIT_REPO:-$DEFAULT_REPO}"
github_base="${SEEGIT_GITHUB_BASE_URL:-$DEFAULT_GITHUB_BASE_URL}"
api_base="${SEEGIT_API_BASE_URL:-$DEFAULT_API_BASE_URL}"
bin_name="$DEFAULT_BIN_NAME"

while [ "$#" -gt 0 ]; do
  case "$1" in
    -v | --version)
      [ "$#" -ge 2 ] || die "$1 requires a version argument"
      version="$2"
      shift 2
      ;;
    --version=*)
      version="${1#*=}"
      shift
      ;;
    -d | --dir)
      [ "$#" -ge 2 ] || die "$1 requires a directory argument"
      install_dir="$2"
      shift 2
      ;;
    --dir=*)
      install_dir="${1#*=}"
      shift
      ;;
    -r | --repo)
      [ "$#" -ge 2 ] || die "$1 requires an owner/repo argument"
      repo="$2"
      shift 2
      ;;
    --repo=*)
      repo="${1#*=}"
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      die "unknown option: '$1' (run with --help for usage)"
      ;;
  esac
done

need_cmd curl
need_cmd tar
need_cmd awk

github_base="${github_base%/}"
api_base="${api_base%/}"

os="$(detect_os)"
arch="$(detect_arch)"

if [ -z "$version" ]; then
  tag="$(resolve_latest_tag "$repo" "$github_base" "$api_base")"
else
  validate_version_token "$version"
  case "$version" in
    v*) tag="$version" ;;
    *) tag="v${version}" ;;
  esac
fi

ver_no_v="${tag#v}"
ver_no_v="${ver_no_v#V}"
validate_version_token "$ver_no_v"

archive_name="${bin_name}_${ver_no_v}_${os}_${arch}.tar.gz"
release_base="${github_base}/${repo}/releases/download/${tag}"
archive_url="${release_base}/${archive_name}"
checksums_url="${release_base}/checksums.txt"

tmp_dir="$(mktemp -d)"
chmod 0700 "$tmp_dir"
cleanup() {
  rm -rf -- "$tmp_dir"
}
trap cleanup EXIT

archive_path="${tmp_dir}/${archive_name}"
checksums_path="${tmp_dir}/checksums.txt"
extract_dir="${tmp_dir}/extract"
mkdir -p "$extract_dir"

printf 'Downloading %s (%s/%s)...\n' "$archive_name" "$os" "$arch"
curl -fsSL --retry 3 "$archive_url" -o "$archive_path"
curl -fsSL --retry 3 "$checksums_url" -o "$checksums_path"

expected_sha="$(awk -v target="$archive_name" '$2 == target || $2 == ("*" target) { print tolower($1); exit }' "$checksums_path")"
[ -n "$expected_sha" ] || die "checksum entry for ${archive_name} not found in checksums.txt"

actual_sha="$(compute_sha256 "$archive_path" | tr '[:upper:]' '[:lower:]')"
if [ "$actual_sha" != "$expected_sha" ]; then
  die "SHA-256 mismatch for ${archive_name} (expected ${expected_sha}, got ${actual_sha})"
fi
printf 'Verified SHA-256 checksum: %s\n' "$actual_sha"

tar -xzf "$archive_path" -C "$extract_dir"
extracted_bin="${extract_dir}/${bin_name}"
[ -f "$extracted_bin" ] || die "expected binary '${bin_name}' missing inside ${archive_name}"

mkdir -p "$install_dir"
staging_bin="${install_dir}/.${bin_name}.tmp.$$"
cp "$extracted_bin" "$staging_bin"
chmod 0755 "$staging_bin"
mv -f "$staging_bin" "${install_dir}/${bin_name}"

target_bin="${install_dir}/${bin_name}"
printf 'Installed %s to %s\n' "$bin_name" "$target_bin"

if "$target_bin" version >/dev/null 2>&1; then
  "$target_bin" version
fi

case ":${PATH:-}:" in
  *":${install_dir}:"*) ;;
  *)
    printf '\nNote: %s is not currently on your PATH.\n' "$install_dir"
    printf 'Add it to your shell profile (e.g. ~/.zshrc or ~/.bashrc):\n'
    printf '  export PATH="%s:$PATH"\n' "$install_dir"
    ;;
esac

if ! command -v git >/dev/null 2>&1; then
  printf '\nWarning: git was not found on PATH. SeeGit requires Git >= 2.37 at runtime.\n' >&2
fi
