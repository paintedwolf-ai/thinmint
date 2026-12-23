# How thinmint analyzes a checkout

## Pipeline

1. The repository reader asks Git for tracked entries. Revision comparisons use raw commit blobs, without checkout, smudge filters or project build commands. A tracked content search relies on membership in the selected snapshot. It does not verify that the searched text occurs.
2. [Adapters](../internal/graph) lower Tree-sitter nodes into declarations, checks, operations, control flow and value dependencies. Parser trees are freed after each file. A shared definition index lets workers lower one test file at a time. A declaration can expand into multiple static cases.
3. [The compiler](../internal/query) reads YAML and JSON modules into one typed plan. It resolves named predicate calls and validates selectors against the [registry](../internal/engine/registry.go). The generic evaluator uses three truth values and bounded quantification.
4. [The analysis engine](../internal/engine) supplies facts about the test graph, families of similar cases and revision pairs. A positive proof can provide source spans, a feasible path or a replayed alternative result. Reports group evidence by declaration. Order is independent of worker scheduling.

## Supported surfaces

<!-- BEGIN GENERATED: thinmint languages --format markdown -->
| Surface | Extensions | Frameworks | Declarations | Checks | Fatality | Setup scope | Declared rows | Branches and loops | Regions and exits | Value flow | Unknowns | Interactions | Receiver methods | Expected failures | Settlement | Snapshots | Tolerances | Ambient reads | Size projections | Auto-member doubles | Target patching | Universal quantifiers | Membership probes | Text boundaries |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go (`go`) | `.go` | `go-testing`, `testify`, `testify-suite` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Go mock framework table | supported | unsupported: root failure types not lowered on go | supported | unsupported: no snapshot conventions in go-testing, testify, testify-suite | supported | supported | supported | unsupported: no auto-member double conventions in go-testing, testify, testify-suite | unsupported: no target patching conventions on go | supported | supported | supported |
| Python (`py`) | `.py` | `numpy`, `numpy-testing`, `pytest`, `pytest-fixtures`, `python-builtins`, `python-mock-patch`, `python-tempfile`, `python-warnings`, `unittest`, `unittest-mock` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no detached execution conventions in numpy, numpy-testing, pytest, pytest-fixtures, python-builtins, python-mock-patch, python-tempfile, python-warnings, unittest, unittest-mock | unsupported: no snapshot conventions in numpy, numpy-testing, pytest, pytest-fixtures, python-builtins, python-mock-patch, python-tempfile, python-warnings, unittest, unittest-mock | supported | supported | supported | supported | supported | supported | supported | supported |
| JavaScript (`js`) | `.js`, `.jsx`, `.mjs`, `.cjs` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no auto-member double conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | supported | supported | supported | supported |
| TypeScript (`ts`) | `.ts`, `.mts`, `.cts` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no auto-member double conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | supported | supported | supported | supported |
| TSX (`tsx`) | `.tsx` | `chai-assert`, `chai-expect`, `console`, `expect`, `expect-type`, `node-assert`, `tape`, `testing-library`, `unittest-mock`, `web-runners` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no auto-member double conventions in chai-assert, chai-expect, console, expect, expect-type, node-assert, tape, testing-library, unittest-mock, web-runners | supported | supported | supported | supported |
| Rust (`rs`) | `.rs` | `assert-matches`, `pretty-assertions`, `quickcheck`, `rust-assert`, `similar-asserts`, `unittest-mock` | supported | supported | supported | unsupported: standard #[test] functions have no built-in setup hook | unsupported: standard #[test] functions have no built-in parametrized row attribute | supported | supported | supported | supported | unsupported: no built-in Rust mock double setup | supported | supported | unsupported: no detached execution conventions in assert-matches, pretty-assertions, quickcheck, rust-assert, similar-asserts, unittest-mock | unsupported: no snapshot conventions in assert-matches, pretty-assertions, quickcheck, rust-assert, similar-asserts, unittest-mock | unsupported: no tolerance conventions in assert-matches, pretty-assertions, quickcheck, rust-assert, similar-asserts, unittest-mock | supported | supported | unsupported: no auto-member double conventions in assert-matches, pretty-assertions, quickcheck, rust-assert, similar-asserts, unittest-mock | unsupported: no target patching conventions on rs | supported | supported | supported |
| Java (`java`) | `.java` | `assertj`, `hamcrest`, `junit4`, `junit5`, `mockito`, `testng`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on java | unsupported: no detached execution conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no snapshot conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | supported | supported | supported | unsupported: no auto-member double conventions in assertj, hamcrest, junit4, junit5, mockito, testng, truth | unsupported: no target patching conventions on java | unsupported: no universal quantifier hook registered on java | unsupported: no membership probe hook registered on java | unsupported: no text boundary hook registered on java |
| Kotlin (`kt`) | `.kt` | `assertj`, `hamcrest`, `junit4`, `junit5`, `kotest`, `kotlin-test`, `mockito`, `truth` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on kt | unsupported: no detached execution conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no snapshot conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | supported | supported | supported | unsupported: no auto-member double conventions in assertj, hamcrest, junit4, junit5, kotest, kotlin-test, mockito, truth | unsupported: no target patching conventions on kt | unsupported: no universal quantifier hook registered on kt | unsupported: no membership probe hook registered on kt | unsupported: no text boundary hook registered on kt |
| C# (`cs`) | `.cs` | `fluentassertions`, `moq`, `mstest`, `nunit`, `shouldly`, `xunit` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on cs | unsupported: no detached execution conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no snapshot conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | supported | supported | supported | unsupported: no auto-member double conventions in fluentassertions, moq, mstest, nunit, shouldly, xunit | unsupported: no target patching conventions on cs | unsupported: no universal quantifier hook registered on cs | unsupported: no membership probe hook registered on cs | unsupported: no text boundary hook registered on cs |
| Ruby (`rb`) | `.rb` | `minitest`, `minitest-spec`, `rspec` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on rb | unsupported: no detached execution conventions in minitest, minitest-spec, rspec | unsupported: no snapshot conventions in minitest, minitest-spec, rspec | supported | supported | supported | supported | unsupported: no target patching conventions on rb | unsupported: no universal quantifier hook registered on rb | unsupported: no membership probe hook registered on rb | unsupported: no text boundary hook registered on rb |
| PHP (`php`) | `.php` | `pest`, `phpunit` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on php | unsupported: no detached execution conventions in pest, phpunit | unsupported: pest snapshot layout (.pest/snapshots/) not modeled | supported | supported | supported | unsupported: no auto-member double conventions in pest, phpunit | unsupported: no target patching conventions on php | unsupported: no universal quantifier hook registered on php | unsupported: no membership probe hook registered on php | unsupported: no text boundary hook registered on php |
| Swift (`swift`) | `.swift` | `swift-testing`, `xctest` | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: no built-in Swift mock framework table | supported | unsupported: root failure types not lowered on swift | unsupported: no detached execution conventions in swift-testing, xctest | unsupported: no snapshot conventions in swift-testing, xctest | supported | unsupported: no ambient read convention registered on swift | supported | unsupported: no auto-member double conventions in swift-testing, xctest | unsupported: no target patching conventions on swift | unsupported: no universal quantifier hook registered on swift | unsupported: no membership probe hook registered on swift | unsupported: no text boundary hook registered on swift |
| C++ (`cpp`) | `.cc`, `.cpp`, `.cxx`, `.h`, `.hpp`, `.hxx`, `.hh` | `catch2`, `doctest`, `gmock`, `gtest` | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | supported | unsupported: root failure types not lowered on cpp | unsupported: no detached execution conventions in catch2, doctest, gmock, gtest | unsupported: no snapshot conventions in catch2, doctest, gmock, gtest | supported | supported | supported | unsupported: no auto-member double conventions in catch2, doctest, gmock, gtest | unsupported: no target patching conventions on cpp | unsupported: no universal quantifier hook registered on cpp | unsupported: no membership probe hook registered on cpp | unsupported: no text boundary hook registered on cpp |
<!-- END GENERATED: thinmint languages --format markdown -->

