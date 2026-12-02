#!/usr/bin/env bash
# Install and run the pinned GoReleaser binary on the Ubuntu CI runner.
set -euo pipefail

version=v2.20.3
archive=goreleaser_Linux_x86_64.tar.gz
sha256=a36d5d7d07a5e538e052cef2a9f93f1cd4af493cf5a3712b9177c1ebe360f0e7
work_dir="$(mktemp -d "${RUNNER_TEMP:?}/goreleaser.XXXXXX")"
trap 'rm -rf -- "$work_dir"' EXIT

curl -fsSL --retry 3 "https://github.com/goreleaser/goreleaser/releases/download/$version/$archive" \
  -o "$work_dir/$archive"
printf '%s  %s\n' "$sha256" "$work_dir/$archive" | sha256sum --check --strict
tar -xzf "$work_dir/$archive" -C "$work_dir" goreleaser
"$work_dir/goreleaser" "$@"
