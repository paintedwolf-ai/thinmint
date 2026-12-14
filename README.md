# Thin

Thin is a local command-line utility for reviewing test assertions in Go, Python,
JavaScript, TypeScript and Rust. It shows the expression, the evidence behind a
finding and nearby examples worth comparing. It never executes the target test
suite, modifies it, or fails a build because of findings.

A useful starting question is *what observable rule would go unchecked if this
assertion disappeared?* If a gap exists, exercise that rule across cases. A past
incident can supply an input. Its existence alone doesn't justify a dedicated test.

## Build and run

Use Go 1.23 or later with CGO enabled, a C compiler and Git. The build fetches
pinned Go modules including Tree-sitter grammars. The resulting binary runs
without installed language runtimes or a model. No installation inside the
repository under review is required.

```sh
go build -o thin .
THIN="$PWD/thin"
cd /path/to/checkout
"$THIN" scan --severity medium
"$THIN" scan --rules T101,T301 --format html > /tmp/thin.html
"$THIN" clusters
"$THIN" scan --changed origin/main
"$THIN" scan --rules T501,T502,T503 --changed HEAD
"$THIN" rules
```

Use `thin explain T301 path/to/example_test.go:27` with a location from a scan.
Explain scans the checkout to find related checks. Put options before optional
Git pathspecs. Scan from the repository root for the widest context. The
default scan is a broad queue. Use `--severity medium` to focus on high and
medium candidates or `--severity high` for the smallest set. `--limit 20`
selects whole tests, preserving every included match. Flags are advisory.

## Severity and evidence

Thin groups findings by file, test declaration and name. The highest included
severity sets the priority of that test. Each rule has a mechanical condition.
Severity is a review order, not a probability of correctness.

| Priority | What puts a test here |
| --- | --- |
| High | The same identifier is compared to itself (T404), the assertion checks literal syntax alone (T405), or every recognized check searches for the same literal passed to its producer (T301). A supported assertion change with a distinguishing counterexample also qualifies (T501). |
| Medium | All recognized checks search file contents read from paths matching tracked files (T101), all direct checks disappear (T502), or a skip marker is added (T503). |
| Low | Only literal membership tests are observed (T201), or file searches and input echoes occur alongside other checks. These often protect legitimate behavior. |

For example, returning an argument unchanged can satisfy a check that the
result contains it. A separate equality check on a computed property changes
that assessment. A counter initialized to zero and checked after a callback
is not a literal assertion. Thin does not infer constancy from the initializer.

The queue distinguishes a flagged assertion in a larger test from a test
whose recognized checks all match. Unresolved calls are flagged separately.
Even a high priority finding can be intentional, such as checking for NaN
through self-comparison. Evaluate the evidence in context.

`--all` adds individual membership checks in mixed tests, presence checks
(T103), identical calls (T302), interactions (T304) and clusters. Select an
individual rule with `--rules T201` to see all of its observations.
`thin clusters` groups repeated call expressions (T402) and variants differing
in literal operands (T403). These are leads for manual comparison.

## How it works

Tree-sitter adapters extract assertion operands, assignments and calls from
the syntax tree. A common representation normalizes assertion argument order,
failure polarity and membership predicates. Starting at a check, Thin traces
supported operands back through local bindings and helper arguments. The
report shows a histogram of the test's predicates, calls on each operand
path, maximum call depth and unresolved leaves. Depth is descriptive. A
deep setup can feed a single substring test and a one-line equality can
fully specify the expected result. No score depends on test names, issue
references, prose keywords, source length or call depth.

`--changed REF` compares the working tree, including staged changes, with the
specified commit. To compare with a branch point, pass
`--changed "$(git merge-base HEAD origin/main)"`. The comparison follows unique
test names in the same path. T501 compares single recognized checks on the same
operand. It reports supported transitions from equality to presence, truthiness
or membership with an example accepted by the new predicate. This is a
predicate-level comparison, without proving reachability in the program. T502 reports when all recognized direct
checks disappear. A move into a helper can explain it. T503 reports explicit
skip markers, including some conditional skips. Deleted files, renamed tests,
ambiguous names and incomplete file parses have no before/after comparison.

## Scope and limits

- Thin scans tracked working-tree files under the current directory. It skips
  vendor, third_party, node_modules, target, testdata and .venv directories.
  Nonregular files and files above 4 MiB produce warnings. JSON lists warnings,
  skipped tests and tests with no recognized checks.
- Adapters recognize Go tests and subtests, common testify calls, Python
  unittest and pytest conventions, Jest/Vitest-style callbacks, common Node
  assertions and Rust test attributes and assertion macros. Custom runners,
  generated cases and unusual matchers may escape detection.
- Tree-sitter identifies structure. Local assignments expand in lexical order.
  Thin follows unambiguous named test helpers in the same file or selected Go
  package, with bounded recursion. Branches, aliases, shadowing, fixture setup,
  dynamic dispatch and callback effects can confuse it. It does not type-check
  or construct a whole-program call graph. Related calls use textual names.
- Clusters compare resolved operands across tests with the same operator
  and call syntax. They do not require the same setup.
  Similar syntax does not establish equivalent behavior. A single failing
  condition can itself encode several properties.
- Scans are advisory. Exit 0 means the command completed. Usage and operational
  failures return 2. Inspect warnings before relying on a partial scan.

## Outputs and optional local review

`--format text` is the default. HTML is a searchable standalone file. JSON
contains the report, SARIF 2.1.0 emits notes, and JSONL emits one unlabeled
`thin.review/2` candidate per line. Keep reports local if they contain private
paths or literals. Summary counts go to stderr.

For manual labeling, record a disposition (retain, rewrite, consolidate, remove
or unsure), the invariant and the rationale in the JSONL fields. Keep reviewed
decisions independent of detector severity. Hold whole repositories and
related examples out together when evaluating a future classifier. No training
data is collected automatically.

`thin review --model NAME --limit 3` optionally sends each selected finding,
including expanded operands and up to eight related examples, to an
OpenAI-compatible chat completions server at
`http://127.0.0.1:11434/v1/chat/completions`. Override with `--endpoint` using
a literal HTTP loopback address. The client follows no redirects and uses no
proxy. Use a trusted local server that keeps data local. Model answers are
unverified hypotheses. No other command calls a model.

## Development

Run `go test ./...` and `go vet ./...` manually. The analyzer's own fixtures
exercise parsing, data flow and comparison in disposable checkouts. There are
no repository hooks or CI workflows. To add a rule, register its review
guidance in `internal/analyze/catalog.go`, preserve the observation in the
relevant analyzer and validate both useful findings and legitimate near misses.