A rule works in a language if its examples there show it: one that must match, one that must be clear, and each with the outcome it expects. An example that comes out unknown shows nothing, since a rule that is always unknown would never report. Where a rule does not work, the reason is under `unsupported` in its file. `thinmint rules test` fails for a pair of rule and language with neither, and for a reason that no longer holds. A language that is not supported yet is not measured.

Run `thinmint languages --format markdown` to generate the tables. A user-defined API with a familiar call shape can be ambiguous.

## Revision selection

Use `thinmint scan --changed HEAD` for a working-tree review.

### Paths

Path arguments name literal files and directories and resolve from the working directory. Reports, finding IDs and acknowledgement lookups use paths relative to the repository root, so a finding has the same ID wherever the scan starts. Without arguments, a scan from a subdirectory reports that directory. Support definitions always come from the whole repository. thinmint requires a Git work tree and exits 2 outside one.

Only files tracked by Git are read, including staged additions. Anything inside a directory named `.git`, `.venv`, `node_modules`, `target`, `testdata`, `third_party` or `vendor` is excluded. A name from there counts as defined outside the project. Every scan reads all other files of the project, also when paths or `--changed` limit which tests it reports. A warning names source files that Git neither tracks nor ignores.

Each named path has one of three outcomes:

- **Analyzed.** At least one test file was read and parsed. Remaining gaps appear as warnings and unresolved tests.
- **Nothing to analyze.** It is a file that is not a test file, for example `README.md` or production source, or a tracked directory without test files. It is mentioned on stderr. A file holds tests if a runner reads it by its name or if it registers a test, a hook or a fixture.
- **Not analyzed.** The path might hold tests that thinmint did not read. It is a test file or directory that is untracked, excluded, a symbolic link, in a submodule, missing from the work tree or too large. This also covers test files where syntax errors reach every test, directories whose only test files are untracked, and a file that may hold tests because a name in it does not resolve. The path and reason appear as a warning, on stderr and in `run.unanalyzed_paths`.

