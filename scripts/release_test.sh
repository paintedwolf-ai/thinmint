#!/usr/bin/env bash
# Offline behavioral tests for thinmint release scripts.
# Uses a temporary fake curl on PATH; performs no network calls and uses no real secrets.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPTS="${ROOT}/scripts"
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/thinmint-release-test.XXXXXX")"
trap 'rm -rf "${WORKDIR}"' EXIT

BIN="${WORKDIR}/bin"
STATE="${WORKDIR}/state"
FIX="${WORKDIR}/fixtures"
mkdir -p "${BIN}" "${STATE}/objects" "${STATE}/public" "${FIX}"

cat > "${BIN}/curl" << 'PY'
#!/usr/bin/env python3
import hashlib, json, os, sys
from pathlib import Path
from urllib.parse import urlparse

state = Path(os.environ["FAKE_CURL_STATE"])
log_file = state / "calls.log"
objects = state / "objects"
public = state / "public"

args = sys.argv[1:]
method = "GET"
output = None
write_out = None
data_file = None
prefix = None
url = None
i = 0
while i < len(args):
    a = args[i]
    if a == "--request":
        method = args[i + 1]; i += 2
    elif a == "--output":
        output = args[i + 1]; i += 2
    elif a == "--write-out":
        write_out = args[i + 1]; i += 2
    elif a == "--data-binary":
        val = args[i + 1]; i += 2
        if val.startswith("@"):
            data_file = Path(val[1:])
    elif a == "--data-urlencode":
        val = args[i + 1]; i += 2
        if val.startswith("prefix="):
            prefix = val[len("prefix="):]
    elif a in ("--header", "-H", "--connect-timeout", "--max-time"):
        i += 2
    elif a.startswith("-"):
        i += 1
    else:
        url = a; i += 1

with log_file.open("a", encoding="utf-8") as f:
    f.write(f"{method} {url} prefix={prefix or ''}\n")

parsed = urlparse(url or "")
path = parsed.path

def finish(code: int, body: bytes = b"", exit_rc: int = 0):
    if output == "/dev/null":
        pass
    elif output is not None:
        Path(output).write_bytes(body)
    else:
        sys.stdout.buffer.write(body)
    if write_out == "%{http_code}":
        sys.stdout.write(str(code))
    raise SystemExit(exit_rc)

if parsed.netloc == "api.cloudflare.com":
    marker = "/objects"
    idx = path.index(marker)
    rest = path[idx + len(marker):]
    if method == "GET" and rest == "":
        found = []
        if prefix is not None:
            for p in sorted(objects.rglob("*")):
                if not p.is_file():
                    continue
                key = str(p.relative_to(objects))
                if key.startswith(prefix):
                    etag = hashlib.md5(p.read_bytes()).hexdigest()
                    found.append({"key": key, "etag": etag})
        doc = {"success": True, "result": found}
        finish(200, json.dumps(doc).encode("utf-8"))
    key = rest.lstrip("/")
    target = objects / key
    if method == "PUT":
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data_file.read_bytes())
        finish(200, b"{}")
    if method == "GET":
        if target.is_file():
            finish(200, target.read_bytes())
        finish(404, b"")

if parsed.netloc == "downloads.paintedwolf.dev":
    rel = path.lstrip("/")
    target = public / rel
    if target.is_file():
        finish(200, target.read_bytes())
    finish(404, b"", exit_rc=22)

sys.stderr.write(f"fake curl: unexpected request {method} {url}\n")
raise SystemExit(99)
PY
chmod +x "${BIN}/curl"

export PATH="${BIN}:${PATH}"
export FAKE_CURL_STATE="${STATE}"
export CLOUDFLARE_ACCOUNT_ID="acct-test"
export CLOUDFLARE_API_TOKEN="tok-test"
export R2_BUCKET="bucket-test"

reset_calls() { : > "${STATE}/calls.log"; }
call_count() { wc -l < "${STATE}/calls.log" | tr -d ' '; }
put_count() { grep -c '^PUT ' "${STATE}/calls.log" || true; }

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

# Create deterministic fixture files and SHA256SUMS.
printf 'notices-bytes\n' > "${FIX}/NOTICES"
for t in thinmint-linux-amd64 thinmint-linux-arm64 thinmint-darwin-amd64 thinmint-darwin-arm64; do
  printf 'binary-%s\n' "${t}" > "${FIX}/${t}"
done
(cd "${FIX}" && sha256sum NOTICES thinmint-linux-amd64 thinmint-linux-arm64 thinmint-darwin-amd64 thinmint-darwin-arm64 > SHA256SUMS)

