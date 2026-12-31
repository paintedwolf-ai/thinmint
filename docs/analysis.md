# Analysis model

thinmint scans each runner-collected test file independently using a pure-Go tree-sitter parser (`internal/syntax`), file-local import and binding analysis (`internal/core`), and four Go rules listed in `internal/core/rules.go` (`rule_t405_cannot_fail.go`, `rule_t409_too_late.go`, `rule_t410_only_on_error.go`, `rule_t411_discarded.go`). To add a rule: add a new file, one line in `coreRules`, and any needed facts in the adapters.

## Supported surfaces

| Surface | Recognized checks | Rules |
| --- | --- | --- |
| Python (`py`) | `assert`, `unittest.TestCase` / `django.test` `self.assert*` (same-file inheritance only), `pytest.raises` (including local aliases), `pytest.fail`, `self.fail` | `T405`, `T409`, `T410`, `T411` |
| Go (`go`) | `if cond { t.Fatal/Fatalf/Error/Errorf/Fail/FailNow }` (counts as read only; `T405` checks unshadowed `len` non-negative guards), `github.com/stretchr/testify/{assert,require}` (package and `New(t)` object forms, with local aliases) | `T405`, `T410`, `T411` |
| JS / TS / TSX (`js`, `ts`, `tsx`) | Imports and CommonJS `require` of `node:assert`, `assert`, `chai`, `@jest/globals`, `vitest`, `jest`; importless `jest`/`vitest` globals only when declared in nearest `package.json`, `jest.config.*`, `vitest.config.*`, or `tsconfig.json` | `T405`, `T410`, `T411` |
| Rust (`rs`) | `assert!`, `assert_eq!`, `assert_ne!`, `debug_assert!`, `debug_assert_eq!`, `debug_assert_ne!` inside `#[test]`-like functions, `#[cfg(test)]` modules, or `tests/` only | `T405`, `T410`, `T411` |

## Rule forms and quiet cases

### T405 (`True constant`) — Python, Go, JS/TS/TSX, Rust

Reports a check whose expression always passes (for a conditional expression, always passes on the branch where the constant stands):

- A truthy constant arm of a conditional expression not written as `True`/`true` (e.g. `assert (x if cond else 4)`).
- A truthy constant after a non-constant in `or` / `||` (e.g. `assert compute() or "ok"`).
- A non-empty tuple or list literal with at least one non-spread entry, or an empty `[]` in JS/TS/TSX (e.g. `assert [a, b]`).
- A lone complete text or number literal that is truthy followed by a non-literal further argument (e.g. `assert "ok", repr(x)`).
- A non-negative length check on an unshadowed `len(...)`: `len(x) >= 0` or `0 <= len(x)` in Python and Go, `len(x) < 0` or `0 > len(x)` in Go `if ... { t.Fatal/Error/Fail... }` guards, and `GreaterOrEqual(len(x), 0)` / `LessOrEqual(0, len(x))` in Go testify.

Quiet cases:

- `assert True` / `true`, incomplete literals, and expressions containing opaque or lost syntax (all languages).
- Comparisons of two literals, dictionaries, and sets (all languages).
- Shadowed `len` (Python and Go).
- Empty tuples/lists in Python, Go, and Rust; lists/tuples containing only spread entries (all languages).
- A truthy constant first in `or` / `||` (all languages).

### T409 (`Check after expected error`) — Python only

Reports a trailing direct check inside a recognized `with` / `async with` expected-error block (`pytest.raises`, `unittest.TestCase.assertRaises` / `assertRaisesRegex`, `django.test.assertRaisesMessage`, with `as <name>`) that reads the caught error name after at least one prior statement.

Quiet cases:

- No `as <name>` binding on the expected-error block.
- The check is the first statement in the block (no prior statement).
- The check is not a trailing direct statement inside the block.
- The check does not read the caught error name.
- The caught error name is reassigned in the block (attribute or index writes such as `holder.e = 1` or `items[0] = 1` do not count as reassignment).
- The test class base is unknown from the file.

### T410 (`Check only runs on error`) — Python, Go, JS/TS/TSX, Rust

Reports a check that runs only inside an error handler (`except`, `catch`, `if err != nil`, or `Err(...)`), so the test checks nothing when no error occurs.

Quiet cases:

