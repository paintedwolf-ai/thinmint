# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

> **Status boundary (target model vs. current implementation)**
>
> - **Implemented today**: `internal/graph` lowers tests into `Test`, `Check`, `Region`, `Exit`, `FlowEdge`, `Unknown`, `Path`, `Loop`, `LoopVisit`, `Value`, `Operation`, `Summary`, `Output`, and `Effect` (plus engine-constructed `Slice`, `Observation`, `ConstraintObservation`, `CheckPair`, `Family`, `Case`, `CasePair`, `Loss`, and `Change`). Every live fact in [internal/engine/registry.go](../internal/engine/registry.go) is explicitly classified as `primitive`, `derivable`, or `replay` with no default fallback, enforced by `ValidateRegistryClasses` and the `every-fact-explicitly-classified` catalog invariant. Direct value-flow (`FlowEdge`, `flow_kind`, `flows_to`), testing-handle role (`testing_handle`), first-class `Unknown` entities (`unknown_extent`, `unknown_reaches`), region/exit primitives (`Region`, `Exit`, `region_kind`, `settled`, `block_region`, `region_encloses`, `exit_kind`, `unconditional_exit`, `exit_caught`, `precedes_in_region`), check operators/variants (`check_operator`, `check_variant`), and atomic value/quantifier primitives back the YAML predicates `value.depends_on`, `value.same_origin`, `value.used`, `value.projects_from`, `check.presence`, `check.boundary`, `check.ordering`, `check.membership`, `check.positive_constant`, `check.universal`, `check.empty_input`, `check.reachable`, `check.idle`, `check.unsettled`, `check.broad_failure`, `check.competing_failure`, `check.ambiguous_failure`, and `test.reached`.
> - **Retained Go derivations**: 23 `derivable` facts remain in Go where constraint-domain entailment, structural case-key normalization, recursive AST traversal, or multi-check arithmetic cannot be expressed cleanly without speculative query-language extensions.

## Core Entities

| Target Entity | Implemented Counterpart(s) | Meaning |
| --- | --- | --- |
| `Declaration` | `Test`, `Case` | One test function, method, callback, or statically expanded table row. |
| `Region` | `Region`, `Path`, `Loop` | A lexical/control-flow scope: test body, branch, loop, handler, expected-failure scope, callback, detached scope, uninvoked closure, or cleanup. |
| `Exit` | `Exit` | A control-flow transfer leaving a region: `return`, `throw`, `fail`, `skip`, `break`, or `continue`. |
| `Call` | `Operation`, `Check` (framework call) | One invocation of a local helper, production definition, double, or framework API. |
| `Value` | `Value` | A literal, parameter, binding, projection, or call result with provenance and dependencies. |
| `Effect` | `Effect` | A state mutation, mock configuration, or interaction observable across calls. |
| `Role` | Framework table bindings (`internal/graph/frameworks`) | A typed framework table binding attaching check kind, operator, expected failure, settlement, double, wildcard, snapshot, tolerance, normalization, ambient read, lenient mark, or skip semantics to a call or attribute. |
| `Unknown` | `Unknown` (`Reason`, `Site`, `Extent`, `Call`, `Reach`) | A first-class limitation with `reason`, `site`, `extent` (`call`, `variable`, `construct`, `declaration`, `file`), and affected entities. |

## Three-Valued Semantics Under Unknown

- Every relation returns `true`, `false`, or `unknown`.
- Absence of a positive fact never collapses to `false` when an `Unknown` covers the relevant extent: quantifiers over incomplete collections (`Test.checks`, `Operation.observations`, `Slice.operations`, etc.) and reachability queries (`check.reachable`) return `unknown` rather than `false`.
- Completeness conditions (`complete` and `about`) are true or unknown and never false. An unknown that could hide a check leaves the claim unknown under any negation or predicate call.
- `Test.patches` lists modeled patch calls, including those whose target or effect is unresolved. It is incomplete when an unresolved call could install another.
- Conjunction (`all`), disjunction (`any`), negation (`not`), and bounded quantifiers (`exists`, `every`, `none`) follow Kleene three-valued logic so refining any `unknown` to `true` or `false` is monotone.

## Fact Classification

Every fact registered in [internal/engine/registry.go](../internal/engine/registry.go) declares an explicit class (no default fallback; unclassified registrations fail `ValidateRegistryClasses` and `test/invariants/catalog`):

