# How thinmint analyzes a checkout

## Pipeline

1. The repository reader asks Git for tracked entries. Revision comparisons use raw commit blobs, without checkout, smudge filters or project build commands. A tracked content search relies on membership in the selected snapshot. It does not verify that the searched text occurs.
2. [Syntax mappings](../internal/syntax) convert parser output to a shared tree and release the parser tree. [Adapters](../internal/graph) lower shared nodes into declarations, checks, operations, control flow and value dependencies. A shared definition index lets workers lower one test file at a time. A declaration can expand into multiple static cases.
3. [The compiler](../internal/query) reads YAML and JSON modules into one typed plan. It resolves named predicate calls and validates selectors against the [registry](../internal/engine/registry.go). The generic evaluator uses three truth values and bounded quantification.
4. [The analysis engine](../internal/engine) supplies facts about the test graph and revision pairs. A positive proof can provide source spans, a feasible path or a replayed alternative result. Reports group evidence by declaration. Order is independent of worker scheduling.

## Indexing limits

A scan can request up to 512 MiB for final syntax records, attributes,
interned attribute text, source strings and support file copies. This is
cumulative across the working tree,
the base revision and any probes needed to classify selected paths. Reusing a tree
or support file adds no charge. A file used as both source and configuration
needs two copies. A separate 128 MiB per-file limit covers parser copy arrays
and final syntax arrays, interned text and retries within the parser.
Each distinct attribute string is charged once per tree in both allowances.

Each time a worker reads the tests in a file it has a separate 128 MiB graph
allowance. After walking a test row and its subtests, the worker counts graph
records and selected nested lists before sharing results across tests. Sharing
adds a charge for new references and evidence. Borrowed results keep their
original charge, and unknowns that share a list of results from one sibling
count that list once. Cardinality inputs include their record and the full
capacity of the iterator source list. The active row can exceed the allowance
before this check. Other spare capacity, maps, text payloads and graphs in other files or revisions are outside this count.
Full scans evaluate each declaration with the subtests it started, then release
those graphs while retaining the evidence for reporting in discovery order.
The 128 MiB limit applies to the current block together with evidence retained
from all completed rows. The worker charges the row slots before evaluation,
then charges each projection before releasing its block. This includes
finding and proof storage, diagnostic traces, numbering inputs and selected
text. It also charges the file report arrays during final numbering.

A full file can turn over at most 1 GiB of graph charges and spend at most
192 million lowering work units (eight declaration allowances) and 8 million
query visits (800 rule allowances). Visits include proof replay. Reusing a
memoized answer incurs its original visit charge.
A walk must have room for its row allowance before it starts. The worker
charges the work recorded through the end of the walk, including work
performed before a recovered failure.
Changed scans keep all file graphs for comparison and charge the original
128 MiB cumulatively. File charges do not bound the combined report across files.

Exceeding the per-file 128 MiB syntax array limit or a per-file graph,
lowering work, graph turnover or evaluation visit allowance leaves that file
in `run.unanalyzed_paths` with its resource and limit, discarding any groups,
findings, counts, reasons or acknowledgements from earlier blocks of that file.
Other files continue. Without `--gate`, the report is written and the scan
exits 0; with `--gate`, if the refused file is part of the selected scan, the
gate is marked incomplete and exits 2 unless a proven blocker in another file
exits 1. Exceeding the cumulative 512 MiB storage limit, a Git listing limit,
or an interrupted parse still stops the scan with exit 2 before it writes a
report.
These allowances cover specific allocation requests. Peak process memory also
depends on parser memory, temporary structures, interned text,
parse losses, resolver answers, evaluation and output.

## Supported surfaces

