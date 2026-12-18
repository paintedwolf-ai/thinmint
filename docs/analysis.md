# How thinmint analyzes a checkout

## Pipeline

1. The repository reader asks Git for tracked entries. Revision comparisons use raw commit blobs, without checkout, smudge filters or project build commands. A tracked content search uses index membership. thinmint does not read the referenced file to prove that its text occurs.
2. [Adapters](../internal/graph) lower Tree-sitter nodes into declarations, checks, operations, control flow and value dependencies. Parser trees are freed after each file. A shared definition index lets workers lower one test file at a time. A declaration can expand into multiple static cases.
3. [The compiler](../internal/query) reads YAML and JSON modules into one typed plan. It resolves named predicate calls and validates selectors against the [registry](../internal/engine/registry.go). The generic evaluator uses three truth values and bounded quantification.
4. [The analysis engine](../internal/engine) supplies facts about the test graph, families of similar cases and revision pairs. A positive proof can provide source spans, a feasible path, an implication or a replayed alternative result. Reports group evidence by declaration. Order is independent of worker scheduling.
5. [The evaluation tool](evaluation.md) samples findings, unresolved cases and quiet tests separately. Source hashes and lineages help prevent label reuse and evaluation leakage.

## Supported surfaces

<!-- BEGIN GENERATED: thinmint languages --format markdown -->
| Surface | Extensions | Frameworks | Declarations | Checks | Fatality | Setup scope | Declared rows | Branches and loops | Value flow | Interactions |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go (`go`) | `.go` | `go-testing`, `testify`, `testify-suite` | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Go mock framework table |
| Python (`py`) | `.py` | `numpy`, `numpy-testing`, `pytest`, `pytest-fixtures`, `python-builtins`, `python-mock-patch`, `python-tempfile`, `python-warnings`, `unittest`, `unittest-mock` | supported | supported | supported | supported | supported | supported | supported | supported |
| JavaScript (`js`) | `.js`, `.jsx`, `.mjs`, `.cjs` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported |
| TypeScript (`ts`) | `.ts`, `.mts`, `.cts` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported |
| TSX (`tsx`) | `.tsx` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported |
| Rust (`rs`) | `.rs` | `assert-matches`, `pretty-assertions`, `rust-assert`, `similar-asserts`, `unittest-mock` | supported | supported | supported | unsupported: standard #[test] functions have no built-in setup hook | unsupported: standard #[test] functions have no built-in parametrized row attribute | supported | supported | unsupported: no built-in Rust mock double setup |
| Java (`java`) | `.java` | `assertj`, `hamcrest`, `junit4`, `junit5`, `mockito`, `testng`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported |
| Kotlin (`kt`) | `.kt` | `assertj`, `hamcrest`, `junit4`, `junit5`, `kotest`, `kotlin-test`, `mockito`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported |
| C# (`cs`) | `.cs` | `fluentassertions`, `moq`, `mstest`, `nunit`, `shouldly`, `xunit` | supported | supported | supported | supported | supported | supported | supported | supported |
| Ruby (`rb`) | `.rb` | `minitest`, `minitest-spec`, `rspec` | supported | supported | supported | supported | supported | supported | supported | supported |
| PHP (`php`) | `.php` | `pest`, `phpunit` | supported | supported | supported | supported | supported | supported | supported | supported |
| Swift (`swift`) | `.swift` | `swift-testing`, `xctest` | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Swift mock framework table |
| C++ (`cpp`) | `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.hxx`, `.hh` | `catch2`, `doctest`, `gmock`, `gtest` | supported | supported | supported | supported | supported | supported | supported | supported |
<!-- END GENERATED: thinmint languages --format markdown -->