With `--changed`, a changed file that may hold tests and could not be recognized or read counts as not analyzed too. In a scan of the whole repository such files are listed in `run.possible_tests` and as a warning, each with the name that did not resolve. The analysis is then incomplete, but `--gate` does not fail for it.

Files of a language that is [not supported yet](../internal/language/unsupported.yaml) are not read. Every report format starts with how many there are of each language, and JSON has them in `run.unsupported`. With `--changed` only changed files count. They do not fail `--gate` beside tests that were analyzed. A named path that holds such files and no analyzed test is not analyzed. The same holds for a whole repository, and for a change in which only such files could hold tests.

A path that neither exists nor is tracked, or that lies outside the repository, is an invalid request.

### Selected declarations

[Selection](../internal/engine/scan.go) assigns one reason per declaration in the order below. With a base revision, `--direct` keeps only added and modified declarations and warns about ambiguous ones it leaves out.

| Reason | Selection |
| --- | --- |
| moved | A unique, byte-identical whole file moved and its original path disappeared, or two files exchanged contents. An unchanged declaration that moved to another class or suite in its file also counts. |
| modified | The source of a paired declaration or its skip state changed. Decorators and attributes participate. Formatting does not, and a comment only if it states something, as a build line or the expected output of an example does. |
| ambiguous | Duplicate names, ambiguous file moves, a same-named test in a deleted file or parse loss prevent reliable pairing of an unmatched declaration. |
| added | No corresponding base declaration was identified. A rename can appear as an addition. |
| dependency | The declaration is the same and its facts differ, because another place in the repository changed. |
| file-only | One revision of the file could not be read. |
| sibling | The declaration and its facts are the same, and a test that rules compare it with changed, appeared or went away: another case of the same function, or another row of the same table. Only rules that look at other tests are asked about it, and it is not in the counts of the run. |

[Parse loss](diagnostics.md) on either side prevents pairing. Line shifts, comments and edits that change no fact drop out. Nested tests can share setup, and editing a nested test can change its enclosing declaration. Added or ambiguous tests cannot establish weakening. Deleted tests have no current declaration.

### Finding identity

A finding ID combines the rule, the owning declaration and the claim's subject. It contains no line numbers.

- A declaration is its path, enclosing classes, namespaces and suites, name and row values. Editing the body of a unique declaration keeps its ID. Renaming its file or moving it to another container changes the ID in full and changed scans alike.
- Declarations that share all of these are told apart by their syntax without comments and formatting. Editing one leaves the others in place. Identical copies are numbered in source order. Adding a second declaration changes the ID of the first, so its acknowledgement goes stale instead of covering the newcomer.
- A pair claim belongs to both cases. A claim about a whole family belongs to the shared producer, and a table claim to its declaration, whichever cases were selected.
- A suite with a computed label, an unmodeled wrapper and an unnamed namespace are recorded as such and never as the top level.

