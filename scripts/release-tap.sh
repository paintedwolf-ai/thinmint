#!/usr/bin/env bash
# Update Formula/thinmint.rb in the Homebrew tap repository and push if changed.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
TAG=""
SUMS=""
REPO_URL=""

usage() {
  echo "Usage: release-tap.sh --tag vX.Y.Z --sums PATH --repo URL" >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --tag) TAG="${2:-}"; shift 2 ;;
    --sums) SUMS="${2:-}"; shift 2 ;;
    --repo) REPO_URL="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "error: unknown argument: $1" >&2; usage ;;
  esac
done

[[ -n "${TAG}" && -n "${SUMS}" && -n "${REPO_URL}" ]] || usage
[[ "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
  echo "error: tag must match vX.Y.Z (got: ${TAG})" >&2
  exit 2
}
[[ -f "${SUMS}" ]] || { echo "error: missing SHA256SUMS: ${SUMS}" >&2; exit 1; }

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/release-tap.XXXXXX")"
trap 'rm -rf "${WORKDIR}"' EXIT
TAP_DIR="${WORKDIR}/tap"

git clone "${REPO_URL}" "${TAP_DIR}"
mkdir -p "${TAP_DIR}/Formula"
python3 "${SCRIPT_DIR}/release-formula.py" \
  --tag "${TAG}" \
  --sums "${SUMS}" \
  --existing "${TAP_DIR}/Formula/thinmint.rb" \
  --output "${TAP_DIR}/Formula/thinmint.rb"

if [[ ! -f "${TAP_DIR}/Formula/thinmint.rb" ]]; then
  echo "release-tap: no formula written" >&2
  exit 0
fi
if command -v ruby >/dev/null 2>&1; then
  ruby -c "${TAP_DIR}/Formula/thinmint.rb"
fi

cd "${TAP_DIR}"
if git diff --quiet && [ -z "$(git ls-files --others --exclude-standard)" ]; then
  echo "release-tap: Formula/thinmint.rb already up to date" >&2
  exit 0
fi
git config user.name "github-actions[bot]"
git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
git add Formula/thinmint.rb
git commit -m "Update thinmint to ${TAG}"
git push origin HEAD:main
