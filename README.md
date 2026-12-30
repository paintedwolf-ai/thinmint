# thinmint

A small, fast, read-only static linter for tests in **Python, Go, JavaScript, TypeScript/TSX, and Rust**. It judges **one file at a time** — its text, its file-local imports, and the project's test runner settings — without executing, building, or installing the scanned project.

## Install

1. **Download a release binary** from GitHub Releases and verify its checksum:

```sh
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
BASE="https://github.com/paintedwolf-ai/thinmint/releases/latest/download"
curl -fsSLO "${BASE}/thinmint-${OS}-${ARCH}" &&
curl -fsSLO "${BASE}/SHA256SUMS" &&
grep " thinmint-${OS}-${ARCH}$" SHA256SUMS |
  if command -v shasum >/dev/null; then shasum -a 256 -c -; else sha256sum -c -; fi &&
chmod +x "thinmint-${OS}-${ARCH}" &&
mv "thinmint-${OS}-${ARCH}" thinmint
```

Move `thinmint` into a folder on your `PATH`.

2. **Install with Go** (requires **Go 1.26.12** or newer):

```sh
go install github.com/paintedwolf-ai/thinmint@latest
```

3. **Build from a checkout** (requires **Go 1.26.12** or newer):

```sh
git clone https://github.com/paintedwolf-ai/thinmint.git
cd thinmint
go build -o thinmint .
```

Go is needed only for the last two options. macOS files are not notarized yet; use `curl` or `go install`.

## Rules

| Rule | Languages | Reports |
| --- | --- | --- |
| **T405** (`True constant`) | Python, Go, JS/TS/TSX, Rust | A check that cannot fail. |
| **T409** (`Check after expected error`) | Python only | A check placed after the line that raises the expected error, so it never runs when the test passes. |
| **T410** (`Check only runs on error`) | Python, Go, JS/TS/TSX, Rust | A check that only runs inside an error handler, so the test checks nothing when no error occurs. |
| **T411** (`Discarded check`) | Python, Go, JS/TS/TSX, Rust | A check whose value is thrown away instead of asserted or used. |

