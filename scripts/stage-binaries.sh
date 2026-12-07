#!/usr/bin/env bash
# Stage standalone per-OS/arch executables from GoReleaser's artifacts.json into dist/
# and append their SHA-256 digests to dist/checksums.txt.
set -euo pipefail

dist_dir="${1:-dist}"
dist_dir="${dist_dir%/}"
metadata_file="${dist_dir}/metadata.json"
artifacts_file="${dist_dir}/artifacts.json"
checksum_file="${dist_dir}/checksums.txt"

[ -f "$metadata_file" ] || { printf 'error: missing %s\n' "$metadata_file" >&2; exit 1; }
[ -f "$artifacts_file" ] || { printf 'error: missing %s\n' "$artifacts_file" >&2; exit 1; }
command -v jq >/dev/null 2>&1 || { printf 'error: jq is required on PATH\n' >&2; exit 1; }

compute_sha256() {
  local file_path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file_path" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file_path" | awk '{print $1}'
  else
    printf 'error: neither sha256sum nor shasum is installed on PATH\n' >&2
    exit 1
  fi
}

version="$(jq -er '.version' "$metadata_file")"
version="${version#v}"

binaries="$(jq -er '
  map(select(.type == "Binary"))
  | select(length > 0)
  | .[] | [.goos, .goarch, .path] | @tsv
' "$artifacts_file")"

tmp_checksums="$(mktemp "${dist_dir}/.checksums.XXXXXX")"
trap 'rm -f -- "$tmp_checksums"' EXIT
if [ -f "$checksum_file" ]; then
  cp "$checksum_file" "$tmp_checksums"
fi

while IFS=$'\t' read -r goos goarch bin_path; do
  [ -f "$bin_path" ] || { printf 'error: missing built binary: %s\n' "$bin_path" >&2; exit 1; }

  out_name="seegit_${version}_${goos}_${goarch}"
  if [ "$goos" = "windows" ]; then
    out_name="${out_name}.exe"
  fi
  out_path="${dist_dir}/${out_name}"

  cp "$bin_path" "$out_path"
  if [ "$goos" != "windows" ]; then
    chmod 0755 "$out_path"
  fi

  sha256="$(compute_sha256 "$out_path")"
  entry="${sha256}  ${out_name}"

  filtered="$(mktemp "${dist_dir}/.checksums.filter.XXXXXX")"
  awk -v target="$out_name" '!(NF == 2 && $2 == target) { print }' "$tmp_checksums" > "$filtered"
  printf '%s\n' "$entry" >> "$filtered"
  mv "$filtered" "$tmp_checksums"

  printf 'Staged binary: %s\n' "$out_path"
done <<< "$binaries"

mv "$tmp_checksums" "$checksum_file"