# 1. Missing secret stops before any curl call.
for var in CLOUDFLARE_ACCOUNT_ID CLOUDFLARE_API_TOKEN R2_BUCKET; do
  reset_calls
  if env -u "${var}" "${SCRIPTS}/release-r2-put.sh" --tag v0.1.0 --file "${FIX}/NOTICES" 2>/dev/null; then
    fail "missing ${var} should have failed"
  fi
  [[ "$(call_count)" -eq 0 ]] || fail "missing ${var} made $(call_count) curl calls"
done

# 2. Invalid tags and disallowed file names refused before any curl call.
for bad_tag in v0.1 "v0.1.0/../x" 0.1.0 v0.1.0-rc1; do
  reset_calls
  if "${SCRIPTS}/release-r2-put.sh" --tag "${bad_tag}" --file "${FIX}/NOTICES" 2>/dev/null; then
    fail "bad tag ${bad_tag} should have been refused"
  fi
  [[ "$(call_count)" -eq 0 ]] || fail "bad tag ${bad_tag} made $(call_count) curl calls"
done

printf 'bad\n' > "${FIX}/other.txt"
reset_calls
if "${SCRIPTS}/release-r2-put.sh" --tag v0.1.0 --file "${FIX}/other.txt" 2>/dev/null; then
  fail "disallowed file name should have been refused"
fi
[[ "$(call_count)" -eq 0 ]] || fail "disallowed file name made $(call_count) curl calls"

# 3. First upload works; identical bytes again accepted without PUT; different bytes stop with 65.
reset_calls
"${SCRIPTS}/release-r2-put.sh" --tag v0.1.0 --file "${FIX}/NOTICES" 2>/dev/null
[[ "$(put_count)" -eq 1 ]] || fail "first upload expected 1 PUT, got $(put_count)"
cmp -s "${FIX}/NOTICES" "${STATE}/objects/thinmint/releases/v0.1.0/NOTICES" || fail "uploaded bytes mismatch"

reset_calls
"${SCRIPTS}/release-r2-put.sh" --tag v0.1.0 --file "${FIX}/NOTICES" 2>/dev/null
[[ "$(put_count)" -eq 0 ]] || fail "identical re-upload should perform 0 PUTs, got $(put_count)"

DIFF_DIR="${WORKDIR}/diff"
mkdir -p "${DIFF_DIR}"
printf 'tampered-notices\n' > "${DIFF_DIR}/NOTICES"
reset_calls
rc=0
"${SCRIPTS}/release-r2-put.sh" --tag v0.1.0 --file "${DIFF_DIR}/NOTICES" 2>/dev/null || rc=$?
[[ "${rc}" -eq 65 ]] || fail "different bytes expected exit 65, got ${rc}"
[[ "$(put_count)" -eq 0 ]] || fail "different bytes must not overwrite (got $(put_count) PUTs)"

# 4. Public download verification: exact bytes pass; one wrong byte fails.
PUB="${STATE}/public/thinmint/releases/v0.1.0"
mkdir -p "${PUB}"
cp "${FIX}/NOTICES" "${FIX}/SHA256SUMS" "${FIX}/thinmint-"* "${PUB}/"
"${SCRIPTS}/release-verify-public.sh" --tag v0.1.0 --dir "${FIX}" 2>/dev/null

printf 'binary-thinmint-linux-amd6X\n' > "${PUB}/thinmint-linux-amd64"
if "${SCRIPTS}/release-verify-public.sh" --tag v0.1.0 --dir "${FIX}" 2>/dev/null; then
  fail "one wrong byte in public download should have failed"
fi

# 5. Formula generation: right URL and checksum per platform; swapped checksums detected.
FORMULA="${WORKDIR}/thinmint.rb"
python3 "${SCRIPTS}/release-formula.py" --tag v0.1.0 --sums "${FIX}/SHA256SUMS" --output "${FORMULA}"
if command -v ruby >/dev/null 2>&1; then
  ruby -c "${FORMULA}" >/dev/null
fi

python3 - "${FIX}/SHA256SUMS" "${FORMULA}" << 'PY'
import re, sys
from pathlib import Path

sums = {}
for line in Path(sys.argv[1]).read_text(encoding="utf-8").splitlines():
    d, name = line.split()
    sums[name] = d

def check_formula(text: str):
    pairs = re.findall(r'url "([^"]+)"\s+sha256 "([0-9a-f]{64})"', text)
    assert len(pairs) == 4, f"expected 4 url/sha256 pairs, got {len(pairs)}"
    for url, digest in pairs:
        name = url.rsplit("/", 1)[-1]
        assert url == f"https://downloads.paintedwolf.dev/thinmint/releases/v0.1.0/{name}", f"bad url {url}"
        assert digest == sums[name], f"checksum mismatch for {name}: got {digest}, want {sums[name]}"