<!-- BEGIN GENERATED: thinmint languages --format markdown -->
| Language | Extensions | Frameworks |
| --- | --- | --- |
| Go (`go`) | `.go` | `go-builtin`, `go-bytes`, `go-cmp`, `go-error`, `go-errors`, `go-fmt`, `go-log`, `go-os`, `go-reflect`, `go-slices`, `go-strings`, `testify`, `testify-methods`, `testify-methods-require`, `testify-mock`, `testify-mock-values`, `testify-require`, `testify-suite`, `testing` |
| JavaScript (`js`) | `.js`, `.jsx`, `.mjs`, `.cjs` | `bun`, `chai`, `chai-assert`, `chai-assert-call`, `chai-expect`, `chai-expect-deep`, `chai-expect-include`, `chai-expect-include-deep`, `chai-expect-length`, `chai-expect-nested`, `chai-expect-ordered`, `chai-expect-ordered-deep`, `console`, `expect-type`, `jest`, `jest-dom`, `jest-doubles`, `jest-matchers`, `jest-replaced`, `jest-values`, `mocha`, `node:assert`, `node:assert/strict`, `node:test`, `node:util`, `playwright`, `playwright-matchers`, `playwright-matchers-soft`, `sinon`, `sinon-assert`, `sinon-call`, `sinon-double`, `sinon-mock`, `sinon-sandbox`, `sinon-values`, `tape`, `testing-library`, `testing-library-calls`, `vitest`, `vitest-doubles`, `vitest-matchers`, `vitest-matchers-soft`, `vitest-wait` |
| Python (`py`) | `.py` | `django`, `hypothesis`, `numpy`, `numpy-testing`, `pytest`, `pytest-mock`, `python`, `unittest`, `unittest-mock` |
| Rust (`rs`) | `.rs` | `assert_matches`, `pretty_assertions`, `rust`, `similar_asserts` |
| TSX (`tsx`) | `.tsx` | `bun`, `chai`, `chai-assert`, `chai-assert-call`, `chai-expect`, `chai-expect-deep`, `chai-expect-include`, `chai-expect-include-deep`, `chai-expect-length`, `chai-expect-nested`, `chai-expect-ordered`, `chai-expect-ordered-deep`, `console`, `expect-type`, `jest`, `jest-dom`, `jest-doubles`, `jest-matchers`, `jest-replaced`, `jest-values`, `mocha`, `node:assert`, `node:assert/strict`, `node:test`, `node:util`, `playwright`, `playwright-matchers`, `playwright-matchers-soft`, `sinon`, `sinon-assert`, `sinon-call`, `sinon-double`, `sinon-mock`, `sinon-sandbox`, `sinon-values`, `tape`, `testing-library`, `testing-library-calls`, `vitest`, `vitest-doubles`, `vitest-matchers`, `vitest-matchers-soft`, `vitest-wait` |
| TypeScript (`ts`) | `.ts`, `.mts`, `.cts` | `bun`, `chai`, `chai-assert`, `chai-assert-call`, `chai-expect`, `chai-expect-deep`, `chai-expect-include`, `chai-expect-include-deep`, `chai-expect-length`, `chai-expect-nested`, `chai-expect-ordered`, `chai-expect-ordered-deep`, `console`, `expect-type`, `jest`, `jest-dom`, `jest-doubles`, `jest-matchers`, `jest-replaced`, `jest-values`, `mocha`, `node:assert`, `node:assert/strict`, `node:test`, `node:util`, `playwright`, `playwright-matchers`, `playwright-matchers-soft`, `sinon`, `sinon-assert`, `sinon-call`, `sinon-double`, `sinon-mock`, `sinon-sandbox`, `sinon-values`, `tape`, `testing-library`, `testing-library-calls`, `vitest`, `vitest-doubles`, `vitest-matchers`, `vitest-matchers-soft`, `vitest-wait` |

| Rule | Go | JavaScript | Python | Rust | TSX | TypeScript |
| --- | --- | --- | --- | --- | --- | --- |
| T306 Empty output passes | yes | yes | yes | yes | yes | yes |
| T307 Unchanged argument | yes | yes | yes | yes | yes | yes |
| T309 One answer across iterations | yes | yes | yes | yes | yes | yes |
| T404 Reflexive equality | yes | yes | yes | yes | yes | yes |
| T405 True constant | yes | yes | yes | yes | yes | yes |
| T408 Comparison result does not trigger test failure | yes | yes | yes | yes | yes | yes |
| T409 Check runs on no successful path | yes | yes | yes | yes | yes | yes |
| T501 A weaker assertion | yes | yes | yes | yes | yes | yes |
| T502 Checks disappeared | yes | yes | yes | yes | yes | yes |
| T503 New skip | yes | yes | yes | yes | yes | yes |
| T504 Some checks disappeared | yes | yes | yes | yes | yes | yes |
| T605 Copied oracle | yes | yes | yes | yes | yes | yes |
| T606 Mirrored computation | yes | yes | yes | yes | yes | yes |
| T612 Overwritten result | yes | yes | yes | yes | yes | yes |
| T614 Only the input is asserted | yes | yes | yes | yes | yes | yes |
| T621 Checks depend on a nonempty iteration | yes | yes | yes | yes | yes | yes |
| T622 Conditional bypass | yes | yes | yes | yes | yes | yes |
| T623 A result can bypass its own equality check | yes | yes | yes | yes | yes | yes |
| T624 Caught failure | no: no modeled check throws an exception | yes | yes | no: no modeled interception of a throw outside an expected failure | yes | yes |
| T625 Universal predicates accept an empty input | yes | no: no modeled all quantifier; no modeled any quantifier | yes | no: no modeled all quantifier; no modeled any quantifier | no: no modeled all quantifier; no modeled any quantifier | no: no modeled all quantifier; no modeled any quantifier |
| T626 Any failure satisfies the expectation | yes | yes | yes | yes | yes | yes |
| T651 Expected result loses independence | yes | yes | yes | yes | yes | yes |
| T652 New successful bypass | yes | yes | yes | yes | yes | yes |
| T654 Lost exact result | yes | yes | yes | no: no size projection or direct membership or presence check for a single result | yes | yes |
| T660 Lookup supplies its own positive cases | yes | no: no modeled membership lookup returning a result for the iterated collection | yes | no: no modeled membership lookup returning a result for the iterated collection | no: no modeled membership lookup returning a result for the iterated collection | no: no modeled membership lookup returning a result for the iterated collection |
| T661 Membership in the iterated collection | yes | yes | yes | no: no modeled membership check on a collection | yes | yes |
| T703 Strongest check is presence, type or size | yes | yes | yes | no: no ordinary presence constraint independent of a constructor; no modeled dynamic type check; no size projection or cardinality check | yes | yes |
<!-- END GENERATED: thinmint languages --format markdown -->

