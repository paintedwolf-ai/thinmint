# How thinmint analyzes a checkout

## Pipeline

1. The repository reader asks Git for tracked entries. Revision comparisons use raw commit blobs, without checkout, smudge filters or project build commands. A tracked content search relies on membership in the selected snapshot. It does not verify that the searched text occurs.
2. [Adapters](../internal/graph) lower Tree-sitter nodes into declarations, checks, operations, control flow and value dependencies. Parser trees are freed after each file. A shared definition index lets workers lower one test file at a time. A declaration can expand into multiple static cases.
3. [The compiler](../internal/query) reads YAML and JSON modules into one typed plan. It resolves named predicate calls and validates selectors against the [registry](../internal/engine/registry.go). The generic evaluator uses three truth values and bounded quantification.
4. [The analysis engine](../internal/engine) supplies facts about the test graph, families of similar cases and revision pairs. A positive proof can provide source spans, a feasible path, an implication or a replayed alternative result. Reports group evidence by declaration. Order is independent of worker scheduling.

## Supported surfaces

<!-- BEGIN GENERATED: thinmint languages --format markdown -->
| Surface | Extensions | Frameworks | Declarations | Checks | Fatality | Setup scope | Declared rows | Branches and loops | Value flow | Interactions | Receiver methods | Expected failures | Settlement | Snapshots | Tolerances | Lenient marks | Ambient reads |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go (`go`) | `.go` | `go-testing`, `testify`, `testify-suite` | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Go mock framework table | supported | unsupported: no root failure types in go-testing, testify, testify-suite | supported | unsupported: no snapshot conventions in go-testing, testify, testify-suite | unsupported: no tolerance conventions in go-testing, testify, testify-suite | unsupported: no lenient mark conventions in go-testing, testify, testify-suite | unsupported: no ambient read rows in go-testing, testify, testify-suite |
| Python (`py`) | `.py` | `numpy`, `numpy-testing`, `pytest`, `pytest-fixtures`, `python-builtins`, `python-mock-patch`, `python-tempfile`, `python-warnings`, `unittest`, `unittest-mock` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no detached execution conventions in numpy, numpy-testing, pytest, pytest-fixtures, python-builtins, python-mock-patch, python-tempfile, python-warnings, unittest, unittest-mock | unsupported: no snapshot conventions in numpy, numpy-testing, pytest, pytest-fixtures, python-builtins, python-mock-patch, python-tempfile, python-warnings, unittest, unittest-mock | supported | supported | unsupported: no ambient read rows in numpy, numpy-testing, pytest, pytest-fixtures, python-builtins, python-mock-patch, python-tempfile, python-warnings, unittest, unittest-mock |
| JavaScript (`js`) | `.js`, `.jsx`, `.mjs`, `.cjs` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no lenient mark conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | unsupported: no ambient read rows in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners |
| TypeScript (`ts`) | `.ts`, `.mts`, `.cts` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no lenient mark conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | unsupported: no ambient read rows in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners |
| TSX (`tsx`) | `.tsx` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no lenient mark conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | unsupported: no ambient read rows in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners |
| Rust (`rs`) | `.rs` | `assert-matches`, `pretty-assertions`, `rust-assert`, `similar-asserts`, `unittest-mock` | supported | supported | supported | unsupported: standard #[test] functions have no built-in setup hook | unsupported: standard #[test] functions have no built-in parametrized row attribute | supported | supported | unsupported: no built-in Rust mock double setup | supported | unsupported: no root failure types in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock | unsupported: no detached execution conventions in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock | unsupported: no snapshot conventions in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock | unsupported: no tolerance conventions in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock | unsupported: no lenient mark conventions in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock | unsupported: no ambient read rows in assert-matches, pretty-assertions, rust-assert, similar-asserts, unittest-mock |
| Java (`java`) | `.java` | `assertj`, `hamcrest`, `junit4`, `junit5`, `mockito`, `testng`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no root failure types in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no detached execution conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no snapshot conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no tolerance conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no lenient mark conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no ambient read rows in assertj, hamcrest, junit4, junit5, mockito, testng, truth |
| Kotlin (`kt`) | `.kt` | `assertj`, `hamcrest`, `junit4`, `junit5`, `kotest`, `kotlin-test`, `mockito`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no root failure types in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no detached execution conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no snapshot conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no tolerance conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no lenient mark conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no ambient read rows in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth |
| C# (`cs`) | `.cs` | `fluentassertions`, `moq`, `mstest`, `nunit`, `shouldly`, `xunit` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no root failure types in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no detached execution conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no snapshot conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no tolerance conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no lenient mark conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no ambient read rows in fluentassertions, moq, mstest, nunit, shouldly, xunit |
| Ruby (`rb`) | `.rb` | `minitest`, `minitest-spec`, `rspec` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on rb | unsupported: no detached execution conventions in minitest, minitest-spec, rspec | unsupported: no snapshot conventions in minitest, minitest-spec, rspec | unsupported: no tolerance conventions in minitest, minitest-spec, rspec | unsupported: no lenient mark conventions in minitest, minitest-spec, rspec | unsupported: no ambient read rows in minitest, minitest-spec, rspec |
| PHP (`php`) | `.php` | `pest`, `phpunit` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on php | unsupported: no detached execution conventions in pest, phpunit | unsupported: no snapshot conventions in pest, phpunit | supported | unsupported: no lenient mark conventions in pest, phpunit | unsupported: no ambient read rows in pest, phpunit |
| Swift (`swift`) | `.swift` | `swift-testing`, `xctest` | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Swift mock framework table | supported | unsupported: no root failure types in swift-testing, xctest | unsupported: no detached execution conventions in swift-testing, xctest | unsupported: no snapshot conventions in swift-testing, xctest | unsupported: no tolerance conventions in swift-testing, xctest | unsupported: no lenient mark conventions in swift-testing, xctest | unsupported: no ambient read rows in swift-testing, xctest |
| C++ (`cpp`) | `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.hxx`, `.hh` | `catch2`, `doctest`, `gmock`, `gtest` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no root failure types in catch2, doctest, gmock, gtest | unsupported: no detached execution conventions in catch2, doctest, gmock, gtest | unsupported: no snapshot conventions in catch2, doctest, gmock, gtest | supported | unsupported: no lenient mark conventions in catch2, doctest, gmock, gtest | unsupported: no ambient read rows in catch2, doctest, gmock, gtest |
<!-- END GENERATED: thinmint languages --format markdown -->

