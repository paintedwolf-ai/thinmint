# thinmint

A small, fast, read-only static linter for tests in **Python, Go, JavaScript, TypeScript/TSX, and Rust**. It judges **one file at a time** — its text, its file-local imports, and the project's test runner settings — without executing, building, or installing the scanned project.

## Rules

| Rule | Languages | Reports |
| --- | --- | --- |
| **T405** (`True constant`) | Python, Go, JS/TS/TSX, Rust | A check whose own expression passes even when the behavior under test is wrong (for a conditional expression such as `a == b if c else 4`, it always passes on the branch where the constant stands) in one of these forms: (1) a truthy constant arm of a conditional not written as `True`/`true` (e.g. `assert (x if cond else 4)`), (2) a truthy constant after a non-constant in `or`/`\|\|` (e.g. `assert compute() or "ok"`), (3) a non-empty tuple or list literal (and empty `[]` in JS/TS/TSX; e.g. `assert [a, b]`), (4) a lone text or number literal followed by a non-literal further argument (e.g. `assert "ok", repr(x)`), or (5) a non-negative length check on an unshadowed `len(...)` (`len(x) >= 0` or `0 <= len(x)` in Python and Go, and `len(x) < 0` or `0 > len(x)` in Go guards). Deliberately quiet: `assert True`, comparisons of two constants, dictionaries, and sets. |
| **T409** (`Check after expected error`) | Python only | Trailing direct checks inside a recognized `with`/`async with` expected-error block (`pytest.raises`, `unittest.TestCase.assertRaises`/`assertRaisesRegex`, `django.test.assertRaisesMessage`, with `as <name>`) that read the caught error name after at least one prior statement. Quiet if the name is reassigned in the block or the class base is unknown from the file. |
| **T410** (`Check only runs on error`) | Python, Go, JS/TS/TSX, Rust | A check that runs only inside an error handler (such as `except`, `catch`, `if err != nil`, or `Err(...)`), so the test checks nothing if no error occurs. Quiet if the test has a check outside the handler, requires the error (e.g. `raise`/`fail`), in Go does not prove the caught value is an error (Go requires `x.Error()`, `errors.Is`/`errors.As`, or testify `Error`/`ErrorIs`/`ErrorAs`/`ErrorContains`/`EqualError`), or in JS/TS/TSX calls the test callback parameter inside the handler. |
| **T411** (`Discarded check`) | Python, Go, JS/TS/TSX, Rust | A check whose value is discarded instead of asserted or returned. Quiet if the check result is used (assigned, returned, awaited, yielded, asserted on, or in JS/TS/TSX chained through a check method). |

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

## What thinmint does not see

- No cross-file call following, value flow, or helper resolution. Mistakes inside custom helper modules are not reported.
- Go `if cond { t.Fatal(...) }` guards make a file count as read; `T405` checks unshadowed `len` non-negative comparisons in their condition and does not judge other conditions.
- Only files collected by each test runner's documented rules and settings are read, judged, and reported as unread during directory and `--changed` scans. A file named directly on the CLI is judged even if the runner would not collect it, and duplicate paths to the same file are judged once. Unrecognized runner configurations (such as Mocha without readable patterns) are noted in output.

## Unread reporting

- Files that could not be read, files without a syntax tree (`not judged: parse error: ...`), files with undecided checks or evaluation limits (`not judged: ...`), or files with partial syntax errors.
- Runner-collected test files where no check library was recognized (`no check recognized in this file`).
