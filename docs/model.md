# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

> **Status boundary (proposed model vs. current implementation)**
>
> - **Implemented today**: `internal/graph` lowers tests into `Test`, `Check`, `Path`, `Loop`, `LoopVisit`, `Value`, `Operation`, `Summary`, `Output`, and `Effect` (plus engine-constructed `Slice`, `Observation`, `ConstraintObservation`, `CheckPair`, `Family`, `Case`, `CasePair`, `Loss`, and `Change`). Every live fact in [internal/engine/registry.go](../internal/engine/registry.go) is explicitly classified as `primitive`, `derivable`, or `replay` with no default fallback, enforced by `ValidateRegistryClasses` and the `every-fact-explicitly-classified` catalog invariant.
> - **Proposed target model (FM02–FM07)**: Consolidates adapter output onto the 8 target entities below (`Declaration`, `Region`, `Exit`, `Call`, `Value`, `Effect`, `Role`, `Unknown`) and migrates `derivable` facts out of Go into YAML predicates once the missing primitives listed in [Missing Primitives Required Before FM07](#missing-primitives-required-before-fm07) land. This specification (FM01) changes zero runtime behavior.

## Target Entities

| Target Entity | Implemented Counterpart(s) | Meaning |
| --- | --- | --- |
| `Declaration` | `Test`, `Case` | One test function, method, callback, or statically expanded table row. |
| `Region` | `Path`, `Loop`, `Test` (partial — see gaps) | A lexical/control-flow scope: test body, branch, loop, handler, expected-failure scope, callback, detached scope, or cleanup. |
| `Exit` | `Path.EarlyReturn`, `Path.CaughtFailure`, `Check.Fatal` (partial — see gaps) | A control-flow transfer leaving a region: `return`, `throw`, `failure`, `skip`, or `process_exit`. |
| `Call` | `Operation`, `Check` (framework call) | One invocation of a local helper, production definition, double, or framework API. |
| `Value` | `Value` | A literal, parameter, binding, projection, or call result with provenance and dependencies. |
| `Effect` | `Effect` | A state mutation, mock configuration, or interaction observable across calls. |
| `Role` | Framework table bindings (`internal/graph/frameworks`) | A typed framework table binding attaching check kind, operator, expected failure, settlement, double, wildcard, snapshot, tolerance, normalization, ambient read, lenient mark, or skip semantics to a call or attribute. |
| `Unknown` | `Unknown` (`Reason`, `Site`, `Extent`, `Call`, `Reach`) | A first-class limitation with `reason`, `site`, `extent` (`call`, `variable`, `construct`, `declaration`, `file`), and affected entities. |

### Target Primitive Relations (Proposed Core)

| Relation | Typed Signature | Value Under `Unknown` |
| --- | --- | --- |
| `in_region` | `(Entity, Region)` | `unknown` if enclosing control flow has `construct`/`declaration` unknown |
| `region_kind` | `(Region, RegionKind)` | `unknown` if region construct is unmodeled |
| `exits_region` | `(Exit, Region)` | `unknown` if control-flow path budget or construct unknown covers region |
| `exit_kind` | `(Exit, ExitKind)` | `unknown` if exit transfer is dynamic/unmodeled |
| `flows_to_exit` | `(Value, Exit)` | `unknown` if value or intervening call is reached by an unknown |
| `call_role` | `(Call, RoleKind)` | `unknown` if callee is unresolved or table row is `unmodeled` |
| `check_operator` | `(Check, OperatorKind)` | `unknown` if check is lowered as `condition` |
| `depends_on` | `(Value, Value)` | `true` if static backward slice reaches target; `unknown` if slice hits an unknown value or budget; `false` otherwise |
| `origin` | `(Value, Call)` | `unknown` if binding was reassigned inside an unknown closure/construct |
| `writes_target` | `(Effect, Value)` | `unknown` if call is opaque or effect escapes |
| `reaches_unknown` | `(Entity, Unknown)` | `true` if `Unknown.Call` / `Unknown.Reach` / `Unknown.Extent` covers entity; `false` otherwise |

## Three-Valued Semantics Under Unknown

- Every relation returns `true`, `false`, or `unknown`.
- Absence of a positive fact never collapses to `false` when an `Unknown` covers the relevant extent (`closed_checks`, `observations_complete`, `reached`, `complete`).
- Conjunction (`all`), disjunction (`any`), negation (`not`), and bounded quantifiers (`exists`, `every`, `none`) follow Kleene three-valued logic so refining any `unknown` to `true` or `false` is monotone.

## Fact Classification

Every fact registered in [internal/engine/registry.go](../internal/engine/registry.go) declares an explicit class (no default fallback; unclassified registrations fail `ValidateRegistryClasses` and `test/invariants/catalog`):

- **`primitive`** (57 facts): structural facts emitted directly by adapters, graph lowering, framework role tables, or completeness/unknown tracking.
- **`derivable`** (54 facts): detector-oriented or composite facts currently computed in Go that are definable as YAML predicates over primitives (migration target: FM07).
- **`replay`** (14 facts): static witness-replay and alternative-answer simulation predicates (including revision-replay `accepts_before`/`accepts_after` and literal-consistency `consistent`; upcoming witness-replay extensions in `#105`/`#100` for typed empty witnesses and claim-class replay remain in the `replay` class without expanding `primitive`).

Total live registered facts: **125** (`57` primitive + `54` derivable + `14` replay).

### Complete Live Registry Inventory

#### 1. Primitive Facts (57)

| Fact | Signature | Unknown Semantics |
| --- | --- | --- |
| `same` | `(T, T)` | Never `unknown` (pointer/node identity) |
| `contains` | `([]T, T)` | `true` if present; `false` if absent (collection incompleteness handled by quantifiers) |
| `complete` | `(Test)` | Never `unknown` (`false` when `len(Test.Unknowns) > 0`) |
| `closed_checks` | `(Test)` | Never `unknown` (`false` when any unknown may hide a check) |
| `skipped` | `(Test)` | Never `unknown` (static skip role on declaration) |
| `has_subtests` | `(Test)` | Never `unknown` (structural discovery of nested subtests) |
| `reached` | `(Test, Value)` | `unknown` if `Test.Widest() > VariableExtent` or value nil |
| `check_kind` | `(Check, ObservationKind)` | `unknown` if `Check.Kind == "condition"` |
| `direct_operands` | `(Check)` | `unknown` if original operand spellings are unavailable |
| `same_spelling` | `(Check)` | Never `unknown` (compares parsed operand spellings) |
| `establishes` | `(ConstraintObservation, ObservationKind)` | `unknown` if `ConstraintObservation.uncertain` |
| `true_literal` | `(Value)` | `unknown` if `Value.Unknown` |
| `member_call` | `(Value)` | `unknown` if `Value.Unknown` |
| `size` | `(Value)` | `unknown` if `Value.Unknown` |
| `member` | `(Value)` | `unknown` if `Value.Unknown` |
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
| `boolean` | `(Value)` | `unknown` if `Value.Unknown` |
| `number` | `(Value)` | `unknown` if `Value.Unknown` |
| `wildcard` | `(Value)` | `unknown` if `Value.Unknown` |
| `ambient` | `(Value)` | Never `unknown` (framework table ambient-read role) |
| `depends_on` | `(Value, Value)` | `true` if backward slice reaches target; `unknown` if slice hits unknown value or 4096-node limit |
| `same_origin` | `(Value, Value)` | `unknown` if left value is `Unknown` |
| `same_value` | `(Value, Value)` | `true`/`false` for identical node or both literals; `unknown` otherwise |
| `same_view` | `(Value, Value)` | Never `unknown` (structural text/view equivalence) |
| `message_of` | `(Value, Value)` | Never `unknown` (structural diagnostic message relation) |
| `observations_complete` | `(Operation)` | `unknown` if `Operation` observations field is incomplete |
| `production` | `(Operation)` | Never `unknown` (resolved non-test target classification) |
| `pure` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `total` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `transforms` | `(Operation)` | `unknown` if `Operation.Unknown` |
| `mock_setup` | `(Operation)` | Never `unknown` (framework mock/patch setup role) |
| `same_target` | `(Operation, Operation)` | `unknown` if either `Operation.Target == ""` |
| `same_inputs` | `(Operation, Operation)` | `unknown` if either operation has unknown/uncomparable arguments |
| `same_state` | `(Operation, Operation)` | `true` if both calls are closed/pure; `unknown` otherwise |
| `returned_expression` | `(Operation, Value)` | `unknown` if operation summary or returned expression is incomplete |
| `configured_value` | `(Operation, Value)` | `unknown` if mock configuration is incomplete |
| `summarized` | `(Summary)` | Never `unknown` (`Summary.Complete`) |
| `resolved_output` | `(Output)` | Never `unknown` (`Output.Complete`) |
| `escapes` | `(Effect)` | Never `unknown` (`Effect.Escapes`) |
| `successful` | `(Path)` | `unknown` if `Path.Unknown` |
| `equality_branch` | `(Path)` | `unknown` if `Path.Unknown`, guard nil/unknown, or non-equality operator |
| `early_return` | `(Path)` | `unknown` if `Path.Unknown` |
| `conditional` | `(Path)` | `unknown` if `Path.Unknown` |
| `caught_failure` | `(Path)` | `unknown` if `Path.Unknown` |
| `handler_path` | `(Path)` | `unknown` if `Path.Unknown` |
| `item_iteration` | `(Loop)` | Never `unknown` (`Loop.Items`) |
| `truncating_loop` | `(Loop)` | Never `unknown` (`Loop.Truncating`) |

#### 2. Replay Facts (14)

| Fact | Signature | Unknown Semantics |
| --- | --- | --- |
| `accepts` | `(Test, Value, ScalarSubstitute)` | `true` only when replayed substitute passes every modeled check; `unknown` otherwise |
| `accepts_observation` | `(Observation, ObservationSubstitute)` | `true` when substitute satisfies observation group; `unknown` otherwise |
| `accepts_iteration` | `(Test, Loop)` | `true` when constant-iteration proof succeeds; `unknown` otherwise |
| `accepts_sequence` | `(Test, Value)` | `true` when sequence replacement passes all checks; `unknown` otherwise |
| `accepts_pair` | `(CasePair, PairSubstitute)` | `true` when constant/swapped pair replay succeeds; `unknown` otherwise |
| `accepts_family` | `(Family, FamilySubstitute)` | `true` when family substitute satisfies all cases; `unknown` otherwise |
| `accepts_effect` | `(Test, Operation, EffectSubstitute)` | `true` when omitting write passes all checks; `unknown` otherwise |
| `accepts_comparison` | `(Test, Check, ComparisonSubstitute)` | `true` when `both_missing` passes comparison; `unknown` otherwise |
| `accepts_literal` | `(Check, Value)` | `unknown` if check unsupported, candidate non-literal, or subject unknown/killed/type-mismatched |
| `accepts_before` | `(Change, Value)` | `unknown` if value non-literal or prior test replay inconclusive |
| `accepts_after` | `(Change, Value)` | `unknown` if value non-literal or updated test replay inconclusive |
| `consistent` | `(Test, Value, Value)` | `unknown` if second value is non-literal or replay inconclusive |
| `alternatives` | `(Test, Value)` | `unknown` if alternative return analysis is incomplete |
| `file_constant` | `(Test, Value)` | `true` when file-level constant witness validates; `unknown` otherwise |

#### 3. Derivable Facts (54) — Predicate Definitions, Unknown Semantics, and Missing Primitives

| Fact | Signature | Predicate Definition Over Primitives | Unknown Semantics | Missing Primitive(s) Before FM07 |
| --- | --- | --- | --- | --- |
| `inert` | `(Check)` | `none(exit in test.exits: exit_kind(exit, failure) and flows_to_exit(check.value, exit))` | `unknown` if control-flow region has construct/declaration unknown | `Exit`, `exit_kind`, `flows_to_exit` |
| `reachable` | `(Check)` | `not inert(check) and exists(p in test.paths: contains(p.checks, check) and not idle(check))` | `unknown` if `check_kind` unknown (`condition`), `inert`, or `Path.Unknown` | `Exit`/`Region` reachability (`idle` from dead region) |
| `positive_constant` | `(Check)` | `(check_operator(c, constant) and true_literal(c.subject)) or (check_operator(c, truthy) and always_truthy(c.subject)) or (check_operator(c, affix_or_contains) and empty_value(c.expected))` | `unknown` if operand is `Unknown` | `check_operator`, `Value.always_truthy` |
| `pattern_message` | `(Check)` | `check_role(c, message_arg) and regex_literal(c.message)` | `unknown` if `c.message` is `Unknown` | `Value.regex_literal`, `check_operator` |
| `broad_failure` | `(Check)` | `exists(r in test.regions: region_kind(r, expected_failure) and contains(r.checks, c) and role_root_type(r))` | `unknown` if expected-failure type is unresolved | `Region`, `region_kind`, `role_root_type` |
| `competing_failure` | `(Check)` | `exists(r in test.regions: region_kind(r, expected_failure) and contains(r.checks, c) and exists(a, b in r.calls: not same(a, b) and not total(a) and not total(b)))` | `unknown` if call totality in region is `unknown` | `Region`, `region_kind`, `Region.calls` |
| `ambiguous_failure` | `(Check)` | `exists(r in test.regions: region_kind(r, expected_failure) and contains(r.checks, c) and not single_throw_site(r))` | `unknown` if throwing call resolution is incomplete | `Region`, `region_kind`, `Region.calls` |
| `unsettled` | `(Check)` | `exists(r in test.regions: region_kind(r, detached) and contains(r.checks, c) and not awaited_or_settled(r))` | `unknown` if callback/async settlement is unresolved | `Region`, `region_kind(detached)`, `awaited_or_settled` |
| `tracked_expectation` | `(Check)` | `check_role(c, snapshot) and exists(f in repo.tracked: snapshot_file_for(c, f))` | `unknown` if snapshot target path is dynamic | `Role(snapshot)`, `snapshot_file_for` |
| `universal` | `(Check)` | `check_operator(c, universal_quantifier)` (e.g. `all(...)` / `.every(...)`) | `unknown` if check is `condition` | `check_operator` |
| `empty_input` | `(Check)` | `universal(c) and not exists(g in test.checks: check_kind(g, cardinality) and depends_on(g.subject, c.subject))` | `unknown` if `not closed_checks(test)` or operand `Unknown` | `check_operator` |
| `complementary` | `(Check, Value)` | `exists(p in test.paths: contains(p.checks, c) and opposite_branch_guard(p.guard, v))` | `unknown` if guard or path is `Unknown` | `Path.guard` polarity primitive (`guard_polarity`) |
| `wide_tolerance` | `(Test, Check)` | `check_role(c, tolerance) and tolerance_exceeds_bound(c)` | `unknown` if tolerance argument is non-literal/unknown | `Role(tolerance)`, `tolerance_delta` literal extraction |
| `normalized_equality` | `(Test, Check)` | `check_kind(c, equality) and exists(op in c.slice.operations: call_role(op, normalization))` | `unknown` if slice operations incomplete | `Role(normalization)` |
| `implies` | `(Check, Check)` | `same(a.subject, b.subject) and constraint_entails(a, b)` | `unknown` if either check is `condition` or subject unknown | `constraint_entails` (or replay-backed entailment) |
| `paired` | `(Check, Check)` | `same_operator(a, b) and same_operand_keys(a, b)` | Never `unknown` (structural key equality) | `check_operator`, structural operand key primitive |
| `lost_oracle` | `(Check, Check)` | `independent_operand(before) and not independent_operand(after)` | `unknown` if either operand slice is incomplete | Revision check-operand independence over `depends_on` |
| `independently_constrains` | `(Check, Operation)` | `exists(r in op.results: exists(x in c.operands: depends_on(x, r))) and (len(c.operands) == 1 or exists(y in c.operands: not exists(r in op.results: depends_on(y, r))))` | `unknown` if `c.Kind == "condition"`, `op.results` empty, or `depends_on` is `unknown` | **Directly definable today** (plus operand count check) |
| `observes_effect` | `(Check, Operation)` | `exists(e in op.effects: not escapes(e) and exists(x in c.operands: not contains(op.results, x) and depends_on(x, e.subject)))` | `unknown` if any effect escapes, lacks subject, or `depends_on` is `unknown` | **Directly definable today** |
| `verifies_invocation` | `(Check, Operation)` | `check_kind(c, effect) and exists(arg in op.arguments: exists(x in c.operands: depends_on(x, arg)))` | `unknown` if `op.arguments` empty or `depends_on` is `unknown` | **Directly definable today** (with `check_operator(interaction)`) |
| `double_derived` | `(Value)` | `value_double(v) and double_auto_members(v) and not double_configured(v) and not exists(c in v.origin.configuration)` | `unknown` if `Value.Unknown` | `Role(double)`, `double_auto_members`, `double_configured` |
| `identity_projection` | `(Value, Value)` | `reversible(v) and exists(mid in v.arguments: contains(mid.arguments, target))` | `unknown` if `Value.Unknown` | `Value.reversible` primitive |
| `projects_from` | `(Value, Value)` | `(member(v) or zero_arg_call(v)) and contains(v.dependencies, target)` | `unknown` if `Value.Unknown` | `Value.zero_arg_call` (or `len(v.arguments) == 0`) |
| `equivalent` | `(Operation, Operation)` | `same_target(a, b) and same_inputs(a, b) and same_state(a, b)` | Kleene conjunction of `same_target`, `same_inputs`, `same_state` | **Directly definable today** |
| `replaces` | `(Operation, Operation)` | `mock_setup(a) and patch_target_matches(a, b)` | `unknown` if target unresolved | `Operation.patch_target` matching primitive |
| `overwrites` | `(Operation, Value)` | `killed(v) and contains(op.results, v)` | `unknown` if `Value.Unknown` | **Directly definable today** |
| `iterated_membership` | `(Operation, Loop)` | `item_iteration(l) and exists(c in l.checks: check_kind(c, membership) and depends_on(c.subject, l.element))` | `unknown` if loop checks or membership target unknown | `Loop.collection` field exposed to query |
| `scalar_projection` | `(Operation, Value)` | `single_result(op) and scalar_tree_from(v, op.results[0])` | `unknown` if `Operation.Unknown` or `len(op.results) != 1` | Recursive scalar-tree projection primitive |
| `isolated_result` | `(Observation)` | `not killed(obs.result) and none(op in test.operations: overwrites(op, obs.result))` | `unknown` if `not closed_checks(test)` or `obs.result` unknown | `Observation` write-isolation over `Effect`/`Unknown` |
| `direct_observation` | `(ConstraintObservation)` | `same(co.check.subject, co.result)` | `unknown` if `ConstraintObservation.uncertain` | **Directly definable today** |
| `independent_expectation` | `(ConstraintObservation)` | `literal(co.expected) or not depends_on(co.expected, co.result)` | `unknown` if `co.expected` is `Unknown`/`killed` or `depends_on` unknown | **Directly definable today** |
| `lenient_mark` | `(Test)` | `exists(r in test.roles: role_kind(r, lenient_mark))` | Never `unknown` (static decorator/annotation role) | `Role(lenient_mark)` on `Declaration` |
| `joint_path` | `(Test)` | `all_checks_share_feasible_path(test)` | `unknown` if `Test.Widest() > VariableExtent` | Path-coverage quantifier over `Test.paths` |
| `call_free` | `(Slice)` | `none(op in slice.operations: true)` | `unknown` if `Slice.Incomplete["operations"]` | **Directly definable today** |
| `observable` | `(Effect)` | `escapes(e) or exists(s in [e.subject]: true)` | Never `unknown` (structural check on `Effect`) | **Directly definable today** |
| `equality`, `presence`, `membership`, `pattern`, `truthiness`, `interaction`, `excludes`, `ordering`, `boundary` | `(Check)` | `check_operator(c, <op>)` (9 operator-specific convenience checks over `Check.Kind`) | `unknown` if `Check.Kind == "condition"` (today `false` for non-matching `Kind`) | `check_operator(Check, OperatorKind)` |
| `nonexact` | `(Case)` | `none(c in case.checks: check_kind(c, equality))` | `unknown` if `not closed_checks(case)` or domain lowering fails | `Case` constraint domain completeness |
| `strict_subset`, `varying_input`, `equivalent_domain`, `same_shape`, `same_setup`, `same_slice`, `same_expression`, `same_operation`, `distinct_inputs` | `(Case, Case)` | Pairwise comparison of normalized case parameter bindings, operations, slices, and constraint domains | `unknown` if either case is incomplete or has unmodeled checks | Cross-case `Case` domain & structural key primitives |

## Missing Primitives Required Before FM07

Attempting to define every `derivable` fact strictly from the current graph exposed seven concrete primitive gaps that must be added to `internal/graph` / `internal/engine` (in FM02–FM06) before migrating `derivable` facts to YAML predicates in FM07:

1. **`Region` and `Exit` entities (`in_region`, `region_kind`, `exits_region`, `exit_kind`, `flows_to_exit`)**: Required by `inert`, `reachable`, `broad_failure`, `competing_failure`, `ambiguous_failure`, and `unsettled`.
2. **Fine-grained `check_operator(Check, OperatorKind)`**: Coarse `check_kind(Check, ObservationKind)` merges `contains`/`excludes` into `membership` and `gt`/`lt`/`prefix`/`suffix`/`truthy`/`pattern` into `relationship`; `check_operator` is needed to derive all 9 check-kind convenience predicates plus `positive_constant`, `universal`, `empty_input`, and `paired`.
3. **Explicit `Role` bindings on declarations, calls, and values**: Required for `lenient_mark`, `double_derived` (`double_auto_members`, `double_configured`), `wide_tolerance` (`tolerance_delta`), `normalized_equality`, `tracked_expectation` (`snapshot_file_for`), and `pattern_message` (`regex_literal`).
4. **Value-shape primitives (`Value.always_truthy`, `Value.reversible`, `Value.zero_arg_call`)**: Needed for `positive_constant`, `identity_projection`, and `projects_from`.
5. **Operation & Loop structural links (`Operation.patch_target`, `Loop.collection`)**: Needed for `replaces` and `iterated_membership`.
6. **Path guard polarity (`guard_polarity`)**: Needed for `complementary`.
7. **Cross-case normalized domain & key primitives**: Needed for `nonexact`, `strict_subset`, `varying_input`, `equivalent_domain`, `same_shape`, `same_setup`, `same_slice`, `same_expression`, `same_operation`, `distinct_inputs`, and `implies`.
