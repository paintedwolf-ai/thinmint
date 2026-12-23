# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

> **Status boundary (target model vs. current implementation)**
>
> - **Implemented today**: `internal/graph` lowers tests into `Test`, `Check`, `Region`, `Exit`, `FlowEdge`, `Unknown`, `Path`, `Loop`, `LoopVisit`, `Value`, `Operation`, and `Effect` (plus engine-constructed `Slice`, `ConstraintObservation`, `Family`, `Case`, `CasePair`, `Loss`, and `Change`). Every live fact in [internal/engine/registry.go](../internal/engine/registry.go) is explicitly classified as `primitive`, `derivable`, or `replay` with no default fallback, enforced by `ValidateRegistryClasses`. Direct value-flow (`FlowEdge`, `flow_kind`, `flows_to`), testing-handle role (`testing_handle`), first-class `Unknown` entities (`unknown_extent`, `unknown_reaches`), region/exit primitives (`Region`, `Exit`, `region_kind`, `settled`, `block_region`, `region_encloses`, `exit_kind`, `unconditional_exit`, `exit_caught`, `precedes_in_region`), check operators/variants (`check_operator`, `check_variant`), and atomic value/quantifier primitives back the YAML predicates `value.depends_on`, `check.presence`, `check.boundary`, `check.ordering`, `check.membership`, `check.positive_constant`, `check.universal`, `check.empty_input`, `check.reachable`, `check.idle`, `check.broad_failure`, `check.competing_failure`, `check.ambiguous_failure`, and `test.reached`.
> - **Retained Go derivations**: 10 `derivable` facts remain in Go where case comparison, dependency proofs over several checks, or tolerance arithmetic cannot be expressed cleanly without speculative query-language extensions.

## Core Entities

| Target Entity | Implemented Counterpart(s) | Meaning |
| --- | --- | --- |
| `Declaration` | `Test`, `Case` | One test function, method, callback, or statically expanded table row. |
| `Region` | `Region`, `Path`, `Loop` | A lexical/control-flow scope: test body, branch, loop, handler, expected-failure scope, callback, detached scope, uninvoked closure, or cleanup. |
| `Exit` | `Exit` | A control-flow transfer leaving a region: `return`, `throw`, `fail`, `skip`, `break`, or `continue`. |
| `Call` | `Operation`, `Check` (framework call) | One invocation of a local helper, production definition, double, or framework API. |
| `Value` | `Value` | A literal, parameter, binding, projection, or call result with provenance and dependencies. |
| `Effect` | `Effect` | A state mutation, mock configuration, or interaction observable across calls. |
| `Role` | Framework table bindings (`internal/graph/frameworks`) | A typed framework table binding attaching check kind, operator, expected failure, settlement, double, wildcard, snapshot, tolerance, ambient read, or skip semantics to a call or attribute. |
| `Unknown` | `Unknown` (`Reason`, `Site`, `Extent`, `Call`, `Reach`) | A first-class limitation with `reason`, `site`, `extent` (`call`, `variable`, `construct`, `declaration`, `file`), and affected entities. |

## Three-Valued Semantics Under Unknown

- Every relation returns `true`, `false`, or `unknown`.
- Absence of a positive fact never collapses to `false` when an `Unknown` covers the relevant extent: quantifiers over incomplete collections (`Test.checks`, `Operation.observations`, `Slice.operations`, etc.) and reachability queries (`check.reachable`) return `unknown` rather than `false`.
- Completeness conditions (`complete` and `about`) are true or unknown and never false. An unknown that could hide a check leaves the claim unknown under any negation or predicate call.
- Conjunction (`all`), disjunction (`any`), negation (`not`), and bounded quantifiers (`exists`, `every`, `none`) follow Kleene three-valued logic so refining any `unknown` to `true` or `false` is monotone.

## Fact Classification

Every fact registered in [internal/engine/registry.go](../internal/engine/registry.go) declares an explicit class (no default fallback; unclassified registrations fail `ValidateRegistryClasses`):

