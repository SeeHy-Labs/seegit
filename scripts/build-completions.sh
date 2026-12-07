#!/usr/bin/env bash
# Generate bash, zsh, and fish shell completion scripts for `seegit`.
set -euo pipefail

script_dir="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(CDPATH= cd -- "${script_dir}/.." && pwd)"

if [ "$#" -gt 1 ]; then
  printf 'usage: %s [OUT_DIR]\n' "$0" >&2
  exit 1
fi

if [ "$#" -eq 1 ] && [ -n "$1" ]; then
  case "$1" in
    /*) out_dir="$1" ;;
    *) out_dir="${PWD}/$1" ;;
  esac
else
  out_dir="${repo_root}/.cache/completions"
fi

cd "$repo_root"

tmp_dir="$(mktemp -d)"
trap 'rm -rf -- "$tmp_dir"' EXIT

bin_path="${tmp_dir}/seegit"
GOOS="" GOARCH="" go build -mod=readonly -o "$bin_path" ./cmd/seegit

mkdir -p "$out_dir"
"$bin_path" completion bash > "${out_dir}/seegit.bash"
"$bin_path" completion zsh > "${out_dir}/_seegit"
"$bin_path" completion fish > "${out_dir}/seegit.fish"

for file in seegit.bash _seegit seegit.fish; do
  if [ ! -s "${out_dir}/${file}" ]; then
    printf 'error: generated completion file is empty: %s\n' "${out_dir}/${file}" >&2
    exit 1
  fi
done

printf 'Generated shell completions in %s\n' "$out_dir"