- **`primitive`** (86 facts): structural facts emitted directly by adapters, graph lowering, framework role tables, or completeness/unknown tracking.
- **`derivable`** (23 facts): remaining composite, recursive, arithmetic, or constraint-domain derivations kept in Go (domain-entailment solver facts `implies`/`nonexact`/`strict_subset`/`equivalent_domain`, structural case-key comparisons, recursive `scalar_projection`, `wide_tolerance`, `normalized_equality`, `joint_path`, `complementary`, `lost_oracle`, `independently_constrains`, `observes_effect`, `independent_expectation`, `isolated_result`, `identity_projection`, and `equivalent`).
- **`replay`** (14 facts): static witness-replay and alternative-answer simulation predicates (including revision-replay `accepts_before`/`accepts_after` and literal-consistency `consistent`).

Total live registered facts: **123** (`86` primitive + `23` derivable + `14` replay).

### Complete Live Registry Inventory

#### 1. Primitive Facts (86)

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
| `on_modeled_path` | `(Test, Check)` | `true` if `Check` executes on a modeled path before any construct unknown; `unknown` if body control flow is incomplete, no paths are modeled, or an unknown path precedes `Check` |
| `all_paths_exit_before` | `(Test, Check)` | `true` if every modeled path terminates via `return`/`fail`/`skip`/uncaught `throw` before `Check`; `unknown` if body control flow is incomplete, no paths are modeled, or any path is unknown |
| `modeled_check` | `(Check)` | `unknown` if `Check.Kind == "condition"` or `Check.Inert`; `true` otherwise |
| `flow_kind` | `(FlowEdge, FlowKind)` | Never `unknown` (`def_use`, `arg_param`, `receiver_member`, `result_consumer`) |
| `flows_to` | `(Value, Value)` | `true` if the `Test.Flows` backward slice reaches the source by resolved steps; `unknown` if every route crosses the inputs of an unresolved call, or the slice hits an unknown value or the 4096-node bound; `false` otherwise |
| `input_to` | `(Value, Value)` | `true` if the backward slice reaches the source by any step, including the inputs of an unresolved call; `unknown` if the slice hits an unknown value or the 4096-node bound; `false` otherwise |
| `unknown_extent` | `(Unknown, UnknownExtent)` | Never `unknown` (`call`, `variable`, `construct`, `declaration`) |
| `unknown_reaches` | `(Unknown, Value)` | `true` if `Unknown.Reaches(value)` holds; `unknown` if `Unknown.Extent > VariableExtent` or reach traversal hits an unknown value or the 4096-node bound; `false` otherwise |
| `skipped` | `(Test)` | Never `unknown` (static skip role on declaration) |
| `has_subtests` | `(Test)` | Never `unknown` (structural discovery of nested subtests) |
| `explicit_failure` | `(Test)` | `true` if a modeled path ends in an uncaught `fail` or `throw` statement written in the test or a resolved helper, excluding a call that may throw; `unknown` if body control flow is incomplete or no paths are modeled |
| `lenient_mark` | `(Test)` | Never `unknown` (declaration carries a lenient expected-failure mark role) |
| `check_kind` | `(Check, ObservationKind)` | `unknown` if `Check.Kind == "condition"` |
| `check_operator` | `(Check, OperatorKind)` | `unknown` if `Check.Kind == "condition"` (except `inert`, which is definite `false` on real conditions) |
| `check_variant` | `(Check, CheckVariant)` | Never `unknown` (`always_true`/`negated`/`pattern_message`/`presence_true`/`presence_false`) |
| `direct_operands` | `(Check)` | `unknown` if original operand spellings are unavailable |
| `same_spelling` | `(Check)` | Never `unknown` (compares parsed operand spellings) |
| `root_failure` | `(Check)` | `unknown` if expected-failure contract is unresolved or filtered by unmodeled predicate |
| `binds_caught` | `(Check)` | Never `unknown` (expected-failure region binds the caught error/exception to a local variable) |
| `single_operand` | `(Check)` | Never `unknown` (`len(Check.Operands) == 1`) |
| `binary_operands` | `(Check)` | Never `unknown` (`len(Check.Operands) == 2`) |
| `has_controls` | `(Check)` | Never `unknown` (`len(Check.Controls) > 0`) |
| `tracked_expectation` | `(Check)` | Never `unknown` (snapshot check backed by a tracked snapshot file) |
| `inspects_caught` | `(Check, Check)` | `true` if second check inspects the caught error/exception bound by the first expected-failure check |
| `establishes` | `(ConstraintObservation, ObservationKind)` | `unknown` if `ConstraintObservation.uncertain` |
| `direct_observation` | `(ConstraintObservation)` | `unknown` if `ConstraintObservation.uncertain` |
| `true_literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `member_call` | `(Value)` | `unknown` if `Value.Unknown` |
| `size` | `(Value)` | `unknown` if `Value.Unknown` |
| `member` | `(Value)` | `unknown` if `Value.Unknown` |
| `call_value` | `(Value)` | `unknown` if `Value.Unknown` |
| `used` | `(Value)` | `unknown` if `Value.Unknown` |
| `collection` | `(Value)` | `unknown` if `Value.Unknown` |
| `null_literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `nullable_lookup` | `(Value)` | `unknown` if `Value.Unknown` |
| `error_result` | `(Value)` | `unknown` if `Value.Unknown` |
| `literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `immutable` | `(Value)` | `unknown` if `Value.Unknown` |
| `tracked_read` | `(Value)` | Never `unknown` (tracks static read from repository file) |
| `killed` | `(Value)` | `unknown` if `Value.Unknown` |
| `text` | `(Value)` | `unknown` if `Value.Unknown` |
| `empty_value` | `(Value)` | `unknown` if `Value.Unknown` |
| `always_truthy` | `(Value)` | `unknown` if `Value.Unknown` |
| `possibly_empty_iterable` | `(Value)` | `unknown` if `Value.Unknown` or `graph.EmptyIteration` returns `known == false` |
| `boolean` | `(Value)` | `unknown` if `Value.Unknown` |
| `number` | `(Value)` | `unknown` if `Value.Unknown` |
| `wildcard` | `(Value)` | `unknown` if `Value.Unknown` |
| `ambient` | `(Value)` | Never `unknown` (framework table ambient-read role) |
| `testing_handle` | `(Value)` | Never `unknown` (resolved framework testing handle role, e.g., `*testing.T`) |
| `double_derived` | `(Value)` | `unknown` if `Value.Unknown` or producing `Value.Origin.Unknown` (distinguishes missing `Origin == nil` from unresolved `Origin.Unknown`) |
| `quantifier_kind` | `(Value, QuantifierKind)` | `unknown` if `Value.Unknown` (`all`/`any`) |
| `same_value` | `(Value, Value)` | `true`/`false` for identical node or both literals; `unknown` otherwise |
| `same_view` | `(Value, Value)` | Never `unknown` (structural text/view equivalence) |
| `message_of` | `(Value, Value)` | Never `unknown` (structural diagnostic message relation) |
| `observations_complete` | `(Operation)` | `unknown` if `Operation` observations field is incomplete; `true` otherwise |
| `production` | `(Operation)` | Never `unknown` (resolved non-test target classification) |
| `pure` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `total` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `transforms` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `mock_setup` | `(Operation)` | Never `unknown` (framework mock/patch setup role) |
| `fallible` | `(Operation)` | Never `unknown` (`!Operation.Total && !Operation.MockSetup`) |
| `multi_failure_exit` | `(Operation)` | Never `unknown` (`len(Operation.FailureExits) >= 2`) |
| `same_target` | `(Operation, Operation)` | `unknown` if either `Operation.Target == ""` |
| `same_inputs` | `(Operation, Operation)` | `unknown` if either operation has unknown/uncomparable arguments |
| `same_state` | `(Operation, Operation)` | `true` if both calls are closed/pure; `unknown` otherwise |
| `replaces` | `(Operation, Operation)` | `true` if the patch is active at the call, overwrites the binding the call reads its callee from, and installs a double proved not to reach the original; `false` if the first operation is a resolved call that installs nothing, the patch is inactive or calls through, or the call reads another binding; `unknown` for a dynamic or ambiguous target, an unproven interval or double, or an unresolved first operation |
| `within_production` | `(Operation)` | Never `unknown` (the call runs inside a resolved production call) |
| `returned_expression` | `(Operation, Value)` | `unknown` if operation summary or returned expression is incomplete |
| `configured_value` | `(Operation, Value)` | `unknown` if operation or configuration is unknown, arity is not 1, or either operand is non-literal (`false` on async responses or distinct literals) |
| `iterated_membership` | `(Operation, Loop)` | `unknown` if loop checks or membership target are incomplete |
| `summarized` | `(Summary)` | Never `unknown` (`Summary.Complete`) |
| `resolved_output` | `(Output)` | Never `unknown` (`Output.Complete`) |
| `escapes` | `(Effect)` | Never `unknown` (`Effect.Escapes`) |
| `has_subject` | `(Effect)` | Never `unknown` (`Effect.Subject != nil`) |
| `equality_branch` | `(Path)` | `unknown` if `Path.Unknown`, guard nil/unknown, or non-equality operator |
| `item_iteration` | `(Loop)` | Never `unknown` (`Loop.Items`) |
| `truncating_loop` | `(Loop)` | Never `unknown` (`Loop.Truncating`) |

#### 2. Replay Facts (14)

| Fact | Signature | Unknown & Definite-False Semantics |
| --- | --- | --- |
| `accepts` | `(Test, Value, ScalarSubstitute)` | For exhaustive finite modes (`argument` with `<=256` literal args, `success` on boolean results, `empty` via `emptyCandidate`), returns `true` if a candidate passes, definite `false` when every in-domain candidate is definitively rejected (or `success` on non-boolean result), and `unknown` if any candidate is non-literal, unavailable, unmodeled, or exceeds budget (`>4096` bytes). For non-exhaustive `constant`, returns `true` if a candidate passes and `unknown` otherwise. |
| `accepts_observation` | `(Observation, ObservationSubstitute)` | `true` when substitute satisfies observation group; `unknown` otherwise |
| `accepts_iteration` | `(Test, Loop)` | `true` when constant-iteration proof succeeds; `unknown` otherwise |
| `accepts_sequence` | `(Test, Value)` | `true` when sequence replacement passes all checks; `unknown` otherwise |
| `accepts_pair` | `(CasePair, PairSubstitute)` | `true` when constant/swapped pair replay succeeds; `unknown` otherwise |
| `accepts_family` | `(Family, FamilySubstitute)` | `true` when family substitute satisfies all cases; `unknown` otherwise |
| `accepts_effect` | `(Test, Operation, EffectSubstitute)` | `true` when omitting write passes all checks; `unknown` otherwise |
| `accepts_comparison` | `(Test, Check, ComparisonSubstitute)` | `true` when `both_missing` passes comparison; `unknown` otherwise |
| `accepts_literal` | `(Check, Value)` | `true`/`false` by replaying literal against lowered check predicate; `unknown` if check unsupported, candidate non-literal, or subject unknown/killed/type-mismatched |
| `accepts_before` | `(Change, Value)` | `true`/`false` by replaying literal against `before` test requirements; `unknown` if value non-literal or prior requirements unavailable |
| `accepts_after` | `(Change, Value)` | `true`/`false` by replaying literal against `after` test requirements; `unknown` if value non-literal, subject changed, or updated requirements unavailable |
| `consistent` | `(Test, Value, Value)` | `true`/`false` by checking whether second value's literal satisfies all modeled checks on first value; `unknown` if second value non-literal or replay inconclusive |
| `alternatives` | `(Test, Value)` | `true`/`false` from alternative-return analysis; `unknown` if incomplete |
| `file_constant` | `(Test, Value)` | `true` when file-level constant witness validates; `unknown` otherwise |

#### 3. Retained Derivable Facts (23)

These 23 facts remain in Go because they implement constraint-domain entailment solving, normalized cross-case structural key comparisons, recursive AST/tree projections, or numeric tolerance/multi-check derivations:

| Fact | Signature | Semantics | Unknown Semantics |
| --- | --- | --- | --- |
| `joint_path` | `(Test)` | All checks share a single joint feasible path covering the test | `unknown` if `Test.Widest() > VariableExtent` |
| `complementary` | `(Check, Value)` | The check holds wherever the guard is false. Covers equality in either operand order, truthiness of the checked value, negation, conjunction and disjunction | `unknown` if the check is a `condition`, the guard is `Unknown` or is itself an unresolved call, or it reads the checked value in a way that is not compared; `false` if the guard states the same relation or concerns other values |
| `implies` | `(Check, Check)` | Left check logically entails right check on the same subject via scalar constraint domain | `unknown` if either check is `condition` or subject unknown |
| `lost_oracle` | `(Check, Check)` | Both checks are `equal` with no controls on `sameSubject`, and `after`'s second operand became the same binding or a pure, total, production call with identical literal arguments | `unknown` if checks are not `equal`, controls present, subject differs, or callee purity/totality/arguments unprovable |
| `independently_constrains` | `(Check, Operation)` | Non-condition check with at least one operand depending on `op.Results` and either single operand or another operand independent of `op.Results` | `unknown` if `c.Kind == "condition"`, `op.Results` empty, or dependency is `unknown` |
| `observes_effect` | `(Check, Operation)` | Non-condition check observing an effect subject of `op.Effects` (non-empty, non-escaping, with subject) via an operand outside `op.Results` | `unknown` if `c.Kind == "condition"`, any effect escapes/lacks subject, `op.Effects` empty, or dependency is `unknown` |
| `wide_tolerance` | `(Test, Check)` | Numeric tolerance check whose parsed delta/rtol exceeds strict bound | `unknown` if tolerance argument is non-literal or unmodeled |
| `normalized_equality` | `(Test, Check)` | Equality check comparing normalized/canonicalized forms (rejecting locally shadowed normalization helpers) | `unknown` if normalizer call is shadowed/imported/rebound or normalized inner value/origin is `Unknown` |
| `independent_expectation` | `(ConstraintObservation)` | Observation compares against an expectation independent of the operation's result (literal, type/null, or sequence of literals) | `unknown` if `co.uncertain`, `expected` unknown/killed, or independence unprovable |
| `isolated_result` | `(Observation)` | Observation group whose result is not aliased/written elsewhere | `unknown` if the test's checks are incomplete or `obs.result` unknown |
| `identity_projection` | `(Value, Value)` | Reversible round-trip projection wrapping `target` (`len(Args) == 1 && len(Args[0].Args) == 1 && Args[0].Args[0] == target`) | `unknown` if `Value.Unknown` |
| `equivalent` | `(Operation, Operation)` | Matching resolved `Target`, equal `WriteState` epoch, equal argument count, and pairwise `structurallyEqualValue` on all arguments | `unknown` if either target empty or any argument equality is `unknown` |
| `scalar_projection` | `(Operation, Value)` | `len(op.Results) == 1` and recursive `scalarTree(v, op.Results[0], depth <= 16)` | `unknown` if `Operation.Unknown` or `len(op.Results) != 1` |
| `nonexact` | `(Case)` | `requirements(case)` succeeds and contains no constraint with `op == "equal"` | `unknown` if `requirements(case)` fails |
| `strict_subset` | `(Case, Case)` | `strong` (arg 0) strictly entails `weak` (arg 1): matching kind, `preserves(strong, weak)`, and witness candidate rejected by `strong` and accepted by `weak` | `false` if bidirectional `preserves` holds; `unknown` if requirements unavailable, kinds differ, or inclusion unprovable |
| `varying_input` | `(Case, Case)` | Same declaration span, non-empty equal-length `Parameters`, equal-length literal `Origin.Arguments`, and at least one differing argument at the same parameter index | `false` if spans/counts differ or no parameter varies; `unknown` if origins/counts missing or any argument non-literal |
| `equivalent_domain` | `(Case, Case)` | Matching `requirements.kind` and bidirectional `preserves(left, right) && preserves(right, left)` | `true` if bidirectional inclusion holds; `unknown` otherwise |
| `same_shape` | `(Case, Case)` | Sorted normalized check-shape keys match (`checksKey(a, true) == checksKey(b, true)`) | `unknown` if `!Supports(producer)` on either case |
| `same_setup` | `(Case, Case)` | Both cases are isolated (single closed producer operation, single path, modeled requirements) | `true` if both isolated; `unknown` otherwise |
| `same_slice` | `(Case, Case)` | Both cases isolated with matching resolved `Origin.Target` and identical multiset of lowered result constraints (`sameContract`) | `unknown` if not isolated, targets differ, or requirements unavailable; `false` if constraint multisets differ |
| `same_expression` | `(Case, Case)` | Sorted exact check keys match (`checksKey(a, false) == checksKey(b, false)`) | `unknown` if `!Supports(producer)` on either case |
| `same_operation` | `(Case, Case)` | Both cases support producer with matching non-empty `Origin.Target` | `unknown` if `!Supports`, missing producer/origin, or empty target |
| `distinct_inputs` | `(Case, Case)` | Kleene negation of `equalInputs(x.Origin, y.Origin)` on case producers | `true`/`false` from `equalInputs`; `unknown` if `equalInputs == Unknown` or origins missing |