Generated from registered adapters and framework tables with `thinmint languages --format markdown`. See [adapter registrations](../internal/graph/adapter.go), [file discovery](../internal/graph/parser.go), [declarations](../internal/graph/discover.go), [framework operands](../internal/graph/assert.go) and the [paired capability fixtures](../internal/graph/capability_matrix_test.go). Optional [checker-assisted bindings](resolution.md) are available for Go, JavaScript, TypeScript and TSX without project configuration or transpilation. Framework recognition is structural. A user-defined API with a familiar call shape can be ambiguous. All registered surfaces share the rule catalog. The facts available for individual constructs vary.

## Revision selection

Use `thinmint scan --changed HEAD` for a working-tree review. Use `--at REV` to read committed blobs, optionally with `--changed BASE` to compare two commits. Neither committed snapshot depends on local edits or index state. Paths select literal files and directories in the target tree.

[Selection](../internal/engine/scan.go) assigns one reason per declaration in the order below. With a base revision, `--direct` keeps only added and modified declarations.

| Reason | Selection |
| --- | --- |
| moved | A unique, byte-identical whole file moved and its original path disappeared. |
| modified | A paired declaration changed bytes or skip state. Python decorators and Rust test attributes participate. Formatting edits inside a declaration count. |
| ambiguous | Duplicate names, ambiguous file moves or parse loss prevent reliable pairing of an unmatched declaration. |
| added | No corresponding base declaration was identified. A rename can appear as an addition. |
| dependency | A recognized dependency changed on either side. Resolution is file-level, so this is a review lead. |
| file-only | Shared file context such as imports, fixtures or surrounding setup changed, or an unreadable file makes exclusion unsafe. |

[Parse loss](diagnostics.md) on either side prevents pairing. Simple line shifts and edits confined to siblings usually drop out. Nested tests can share setup, and editing a nested test can change its enclosing declaration. Added or ambiguous tests cannot establish weakening. Deleted tests have no current declaration.

## Interpreting evidence

- **Value flow.** Aliases can share a binding. Separate calls have distinct results. [Assertion slices](slices.md) trace dependencies, [function summaries](summaries.md) follow helpers and [operation observations](operation-observations.md) show what each call contributes.
- **Paths.** A production invariant unknown to thinmint may exclude a modeled path at runtime.
- **Alternative results.** [Replay](substitutions.md) tests a candidate against the modeled constraints. [Observation groups](observations.md) isolate individual outputs. Failure to construct a candidate leaves the question open.
- **Families.** [Case comparisons](domains.md) can expose interchangeable results. Review the member spans, differences in setup and omitted cases before generalizing.
- **Changes.** A source edit can affect callers and tracked reads. Unresolved imports and ambiguous renames can hide impacts. Only comparable base evidence supports a claim of lost protection.

**Result-dependent returns.** T623 requires an unchecked successful return on the equality side of a single comparison with a literal. On the opposite side the test must actually check the same resolved pure result against a different value. For example, returning when the result is zero and otherwise requiring four lets a broken implementation returning zero pass. Independent environment switches, skipped tests and unknown cleanup do not establish this path. See [the predicate](../predicates/paths.yaml).

## Extending the analyzer

