#!/usr/bin/env bash
set -euo pipefail

GIT_USER_EMAIL="${GIT_USER_EMAIL:-cf-buildpacks-eng@pivotal.io}"
GIT_USER_NAME="${GIT_USER_NAME:-CF Buildpacks Team CI Server}"

# Seed merged-builds-metadata from the builds git resource (including .git/).
# merged-builds-metadata is an output dir, so we need .git/ for commits and
# for the subsequent `put: builds` step to push.
rsync -a builds/ merged-builds-metadata/

pushd merged-builds-metadata >/dev/null
git config user.email "${GIT_USER_EMAIL}"
git config user.name  "${GIT_USER_NAME}"
popd >/dev/null

for stack_dir in *-builds-metadata; do
  # Guard against the glob expanding to its literal string when no dirs match.
  [[ -d "${stack_dir}" ]] || continue
  [[ "${stack_dir}" == "merged-builds-metadata" ]] && continue
  [[ -d "${stack_dir}/binary-builds-new" ]] || continue

  # Each stack dir is seeded with the full builds/ checkout by build-binary/build.sh
  # before it writes its own JSON, so it also carries stale copies of every other
  # file. Copy only files whose content differs from builds/ — i.e. the JSON this
  # stack actually wrote — so new versions and rebuilds of an existing version
  # are both recorded, while stale seed copies never overwrite another stack's
  # fresh JSON. Content is compared (not size+mtime) because a rebuilt JSON often
  # has the same size as the one it replaces.
  count=0
  while IFS= read -r -d '' src; do
    rel="${src#"${stack_dir}/"}"
    if cmp -s "${src}" "builds/${rel}"; then
      [[ "${DEBUG:-}" == "true" ]] && echo "[merge]   unchanged: ${rel}"
      continue
    fi
    if [[ -e "builds/${rel}" ]]; then reason="updated"; else reason="new"; fi
    echo "[merge]   ${reason}: ${rel}"
    mkdir -p "merged-builds-metadata/$(dirname "${rel}")"
    cp -p "${src}" "merged-builds-metadata/${rel}"
    count=$((count + 1))
  done < <(find "${stack_dir}/binary-builds-new" -type f -name '*.json' -print0)

  echo "[merge] Copied ${count} new or rebuilt JSON file(s) from ${stack_dir}"
done

pushd merged-builds-metadata >/dev/null

# binary-builds-new/ may not exist if no stack dirs had any JSON files.
[[ -d binary-builds-new ]] || { echo "[merge] No binary-builds-new/ directory — nothing to commit"; exit 0; }

git add binary-builds-new/

if git diff --cached --quiet; then
  echo "[merge] No changes staged — builds repo already up to date"
else
  FILES=$(git diff --cached --name-only | tr '\n' ' ')
  git commit -m "Merge builds metadata: ${FILES}"
  echo "[merge] Committed merged builds metadata"
fi
popd >/dev/null
