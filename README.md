# thinmint

A small, fast, read-only static linter for tests in **Python, Go, JavaScript, TypeScript/TSX, and Rust**. It judges **one file at a time** — its text, its file-local imports, and the project's test runner settings — without executing, building, or installing the scanned project.

## Install

Requires **Go 1.26.12** or newer.

Build from a checkout:

```sh
git clone https://github.com/paintedwolf-ai/thinmint.git
cd thinmint
go build -o thinmint .
```

Or install into your Go bin directory:

```sh
go install github.com/paintedwolf-ai/thinmint@latest
```

## Rules

| Rule | Languages | Reports |
| --- | --- | --- |
| **T405** (`True constant`) | Python, Go, JS/TS/TSX, Rust | A check that passes even when the behavior under test is wrong. |
| **T409** (`Check after expected error`) | Python only | A trailing check inside an expected-error block that reads the caught error name before the block exits. |
| **T410** (`Check only runs on error`) | Python, Go, JS/TS/TSX, Rust | A check that only runs inside an error handler, so the test checks nothing when no error occurs. |
| **T411** (`Discarded check`) | Python, Go, JS/TS/TSX, Rust | A check whose value is thrown away instead of asserted or used. |

See [docs/analysis.md](docs/analysis.md#rule-forms-and-quiet-cases) for the exact forms and quiet cases for each rule.

### T405 — True constant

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

- `--changed REV`: compares base commit `REV` against the working tree across all runner-collected test files by blob OID (no `git diff`, no textconv/filters, isolated Git config/env). Old vs new is decided by **multiset counts** of `(rule, normalized check text)` across all changed files together, preferring same `(path, function)` first. Only changed files are judged. After a change to the test runner's settings, run a full scan.
- `--acknowledged PATH`: explicit YAML/JSON file with `acknowledged: [{rule, path, text}]`, resolved relative to `--root` in both full and `--changed` scans. On `--changed`, it is read from the base commit so a PR cannot accept its own findings.
- `--gate`: exits `0` when clean, `1` on any new finding, `2` on any unreadable file, file without a syntax tree (parse/work limit or recovered scanner panic), undecided check or evaluation limit (`not judged: ...`), or Git error. On `--changed`, if the base revision also had no tree (or was also not judged), only the notice is reported and exit stays `0`. Partial parse losses are reported in output and do **not** fail the build.
- `--workers N`: parser workers (`1–6`, `0` for automatic).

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

- No cross-file call following, value flow, or helper resolution. Mistakes inside custom helper modules are not reported.
- Go `if cond { t.Fatal(...) }` guards make a file count as read; `T405` checks unshadowed `len` non-negative comparisons in their condition and does not judge other conditions.
- Only files collected by each test runner's documented rules and settings are read, judged, and reported as unread during directory and `--changed` scans. A file named directly on the CLI is judged even if the runner would not collect it, and duplicate paths to the same file are judged once. Unrecognized runner configurations (such as Mocha without readable patterns) are noted in output.

## Unread reporting

- Files that could not be read, files without a syntax tree (`not judged: parse error: ...`), files with undecided checks or evaluation limits (`not judged: ...`), or files with partial syntax errors.
- Runner-collected test files where no check library was recognized (`no check recognized in this file`).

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
./task test -- ./internal/core -run TestGateReturnsAllMatchesAndComparesAbove32
./task test:race
sh test/task.sh
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for commit sign-off, structural budgets, and shared runner usage.