Generated from registered adapters and framework tables with `thinmint languages --format markdown`. See [adapter registrations](../internal/graph/adapter.go), [file discovery](../internal/graph/parser.go), [declarations](../internal/graph/discover.go), [framework operands](../internal/graph/assert.go) and the [paired capability fixtures](../internal/graph/capability_matrix_test.go). Optional [checker-assisted bindings](resolution.md) are available for Go and TypeScript without project configuration or transpilation. Framework recognition is structural. A user-defined API with a familiar call shape can be ambiguous. All registered surfaces share the rule catalog. The facts available for individual constructs vary.

## Revision selection

Use `thinmint scan --changed HEAD` for a working-tree review. Each selected group has one change reason, in priority order below. The optional `--direct` filter keeps only `added` and `modified` before limits and severity filtering. It requires a base revision.

Use `--at REV` to scan the committed blobs of a commit instead of the working tree. `thinmint scan --at C --changed P` compares two commits without a checkout and reports what a clean checkout of `C` scanned with `--changed P` would report. Neither side reads the index or working files, so local edits, untracked files and unmerged entries have no effect. Positional paths select literal paths and directories in that commit's tree. A name that is not a commit, such as a tree or blob ID, and a path outside the repository are refused.

| Reason | Selection |
| --- | --- |
| moved | A unique, byte-identical whole file moved and its original path disappeared. |
| modified | A paired declaration changed bytes or skip state. Python decorators and Rust test attributes participate. Formatting edits inside a declaration count. |
| ambiguous | Duplicate names, ambiguous file moves or parse loss prevent reliable pairing of an unmatched declaration. |
| added | No corresponding base declaration was identified. A rename can appear as an addition. |
| dependency | A recognized dependency changed on either side. Resolution is file-level, so this is a review lead. |
| file-only | Shared file context such as imports, fixtures or surrounding setup changed, or an unreadable file makes exclusion unsafe. |

A declaration with [parse loss](diagnostics.md) on either side is never paired. Edits confined to sibling declarations and simple line shifts disappear when the remaining context and dependencies are unchanged. Nested tests can share setup, and an enclosing declaration can also change. An added or ambiguous test cannot establish a weakening. Deleted tests have no current declaration. Comparisons of resolved calls include unchanged declarations in the selected paths, even under `--direct`.

## Interpreting evidence

- **Value flow.** Aliases can share an identity. Separate calls have distinct results. Helper summaries follow available definitions and selected local imports. Dynamic dispatch, recursion, escaped state, callbacks and incomplete code can interrupt the analysis.
- **Paths.** A modeled path can include a zero-iteration visit, a conditional return or a caught failure. Static feasibility is relative to the graph. A production invariant unknown to thinmint may exclude that path at runtime.
- **Alternative results.** thinmint replays typed candidates on the supported checks, including simple integer bounds, membership, equality and length. It declines unsupported combinations, including ambiguous mixed subjects. [Observation groups](observations.md) support separate claims when one result can be isolated. Finding an accepted result demonstrates a limitation of the checks. Failure to construct one does not prove the checks sufficient.
- **Families.** [Family comparisons](domains.md) group resolved scalar calls by production definition and other calls by producer shape. Full scans also compare isolated calls with identical inputs across files. A repeated expression can be intentional when setup differs. A common response must satisfy all represented cases. Large families and pair enumerations are bounded. Inspect the member spans and the omitted count.
- **Changes.** A claim about lost protection requires comparable base evidence. A source change can affect helper callers and tracked-read membership. Unresolved imports and ambiguous renames can hide impacts. A paired before/after comparison is local to the modeled checks.
- **Partial scans.** An unresolved declaration may still support an assertion-local finding. A warning, an unknown fact, a limit or a missing declaration is a reason to inspect the source. Do not infer a clean bill of health from an empty report.

[Circular inputs](circular.md) connect collection declarations to a lookup and its test inputs.

**Result-dependent returns.** T623 requires an unchecked successful return on the equality side of a single comparison with a literal. On the opposite side the test must actually check the same resolved pure result against a different value. For example, returning when the result is zero and otherwise requiring four lets a broken implementation returning zero pass. Independent environment switches, skipped tests and unknown cleanup do not establish this path. See [the predicate](../predicates/paths.yaml).

