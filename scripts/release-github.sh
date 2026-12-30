#!/usr/bin/env bash
# Create (or resume) a thinmint GitHub release as draft, attach files, and
# publish it. Never marks an older release as Latest.
set -euo pipefail

TAG=""
REPO=""
DIR=""

usage() {
  echo "Usage: release-github.sh --tag vX.Y.Z --repo OWNER/REPO --dir PATH" >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --tag) TAG="${2:-}"; shift 2 ;;
    --repo) REPO="${2:-}"; shift 2 ;;
    --dir) DIR="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "error: unknown argument: $1" >&2; usage ;;
  esac
done

[[ -n "${TAG}" && -n "${REPO}" && -n "${DIR}" ]] || usage
[[ "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
  echo "error: tag must match vX.Y.Z (got: ${TAG})" >&2
  exit 2
}

FILES=(NOTICES SHA256SUMS thinmint-darwin-amd64 thinmint-darwin-arm64 thinmint-linux-amd64 thinmint-linux-arm64)
for f in "${FILES[@]}"; do
  [[ -f "${DIR}/${f}" ]] || { echo "error: missing release file ${DIR}/${f}" >&2; exit 1; }
done

# Single list call avoids confusing an API/auth failure with a missing release.
all_releases="$(gh release list --repo "${REPO}" --exclude-pre-releases --limit 100 --json tagName,isDraft \
  --jq '.[] | "\(.tagName)\t\(.isDraft)"')"

state="missing"
published_tags="${TAG}"
while IFS=$'\t' read -r rtag is_draft; do
  [[ -n "${rtag}" ]] || continue
  if [[ "${rtag}" == "${TAG}" ]]; then
    if [[ "${is_draft}" == "true" ]]; then
      state="draft"
    else
      state="published"
    fi
  fi
  if [[ "${is_draft}" != "true" && "${rtag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    published_tags="${published_tags}"$'\n'"${rtag}"
  fi
done <<< "${all_releases}"

if [[ "${state}" == "published" ]]; then
  echo "release-github: ${TAG} is already published" >&2
  exit 0
fi

highest="$(printf '%s\n' "${published_tags}" | sort -u | sort -V | tail -n 1)"
latest_flag="--latest=false"
if [[ "${highest}" == "${TAG}" ]]; then
  latest_flag="--latest=true"
fi

cd "${DIR}"
if [[ "${state}" == "draft" ]]; then
  gh release upload "${TAG}" --repo "${REPO}" --clobber "${FILES[@]}"
  gh release edit "${TAG}" --repo "${REPO}" --draft=false "${latest_flag}"
else
  gh release create "${TAG}" --repo "${REPO}" --draft --verify-tag \
    --title "${TAG}" \
    --notes "Verify downloads with sha256sum -c SHA256SUMS." \
    "${FILES[@]}"
  gh release edit "${TAG}" --repo "${REPO}" --draft=false "${latest_flag}"
fi