content = Path(sys.argv[2]).read_text(encoding="utf-8")
check_formula(content)
assert 'assert_match "module v0.1.0"' in content, "formula test block must check module v0.1.0"

# Control: swapping two platform checksums must be rejected.
d_arm = sums["thinmint-darwin-arm64"]
d_amd = sums["thinmint-darwin-amd64"]
swapped = content.replace(d_arm, "__TMP__").replace(d_amd, d_arm).replace("__TMP__", d_amd)
failed = False
try:
    check_formula(swapped)
except AssertionError:
    failed = True
assert failed, "swapped checksums were not rejected"
PY

# 6. Formula never downgrades, comparing numeric versions (0.10.0 > 0.9.0).
VER_TEST="${WORKDIR}/formula-ver.rb"
python3 "${SCRIPTS}/release-formula.py" --tag v0.2.0 --sums "${FIX}/SHA256SUMS" --output "${VER_TEST}"
python3 "${SCRIPTS}/release-formula.py" --tag v0.1.1 --sums "${FIX}/SHA256SUMS" --existing "${VER_TEST}" --output "${VER_TEST}" 2>/dev/null
grep -q 'version "0.2.0"' "${VER_TEST}" || fail "formula downgraded from 0.2.0 to 0.1.1"

python3 "${SCRIPTS}/release-formula.py" --tag v0.9.0 --sums "${FIX}/SHA256SUMS" --output "${VER_TEST}"
python3 "${SCRIPTS}/release-formula.py" --tag v0.10.0 --sums "${FIX}/SHA256SUMS" --existing "${VER_TEST}" --output "${VER_TEST}"
grep -q 'version "0.10.0"' "${VER_TEST}" || fail "formula did not upgrade from 0.9.0 to 0.10.0"

python3 "${SCRIPTS}/release-formula.py" --tag v0.9.0 --sums "${FIX}/SHA256SUMS" --existing "${VER_TEST}" --output "${VER_TEST}" 2>/dev/null
grep -q 'version "0.10.0"' "${VER_TEST}" || fail "formula downgraded from 0.10.0 to 0.9.0"

# 7. GitHub release step (scripts/release-github.sh) with a fake gh on PATH.
GH_STATE="${WORKDIR}/gh-state"
mkdir -p "${GH_STATE}"
cat > "${BIN}/gh" << 'PY'
#!/usr/bin/env python3
import os, sys
from pathlib import Path

state = Path(os.environ["FAKE_GH_STATE"])
log = state / "gh.log"
args = sys.argv[1:]
with log.open("a", encoding="utf-8") as f:
    f.write(" ".join(args) + "\n")

if os.environ.get("FAKE_GH_FAIL") == "1":
    sys.stderr.write("fake gh: api failure\n")
    raise SystemExit(1)

if args[:2] == ["release", "list"]:
    sys.stdout.write(os.environ.get("FAKE_GH_LIST", ""))
    raise SystemExit(0)
if args[:2] in (["release", "create"], ["release", "upload"], ["release", "edit"]):
    raise SystemExit(0)
sys.stderr.write(f"fake gh: unexpected {args}\n")
raise SystemExit(99)
PY
chmod +x "${BIN}/gh"
export FAKE_GH_STATE="${GH_STATE}"

reset_gh() { : > "${GH_STATE}/gh.log"; }
gh_log() { cat "${GH_STATE}/gh.log"; }

# 7a. No release yet -> create draft + edit --draft=false --latest=true.
reset_gh
FAKE_GH_LIST="" "${SCRIPTS}/release-github.sh" --tag v0.1.0 --repo o/r --dir "${FIX}"
gh_log | grep -q '^release create v0.1.0 .* --draft --verify-tag' || fail "7a: expected draft create"
gh_log | grep -q '^release edit v0.1.0 .* --draft=false --latest=true' || fail "7a: expected publish with --latest=true"

# 7b. Draft left from broken run -> upload --clobber + edit --draft=false --latest=true.
reset_gh
FAKE_GH_LIST=$'v0.1.0\ttrue\n' "${SCRIPTS}/release-github.sh" --tag v0.1.0 --repo o/r --dir "${FIX}"
gh_log | grep -q '^release upload v0.1.0 .* --clobber' || fail "7b: expected upload --clobber"
gh_log | grep -q '^release edit v0.1.0 .* --draft=false --latest=true' || fail "7b: expected publish with --latest=true"
if gh_log | grep -q '^release create '; then fail "7b: must not call create on existing draft"; fi

# 7c. Already published -> only list, no mutating calls.
reset_gh
FAKE_GH_LIST=$'v0.1.0\tfalse\n' "${SCRIPTS}/release-github.sh" --tag v0.1.0 --repo o/r --dir "${FIX}" 2>/dev/null
if gh_log | grep -qE '^release (create|upload|edit) '; then fail "7c: must not mutate already published release"; fi