- **`primitive`** (79 facts): structural facts emitted directly by adapters, graph lowering, framework role tables, or completeness/unknown tracking.
- **`derivable`** (11 facts): remaining composite, recursive, arithmetic, or constraint-domain derivations kept in Go (`production_value`, `complementary`, `lost_oracle`, `independently_constrains`, `observes_effect`, `wide_tolerance`, `independent_expectation`, `nonexact`, `same_setup`, `same_operation`, `distinct_inputs`).
- **`replay`** (12 facts): static witness-replay and alternative-answer simulation predicates (including revision-replay `accepts_before`/`accepts_after` and literal-consistency `consistent`).

Total live registered facts: **102** (`79` primitive + `11` derivable + `12` replay).

### Complete Live Registry Inventory

#### 1. Primitive Facts (79)

| Fact | Signature | Unknown Semantics |
| --- | --- | --- |
| `same` | `(T, T)` | Never `unknown` (pointer/node identity) |
| `contains` | `([]T, T)` | `true` if present; `false` if absent (collection incompleteness handled by quantifiers) |
| `region_kind` | `(Region, RegionKind)` | Never `unknown` (`body`/`branch`/`loop`/`handler`/`cleanup`/`expected_failure`/`detached`/`uninvoked`) |
| `settled` | `(Region)` | Never `unknown` (`Region.Settled`) |
| `block_region` | `(Region)` | Never `unknown` (`Region.Block`) |
| `region_encloses` | `(Region, Check)` | `true` if `Check` lies in `Region` or a descendant region without crossing `handler`/`cleanup`; `unknown` if check owner is missing |
| `exit_kind` | `(Exit, ExitKind)` | Never `unknown` (`return`/`fail`/`skip`/`throw`/`break`/`continue`) |
| `unconditional_exit` | `(Exit)` | Never `unknown` (`Exit.Unconditional`) |
| `exit_caught` | `(Exit)` | Never `unknown` (`Exit.Caught`) |
| `precedes_in_region` | `(Exit, Check)` | `true` if `Exit` executes before `Check` in its region or an enclosing active region (stopping at `handler`/`cleanup`) |
| `on_modeled_path` | `(Test, Check)` | `true` if `Check` executes on a modeled path before any construct unknown; `unknown` if body control flow is incomplete, no paths are modeled, or whether a path gets to `Check` is not known |
| `all_paths_exit_before` | `(Test, Check)` | `true` if every modeled path terminates via `return`/`fail`/`skip`/uncaught `throw` before `Check`; `unknown` if body control flow is incomplete, no paths are modeled, or any path is unknown, or a path gets to `Check` only if an unresolved call throws |
| `checks_nothing_on` | `(Test, Path)` | `true` if no check runs on `Path`; `unknown` if the path is unknown, or an unknown call on it gets a value that a check could be about |
| `occurs` | `(Test, Path)` | `true` if each run on which the test passes takes `Path`, since no other path can pass; `unknown` otherwise; never `false` |
| `always_taken` | `(Test, Path)` | `true` if each run of the test takes `Path`, since no other path exists; `unknown` otherwise; never `false` |
| `modeled_check` | `(Check)` | `unknown` if `Check.Kind == "condition"` or `Check.Inert`; `true` otherwise |
| `flow_kind` | `(FlowEdge, FlowKind)` | Never `unknown` (`def_use`, `arg_param`, `receiver_member`, `result_consumer`) |
| `records` | `(Value, RecordKind)` | `true` if the row of a member says that a double keeps there the arguments of its calls (`arguments`), or only whether and how often it was called (`count`); `unknown` if the row does not say which; `Value.double` is the double |
| `same_recording` | `(Value, Value)` | `true` if both values record the same double, the first includes every operation result in the second, and at most one operation reached the double; `false` if they record different doubles or the first was taken before a later call; `unknown` if either is not a recording or multiple operations reached the double |
| `flows_to` | `(Value, Value)` | `true` if the `Test.Flows` backward slice reaches the source by resolved steps; `unknown` if every route crosses the inputs of an unresolved call, or the slice hits an unknown value or the 4096-node bound; `false` otherwise |
| `input_to` | `(Value, Value)` | `true` if the backward slice reaches the source by any step, including the inputs of an unresolved call; `unknown` if the slice hits an unknown value or the 4096-node bound; `false` otherwise |
| `unknown_extent` | `(Unknown, UnknownExtent)` | Never `unknown` (`call`, `variable`, `construct`, `declaration`) |
| `unknown_reaches` | `(Unknown, Value)` | `true` if `Unknown.Reaches(value)` holds; `unknown` if `Unknown.Extent > VariableExtent` or reach traversal hits an unknown value or the 4096-node bound; `false` otherwise |
| `skipped` | `(Test)` | Never `unknown` (static skip role on declaration) |
| `has_subtests` | `(Test)` | Never `unknown` (structural discovery of nested subtests) |
| `calls_resolved` | `(Test)` | `true` when every operation is known and no unknown is wider than one variable or is a call; `unknown` otherwise; never `false` |
| `explicit_failure` | `(Test)` | `true` if a modeled path ends in an uncaught `fail` or `throw` statement written in the test or a resolved helper, excluding a call that may throw; `unknown` if body control flow is incomplete, no paths are modeled, or the test takes a value apart that may have another number of parts |
| `check_kind` | `(Check, ObservationKind)` | `unknown` if `Check.Kind == "condition"` |
| `check_operator` | `(Check, OperatorKind)` | `unknown` if `Check.Kind == "condition"` (except `inert`, which is definite `false` on real conditions), or if `Check.Variant == "perhaps"` |
| `check_variant` | `(Check, CheckVariant)` | Never `unknown` (`always_true`/`discarded`/`negated`/`output_only`/`pattern_message`/`presence_true`/`presence_false`) |
| `direct_operands` | `(Check)` | `unknown` if original operand spellings are unavailable |
| `same_spelling` | `(Check)` | Never `unknown` (compares parsed operand spellings) |
| `root_failure` | `(Check)` | `unknown` if expected-failure contract is unresolved or filtered by unmodeled predicate |
| `binds_caught` | `(Check)` | Never `unknown` (expected-failure region binds the caught error/exception to a local variable) |
| `single_operand` | `(Check)` | Never `unknown` (`len(Check.Operands) == 1`) |
| `binary_operands` | `(Check)` | Never `unknown` (`len(Check.Operands) == 2`) |
| `has_controls` | `(Check)` | Never `unknown` (`len(Check.Controls) > 0`) |
| `inspects_caught` | `(Check, Check)` | `true` if second check inspects the caught error/exception bound by the first expected-failure check |
| `establishes` | `(ConstraintObservation, ObservationKind)` | `unknown` if `ConstraintObservation.uncertain` |
| `direct_observation` | `(ConstraintObservation)` | `unknown` if `ConstraintObservation.uncertain` |
| `weak_part` | `(ConstraintObservation)` | `unknown` if `ConstraintObservation.uncertain` |
| `true_literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `size` | `(Value)` | `unknown` if `Value.Unknown` |
| `collection` | `(Value)` | `unknown` if `Value.Unknown` |
| `null_literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `error_result` | `(Value)` | `unknown` if `Value.Unknown` |
| `literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `immutable` | `(Value)` | `unknown` if `Value.Unknown` |
| `killed` | `(Value)` | `unknown` if `Value.Unknown` |
| `text` | `(Value)` | `unknown` if `Value.Unknown` |
| `empty_value` | `(Value)` | `unknown` if `Value.Unknown` |
| `always_truthy` | `(Value)` | `unknown` if `Value.Unknown` |
| `possibly_empty_iterable` | `(Value)` | `unknown` if `Value.Unknown` or `graph.EmptyIteration` returns `known == false` |
| `boolean` | `(Value)` | `unknown` if `Value.Unknown` |
| `number` | `(Value)` | `unknown` if `Value.Unknown` |
| `wildcard` | `(Value)` | `unknown` if `Value.Unknown` or if a call that is not resolved gives `Value` |
| `ambient` | `(Value)` | Never `unknown` (framework table ambient-read role) |
| `production_value` | `(Value)` | `true` if a call of the code under test gave `Value` or one of its modules holds it, also if the test computed with it; `unknown` if a call that it comes from is not resolved or no source shows what a name stands for |
| `testing_handle` | `(Value)` | Never `unknown` (resolved framework testing handle role, e.g., `*testing.T`) |
| `double_derived` | `(Value)` | `unknown` if `Value.Unknown` or producing `Value.Origin.Unknown` (distinguishes missing `Origin == nil` from unresolved `Origin.Unknown`) |
| `quantifier_kind` | `(Value, QuantifierKind)` | `unknown` if `Value.Unknown` (`all`/`any`) |
| `same_value` | `(Value, Value)` | `true`/`false` for identical node or both literals; `unknown` otherwise |
| `observations_complete` | `(Operation)` | `unknown` if `Operation` observations field is incomplete; `true` otherwise |
| `production` | `(Operation)` | Never `unknown` (resolved non-test target classification) |
| `pure` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `total` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `mock_setup` | `(Operation)` | Never `unknown` (framework mock/patch setup role) |
| `fallible` | `(Operation)` | Never `unknown` (`!Operation.Total && !Operation.MockSetup`) |
| `multi_failure_exit` | `(Operation)` | Never `unknown` (`len(Operation.FailureExits) >= 2`) |
| `same_target` | `(Operation, Operation)` | `unknown` if either `Operation.Target == ""` |
| `same_inputs` | `(Operation, Operation)` | `unknown` if either operation has unknown/uncomparable arguments |
| `same_state` | `(Operation, Operation)` | `true` if both calls are closed/pure; `unknown` otherwise |
| `replaces` | `(Operation, Operation)` | `true` if the first patches or replaces what the second calls, and the test or a helper of it makes that call; `false` for a call that production code makes; `unknown` if either target is unresolved |
| `returned_expression` | `(Operation, Value)` | `unknown` if operation summary or returned expression is incomplete |
| `configured_value` | `(Operation, Value)` | `unknown` if operation or configuration is unknown, arity is not 1, or either operand is non-literal (`false` on async responses or distinct literals) |
| `iterated_membership` | `(Operation, Loop)` | `unknown` if loop checks or membership target are incomplete |
| `escapes` | `(Effect)` | Never `unknown` (`Effect.Escapes`) |
| `has_subject` | `(Effect)` | Never `unknown` (`Effect.Subject != nil`) |
| `equality_branch` | `(Path)` | `unknown` if `Path.Unknown`, guard nil/unknown, or non-equality operator |
| `item_iteration` | `(Loop)` | Never `unknown` (`Loop.Items`) |
| `truncating_loop` | `(Loop)` | Never `unknown` (`Loop.Truncating`) |

#### 2. Replay Facts (12)

| Fact | Signature | Unknown & Definite-False Semantics |
| --- | --- | --- |
| `accepts` | `(Test, Value, ScalarSubstitute)` | For exhaustive finite modes (`argument` with `<=256` literal args, `success` on boolean results, `empty` via `emptyCandidate`), returns `true` if a candidate passes, definite `false` when every in-domain candidate is definitively rejected (or `success` on non-boolean result), and `unknown` if any candidate is non-literal, unavailable, unmodeled, or exceeds budget (`>4096` bytes). For non-exhaustive `constant`, returns `true` if a candidate passes and `unknown` otherwise. |
| `accepts_iteration` | `(Test, Loop)` | `true` when constant-iteration proof succeeds; `unknown` otherwise |
| `accepts_sequence` | `(Test, Value)` | `true` when sequence replacement passes all checks; `unknown` otherwise |
| `accepts_family` | `(Family, FamilySubstitute)` | `true` when family substitute satisfies all cases; `unknown` otherwise |
| `accepts_effect` | `(Test, Operation, EffectSubstitute)` | `true` when omitting write passes all checks; `unknown` otherwise |
| `accepts_literal` | `(Check, Value)` | `true`/`false` by replaying literal against lowered check predicate; `unknown` if check unsupported, candidate non-literal, or subject unknown/killed/type-mismatched |
| `accepts_before` | `(Change, Value)` | `true`/`false` by replaying literal against `before` test requirements; `unknown` if value non-literal or prior requirements unavailable |
| `accepts_after` | `(Change, Value)` | `true`/`false` by replaying literal against `after` test requirements; `unknown` if value non-literal, subject changed, or updated requirements unavailable |
| `consistent` | `(Test, Value, Value)` | `true`/`false` by checking whether second value's literal satisfies all modeled checks on first value; `unknown` if second value non-literal or replay inconclusive |
| `alternatives` | `(Test, Value)` | `true`/`false` from alternative-return analysis; `unknown` if incomplete |
| `file_constant` | `(Test, Value)` | `true` when file-level constant witness validates; `unknown` otherwise |

#### 3. Retained Derivable Facts (10)

These 10 facts remain in Go because they implement case comparisons, dependency proofs over several checks, or numeric tolerance bounds:

| Fact | Signature | Semantics | Unknown Semantics |
| --- | --- | --- | --- |
| `complementary` | `(Check, Value)` | The guard is written as the direct negation of the check's equality, on the same operands in the same order | `unknown` if the check is a `condition`, or the guard or a compared operand is `Unknown`; `false` means only that the guard is not written that way, not that the branch leaves the check open |
| `lost_oracle` | `(Check, Check)` | Both checks are `equal` with no controls on `sameSubject`, and `after`'s second operand became the same binding or a pure, total, production call with identical literal arguments | `unknown` if checks are not `equal`, controls present, subject differs, or callee purity/totality/arguments unprovable |
| `independently_constrains` | `(Check, Operation)` | Non-condition check with at least one operand depending on `op.Results` and either single operand or another operand independent of `op.Results` | `unknown` if `c.Kind == "condition"`, `op.Results` empty, or dependency is `unknown` |
| `observes_effect` | `(Check, Operation)` | Non-condition check observing an effect subject of `op.Effects` (non-empty, non-escaping, with subject) via an operand outside `op.Results` | `unknown` if `c.Kind == "condition"`, any effect escapes/lacks subject, `op.Effects` empty, or dependency is `unknown` |
| `wide_tolerance` | `(Test, Check)` | Numeric tolerance check whose parsed delta/rtol exceeds strict bound | `unknown` if tolerance argument is non-literal or unmodeled |
| `independent_expectation` | `(ConstraintObservation)` | Observation compares against an expectation independent of the operation's result (literal, type/null, or sequence of literals) | `unknown` if `co.uncertain`, `expected` unknown/killed, or independence unprovable |
| `nonexact` | `(Case)` | `requirements(case)` succeeds and contains no constraint with `op == "equal"` | `unknown` if `requirements(case)` fails |
| `same_setup` | `(Case, Case)` | Both cases are isolated (single closed producer operation, single path, modeled requirements) | `true` if both isolated; `unknown` otherwise |
| `same_operation` | `(Case, Case)` | Both cases support producer with matching non-empty `Origin.Target` | `unknown` if `!Supports`, missing producer/origin, or empty target |
| `distinct_inputs` | `(Case, Case)` | Kleene negation of `equalInputs(x.Origin, y.Origin)` on case producers | `true`/`false` from `equalInputs`; `unknown` if `equalInputs == Unknown` or origins missing |
