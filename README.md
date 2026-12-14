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
"$THIN" scan --confidence high
"$THIN" scan --rules T101,T301 --format html > /tmp/thin.html
"$THIN" clusters
"$THIN" scan --changed origin/main
"$THIN" scan --rules T501,T502,T503 --changed HEAD
"$THIN" rules
```

Use `thin explain T301 path/to/example_test.go:27` with a location from a scan.
Explain scans the checkout to find related checks. Put options before optional
Git pathspecs. Scan from the repository root for the widest context. The
default minimum confidence is medium. Use `--confidence low` for incident markers
and uncertain repeated calls. Use `--limit 20` for a shorter report. Confidence
describes evidence for a pattern, never the safety of deleting a test.

## Reading a finding

Suppose a test calls `format(code, "MISSING_INPUT")` and checks only whether the
output contains `"MISSING_INPUT"`. An implementation returning the second argument
unchanged could pass. T301 shows where that literal came from. Compare related
tests, then ask which transformations are required, how invalid codes behave and
where those decisions are checked. A legitimate round-trip requirement can also
match. Thin cannot infer intent from syntax.

| Rules | Signals |
| --- | --- |
| T101–T103 | Tracked implementation text, reflection by name, presence checks |
| T201–T203 | Human-facing text, prompt wording and presentation details |
| T301–T304 | Input echoes, repeated computations, mock echoes and interaction checks |
| T401 | Incident marker with one recognized non-guard check and no detected loop |
| T402–T403 | Repeated checks and families of examples with different literals |
| T404 | Identical identifier operands |
| T501–T503 | Less specific assertion, disappearance of direct checks, new skip marker |

`--changed REF` compares the working tree, including staged changes, with the
specified commit. To compare with a branch point, pass
`--changed "$(git merge-base HEAD origin/main)"`. The comparison follows unique
test names in the same path. T501 looks for equality replaced by a presence or
truthiness check on a matching operand. T502 reports when all recognized direct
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
- Clusters compare expanded expressions among tests with one recognized
  non-guard check. Three distinct literal variants can suggest a shared rule.
  Similar syntax does not establish equivalent behavior. A single failing
  condition can itself encode several properties.
- Scans are advisory. Exit 0 means the command completed. Usage and operational
  failures return 2. Inspect warnings before relying on a partial scan.

## Outputs and optional local review

`--format text` is the default. HTML is a searchable standalone file. JSON
contains the report, SARIF 2.1.0 emits notes, and JSONL emits one unlabeled
`thin.review/1` candidate per line. Keep reports local if they contain private
paths or literals. Summary counts go to stderr.

For manual labeling, record a disposition (retain, rewrite, consolidate, remove
or unsure), the invariant and the rationale in the JSONL fields. Keep reviewed
decisions independent of detector confidence. Hold whole repositories and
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