## Extending the analyzer

First express the relationship in the [predicate library](../predicates) using existing facts. Add a primitive only when the graph exposes a relation the query language cannot express. Keep its type signature and implementation together in the engine. Extend adapters for missing facts and verify both polarities across the affected languages. Severity, advice and the decision to emit belong in [rules](../rules). Never dispatch by rule ID in an adapter or the evaluator.

## What qualifies as evidence

**A replaceable result.** For a numeric boundary check, thinmint looks for the result of a resolved production operation. It requires more than one accepted value and replays a proposed constant against compatible, directly modeled checks of that definition in the same file. Replacing an assertion predicate with true, or replacing a length operator with a convenient number, would test the assertion machinery itself. Neither is evidence for T633. The analysis cannot establish what other files or unsupported checks require.

**An independent check.** An echo observation replays the input against other modeled checks on that result, including aliases. An unrelated assertion need not disprove the echo. An independent equality on the same value can. Implication requires a complete test and a shared state between checks. Writes and potentially effectful calls invalidate that comparison.

**Comparable behavior.** Repeated calls require a resolved, pure computation over known scalar inputs. A comparison with shared setup alone cannot establish a circular oracle. Case comparisons require compatible operations, check constraints and isolated setup. Different expected values can distinguish two cases even when their assertion syntax is identical. Complex setup, captured state and unknown helpers can prevent a comparison. Read family findings as claims about the indicated cases.

**Iteration.** The path model distinguishes fixed empty inputs, one item, multiple items, symbolic inputs and unsupported bounds. It understands supported literals, integer ranges and simple helper returns. A nonempty bound rules out the empty branch. A symbolic-input witness is conditional on the iterable being empty. thinmint does not execute a fixture, prove that a registry can be empty, or assume an opaque helper has an empty result.

**Parameters.** An AST reference in a template substitution, callback, record initializer or cleanup counts as use. A whole record passed to an unknown consumer makes its field use uncertain. This protects against an unused-parameter claim without implying that the parameter affects an assertion.

**[Source text](source.md).** The tracked-read relation follows supported text projections such as trimming, slicing and regex captures. Node.js path resolution includes named path imports, module constants and bounded maps over literal file lists. All mapped files must resolve. Parsing a document into structured values ends the raw-text relationship. Related locations identify read sites. A source-search finding can coexist with a separate behavioral check.

[Assertion slices](slices.md) describe how to follow dependencies, compare the actual and expected sides, and inspect a result substitution. See also [mirrored calculations and stubs](mirrors.md), [equivalent domains and quantifiers](domains.md), and [diagnostics](diagnostics.md).

See [combining counterexamples](counterexamples.md) for a rule that tries two substitutions on one binding.

## Assertion boundaries

Go follows direct Testify assert and require package imports, including aliases. The first argument must be the active testing handle. For Equal the actual operand follows the expected operand. Diagnostic arguments are excluded. Named testing handles also work in direct table subtests. An unconditional Error marks a path failed but execution continues, whereas Fatal ends the case. For forwarded assertions the proof can show both the helper site and its invocation.

Python recognizes explicit imports of NumPy testing's assert_equal, assert_array_equal and assert_allclose with two positional operands. These checks retain their own comparison kinds. They cannot discharge a scalar equality obligation. A successful chained comparison uses the same middle value on both sides. An unknown context manager can suppress failure or supply an iterator, so the checks remain visible while whole-path conclusions stay unresolved.

Rust reparses assertion operands without invoking the compiler. thinmint recognizes direct matches! checks on Ok, Err and Some with a wildcard or supported literal. It can follow one earlier, file-level macro_rules definition with a single arm forwarding up to 16 expression operands once each, in order, to assert, assert_eq or assert_ne. Token transformation, ambiguous bindings and repeated arguments remain opaque. Pattern checks establish syntax only, without resolving arbitrary variant definitions.