- The test has any recognized check outside the error handler (all languages).
- The handler has no check that reads the caught error name (all languages).
- The handler unconditionally fails with `raise` or `throw` (all languages; `return` is not a failure).
- The `try` body directly executes `raise` or `throw` (Python, JS/TS/TSX).
- Any call, `raise`, or `throw` occurs after the error statement up to the end of the test, including in a `finally` block (all languages; assignments in `finally` do not suppress).
- A same-file helper function call or a `self.` / `this.` / `cls.` method call occurs outside the handler (all languages).
- The error statement has an `else` clause, is nested in an unconditional loop or inner function, or the test contains opaque or lost syntax (all languages).
- In Go, the handler does not prove the checked value is an error (requires 0-arg `x.Error()`, `errors.Is`/`errors.As` on `x` or nested `errors.Unwrap(x)` through the bound `"errors"` import, or testify `Error`/`ErrorIs`/`ErrorAs`/`ErrorContains`/`EqualError` on the checked argument).
- In JS/TS/TSX, the handler calls the test callback parameter.

### T411 (`Discarded check`) — Python, Go, JS/TS/TSX, Rust

Reports a check expression whose value is discarded instead of asserted or used:

- **Python** (inside a test and outside `with` / `try`): a statement comparing with `is` / `is not`, or a comparison (`==`, `!=`, `<`, `<=`, `>`, `>=`, `in`, `not in`) where an operand is an unshadowed `len(...)` or `pytest.approx(...)`.
- **Go**: `reflect.DeepEqual`, `cmp.Equal` / `cmp.Diff` with exactly two arguments, or testify `ObjectsAreEqual` / `ObjectsAreEqualValues`, used as a statement.
- **JS/TS/TSX**: `expect(x)` without a matcher; for Jest, Vitest, and Playwright, a known callable matcher property that is named but not called (e.g. `expect(x).toBeTruthy;` or `expect(x).not.toBeNull;`).
- **Rust**: `matches!(...)` (or `std::matches!` / `core::matches!`) used as a statement whose value is dropped.

Quiet cases:

- **Python**: other bare comparisons such as `x == 1`, comparisons inside `with` or `try`, or shadowed `len`.
- **Go**: `cmp.Equal` / `cmp.Diff` with options (more than two arguments), `reflect.DeepEqual` with other than two arguments, Go benchmarks (`*testing.B`), or functions calling `recover()`.
- **JS/TS/TSX**: Chai property assertions (only Jest/Vitest/Playwright uncalled matcher properties report), a Testing Library `getBy*` / `getAllBy*` / `findBy*` / `findAllBy*` query that throws (except in Playwright where `getBy*` is lazy), a check inside `expect(...)`'s arguments, or a direct call to a same-file helper function inside `expect(...)`'s arguments.
- **Rust**: a file defining or importing its own `matches!` macro, or functions inside `#[should_panic]` or `#[bench]`.

## Limitations