# 7d. Higher version exists -> --latest=false.
reset_gh
FAKE_GH_LIST=$'v0.2.0\tfalse\n' "${SCRIPTS}/release-github.sh" --tag v0.1.1 --repo o/r --dir "${FIX}"
gh_log | grep -q '^release edit v0.1.1 .* --draft=false --latest=false' || fail "7d: expected --latest=false when v0.2.0 exists"

# 7e. v0.10.0 after v0.9.0 -> --latest=true (numeric version sort).
reset_gh
FAKE_GH_LIST=$'v0.9.0\tfalse\n' "${SCRIPTS}/release-github.sh" --tag v0.10.0 --repo o/r --dir "${FIX}"
gh_log | grep -q '^release edit v0.10.0 .* --draft=false --latest=true' || fail "7e: expected --latest=true for v0.10.0 after v0.9.0"

# 7f. Any gh failure stops immediately.
reset_gh
if FAKE_GH_FAIL=1 "${SCRIPTS}/release-github.sh" --tag v0.1.0 --repo o/r --dir "${FIX}" 2>/dev/null; then
  fail "7f: gh failure should have failed"
fi

# 8. Homebrew tap update (scripts/release-tap.sh) against a local bare repository.
BARE_TAP="${WORKDIR}/tap.git"
SEED_TAP="${WORKDIR}/seed-tap"
git init --bare -q -b main "${BARE_TAP}"
git clone -q "${BARE_TAP}" "${SEED_TAP}"
git -C "${SEED_TAP}" -c user.name="test" -c user.email="test@example.com" commit --allow-empty -q -m "init"
git -C "${SEED_TAP}" push -q origin main

# 8a. First formula added and pushed.
"${SCRIPTS}/release-tap.sh" --tag v0.9.0 --sums "${FIX}/SHA256SUMS" --repo "file://${BARE_TAP}" 2>/dev/null
git --git-dir="${BARE_TAP}" show main:Formula/thinmint.rb | grep -q 'version "0.9.0"' || fail "8a: expected 0.9.0 in bare tap"
C1="$(git --git-dir="${BARE_TAP}" rev-list --count main)"

# 8b. Unchanged retry creates no new commit.
"${SCRIPTS}/release-tap.sh" --tag v0.9.0 --sums "${FIX}/SHA256SUMS" --repo "file://${BARE_TAP}" 2>/dev/null
C2="$(git --git-dir="${BARE_TAP}" rev-list --count main)"
[[ "${C1}" -eq "${C2}" ]] || fail "8b: unchanged retry created commit (${C1} -> ${C2})"

# 8c. v0.10.0 upgrades from v0.9.0.
"${SCRIPTS}/release-tap.sh" --tag v0.10.0 --sums "${FIX}/SHA256SUMS" --repo "file://${BARE_TAP}" 2>/dev/null
git --git-dir="${BARE_TAP}" show main:Formula/thinmint.rb | grep -q 'version "0.10.0"' || fail "8c: expected 0.10.0 in bare tap"
C3="$(git --git-dir="${BARE_TAP}" rev-list --count main)"
[[ "${C3}" -eq $((C2 + 1)) ]] || fail "8c: expected one commit for upgrade (${C2} -> ${C3})"

# 8d. Higher version present (v0.9.0 after v0.10.0) leaves tap untouched.
"${SCRIPTS}/release-tap.sh" --tag v0.9.0 --sums "${FIX}/SHA256SUMS" --repo "file://${BARE_TAP}" 2>/dev/null
git --git-dir="${BARE_TAP}" show main:Formula/thinmint.rb | grep -q 'version "0.10.0"' || fail "8d: tap downgraded to 0.9.0"
C4="$(git --git-dir="${BARE_TAP}" rev-list --count main)"
[[ "${C3}" -eq "${C4}" ]] || fail "8d: higher version present created commit (${C3} -> ${C4})"

# 8e. Existing formula whose version cannot be read fails without overwriting.
BAD_FORMULA="${WORKDIR}/bad-formula.rb"
BAD_OUT="${WORKDIR}/bad-out.rb"
printf 'class Thinmint < Formula\n  # no version line\nend\n' > "${BAD_FORMULA}"
cp "${BAD_FORMULA}" "${BAD_OUT}"
if python3 "${SCRIPTS}/release-formula.py" --tag v0.11.0 --sums "${FIX}/SHA256SUMS" --existing "${BAD_FORMULA}" --output "${BAD_OUT}" 2>/dev/null; then
  fail "8e: unreadable existing formula version should have failed"
fi
cmp -s "${BAD_FORMULA}" "${BAD_OUT}" || fail "8e: unreadable existing formula was overwritten"

echo "release_test.sh: all checks passed"