With `--changed`, a finding absent from the base is new only when the base comparison is complete. A bounded evaluation, an unknown base answer for the same claim or an ambiguous family member leaves it undecided. The finding stays in the report, marked `base_unknown` in JSON and listed as ambiguous in Markdown, and does not fail `--gate`. For a rule that opts into gating the run also warns. The same limits withhold a claim that a finding was resolved. When either revision of a test has a call that may hide a check, the change rules are not evaluated for it and the pair counts as unknown.

## Interpreting evidence

- **Value flow.** Aliases can share a binding. Separate calls have distinct results. [Assertion slices](slices.md) trace dependencies, [function summaries](summaries.md) follow helpers and [operation observations](operation-observations.md) show what each call contributes.
- **Paths.** A production invariant unknown to thinmint may exclude a modeled path at runtime.
- **Alternative results.** [Replay](substitutions.md) tests a candidate against the modeled constraints. Failure to construct a candidate leaves the question open.
- **Families.** [Family replay](substitutions.md) can show one answer that passes every case. Review the member spans, differences in setup and omitted cases before generalizing.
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

**Caught assertions and handler compatibility.** Path construction synthesizes a throw exit from a check only when the check's default failure behavior is explicitly grounded as throwing (`failure_mode: throw` in the framework table, or native Python/Java `assert`). Recording-only checks under default framework behavior—such as GoogleTest `EXPECT_*`/`ASSERT_*` (`throw_on_failure` defaults to `false`), XCTest `XCTAssert*`, Swift Testing `#expect`, Catch2/doctest `CHECK*`, Go `testing`/Testify, and `tape`—never synthesize a caught throw; explicit `throw`/`raise` statements do. Some assertions record the failure and then throw (`failure_mode: record_throw`): NUnit, `XCTUnwrap`, Swift Testing `#require` and Catch2/doctest `REQUIRE*`. A handler that catches the exception does not rescue the test, so these never synthesize a caught throw either. A `try`/`do` handler intercepts a throw only when the handler is conservatively proven compatible (broad or assertion-matching); narrow handlers such as Python `except ValueError:` record a `narrow exception handler` construct unknown and never claim a caught assertion.

**Tolerances.** An approximate equality keeps its actual value, expected value and tolerance, and the unit of the tolerance. The unit is a distance, a percentage of the expected value (RSpec `percent_of`, NUnit `.Percent`) or a number of decimal places (xUnit `Assert.Equal(double, double, int)`). Framework tables name the unit with `labels` for named arguments and `trailing` for overloads that differ by argument type. thinmint reads that type from literals and from declarations in the same file. When neither establishes the overload, the check is unmodeled rather than exact. A tolerance that is not a numeric literal leaves the width unknown. ULP and time-unit tolerances, custom comparers, rounding modes, negated tolerances and `Approx` from Catch2 and doctest are also unknown.

## Local evidence after opaque setup

Each construct thinmint cannot type is recorded as an unknown with a reason, a site and an extent. The diagnostics report lists them as causes.

| Extent | What it covers |
| --- | --- |
| call | A call with no summary, including an assertion with unknown semantics. It may check or change its receiver, every argument that is not an immutable literal and anything reachable from them. It returns a fresh value that depends on them, and it may fail. |
| variable | Later reads of a local that a closure assigns. |
| construct | An unknown context manager, fixture hook, unsupported control statement or unsupported mock configuration. It covers its block and the rest of the path. |
| declaration | Parse loss, a budget, an unsupported declaration, ambiguous rows or a shadowed handle. It covers the whole declaration. |

The model assumes an unknown call cannot rebind a local of its caller, touch a value it was not given or suppress the failure of a later check. A later call depends on it only through a shared receiver or argument. Reflection into the caller's frame is outside the model. A patch that outlives its test, such as one made through pytest-mock's `session_mocker`, is seen only inside the test that makes it. A path lists unknown calls as assumptions and holds only if each returns.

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

The condition must read a result that the test obtained, or an environment value such as `os.environ.get("CI")`. A wrong result can then turn the checks off, or a run can skip them and still report a pass. A condition on anything else, such as a module constant, usually says where the test applies. T622 also stays quiet when the condition reads both sides of the comparison it guards, because skipping the check may mean that they matched.

T621 covers zero iterations separately. For Rust, thinmint tracks named local arrays and strings through supported iterator views such as `.iter().copied()` and `.chars()`. Module constants and statics with unavailable contents and opaque methods with unmodeled range selections cannot establish an empty iteration.