First express the relationship in the [predicate library](../predicates) using existing facts. Add a primitive only when the graph exposes a relation the query language cannot express. Keep its type signature and implementation together in the engine. Extend adapters for missing facts and verify both polarities across the affected languages. Severity, advice and the decision to emit belong in [rules](../rules). Never dispatch by rule ID in an adapter or the evaluator.

## What qualifies as evidence

**A replaceable result.** For a numeric boundary check, thinmint looks for the result of a resolved production operation. It requires more than one accepted value and replays a proposed constant against compatible, directly modeled checks of that definition in the same file. Replacing an assertion predicate with true, or replacing a length operator with a convenient number, would test the assertion machinery itself. Neither is evidence for T633. The analysis cannot establish what other files or unsupported checks require.

**An independent check.** An echo observation replays the input against other modeled checks on that result, including aliases. An unrelated assertion need not disprove the echo. An independent equality on the same value can. Implication requires a complete test and a shared state between checks. Writes and potentially effectful calls invalidate that comparison.

**Comparable behavior.** Repeated calls require a resolved, pure computation over known scalar inputs. A comparison with shared setup alone cannot establish a circular oracle. Case comparisons require compatible operations, check constraints and isolated setup. Different expected values can distinguish two cases even when their assertion syntax is identical. Complex setup, captured state and unknown helpers can prevent a comparison. Read family findings as claims about the indicated cases.

**Iteration.** The path model distinguishes fixed empty inputs, one item, multiple items, symbolic inputs and unsupported bounds. It understands supported literals, integer ranges and simple helper returns. A nonempty bound rules out the empty branch. A symbolic-input witness is conditional on the iterable being empty. thinmint does not execute a fixture, prove that a registry can be empty, or assume an opaque helper has an empty result.

**Parameters.** An AST reference in a template substitution, callback, record initializer or cleanup counts as use. A whole record passed to an unknown consumer makes its field use uncertain. This protects against an unused-parameter claim without implying that the parameter affects an assertion.

See [tracked text](source.md), [circular inputs](circular.md) and [mirrored calculations and stubs](mirrors.md) for ways a check can inherit its answer from the implementation or fixture.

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

The model assumes an unknown call cannot rebind a local of its caller, touch a value it was not given or suppress the failure of a later check. A later call depends on it only through a shared receiver or argument. Reflection into the caller's frame is outside the model. A path lists unknown calls as assumptions and holds only if each returns.

An unknown can block a claim about every check in a test while leaving a local claim intact. For one result, thinmint must rule out unknown effects on that result and uncertainty covering the block or declaration. Comparisons need that evidence on both sides. [Diagnostics](diagnostics.md) still count the declaration as unresolved.

A direct call with literal inputs can have a closed set of observations even when earlier calls have unknown effects. thinmint requires a straight sequence of checks on that fresh result with literal comparison operands. Writes, unknown cleanup, other potentially interfering calls and branches prevent the local proof. The test remains incomplete. The example describes the checks if reached and gives no assurance that setup succeeds.

For Go testing helpers, thinmint also recognizes a direct panic guard and a successful return followed by unconditional fatal reporting. Optional variadic arguments may supply diagnostics when the guard is independent of that parameter. The check comes from the helper body. A local package named assert does not imply Testify semantics.

For ordinary Python iteration, thinmint carries bounds through a directly observed mapping view, literal split, enumerate and positional zip inputs. A fixed collection supplied to zip cannot prevent a shorter dynamic sibling. Module-level collection contents can change outside the test. An opaque bound does not establish an empty path.

## Repeated evidence

[Text and offline HTML](../internal/engine/review.go) show one explanation for findings on the same evaluated binding with the same scope, risk, severity and observation status. A concrete replacement takes precedence over a location alone. The other finding IDs remain visible. Use explain with any individual ID for the corresponding proof. A separately evaluated call with identical spelling has its own binding.

When an iteration counterexample and a zero-iteration bypass concern the same single loop at the same priority, text and HTML lead with the counterexample. The bypass remains available under it. Selecting just the bypass rule still shows the bypass on its own.

JSON, JSONL and SARIF keep every finding. The optional binding token is meaningful within its declaration group and scan only. Missing or ambiguous bindings stay separate. Filtering happens before display grouping.

## When a branch can skip a check

T622 requires two successful paths. One executes a check and the other passes without one. A branch that prints diagnostics and then always fails can implement the assertion itself. It cannot serve as the checked success. The unchecked branch must also be free of loop visits. thinmint models only the first iteration, so skipping a check on that iteration cannot prove that later iterations skip it.

T621 covers zero iterations separately. For Rust, thinmint tracks named local arrays and strings through supported iterator views such as `.iter().copied()` and `.chars()`. Module constants and statics with unavailable contents and opaque methods with unmodeled range selections cannot establish an empty iteration.

T201 omits a message search when the branch depends on the same source and every successful path executes that search. The guard can independently require a failure before the test examines the message.
