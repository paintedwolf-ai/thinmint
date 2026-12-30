#!/usr/bin/env bash
# Download every file of a thinmint release from downloads.paintedwolf.dev and
# verify each byte against the local release directory and SHA256SUMS.
set -euo pipefail

TAG=""
DIR=""

usage() {
  echo "Usage: release-verify-public.sh --tag vX.Y.Z --dir PATH" >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --tag) TAG="${2:-}"; shift 2 ;;
    --dir) DIR="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "error: unknown argument: $1" >&2; usage ;;
  esac
done

[[ -n "${TAG}" && -n "${DIR}" ]] || usage
[[ "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
  echo "error: tag must match vX.Y.Z (got: ${TAG})" >&2
  exit 2
}
[[ -f "${DIR}/SHA256SUMS" ]] || {
  echo "error: missing ${DIR}/SHA256SUMS" >&2
  exit 1
}

BASE_URL="https://downloads.paintedwolf.dev/thinmint/releases/${TAG}"
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/release-verify.XXXXXX")"
trap 'rm -rf "${WORKDIR}"' EXIT

download_one() {
  local name="$1"
  curl --silent --show-error --fail --location --connect-timeout 10 --max-time 120 \
    --output "${WORKDIR}/${name}" "${BASE_URL}/${name}" || {
    echo "error: failed to download ${BASE_URL}/${name}" >&2
    exit 1
  }
}

download_one "SHA256SUMS"
cmp -s "${DIR}/SHA256SUMS" "${WORKDIR}/SHA256SUMS" || {
  echo "error: public SHA256SUMS differs from local SHA256SUMS" >&2
  exit 1
}

while read -r _ name; do
  [[ -n "${name}" ]] || continue
  download_one "${name}"
  cmp -s "${DIR}/${name}" "${WORKDIR}/${name}" || {
    echo "error: public ${name} differs from local ${name}" >&2
    exit 1
  }
done < "${DIR}/SHA256SUMS"

(cd "${WORKDIR}" && sha256sum -c SHA256SUMS) || {
  echo "error: public checksum verification failed" >&2
  exit 1
}
echo "release-verify-public: verified ${BASE_URL}/" >&2