Generated from registered language surfaces, framework tables, and bundled rule examples with `thinmint languages --format markdown`. See [language surfaces](../internal/language/language.go), [file index](../internal/index/index.go), [framework operands](../internal/frameworks/check_row.go), and [graph conformance](../internal/graph/conformance). Framework recognition is structural. A user-defined API with a familiar call shape can be ambiguous. All registered surfaces share the rule catalog. The facts available for individual constructs vary.

The Rust adapter assumes the default test profile, with debug assertions enabled. It does not infer build overrides. Matching a plain literal against a comparable literal can settle a check. A constructor name alone never proves which value a pattern matches.

Rust library ownership follows Cargo library roots and module declarations. Without an explicit `[lib]`, Cargo discovers `src/lib.rs` even when the edition is omitted or inherited and other targets are listed. Setting `autolib = false` disables this discovery. thinmint assumes valid imports and workspace inheritance. It does not read a parent manifest to validate the edition or check whether an import requires `extern crate`. For nested imports thinmint uses modern lookup rules when an explicit 2018 or later edition applies to the calling library or automatically discovered integration test. It leaves competing bindings open when the edition is inherited, targets are customized or a root crate alias can change the result. If an external wildcard at the root could also provide the name, thinmint records the assumption that it does not. Findings that depend on this assumption cannot block the gate.

An inner `#![cfg(test)]` on a module guards the same declarations as an outer `#[cfg(test)]` on that module. A condition introduced indirectly through `cfg_attr` can go unrecognized. A local call can resolve to a helper in the integration test file even when the library exports the same name. Without a test-only guard such as `#[cfg(test)]`, thinmint may leave that helper’s production role unknown. It does not determine exclusive target ownership from the file path.

## Revision selection

Use `thinmint scan --changed HEAD` for a working-tree review.

### Paths

Path arguments name literal files and directories and resolve from the working directory. Reports, finding IDs and acknowledgement lookups use paths relative to the repository root, so a finding has the same ID wherever the scan starts. Without arguments, a scan from a subdirectory reports that directory. A subtest registered through a helper belongs to the file of the calling test for selection, finding IDs and `PATH::TEST` lookup. Reports point to the actual registration in the helper. Selecting both files reports the subtest once. Support definitions always come from the whole repository. thinmint requires a Git work tree and exits 2 outside one.

Only files tracked by Git are read, including staged additions. Anything inside a directory named `.git`, `.venv`, `node_modules`, `target`, `testdata`, `third_party` or `vendor` is excluded.

Each named path has one of three outcomes:

- **Analyzed.** At least one test file was read and parsed. Remaining gaps appear as warnings and unresolved tests.
- **Nothing to analyze.** A supported production file, a recognized configuration or import input, or a directory containing supported source can have no tests. Explicit empty targets are mentioned on stderr. Discovery uses [language rules](../internal/language/language.go), [framework lifecycle tables](../internal/frameworks/tables/lifecycle) and runner configuration.
- **Not analyzed.** The path names a file outside the input set or a directory without supported source. It can also name an untracked, excluded, linked, missing, oversized or unreadable test, a submodule, or a test file where syntax errors leave no readable tests. The path and reason appear on stderr and in `run.unanalyzed_paths`.

