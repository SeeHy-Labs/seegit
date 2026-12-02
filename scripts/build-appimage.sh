#!/usr/bin/env bash
# Package a compiled Linux `seegit` binary into a standard AppDir and (optionally)
# an AppImage binary with SHA-256 checksums.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: build-appimage.sh [OPTIONS] [BINARY [VERSION [ARCH [OUT_DIR]]]]

Package a compiled Linux seegit binary into an AppDir and build a portable
AppImage (<out_dir>/seegit_<version>_linux_<arch>.AppImage) with SHA-256 output.

Options:
  -b, --binary PATH          Path to compiled Linux seegit binary (env: SEEGIT_BINARY)
  -v, --version VERSION      Release version, e.g. 0.1.0 or v0.1.0 (env: SEEGIT_VERSION)
  -a, --arch ARCH            Target arch: amd64|x86_64|arm64|aarch64 (env: SEEGIT_ARCH, default: uname -m)
  -o, --out-dir DIR          Output directory (env: SEEGIT_OUT_DIR, default: ./dist)
  -c, --checksum-file FILE   Combined checksums file to append/update (default: <out_dir>/checksums.txt)
      --appdir DIR           Explicit AppDir staging directory
      --stage-only           Populate AppDir only; skip appimagetool and AppImage creation
  -h, --help                 Show this help message and exit

Environment overrides:
  SEEGIT_BINARY, SEEGIT_VERSION, SEEGIT_ARCH, SEEGIT_OUT_DIR, SEEGIT_CHECKSUM_FILE, APPIMAGETOOL, APPIMAGE_RUNTIME_FILE

Notes:
  - Maps amd64 -> x86_64 and arm64 -> aarch64 for the AppImage ARCH convention.
  - Requires appimagetool on PATH (or APPIMAGETOOL) unless --stage-only is set.
EOF
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

normalize_arch() {
  case "$1" in
    amd64 | x86_64)
      printf 'x86_64\n'
      ;;
    arm64 | aarch64)
      printf 'aarch64\n'
      ;;
    *)
      return 1
      ;;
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

binary="${SEEGIT_BINARY:-}"
version="${SEEGIT_VERSION:-}"
arch="${SEEGIT_ARCH:-}"
out_dir="${SEEGIT_OUT_DIR:-./dist}"
checksum_file="${SEEGIT_CHECKSUM_FILE:-}"
appdir_arg=""
stage_only=0
appimagetool_bin="${APPIMAGETOOL:-appimagetool}"

positional=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    -b | --binary)
      [ "$#" -ge 2 ] || die "$1 requires a path argument"
      binary="$2"
      shift 2
      ;;
    --binary=*)
      binary="${1#*=}"
      shift
      ;;
    -v | --version)
      [ "$#" -ge 2 ] || die "$1 requires a version argument"
      version="$2"
      shift 2
      ;;
    --version=*)
      version="${1#*=}"
      shift
      ;;
    -a | --arch)
      [ "$#" -ge 2 ] || die "$1 requires an arch argument"
      arch="$2"
      shift 2
      ;;
    --arch=*)
      arch="${1#*=}"
      shift
      ;;
    -o | --out-dir)
      [ "$#" -ge 2 ] || die "$1 requires a directory argument"
      out_dir="$2"
      shift 2
      ;;
    --out-dir=*)
      out_dir="${1#*=}"
      shift
      ;;
    -c | --checksum-file)
      [ "$#" -ge 2 ] || die "$1 requires a file argument"
      checksum_file="$2"
      shift 2
      ;;
    --checksum-file=*)
      checksum_file="${1#*=}"
      shift
      ;;
    --appdir)
      [ "$#" -ge 2 ] || die "$1 requires a directory argument"
      appdir_arg="$2"
      shift 2
      ;;
    --appdir=*)
      appdir_arg="${1#*=}"
      shift
      ;;
    --stage-only)
      stage_only=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    --)
      shift
      while [ "$#" -gt 0 ]; do
        positional+=("$1")
        shift
      done
      ;;
    -*)
      die "unknown option '$1' (run with --help for usage)"
      ;;
    *)
      positional+=("$1")
      shift
      ;;
  esac
done

if [ "${#positional[@]}" -gt 4 ]; then
  die "too many positional arguments (expected at most 4: BINARY VERSION ARCH OUT_DIR)"
fi

if [ -z "$binary" ] && [ "${#positional[@]}" -ge 1 ]; then
  binary="${positional[0]}"
fi
if [ -z "$version" ] && [ "${#positional[@]}" -ge 2 ]; then
  version="${positional[1]}"
fi
if [ -z "$arch" ] && [ "${#positional[@]}" -ge 3 ]; then
  arch="${positional[2]}"
fi
if [ "${#positional[@]}" -ge 4 ]; then
  out_dir="${positional[3]}"
fi

[ -n "$binary" ] || die "binary path is required (pass --binary or positional BINARY; see --help)"
[ -f "$binary" ] || die "binary not found or not a regular file: $binary"

