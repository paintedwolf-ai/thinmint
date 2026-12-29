# Analysis model

thinmint scans each runner-collected test file independently using a pure-Go tree-sitter parser (`internal/syntax`), file-local import and binding analysis (`internal/core`), and bundled YAML rules (`rules/core.yaml`) evaluated by `internal/query`.

## Supported surfaces

| Surface | Recognized checks | Rules |
| --- | --- | --- |
| Python (`py`) | `assert`, `unittest.TestCase` / `django.test` `self.assert*` (same-file inheritance only), `pytest.raises` (including local aliases), `pytest.fail`, `self.fail` | `T405`, `T409`, `T410`, `T411` |
| Go (`go`) | `if cond { t.Fatal/Fatalf/Error/Errorf/Fail/FailNow }` (counts as read only; `T405` checks unshadowed `len` non-negative guards), `github.com/stretchr/testify/{assert,require}` (package and `New(t)` object forms, with local aliases) | `T405`, `T410`, `T411` |
| JS / TS / TSX (`js`, `ts`, `tsx`) | Imports and CommonJS `require` of `node:assert`, `assert`, `chai`, `@jest/globals`, `vitest`, `jest`; importless `jest`/`vitest` globals only when declared in nearest `package.json`, `jest.config.*`, `vitest.config.*`, or `tsconfig.json` | `T405`, `T410`, `T411` |
| Rust (`rs`) | `assert!`, `assert_eq!`, `assert_ne!`, `debug_assert!`, `debug_assert_eq!`, `debug_assert_ne!` inside `#[test]`-like functions, `#[cfg(test)]` modules, or `tests/` only | `T405`, `T410`, `T411` |

## Rule forms and quiet cases

### T405 (`True constant`) — Python, Go, JS/TS/TSX, Rust

Reports a check whose own expression passes even when the behavior under test is wrong (for a conditional expression such as `a == b if c else 4`, it always passes on the branch where the constant stands):

- A truthy constant arm of a conditional not written as `True`/`true` (e.g. `assert (x if cond else 4)`).
- A truthy constant after a non-constant in `or`/`||` (e.g. `assert compute() or "ok"`).
- A non-empty tuple or list literal (and empty `[]` in JS/TS/TSX; e.g. `assert [a, b]`).
- A lone text or number literal followed by a non-literal further argument (e.g. `assert "ok", repr(x)`).
- A non-negative length check on an unshadowed `len(...)` (`len(x) >= 0` or `0 <= len(x)` in Python and Go, and `len(x) < 0` or `0 > len(x)` in Go guards).

Deliberately quiet: `assert True`, comparisons of two constants, dictionaries, sets, and shadowed `len`.

### T409 (`Check after expected error`) — Python only

Reports trailing direct checks inside a recognized `with`/`async with` expected-error block (`pytest.raises`, `unittest.TestCase.assertRaises`/`assertRaisesRegex`, `django.test.assertRaisesMessage`, with `as <name>`) that read the caught error name after at least one prior statement.

Quiet when:

- The caught error name is reassigned in the block (attribute or index writes like `holder.e = 1` or `items[0] = 1` do not count as reassignment).
- The test class base is unknown from the file.
- The check is not a trailing direct statement inside the block or does not read the caught error name.

### T410 (`Check only runs on error`) — Python, Go, JS/TS/TSX, Rust

Reports a check that runs only inside an error handler (`except`, `catch`, `if err != nil`, or `Err(...)`), so the test checks nothing if no error occurs.

Quiet when:

- The test has any recognized check outside the error handler.
- The handler unconditionally fails (for example `raise` or `throw`).
- In Go, the handler does not prove the checked value is an error (requires 0-arg `x.Error()`, `errors.Is`/`errors.As` on the bound `"errors"` import, or testify `Error`/`ErrorIs`/`ErrorAs`/`ErrorContains`/`EqualError` on the checked argument).
- In JS/TS/TSX, the handler calls the test callback parameter.
- The error statement has an `else` clause, is nested in an unconditional loop or inner function, or the test contains opaque/lost syntax or a same-file helper call outside the handler.

### T411 (`Discarded check`) — Python, Go, JS/TS/TSX, Rust

Reports a check expression whose value is discarded instead of asserted or used.

Quiet when:

- The check result is assigned, returned, awaited, yielded, or asserted on.
- In JS/TS/TSX, the check is chained through a check method.
- The test is a Go benchmark, calls `recover()`, or is inside `expect(...)`, `#[should_panic]`, or `#[bench]`.

## Limitations

- Single-file scope: no cross-file call following, type inference, or value tracking.
- Helper modules are ignored unless collected by the runner.
- `T409` is Python-only; Go, JS/TS/TSX, and Rust have no caught-error binding inside the same block.
- Files without a syntax tree (parse limit, work limit, or recovered scanner panic) and files with undecided checks or evaluation limits emit a `not judged:` notice and exit `2` with `--gate`. In `--changed` scans, if the base revision also had no tree (or was also not judged), only the notice is emitted and exit remains `0`.
- Partial parse losses suppress findings in the affected function on head (while still counting findings on base so old findings do not become new) and are reported without exiting `2`.
- Default runner file-collection tables live in `internal/core/runners.yaml`. Python `python_files` is read from `pytest.ini`, `pyproject.toml`, `setup.cfg`, and `tox.ini`, including indented continuation lines (empty lines inside an indented list do not end the value). A pattern containing `/` is matched against the whole path, also below any folder, and its `*` also matches a `/`; a pattern without `/` matches the basename.
- A file passed directly on the CLI is judged even if the test runner would not collect it. Duplicate paths pointing to the same file are judged once.
- Mocha `spec` patterns from `.mocharc.{json,yaml,yml}` are matched segment by segment (`**` and `path.Match`); braces, `!`, extglob, and invalid patterns emit an unread notice instead of being guessed.
- If a root `package.json` exists and neither it nor a configuration file names `jest`, `vitest`, or `mocha`, one unread notice is emitted on `package.json` (`no supported test runner found, JavaScript and TypeScript tests may be skipped`); in changed scans it is emitted only when JS/TS/TSX files changed.