A literal NUL byte can cause the parser to read text inside a string as code. Thinmint leaves the entire source file unanalyzed, even if it also configures a runner. Other files remain available. Written escapes such as `\0` do not contain a NUL byte.

Directories are checked for tracked source before filtering by change. With `--changed`, a source removed since the base also counts. An unrelated file inside a mixed repository does not affect its eligibility. Naming that file separately requests analysis of the file itself, even if another path contains tests.

A path that neither exists nor is tracked, or that lies outside the repository, is an invalid request.

### Selected declarations

Pytest's `python_files` replaces the default filename patterns for functions and classes. A relative pattern containing a slash matches a path suffix. Other patterns match basenames. Use plain whitespace-separated words or a TOML string list. The matcher handles up to 128 patterns of up to 512 bytes each, using ASCII letters, digits, `_`, `-`, `.`, `/`, `*` and `?`. One matching pattern suffices if the word boundaries are clear. When selection is uncertain, thinmint keeps default candidates unresolved and reports other possible tests. Naming a file on the command line narrows the report without overriding discovery.

For pytest, thinmint uses the `test` prefix for functions and methods and `Test` for classes. It does not apply or warn about `python_functions` or `python_classes`. When a project overrides these patterns, thinmint can miss tests or include declarations that pytest would skip.

With `--changed`, thinmint warns when all configurable filename patterns exclude a previously selected file and fewer tests are discovered there. This coverage warning also appears under `--direct`, which still excludes dependency-only findings. An edit to the file itself can also explain a drop. A loss for one runner alone can go unreported if another configurable pattern still matches or the test count stays the same. Independent registration, such as unittest discovery, still allows a warning when the count drops. If possible tests remain but the whole request has no readable test files, the gate still reports incomplete analysis. An unresolved declaration in the base file, such as a class with an external parent, can make newly collected tests in the same file ambiguous for gating.

[Selection](../internal/engine/scan.go) assigns one reason per declaration in the order below. With a base revision, `--direct` keeps only added and modified declarations. It can still warn about ambiguous declarations. It filters tests after comparison, so it can incur the same file analysis costs and resource limits as an ordinary comparison. Use paths to restrict the selection.

Python collection by convention uses the final module or class binding. A declaration replaced unconditionally by a new definition, a literal or a deletion stays in the comparison as skipped. A type annotation alone leaves it active. Conditional replacements, decorators on either definition and saved references can leave execution uncertain. Passing the object as an argument, assigning it to another name or using it as a base in a nested class can keep it visible. This check covers module and class initialization, excluding deferred function bodies. Direct calls to the test function itself during module or class initialization are not evaluated to track whether the call returns a callable. Thinmint does not enumerate separate tests under each alias or derived class.

Editing a subtest declaration or its named callback in a helper can be direct even when the calling file is unchanged. A change in the effective skip state of a paired test also counts as modified, even when an imported value controls it. A dependency that only enrolls an unchanged declaration stays outside direct selection. A new caller or a caller that starts invoking a helper can also add nested subtests directly. If the same helper registration already existed, an added input from a separate table stays a dependency even if the caller changed. A unique file transfer can establish a helper move. A possible extraction or copy into a different file leaves the comparison open.

| Reason | Selection |
| --- | --- |
| modified | A paired declaration changed syntax or skip state. This includes a test activated while moving to another suite. Python decorators participate. Layout and ordinary comments alone do not change the declaration hash. |
| moved | Within one language surface, a unique, byte-identical whole file moved and its original path disappeared, or files exchanged contents. For example, a move from `.ts` to `.mts` qualifies. Moving a registered test from `.ts` to `.tsx` crosses surfaces and can only establish a possible origin. An unchanged declaration that moved to another class or suite in its file also counts. |
| ambiguous | Duplicate names, ambiguous file moves, a possible prior declaration elsewhere, parse loss or a scanner failure in the base file, or uncertain base selection prevent reliable pairing of an unmatched declaration. Even a genuine addition in that file can stay ambiguous. Readable pairs still compare. |
| added | No corresponding base declaration was identified. A rename can appear as an addition. A proven new row at a new declaring path counts as added, including when two files exchanged paths. Rows without a comparable identity remain ambiguous. |
| dependency | A recognized dependency changed. For example, a runner import or filename setting can register a test in unchanged source. Changing only an import can enroll a different call under the same name, even when the import is in the test file. For changed files, unique unchanged top-level calls can still be compared across layout or sibling edits. An imported table can also add a row. In unchanged source, thinmint compares registrations by location and matches rows by their values. Duplicate or unresolved rows can make the comparison ambiguous. Resolution is file-level, so this is a review lead. |
| file-only | Shared file context such as imports, fixtures or surrounding setup changed, or an unreadable file makes exclusion unsafe. |