[ -n "$version" ] || die "version is required (pass --version or positional VERSION; see --help)"
version="${version#v}"
case "$version" in
  "" | */* | *[[:space:]]*)
    die "invalid version '$version'"
    ;;
esac

if [ -z "$arch" ]; then
  arch="$(uname -m)"
fi
appimage_arch="$(normalize_arch "$arch")" || die "unsupported architecture '$arch' (expected amd64/x86_64 or arm64/aarch64)"

if [ "$stage_only" -eq 0 ]; then
  if ! command -v "$appimagetool_bin" >/dev/null 2>&1; then
    die "appimagetool ('$appimagetool_bin') not found on PATH. Install appimagetool or pass --stage-only to build and inspect the AppDir only."
  fi
fi

tmp_dir=""
tmp_checksums=""
cleanup() {
  if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
  if [ -n "$tmp_checksums" ] && [ -f "$tmp_checksums" ]; then
    rm -f "$tmp_checksums"
  fi
}
trap cleanup EXIT

out_dir="${out_dir%/}"
[ -n "$out_dir" ] || out_dir="."
if [ -z "$checksum_file" ]; then
  checksum_file="${out_dir}/checksums.txt"
fi

if [ -n "$appdir_arg" ]; then
  appdir="$appdir_arg"
elif [ "$stage_only" -eq 1 ]; then
  mkdir -p "$out_dir"
  appdir="${out_dir}/seegit_${version}_linux_${appimage_arch}.AppDir"
else
  tmp_dir="$(mktemp -d)"
  appdir="${tmp_dir}/seegit.AppDir"
fi

mkdir -p "${appdir}/usr/bin"
cp "$binary" "${appdir}/usr/bin/seegit"
chmod 0755 "${appdir}/usr/bin/seegit"

cat <<'EOF' > "${appdir}/AppRun"
#!/bin/sh
set -eu
if [ -n "${APPDIR:-}" ]; then
  HERE="${APPDIR}"
elif command -v readlink >/dev/null 2>&1; then
  SELF="$(readlink -f -- "$0" 2>/dev/null || printf '%s' "$0")"
  HERE="$(CDPATH= cd -- "$(dirname -- "$SELF")" && pwd)"
else
  HERE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
fi
exec "${HERE}/usr/bin/seegit" "$@"
EOF
chmod 0755 "${appdir}/AppRun"

cat <<EOF > "${appdir}/seegit.desktop"
[Desktop Entry]
Type=Application
Name=SeeGit
GenericName=Git Repository Browser
Comment=Browse any Git repo from your terminal and fetch just the parts you need
Exec=seegit
Icon=seegit
Terminal=true
Categories=Development;Utility;
X-AppImage-Version=${version}
EOF
chmod 0644 "${appdir}/seegit.desktop"

cat <<'EOF' > "${appdir}/seegit.svg"
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="64" height="64">
  <rect width="64" height="64" rx="14" fill="#1e1e2e"/>
  <path d="M22 18v28M22 26h12a6 6 0 0 1 6 6v14" fill="none" stroke="#89b4fa" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/>
  <circle cx="22" cy="18" r="5" fill="#a6e3a1"/>
  <circle cx="22" cy="46" r="5" fill="#a6e3a1"/>
  <circle cx="40" cy="46" r="5" fill="#f9e2af"/>
</svg>
EOF
chmod 0644 "${appdir}/seegit.svg"

ln -sf seegit.svg "${appdir}/.DirIcon"

if [ "$stage_only" -eq 1 ]; then
  printf 'Staged AppDir: %s\n' "$appdir"
  exit 0
fi

mkdir -p "$out_dir"
appimage_name="seegit_${version}_linux_${appimage_arch}.AppImage"
output_path="${out_dir}/${appimage_name}"

appimagetool_args=(--no-appstream)
if [ -n "${APPIMAGE_RUNTIME_FILE:-}" ]; then
  appimagetool_args+=(--runtime-file "$APPIMAGE_RUNTIME_FILE")
fi
ARCH="$appimage_arch" APPIMAGE_EXTRACT_AND_RUN=1 "$appimagetool_bin" "${appimagetool_args[@]}" "$appdir" "$output_path"
chmod 0755 "$output_path"

sha256="$(compute_sha256 "$output_path")"
entry="${sha256}  ${appimage_name}"

printf '%s\n' "$entry" > "${output_path}.sha256"

checksum_dir="$(dirname "$checksum_file")"
mkdir -p "$checksum_dir"
tmp_checksums="$(mktemp "${checksum_dir}/.checksums.XXXXXX")"
if [ -f "$checksum_file" ]; then
  awk -v target="$appimage_name" '!(NF == 2 && $2 == target) { print }' "$checksum_file" > "$tmp_checksums"
fi
printf '%s\n' "$entry" >> "$tmp_checksums"
mv "$tmp_checksums" "$checksum_file"

printf 'Built AppImage: %s\n' "$output_path"
printf 'SHA-256: %s\n' "$entry"
