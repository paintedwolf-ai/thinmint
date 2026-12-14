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
"$THIN" scan --rules T501,T502,T503,T504 --changed HEAD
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
| Medium | A replacement satisfies the recognized string predicates (T306–T308), all recognized checks search file contents read from paths matching tracked files (T101), two operands come from a shared call binding (T406), a search uses an empty string (T407), some or all direct checks disappear (T504, T502), or a skip marker is added (T503). |
| Low | Literal membership alone (T201), presence and text on the same subject (T202), truthiness alone on calls with string inputs (T103), or file searches and input echoes alongside other checks. These often protect legitimate behavior. |

For example, returning an argument unchanged can satisfy a check that the
result contains it. A separate equality check on a computed property changes
that assessment. A counter initialized to zero and checked after a callback
is not a literal assertion. Thin does not infer constancy from the initializer.

The queue distinguishes a flagged assertion in a larger test from a test
whose recognized checks all match. Unresolved calls are flagged separately.
Even a high priority finding can be intentional, such as checking for NaN
through self-comparison. Evaluate the evidence in context.

`--all` adds individual membership checks in mixed tests, other presence
checks (T103), identical calls (T302), interactions (T304), identity
examples (T309) and clusters. Select an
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

`--changed REF` compares the working tree with a Git revision. Thin pairs
unique test names in a file and cancels unchanged direct check expressions
as a multiset. Reordering checks alone has no effect. T501 can show a
distinguishing result when one remaining predicate weakens, including
replacing equality with membership or shortening a required substring.
T502 and T504 report total and partial loss of direct checks. A helper
may have taken over the work. T503 reports a new skip marker, including
some conditional skips. Deleted files, renamed or ambiguous tests and
incomplete parses have no before/after comparison.

## Shared patterns

[patterns.json](internal/analyze/patterns.json) defines the complete built-in
catalog. All adapters supply facts to the same evaluator. To try a different
catalog, export it, edit a copy and pass its path explicitly.

```sh
thin rules --json > /tmp/my-thin-rules.json
thin scan --patterns /tmp/my-thin-rules.json
```

`--patterns` replaces the built-ins for that invocation. Thin does not
auto-load rules from the checkout. The file is a nonempty JSON array.
Each entry supplies a unique `id`, `scope`, `severity`, `title`, `risk` and
`advice`. An ID starts with an ASCII letter and can include letters, digits,
underscores and hyphens. References must resolve inside the same catalog.
New combinations of existing facts work without rebuilding. A new fact
or substitution operation requires evaluator or adapter support.

### Assertion and change rules

`when` is a list of alternatives. Every fact inside one alternative must
hold. The first matching rule per assertion or change wins. For example,
`[["contains","tracked_read"],["excludes","tracked_read"]]` matches either
membership polarity on a recognized file read.

- Assertion facts include `constant`, `interaction`, `bare`, `present`,
  `truthy`, `variant`, `equal`, `contains`, `excludes`, `condition`,
  `same_identifier`, `same_expression`, `same_binding`, `left_literal`,
  `right_literal`, `left_call`, `right_call`, `text_input`, `right_text`,
  `empty_text`, `tracked_read` and `argument_matches`. Literal syntax is
  checked before binding expansion. Calls and text use resolved operands.
  Tracked reads require a supported read operation and a path matching the
  Git index relative to the test file. Known path joins and file-relative
  directory expressions are supported. Working directories may differ.
- Assertion `evidence` can interpolate `{predicate}`, `{original}`, `{left}`,
  `{right}`, `{binding}`, `{read}`, `{path}`, `{argument}` and `{source}`.
  Use fields supplied by the matching facts. Missing values render empty.
- `thin` reports an individual assertion even in mixed cases. `standalone`
  surfaces an observation when all checks have the same `family` label
  and each passes its optional `gate` clauses. `promote` raises severity
  when every check matches the rule. `uniform: "right"` additionally
  requires matching right operands.
- Change facts include `active`, `skipped`, `has_checks`, `no_checks`,
  `strict_subset` and `weaker`. A changed test needs a previously active
  counterpart with recognized direct checks.

### Group rules

The `family` scope lists allowed assertion IDs in `all` and mandatory IDs
in `require`. With `"uniform": "subject"`, every check must reference one
identifier, a direct member or a zero-argument method on that identifier.
T202 uses this to link a presence check to a literal search. Another
recognized operation outside the allowed set disqualifies the case.
This is a syntactic relation. It cannot prove identity across mutations.

The `cluster` scope selects `group` of `exact` or `variants` to compare
repeated expressions or different expressions sharing one literal-erased
shape. Multiple group and substitution rules can report on one test.

### Replacement rules

For example, Go's failure branch on substring presence, Python's negative
membership assertion and a negated JavaScript matcher can all supply the
same fact, `excludes(result, "secret")`. This rule asks whether replacing
the result with empty text satisfies every recognized check.

```json
{
  "id": "T306", "severity": "medium",
  "scope": "test", "all": ["excludes"], "substitute": "empty",
  "title": "Empty result passes",
  "risk": "No recognized check requires content.",
  "advice": "Check that required data survives alongside the omissions."
}
```

- `scope` selects a single `test` or `call_variants` in one file. Variants
  share the same call expression after replacing supported literals with
  their types. At least two distinct resolved expressions must exist.
- `all` lists permitted predicates. Each predicate in the optional `require`
  list must occur at least once across the selected scope. A conflicting
  predicate can veto a replacement even when its kind is allowed.
- `substitute` proposes `empty`, a literal `argument` at a common position,
  or a nonempty `constant`. For the latter, Thin tries an equality operand
  or joins distinct required fragments with newlines. Construction of the
  fragment list stops above 4096 bytes including separators.
- Thin evaluates every selected equality, substring inclusion and exclusion
  on the proposed string. A successful finding includes the concrete JSON
  `witness`. T307 checks unchanged arguments and T308 checks a fixed response
  across variants. Exact membership echoes already covered by high-priority
  T301 are deduplicated for T307 via `unless`, which references a uniform
  assertion rule. `observation: true` keeps a replacement out of the default
  queue. T309 uses this for intentional input preservation.

Only non-skipped cases with one observed expression and supported literal
string operands qualify. Another recognized check outside that domain
excludes the entire case from the analysis, including comparisons across
cases. Unresolved calls may hide more checks. Membership may operate on a
collection, and matching call syntax does not establish symbol identity.
A witness describes what the modeled string checks accept. It cannot
establish that the result type admits that value or that a whole test
would pass. For example, an intentional redaction check may be complete
even if it accepts empty text.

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
