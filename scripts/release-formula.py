#!/usr/bin/env python3
"""Generate Formula/thinmint.rb from a release tag and SHA256SUMS."""
import argparse
import re
import sys
from pathlib import Path

TAG_RE = re.compile(r"^v([0-9]+\.[0-9]+\.[0-9]+)$")
SHA_RE = re.compile(r"^[0-9a-f]{64}$")
TARGETS = (
    "thinmint-darwin-arm64",
    "thinmint-darwin-amd64",
    "thinmint-linux-arm64",
    "thinmint-linux-amd64",
)


def parse_sums(path: Path) -> dict[str, str]:
    sums: dict[str, str] = {}
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) != 2:
            raise SystemExit(f"error: malformed SHA256SUMS line: {raw!r}")
        digest, name = parts
        if not SHA_RE.match(digest):
            raise SystemExit(f"error: invalid sha256 for {name}: {digest!r}")
        if name in sums:
            raise SystemExit(f"error: duplicate SHA256SUMS entry: {name}")
        sums[name] = digest
    missing = [t for t in TARGETS if t not in sums]
    if missing:
        raise SystemExit(f"error: missing checksums for: {', '.join(missing)}")
    return sums


def render_formula(tag: str, version: str, sums: dict[str, str]) -> str:
    base = f"https://downloads.paintedwolf.dev/thinmint/releases/{tag}"
    return f'''class Thinmint < Formula
  desc "Read-only static linter for weak tests"
  homepage "https://github.com/paintedwolf-ai/thinmint"
  version "{version}"
  license "Apache-2.0"

  on_macos do
    if Hardware::CPU.arm?
      url "{base}/thinmint-darwin-arm64"
      sha256 "{sums["thinmint-darwin-arm64"]}"
    else
      url "{base}/thinmint-darwin-amd64"
      sha256 "{sums["thinmint-darwin-amd64"]}"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "{base}/thinmint-linux-arm64"
      sha256 "{sums["thinmint-linux-arm64"]}"
    else
      url "{base}/thinmint-linux-amd64"
      sha256 "{sums["thinmint-linux-amd64"]}"
    end
  end

  def install
    binary = Dir["thinmint-*"].first
    bin.install binary => "thinmint"
  end

  test do
    assert_match "thinmint", shell_output("#{{bin}}/thinmint version")
  end
end
'''


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--tag", required=True)
    ap.add_argument("--sums", required=True)
    ap.add_argument("--output", required=True)
    args = ap.parse_args()
    m = TAG_RE.match(args.tag)
    if not m:
        raise SystemExit(f"error: tag must match vX.Y.Z (got: {args.tag})")
    sums = parse_sums(Path(args.sums))
    content = render_formula(args.tag, m.group(1), sums)
    Path(args.output).write_text(content, encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
