#!/usr/bin/env bash
set -euo pipefail

repo_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
out_dir="${GO_TASKS_OUTPUT:-go-tasks}"
mkdir -p "${out_dir}"
out_dir="$(cd "${out_dir}" && pwd)"

cd "${repo_dir}"

shopt -s nullglob
commands=(cmd/*)
built=0
for cmd_dir in "${commands[@]}"; do
  if [[ ! -d "${cmd_dir}" ]]; then
    continue
  fi
  name="$(basename "${cmd_dir}")"
  echo "Building ${name}..."
  CGO_ENABLED=0 GOTOOLCHAIN=local go build -buildvcs=false -trimpath -o "${out_dir}/${name}" "./${cmd_dir}"
  built=1
done

if [[ "${built}" -eq 0 ]]; then
  echo "No Go commands found under cmd/" >&2
  exit 1
fi