See [web assertion bindings](web.md) for JavaScript, TypeScript and TSX.

## Local evidence after opaque setup

Each construct thinmint cannot type is recorded as an unknown with a reason, a site and an extent. The diagnostics report lists them as causes.

| Extent | What it covers |
| --- | --- |
| call | A call with no summary, including an assertion with unknown semantics. It may check or change its receiver, every argument that is not an immutable literal and anything reachable from them. It returns a fresh value that depends on them, and it may fail. |
| variable | Later reads of a local that a closure assigns. |
| construct | An unknown context manager, fixture hook, unsupported control statement or unsupported mock configuration. It covers its block and the rest of the path. |
| declaration | Parse loss, a budget, an unsupported declaration, ambiguous rows or a shadowed handle. It covers the whole declaration. |

An unknown call cannot rebind a local of its caller, touch a value it was not given or suppress the failure of a later check. A later call depends on it only through a shared receiver or argument. thinmint assumes that no call inspects or rewrites its caller's frame by reflection. A path through unknown calls lists them as assumptions: the path holds only if each of them returns. Paths are built for every declaration without a declaration unknown.

A claim is withheld only when an unknown reaches its support. A claim about every check on a result needs the result unreached and no construct or declaration unknown. A path claim needs a path with no construct unknown, and the witness names each assumed call. A family, row or revision claim needs the compared results unreached on each side. A claim about every check in the test needs every unknown call to receive at most the testing handle and literals, because an unknown call may hold a check on any other value it receives. The diagnostics report still counts a declaration with any unknown as unresolved.

A direct call with literal inputs can have a closed set of observations even when earlier calls have unknown effects. thinmint requires a straight sequence of checks on that fresh result with literal comparison operands. Writes, unknown cleanup, other potentially interfering calls and branches prevent the local proof. The test remains incomplete. The example describes the checks if reached and gives no assurance that setup succeeds.

For Go testing helpers, thinmint also recognizes a direct panic guard and a successful return followed by unconditional fatal reporting. Optional variadic arguments may supply diagnostics when the guard is independent of that parameter. The check comes from the helper body. A local package named assert does not imply Testify semantics.

For ordinary Python iteration, thinmint carries bounds through a directly observed mapping view, literal split, enumerate and positional zip inputs. A fixed collection supplied to zip cannot prevent a shorter dynamic sibling. Module-level collection contents can change outside the test. An opaque bound does not establish an empty path.

## Repeated evidence

Text and offline HTML show one explanation for findings on the same evaluated binding with the same scope, risk, severity and observation status. A concrete replacement takes precedence over a location alone. The other finding IDs remain visible. Use explain with any individual ID for the corresponding proof. A separately evaluated call with identical spelling has its own binding.

When an iteration counterexample and a zero-iteration bypass concern the same single loop at the same priority, text and HTML lead with the counterexample. The bypass remains available under it. Selecting just the bypass rule still shows the bypass on its own.

JSON, JSONL and SARIF keep every finding. The optional binding token is meaningful within its declaration group and scan only. Missing or ambiguous bindings stay separate. Filtering happens before display grouping.

## When a branch can skip a check

T622 requires two successful paths. One executes a check and the other passes without one. A branch that prints diagnostics and then always fails can implement the assertion itself. It cannot serve as the checked success. The unchecked branch must also be free of loop visits. thinmint models only the first iteration, so skipping a check on that iteration cannot prove that later iterations skip it.

T621 covers zero iterations separately. For Rust, thinmint tracks named local arrays and strings through supported iterator views such as `.iter().copied()` and `.chars()`. Module constants and statics with unavailable contents and opaque methods with unmodeled range selections cannot establish an empty iteration.

T201 omits a message search when the branch depends on the same source and every successful path executes that search. The guard can independently require a failure before the test examines the message.
