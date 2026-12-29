# Analysis model

thinmint scans each runner-collected test file independently using a pure-Go tree-sitter parser (`internal/syntax`), file-local import and binding analysis (`internal/core`), and bundled YAML rules (`rules/core.yaml`) evaluated by `internal/query`.

## Supported surfaces

| Surface | Recognized checks | Rules |
| --- | --- | --- |
| Python (`py`) | `assert`, `unittest.TestCase` / `django.test` `self.assert*` (same-file inheritance only), `pytest.raises` (including local aliases), `pytest.fail`, `self.fail` | `T405`, `T409`, `T410`, `T411` |
| Go (`go`) | `if cond { t.Fatal/Fatalf/Error/Errorf/Fail/FailNow }` (counts as read only; `T405` checks unshadowed `len` non-negative guards), `github.com/stretchr/testify/{assert,require}` (package and `New(t)` object forms, with local aliases) | `T405`, `T410`, `T411` |
| JS / TS / TSX (`js`, `ts`, `tsx`) | Imports and CommonJS `require` of `node:assert`, `assert`, `chai`, `@jest/globals`, `vitest`, `jest`; importless `jest`/`vitest` globals only when declared in nearest `package.json`, `jest.config.*`, `vitest.config.*`, or `tsconfig.json` | `T405`, `T410`, `T411` |
| Rust (`rs`) | `assert!`, `assert_eq!`, `assert_ne!`, `debug_assert!`, `debug_assert_eq!`, `debug_assert_ne!` inside `#[test]`-like functions, `#[cfg(test)]` modules, or `tests/` only | `T405`, `T410`, `T411` |

## Limitations

- Single-file scope: no cross-file call following, type inference, or value tracking.
- Helper modules are ignored unless collected by the runner.
- `T405` also reports non-negative length checks on unshadowed `len(...)` (`len(x) >= 0` / `0 <= len(x)` in Python and Go, `len(x) < 0` / `0 > len(x)` in Go guards).
- `T409` is Python-only; Go, JS/TS/TSX, and Rust have no caught-error binding inside the same block.
- `T410` is quiet when the test has a check outside the error handler, when Go's handler does not prove the checked name is an error (`x.Error()`, `errors.Is`/`errors.As`, or testify `Error`/`ErrorIs`/`ErrorAs`/`ErrorContains`/`EqualError`), or when a JS/TS/TSX handler calls the test callback parameter.
- `T411` is quiet when the check result is used (assigned, returned, awaited, yielded, asserted on, or in JS/TS/TSX chained through a check method).
- Files without a syntax tree (parse limit, work limit, or recovered scanner panic) and files with undecided checks or evaluation limits emit a `not judged:` notice and exit `2` with `--gate`. In `--changed` scans, if the base revision also had no tree (or was also not judged), only the notice is emitted and exit remains `0`.
- Partial parse losses suppress findings in the affected function on head (while still counting findings on base so old findings do not become new) and are reported without exiting `2`.
- Default runner file-collection tables live in `internal/core/runners.yaml`. Python `python_files` is read from `pytest.ini`, `pyproject.toml`, `setup.cfg`, and `tox.ini`, including indented continuation lines; patterns containing `/` match the relative path, and patterns without `/` match the basename.
- A file passed directly on the CLI is judged even if the test runner would not collect it. Duplicate paths pointing to the same file are judged once.
- Mocha `spec` patterns from `.mocharc.{json,yaml,yml}` are matched segment by segment (`**` and `path.Match`); braces, `!`, extglob, and invalid patterns emit an unread notice instead of being guessed.
- If a root `package.json` exists and neither it nor a configuration file names `jest`, `vitest`, or `mocha`, one unread notice is emitted on `package.json` (`no supported test runner found, JavaScript and TypeScript tests may be skipped`); in changed scans it is emitted only when JS/TS/TSX files changed.