- Single-file scope: no cross-file call following, type inference, or value tracking.
- Python name tracking: every name on a path is `unbound`, `known(binding)`, or `unknown` (`len` starts as the builtin at module level; `from x import *` makes `len` `unknown`; `X = None` makes `X` `unbound`; imports and known aliases make it `known`; any other binding—including `del`, `global`, and `nonlocal` bindings in the tree—makes it `unknown`). Joining paths keeps a name when both agree or one is `unbound`, otherwise yields `unknown`; where a body may stop anywhere (`try`, `with`, loops), its entry state is joined with its body bindings (with bindings other than `X = None` treated as `unknown`). On entering a function, names bound in its body start `unbound`, parameters start `unknown`, `_` is tracked normally (except wildcard `case _:`), and not followed are calls, walrus expressions (`:=`), and class bodies. For T410 quiet checks only, imports and direct aliases matching a target T410 asks for (or a dotted prefix of one) are also collected across the file—including functions and classes—without flow ("may be").
- Helper modules are ignored unless collected by the runner.
- `T409` is Python-only; Go, JS/TS/TSX, and Rust have no caught-error binding inside the same block.
- `--changed` compares the base commit against the working tree across runner-collected test files below `--root` by blob OID (no `git diff`, no textconv/filters, isolated Git config/env), deciding old vs new by multiset counts of `(rule, normalized check text)` across all changed files together (preferring same `(path, function)` first). When a file moves into `--root` from outside, the version outside `--root` does not count as old.
- Files without a syntax tree (parse limit, work limit, or recovered scanner panic) emit a `not judged:` notice and exit `2` with `--gate`. In `--changed` scans, if the base revision also had no tree, only the notice is emitted and exit remains `0`. Read errors in a changed file exit `2` also when the base could not be read.
- Partial parse losses suppress findings in the affected function on head (while still counting findings on base so old findings do not become new) and are reported without exiting `2`.
- Default runner file-collection tables live in `internal/core/runners.yaml`. Python `python_files` is read from the scanned root folder only (subfolder settings and `python_files` set via `addopts` or CLI are not read; for subfolder settings run `thinmint scan --root <dir>`, and for `addopts`/CLI overrides name the files directly). It reads the first matching file in pytest's order: `pytest.toml`, `.pytest.toml`, `pytest.ini`, `.pytest.ini`, `pyproject.toml`, `tox.ini`, `setup.cfg`. The first four always count even when empty; `pyproject.toml` counts with a non-empty `[tool.pytest]` or `[tool.pytest.ini_options]` (when both `[tool.pytest]` and `[tool.pytest.ini_options]` are filled, `ini_options` decides; pytest 9 refuses such a project), `tox.ini` with `[pytest]`, and `setup.cfg` with `[tool:pytest]`. An explicitly empty `python_files` (`python_files =` in INI, `python_files = []` in TOML, or `python_files = ""` in `ini_options`) selects nothing; an absent `python_files` uses the default patterns in `runners.yaml`. TOML files are parsed with `go-toml/v2` (`python_files` must be a list of strings, or a string in `ini_options`). INI files follow `iniconfig` rules across the whole file (a leading UTF-8 BOM is stripped, `#`/`;` comments after section headers, `=` or `:` separators, indented continuation lines never treated as keys or headers, inline comments preserved inside values, bare CR and CRLF treated as line breaks, and lines holding only form feeds `\x0c` and whitespace treated as blank). Unreadable, non-UTF-8, malformed TOML or INI (including lines without `=` or `:`, indented lines before a key, duplicate sections or keys anywhere in the file, and other Python `splitlines` separators `\x0b`, `\x0c` on a non-blank line, `\x1c`, `\x1d`, `\x1e`, `\x85`, `U+2028`, `U+2029`), wrong-typed pytest settings, or absolute `python_files` patterns (starting with `/`) emit a `not judged` notice and exit `2` with `--gate` when Python files are found by directory walk in a full scan or changed in a `--changed` scan (not for files named directly on the CLI). Patterns use Python `fnmatch` semantics (`*`, `?`, `[seq]`, `[!seq]`, unclosed `[` as literal, literal `\`); a pattern containing `/` is matched against the whole path, also below any folder, and `*` also matches `/`; a pattern without `/` matches the basename.
- Both scan modes require an existing folder as `--root` and resolve a link to that folder. An invalid root exits `2` even without `--gate`.
- A full scan cleans `.` and `..` in named paths before looking them up. It resolves folder links in named paths and refuses targets outside the root before walking them. A broken link named directly gives one read error, regardless of its extension. A walk does not follow links. A collected link to a file counts as found but gets a read error.
- A supported file named directly is judged even if the runner would skip it, unless excluded with `--exclude`. Duplicate paths are judged once. An unsupported file type gets a notice. Naming only files never triggers an empty folder notice.
- If a full scan walks a folder but finds no files to judge across all targets, it reports `not judged: no test files found` on the root unless another `not judged` notice already explains the failure. Either way, `--gate` exits `2`. A missing runner advisory can appear alongside the root notice. If any file is found, each empty folder gets a nonfatal notice instead. This includes scans where the only file found is unreadable. The empty folder check does not apply to `--changed`.
- Mocha `spec` patterns from `.mocharc.{json,yaml,yml}` are matched segment by segment (`**` and `path.Match`); braces, `!`, extglob, and invalid patterns emit an unread notice instead of being guessed.
- If a root `package.json` exists and neither it nor a configuration file names `jest`, `vitest`, or `mocha`, one unread notice is emitted on `package.json` (`no supported test runner found, JavaScript and TypeScript tests may be skipped`); in changed scans it is emitted only when JS/TS/TSX files changed.