See [docs/analysis.md](docs/analysis.md#rule-forms-and-quiet-cases) for the exact forms and quiet cases for each rule.

### T405 — True constant

A length is never negative, so `len(items) >= 0` always passes even when `items` is empty.

Wrong (Python):

```python
def test_items():
    items = get_items()
    assert len(items) >= 0
```

Corrected:

```python
def test_items():
    items = get_items()
    assert len(items) > 0
```

### T409 — Check after expected error

Once `parse("bad")` raises `ValueError`, Python exits the `with` block immediately, so the assertion on the next line never runs in a passing test.

Wrong (Python):

```python
import pytest

def test_parse_error():
    with pytest.raises(ValueError) as exc:
        parse("bad")
        assert "bad" in str(exc.value)
```

Corrected:

```python
import pytest

def test_parse_error():
    with pytest.raises(ValueError) as exc:
        parse("bad")
    assert "bad" in str(exc.value)
```

### T410 — Check only runs on error

If the call succeeds without raising or returning an error, the handler never runs and the test passes without checking anything.

Wrong (Python):

```python
def test_load():
    try:
        load("missing")
    except FileNotFoundError as exc:
        assert "missing" in str(exc)
```

Corrected:

```python
import pytest

def test_load():
    with pytest.raises(FileNotFoundError) as exc:
        load("missing")
    assert "missing" in str(exc.value)
```

Wrong (Go):

```go
package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOpen(t *testing.T) {
	err := openFile("missing")
	if err != nil {
		assert.Equal(t, "missing", err.Error())
	}
}
```

Corrected:

```go
package sample

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOpen(t *testing.T) {
	err := openFile("missing")
	assert.ErrorContains(t, err, "missing")
}
```

Wrong (JavaScript):

```js
const assert = require("node:assert");

test("rejects bad input", () => {
  try {
    parse("bad");
  } catch (err) {
    assert.match(err.message, /bad/);
  }
});
```

Corrected:

```js
const assert = require("node:assert");

test("rejects bad input", () => {
  assert.throws(() => parse("bad"), /bad/);
});
```

### T411 — Discarded check

The comparison or `expect(...)` call computes a result that is immediately thrown away, so the test never fails.

Wrong (Python):

```python
def test_length():
    items = get_items()
    len(items) > 0
```

Corrected:

```python
def test_length():
    items = get_items()
    assert len(items) > 0
```

Wrong (JavaScript):

```js
import { expect, it } from "vitest";

it("matches", () => {
  expect(compute());
});
```

Corrected:

```js
import { expect, it } from "vitest";

it("matches", () => {
  expect(compute()).toBe(42);
});
```

## Usage

```sh
thinmint scan [--changed REV] [--acknowledged PATH] [--gate] [--format text|json] [--workers N] [--root DIR] [paths...]
thinmint scan --changed origin/main --gate
thinmint version
```

Example printed finding:

```text
tests/test_example.py:4:5: T405 [new] assert "ok", repr(x)
  the text literal is checked directly before a non-literal message argument
scanned=1 checks=1 findings=1 unread=0
```

- `--changed REV`: judges only files changed since `REV`. Old findings do not fail the build. After changing your test runner's settings, run a full scan.
- `--acknowledged PATH`: path to a YAML or JSON acknowledgement file, relative to `--root`. On `--changed`, it is read from the base commit so a pull request cannot accept its own findings.
- `--exclude PATTERN`: exclude files matching `PATTERN` relative to `--root` (supports `**`; repeatable). Invalid patterns exit `2`.
- `--disable RULE`: disable a rule ID (repeatable). Unknown rule IDs exit `2`.
- `--gate`: fails the command using the exit codes below.
- `--format FORMAT`: output format: `text` (default), `json`, or `github` (workflow `::error`/`::warning` annotations plus full text lines so nothing is lost if GitHub caps annotations at 10 errors and 10 warnings per step). Pass `--root .` from the repository root so annotation paths match repository paths.
- `--workers N`: number of parser workers (`1–6`, or `0` for automatic).
- `thinmint help`, `--help`, `-h`, `scan --help`: print usage to stdout and exit `0`; `--version` behaves like `version`.

Exit codes with `--gate`:

| Exit code | Meaning |
| --- | --- |
| `0` | No new findings (partial syntax errors may still be reported). |
| `1` | One or more new findings. |
| `2` | A file could not be read or judged, a folder scan found no test files, or Git returned an error. |

Exit `2` takes precedence over `1`.

A full scan that walks at least one folder and finds no test files exits `2` with `--gate`, even if exclusions removed every test. If another target supplies a file to check, an empty folder gets a warning only. Naming only excluded files or unsupported file types does not trigger the empty scan error.

`--root` must be an existing folder or a link to one. An invalid root exits `2` even without `--gate`. Paths are relative to that root unless absolute. Named folders and files must be inside it. A broken link named directly is a read error.

With `--changed`, the absence of changed tests alone does not fail the gate. If both versions of a file lack a syntax tree, the notice alone does not fail the gate. A read error still fails it.

## Allow a test

To allow a finding in place, add a real comment (`#` in Python, `//` in Go, JS/TS/TSX, and Rust) with one or more comma-separated rule IDs and a reason:

```python
# thinmint: allow T410 the server may accept both
def test_upload():
    try:
        upload("bad")
    except ValueError as exc:
        assert "bad" in str(exc)
```

Place the comment directly above a test (or its decorators/attributes), at the end of the test's first line, directly above a check, or at the end of the check's line. Allowed findings remain in the output with status `allowed` and do not fail `--gate`. An unknown rule ID or an allow comment that covers no finding emits a notice without failing.

## GitHub Actions workflow

The example pins a fixed version so a new rule cannot unexpectedly fail an existing build, and downloads the prebuilt binary without requiring Go. Run `thinmint scan --gate` once to confirm that thinmint finds your tests. The pull request check below can pass when no tests changed.

```yaml
name: thinmint
on: [pull_request]
permissions:
  contents: read
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: Download thinmint
        env:
          VERSION: v0.1.0
        run: |
          set -euo pipefail
          base="https://github.com/paintedwolf-ai/thinmint/releases/download/${VERSION}"
          curl -fsSL "${base}/thinmint-linux-amd64" -o "$RUNNER_TEMP/thinmint-linux-amd64"
          curl -fsSL "${base}/SHA256SUMS" -o "$RUNNER_TEMP/SHA256SUMS"
          (cd "$RUNNER_TEMP" && grep ' thinmint-linux-amd64$' SHA256SUMS | sha256sum -c -)
          install -D -m 0755 "$RUNNER_TEMP/thinmint-linux-amd64" "$RUNNER_TEMP/bin/thinmint"
          echo "$RUNNER_TEMP/bin" >> "$GITHUB_PATH"
      - run: thinmint scan --changed "${{ github.event.pull_request.base.sha }}" --gate --format github --root .
```

## When you get a finding

You have two choices:

1. **Correct the test** so the check can fail when the behavior under test is broken (see the examples above).
2. **Accept the finding** with an explicit acknowledgement file passed via `--acknowledged PATH`:

```yaml
acknowledged:
  - rule: T405
    path: tests/test_example.py
    text: 'assert "ok", repr(x)'
```

Each entry accepts **one** matching finding. If the same check appears twice, list two entries. On `--changed`, thinmint reads the acknowledgement file from the **base commit**, not the working tree, so a pull request cannot accept its own new findings.

## What thinmint does not see

- thinmint reads one file at a time. It does not follow calls or helpers in other files.
- Go `if cond { t.Fatal(...) }` guards count as checks, and `T405` checks unshadowed `len` non-negative comparisons in their condition, but other conditions are not checked.
- Directory and `--changed` scans only check files your test runner collects. A supported file named directly is checked unless excluded, and duplicate paths are checked once.
- thinmint reads pytest settings in the scanned root folder only. Settings in a subfolder, and `python_files` set through `addopts` or the command line, are not read; files with other names are then skipped without a notice. For a subfolder with its own settings, run `thinmint scan --root services/api`; for `python_files` set through `addopts` or the command line, name the files directly.

## Unread reporting

- Files that could not be read, files that could not be judged completely, and files with syntax errors.
- Test files where thinmint did not recognize a check library (`no check recognized in this file`).

## Develop

Run all verification steps from a checkout:

```sh
./task verify
```

Individual steps:

```sh
./task fmt:check
./task vet
./task build
./task test
./task test:race
sh test/task.sh
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for commit sign-off and shared runner usage.
