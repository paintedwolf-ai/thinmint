#!/usr/bin/env bash
# Upload a single thinmint release artifact to R2 once, refusing overwrites.
# Builds the object key strictly from --tag and basename(--file); no free key,
# no overwrite, no delete.
set -euo pipefail

TAG=""
FILE=""
CONTENT_TYPE="application/octet-stream"
CACHE_CONTROL="public, max-age=31536000, immutable"

usage() {
  echo "Usage: release-r2-put.sh --tag vX.Y.Z --file PATH [--content-type TYPE]" >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --tag) TAG="${2:-}"; shift 2 ;;
    --file) FILE="${2:-}"; shift 2 ;;
    --content-type) CONTENT_TYPE="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "error: unknown argument: $1" >&2; usage ;;
  esac
done

[[ -n "${TAG}" && -n "${FILE}" ]] || usage
[[ "${TAG}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
  echo "error: tag must match vX.Y.Z (got: ${TAG})" >&2
  exit 2
}
[[ -f "${FILE}" && ! -L "${FILE}" ]] || {
  echo "error: release file not found or is a symlink: ${FILE}" >&2
  exit 1
}

NAME="$(basename -- "${FILE}")"
case "${NAME}" in
  NOTICES|SHA256SUMS|thinmint-linux-amd64|thinmint-linux-arm64|thinmint-darwin-amd64|thinmint-darwin-arm64) ;;
  *)
    echo "error: file name is not an allowed thinmint release asset: ${NAME}" >&2
    exit 2
    ;;
esac

KEY="thinmint/releases/${TAG}/${NAME}"
case "${KEY}" in
  thinmint/releases/v*/*) ;;
  *) echo "error: refusing key outside thinmint/releases/: ${KEY}" >&2; exit 2 ;;
esac
[[ "${KEY}" != *..* && "${KEY}" != *//* ]] || {
  echo "error: refusing non-normalized key: ${KEY}" >&2
  exit 2
}

: "${CLOUDFLARE_ACCOUNT_ID:?missing CLOUDFLARE_ACCOUNT_ID}"
: "${CLOUDFLARE_API_TOKEN:?missing CLOUDFLARE_API_TOKEN}"
: "${R2_BUCKET:?missing R2_BUCKET}"

API_BASE="https://api.cloudflare.com/client/v4/accounts/${CLOUDFLARE_ACCOUNT_ID}/r2/buckets/${R2_BUCKET}/objects"

file_md5() {
  python3 -c 'import hashlib, sys; print(hashlib.md5(open(sys.argv[1], "rb").read()).hexdigest())' "$1"
}

object_stat() {
  curl --silent --show-error --fail --connect-timeout 10 --max-time 30 --get \
    --data-urlencode "prefix=${KEY}" \
    --data-urlencode "per_page=20" \
    -H "Authorization: Bearer ${CLOUDFLARE_API_TOKEN}" \
    "${API_BASE}" \
    | python3 -c '
import json, sys
key = sys.argv[1]
doc = json.load(sys.stdin)
if not doc.get("success"):
    sys.stderr.write("error: R2 list failed: %s\n" % json.dumps(doc.get("errors")))
    raise SystemExit(1)
result = doc.get("result") or []
if isinstance(result, dict):
    result = result.get("objects") or result.get("keys") or []
for obj in result:
    if isinstance(obj, dict) and obj.get("key") == key:
        json.dump(obj, sys.stdout)
        break
' "${KEY}"
}

extract_etag() {
  python3 -c 'import json, sys
raw = sys.stdin.read().strip()
if not raw:
    raise SystemExit(0)
obj = json.loads(raw)
print(str(obj.get("etag") or "").strip().strip("\""))
'
}

LOCAL_MD5="$(file_md5 "${FILE}")"

existing_stat="$(object_stat)"
if [[ -n "${existing_stat}" ]]; then
  existing_etag="$(printf '%s' "${existing_stat}" | extract_etag)"
  if [[ "${existing_etag}" == "${LOCAL_MD5}" ]]; then
    echo "release-r2-put: ${KEY} already contains identical bytes — ok" >&2
    exit 0
  fi
  echo "error: immutable R2 object ${KEY} already exists with different bytes" >&2
  exit 65
fi

# Upload via R2 REST PUT. Callers are serialized per release environment.
put_status="$(curl --silent --show-error --connect-timeout 10 --max-time 120 \
  --request PUT --output /dev/null --write-out '%{http_code}' \
  -H "Authorization: Bearer ${CLOUDFLARE_API_TOKEN}" \
  -H "Content-Type: ${CONTENT_TYPE}" \
  -H "Cache-Control: ${CACHE_CONTROL}" \
  --data-binary "@${FILE}" \
  "${API_BASE}/${KEY}")" || {
  echo "error: transport failure uploading ${KEY}" >&2
  exit 1
}
case "${put_status}" in
  200|201) ;;
  *)
    echo "error: R2 returned HTTP ${put_status} uploading ${KEY}" >&2
    exit 1
    ;;
esac

verify_etag=""
for _ in $(seq 1 30); do
  verify_stat="$(object_stat)"
  verify_etag="$(printf '%s' "${verify_stat}" | extract_etag)"
  [[ "${verify_etag}" == "${LOCAL_MD5}" ]] && break
  sleep 1
done
[[ "${verify_etag}" == "${LOCAL_MD5}" ]] || {
  echo "error: R2 list did not show ${KEY} with matching bytes after upload" >&2
  exit 1
}

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/release-r2-put.XXXXXX")"
trap 'rm -rf "${WORKDIR}"' EXIT
EXISTING="${WORKDIR}/existing"
get_status="$(curl --silent --show-error --connect-timeout 10 --max-time 60 \
  --output "${EXISTING}" --write-out '%{http_code}' \
  -H "Authorization: Bearer ${CLOUDFLARE_API_TOKEN}" \
  "${API_BASE}/${KEY}")" || {
  echo "error: transport failure verifying ${KEY}" >&2
  exit 1
}
case "${get_status}" in
  200)
    cmp -s "${FILE}" "${EXISTING}" || {
      echo "error: immutable R2 object ${KEY} differs immediately after upload" >&2
      exit 1
    }
    ;;
  404)
    # The listing binds the checksum while GET may still return a cached miss.
    ;;
  *)
    echo "error: R2 returned HTTP ${get_status} verifying ${KEY}" >&2
    exit 1
    ;;
esac
echo "release-r2-put: created and verified ${KEY}" >&2