An unreadable, partially parsed or failed base source can hide a matching
declaration even when a different file now occupies its path. This can leave
an unrelated addition in the same origin family ambiguous. A known match keeps its
own comparison. The same path and a nonempty identical digest can establish
retention. Two missing digests cannot. Thinmint never follows symbolic links.

A chain of unique exact copies counts as moves if the first source
disappears. A surviving edit at the start keeps the same-path comparisons.
A file that receives a move cannot also account for its old contents.

An exact file match supplies candidates. An unpaired test can still have an
origin in another file, including one outside the selection. Identical bytes
on a different surface make a possible origin when a prior registration is
unaccounted for, even if the original path survives. When the bytes differ,
the same scoped test name still suggests a possible origin within an
origin family, even after the body or runner changes. JavaScript,
TypeScript and TSX form one family. Other surfaces stand alone.
This evidence cannot transfer an acknowledgement. An
unresolved registration on intact input alone does not make unrelated
paths ambiguous.

Both revisions contribute registrations outside the selection. An ordinary
registration can establish that an extra copy is new only when it pairs
uniquely by the same name and scope or by unchanged declaration and name.
In unchanged files the registration site must also match.
A table can lose rows even when its declaration stays put. Across files,
thinmint keeps the scoped test name as a possible origin for those rows.
This can leave a genuine copy ambiguous. Within a paired file, rows match
by complete scalar inputs, including the numeric category. A position or formatted call
alone cannot prove a match. A single local collection literal can
also match when its [row identity](#finding-identity) and registration
match uniquely on both sides. Computed values, imported collections and
incomplete tables can leave a comparison open. In unchanged source, a complete local table with
unpaired rows can drop out of changed selection if its entire sequence of
facts is identical. This does not identify any row or transfer a base result.
Rows at a shared line produce one warning
there while retaining their separate judgments.

[Parse loss](diagnostics.md) on either side prevents pairing. Simple line shifts and edits confined to siblings usually drop out. Nested tests can share setup, and editing a nested test can change its enclosing declaration. Added or ambiguous tests cannot establish weakening. Deleted tests have no current declaration.

### Finding identity

Under `--changed`, “new” is relative to the sources thinmint includes in
the comparison. Base files outside the requested paths can supply a match.
Files in [excluded directories](#paths) cannot. A test copied or moved
from `vendor/` into the analyzed tree can therefore count as added even
when its bytes are unchanged.

For tables registered before test setup, thinmint takes inputs before
hooks and patches. Replacing a name during setup leaves the supplied
reference intact. Mutating a shared object can still change what the
test reads. A call that computes an input during registration leaves
the value uncertain and contributes no test operation. This includes
constructor calls. Without separate type evidence, thinmint may be
unable to resolve a method called on the supplied object. If a framework
wrapper can carry unread marks, such as `pytest.param` with `marks`, the
affected row may be skipped. An unknown input value alone does not
make the row conditional.

When a single test becomes a table or a table becomes a single test,
an unpaired case at that registration has an ambiguous origin. This also
applies when a surrounding suite supplies the rows or a subtest moves into
or out of a helper under the same parent. Changing a declaration together
with its column names or changing both callback arity and row width can
likewise obscure the origin. Supplying an extra cell to an unchanged
positional signature can count as a new input on a test or its suite.
An iteration variable has no callback signature. Changing the number of
loops, binding a previously discarded sequence index, or switching between
a sequence and a map can therefore leave a case's origin open. A different
key in the same map still identifies a different case.
An unchanged declaration can receive new inputs from another
file. Those inputs can still count as new, as can extra rows when the
earlier cases have already been paired.

A finding ID combines the rule, the owning declaration and the claim's subject. It contains no line numbers.

- A value includes its modeled inputs. Changing a call argument or receiver can change the ID even when a local variable still has the same name.
- A declaration is its path, enclosing classes, namespaces and suites, name and known row inputs. A complete scalar row uses ordered values for positional inputs and name-value pairs for named inputs. Moving a named column together with its values or reordering unrelated fixtures preserves the case. A stable local collection literal uses the value and enclosing table type. A map entry includes its key even when the loop discards it. A scalar row with an unproved key cannot authorize an acknowledgement. In a dense typed sequence, an implicit index and the same proven constant index are equivalent. The position contributes when the loop binds the index. This distinguishes edits and insertions even when the assertion is unchanged. Pairing across revisions additionally requires matching registration syntax for those literals. Rows without a supported value identity can share the same key and depend on source order. Such IDs label findings but cannot authorize an acknowledgement. A Go subtest name includes its parent, so moving `TestA/sub` to `TestB/sub` changes its name and can count as an addition. Editing the body of a unique declaration keeps its ID. Renaming its file or moving it to another container changes the ID in full and changed scans alike.
- Declarations that share all of these are told apart by their syntax without comments and formatting. Editing one leaves the others in place. Identical copies are numbered in source order. Adding a second declaration changes the ID of the first, so its acknowledgement goes stale instead of covering the newcomer.
- Operation IDs include the resolved function when known, its declaring file and its modeled inputs. Changed scans match the same claims first, then compare remaining calls across unique exact file moves. Each prior occurrence accounts for at most one current occurrence. A copy or a move with edits supplies no such evidence. The new path still participates in the public ID, so moving the file can require a new acknowledgement.
- Checks use parsed expressions and modeled operands. Layout outside literals does not distinguish expressions. Split conditions use the written term where available. Inputs still matter, so the same assertion text can get a new ID when the value it checks changes. Loop and path claims include the modeled loop guards. Distinct inputs survive reordering. An anonymous function is identified by its syntax, ignoring comments and layout. This does not compare the values it captures. When subjects repeat or the comparison exceeds its budget, IDs also depend on the declaration syntax and the occurrence among matching findings. Editing that syntax can require acknowledging them again. Changed scans compare counts per subject. When inputs lack a stable identity and the declaration changed, a possible match stays undecided.
- For a revision pair or a replayed result, the ID includes removed and added checks, including their projected receivers. Reordering checks preserves the ID. Removing another check, even a duplicate, changes it. A pair established by a current path also includes that path’s modeled guard and outcome. Call keys include the modeled receiver, ordered argument values and supplied keyword names, including in nested calls. Switching from a positional argument to a keyword can change the ID even if both bind the same parameter. Spread positions, their sequence or mapping form, and neighboring keywords contribute to identity. Replay cannot assume spread arguments bind identically.
- A suite with a computed label, an unmodeled wrapper and an unnamed namespace are recorded as such and never as the top level.

A positional row keeps its ordered identity. If an unmatched base row has the same inputs in another order, a changed scan cannot prove the row is new unless it can establish the same binding order at the registration. Moving columns with their parameters or exchanging nested loops can therefore leave a finding ambiguous. Swapping values under unchanged parameters changes the case, even if the body reads them in a different order. Keeping the old row and adding its reverse under the same parameters also introduces a new case. When targets switch positions, opposite rows compete even if both ordered keys survive. Only an ordered match without such competition permits comparison. The unordered comparison never pairs rows or transfers acknowledgements.

With `--changed`, a finding absent from the base is new only when the base comparison is complete. A bounded evaluation, an unknown base answer for the same claim or an ambiguous declaration leaves it undecided. The finding stays in the report, marked `base_unknown` in JSON and listed as ambiguous in Markdown, and does not fail `--gate`. For a rule that opts into gating the run also warns. The same limits withhold a claim that a finding was resolved. When either revision of a test has a call that may hide a check, the change rules are not evaluated for it and the pair counts as unknown.

A newly visible helper can predate the change. If the base could not inspect the call, findings about work inside it and paths through it remain undecided even when the call took no arguments. In edited callers, comparison uses call syntax without layout or comments. When a possible origin disappears, a rewritten call may still be that origin. Duplicate sites cannot be distinguished by order. Independent assertions in the test or in an already visible helper remain comparable.

## Interpreting evidence

- **Value flow.** Aliases can share a binding. Separate calls have distinct results. [Assertion slices](slices.md) trace dependencies, [function summaries](summaries.md) follow helpers and [operation observations](operation-observations.md) show what each call contributes.
- **Paths.** A production invariant unknown to thinmint may exclude a modeled path at runtime.
- **Alternative results.** [Replay](substitutions.md) tests a candidate against the modeled constraints. Failure to construct a candidate leaves the question open.
- **Changes.** A source edit can affect callers and tracked reads. Unresolved imports and ambiguous renames can hide impacts. Only comparable base evidence supports a claim of lost protection.

**Result-dependent returns.** T623 requires an unchecked successful return on the equality side of a single comparison with a literal. On the opposite side the test must actually check the same resolved pure result against a different value. For example, returning when the result is zero and otherwise requiring four lets a broken implementation returning zero pass. Independent environment switches, skipped tests and unknown cleanup do not establish this path. See [the predicate](../predicates/paths.yaml).

## Extending the analyzer

First express the relationship in the [predicate library](../predicates) using existing facts. Add a primitive only when the graph exposes a relation the query language cannot express. Keep its type signature and implementation together in the engine. Extend adapters for missing facts and verify both polarities across the affected languages. Severity, advice and the decision to emit belong in [rules](../rules). Never dispatch by rule ID in an adapter or the evaluator.

## What qualifies as evidence

**An independent check.** An echo observation replays the input against other modeled checks on that result, including aliases. An unrelated assertion need not disprove the echo. An independent equality on the same value can. Implication requires a complete test and a shared state between checks. Writes and potentially effectful calls invalidate that comparison.

**Comparable behavior.** Repeated calls require a resolved, pure computation over known scalar inputs. A comparison with shared setup alone cannot establish a circular oracle.

**Iteration.** The path model distinguishes fixed empty inputs, one item, multiple items, symbolic inputs and unsupported bounds. It understands supported literals, integer ranges and simple helper returns. A nonempty bound rules out the empty branch. A symbolic-input witness is conditional on the iterable being empty. thinmint does not execute a fixture, prove that a registry can be empty, or assume an opaque helper has an empty result.

In Rust, a loop over a slice or array reference parameter can use the length of a shared array literal such as `&[1, 2]` while the original array is still known. This proves how many elements are available. It does not identify their values. The proof excludes trait objects, mutable and raw borrows, array repeats, arrays with entry attributes and direct inline borrows without a typed parameter.

**Parameters.** An AST reference in a template substitution, callback, record initializer or cleanup counts as use. A whole record passed to an unknown consumer makes its field use uncertain. This protects against an unused-parameter claim without implying that the parameter affects an assertion.

See [tracked text](source.md), [circular inputs](circular.md) and [mirrored calculations and stubs](mirrors.md) for ways a check can inherit its answer from the implementation or fixture.

## Assertion boundaries

Go follows direct Testify assert and require package imports, including aliases. The first argument must be the active testing handle. For Equal the actual operand follows the expected operand. Diagnostic arguments are excluded. Named testing handles also work in direct table subtests. An unconditional Error marks a path failed but execution continues, whereas Fatal ends the case. For forwarded assertions the proof can show both the helper site and its invocation.

Python recognizes explicit imports of NumPy testing's assert_equal, assert_array_equal and assert_allclose with two positional operands. The comparison rules for arrays, including the sum of NumPy's absolute and relative limits, cannot establish exact scalar equality. A successful chained comparison uses the same middle value on both sides. An unknown context manager can suppress failure or supply an iterator, so the checks remain visible while whole-path conclusions stay unresolved.

**Caught assertions and handler compatibility.** Path construction synthesizes a throw exit from a check only when the check's default failure behavior is explicitly grounded as throwing (`failure: throw` in the framework table, or native Python `assert`). Recording-only checks under default framework behavior—such as Go `testing` and Testify—never synthesize a caught throw; explicit `throw`/`raise` statements do. A handler intercepts a throw only when the handler type is proven compatible with the thrown type (for example, Python's built-in exception hierarchy proves `except ValueError:` does not catch `AssertionError`); unresolved or dynamic exception types record a handler unknown and never claim a caught assertion.

T624 reports each swallowed assertion once, even when several paths reach it. A `feasible_path` witness on a check needs a path in the proof that links the assertion to its caught throw and handler. T624 reports a caught failure only when the modeled success requires no unresolved branch choice. A return inside a loop cannot prove success when the iterable might always be empty, even if the test saved it before entering the handler. An expectation such as `pytest.raises(AssertionError)` verifies the exception it catches. A separate failure ignored by a nested `except` can still be reported. A conditional rethrow can leave two modeled paths even if one is impossible. This excludes some genuine swallows, including those controlled by an environment read whose possible values are unknown.

T626 looks for two potentially failing calls inside an unrestricted failure expectation. In JavaScript and TypeScript, `toThrow()` accepts any thrown value. Even if both calls throw subclasses of `Error`, `toThrow(Error)` asks for a type and excludes thrown strings. The rule uses the possible failures of the callees. It does not establish that the actual arguments or branch choices of this test can trigger both failures.

**Approximate comparisons.** A numeric comparison with a tolerance can observe a relationship between values. It cannot establish exact equality.

## Local evidence after opaque setup

Each construct thinmint cannot type is recorded as an unknown with a reason, a site and an extent. The diagnostics report lists them as causes.

| Extent | What it covers |
| --- | --- |
| call | A call with no summary, including an assertion with unknown semantics. It may check or change its receiver, every argument that is not an immutable literal and anything reachable from them. It returns a fresh value that depends on them, and it may fail. |
| variable | Later reads of a local that a closure assigns. |
| construct | An unsupported control transfer or a construct that may redirect execution. Later steps on that path are uncertain. An earlier check can still be known to run. |
| declaration | Parse loss, a budget, an unsupported declaration, ambiguous rows or a shadowed handle. It covers the whole declaration. |

The model assumes an unknown call cannot rebind a local of its caller, touch a value it was not given or suppress the failure of a later check. A later call depends on it only through a shared receiver or argument. Reflection into the caller's frame is outside the model. A patch that outlives its test, such as one made through pytest-mock's `session_mocker`, is seen only inside the test that makes it. A path lists unknown calls as assumptions and holds only if each returns.

An unknown can block a claim about every check in a test while leaving a local claim intact. For one result, thinmint must rule out unknown effects on that result and uncertainty covering the block or declaration. Comparisons need that evidence on both sides. [Diagnostics](diagnostics.md) still count the declaration as unresolved.

A direct call with literal inputs can have a closed set of observations even when earlier calls have unknown effects. thinmint requires a straight sequence of checks on that fresh result with literal comparison operands. Writes, unknown cleanup, other potentially interfering calls and branches prevent the local proof. The test remains incomplete. The example describes the checks if reached and gives no assurance that setup succeeds.

For Go testing helpers, thinmint also recognizes a direct panic guard and a successful return followed by unconditional fatal reporting. Optional variadic arguments may supply diagnostics when the guard is independent of that parameter. The check comes from the helper body. A local package named assert does not imply Testify semantics.

For ordinary Python iteration, thinmint carries bounds through a directly observed mapping view, literal split, enumerate and positional zip inputs. A fixed collection supplied to zip cannot prevent a shorter dynamic sibling. Module-level collection contents can change outside the test. An opaque bound does not establish an empty path.

## Repeated evidence

[Text output](../internal/engine/review.go) shows one explanation for findings on the same evaluated binding with the same scope, risk, severity and observation status. A concrete replacement takes precedence over a location alone. Text output labels each finding with its ID, including additional findings grouped under one explanation. For a finding that relies on assumptions it prints the full `thinmint explain FINDING_ID` command. In JSON use `groups[].findings[].id` for the individual proof. The group ID identifies the declaration. A separately evaluated call with identical spelling has its own binding.

With `--changed BASE`, the header describes the declaration and marks incomplete analysis. Each finding, including each additional ID, shows whether it is `new` or `existing`. A `base unknown` finding could not be compared reliably and cannot block the change. With `--gate`, the gate marker identifies each displayed blocker.

When an iteration counterexample and a zero-iteration bypass concern the same single loop at the same priority, text output leads with the counterexample. The bypass remains available under it. Selecting just the bypass rule still shows the bypass on its own.

JSON, SARIF and Markdown keep every finding. The optional binding token is meaningful within its declaration group and scan only. Missing or ambiguous bindings stay separate. Filtering happens before display grouping.

## When a branch can skip a check

T622 asks whether a production result can bypass every check and let the test pass. For example, `if result != "": assert result == "red!"` accepts an empty result without checking it. The opposite branch must contain a check and have no known failure or skip. The finding concerns the unchecked path. It does not establish that all the checks on the opposite path can pass together.

The guard must test the result directly or compare it for equality or inequality against a scalar literal or a nil error. A missing error can bypass a check of its message. When the condition or assertion fixes the value, thinmint compares it with the other constraint. For example, `if result != "": assert result == ""` can pass only for the expected empty result, so it stays quiet. Environment settings, ordered comparisons and multiple open conditions do not establish this bypass. T623 covers early returns separately.

T621 looks for a successful path that runs a loop zero times and misses every check. The loop must contain all checks in a fully understood test, or it must be the only loop in a test whose unchecked path has no unresolved branch. This allows a call inside the skipped body while excluding independent ways to bypass checks. An unresolved iterable alone cannot establish an empty path. When a path visits several loops, the finding points to the test and lists each loop’s location and modeled iteration count.
