# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

> **Status boundary (proposed model vs. current implementation)**
>
> - **Implemented today**: `internal/graph` lowers tests into `Test`, `Check`, `Region`, `Exit`, `FlowEdge`, `Unknown`, `Path`, `Loop`, `LoopVisit`, `Value`, `Operation`, `Summary`, `Output`, and `Effect` (plus engine-constructed `Slice`, `Observation`, `ConstraintObservation`, `CheckPair`, `Family`, `Case`, `CasePair`, `Loss`, and `Change`). Every live fact in [internal/engine/registry.go](../internal/engine/registry.go) is explicitly classified as `primitive`, `derivable`, or `replay` with no default fallback, enforced by `ValidateRegistryClasses` and the `every-fact-explicitly-classified` catalog invariant. Direct value-flow (`FlowEdge`, `flow_kind`, `flows_to`), testing-handle role (`testing_handle`), first-class `Unknown` entities (`unknown_extent`, `unknown_reaches`), check operators/variants (`check_operator`, `check_variant`), and atomic value/mock/quantifier primitives back the YAML predicates `value.depends_on`, `value.same_origin`, `value.used`, `value.projects_from`, `value.double_derived`, `check.presence`, `check.boundary`, `check.ordering`, `check.membership`, `check.positive_constant`, `check.universal`, `check.empty_input`, `test.reached`, `test.complete`, and `test.closed_checks`.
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
- Absence of a positive fact never collapses to `false` when an `Unknown` covers the relevant extent: quantifiers over incomplete collections (`Test.checks`, `Operation.observations`, `Slice.operations`, etc.) and reachability queries (`reached`) return `unknown` rather than `false`.
- Completeness-closure guards (`closed_checks`, `complete`) are intentionally **two-valued**: they return definite `false` when closure is lost (for example `closed_checks` returns `false` if `Test.Widest() > VariableExtent` or any `Unknown.Reach` touches a non-testing-handle value), so rules requiring closed checks fail to match rather than emitting speculative findings.
- Conjunction (`all`), disjunction (`any`), negation (`not`), and bounded quantifiers (`exists`, `every`, `none`) follow Kleene three-valued logic so refining any `unknown` to `true` or `false` is monotone.

## Fact Classification

Every fact registered in [internal/engine/registry.go](../internal/engine/registry.go) declares an explicit class (no default fallback; unclassified registrations fail `ValidateRegistryClasses` and `test/invariants/catalog`):

- **`primitive`** (84 facts): structural facts emitted directly by adapters, graph lowering, framework role tables, or completeness/unknown tracking.
- **`derivable`** (23 facts): remaining composite, recursive, arithmetic, or constraint-domain derivations kept in Go (domain-entailment solver facts `implies`/`nonexact`/`strict_subset`/`equivalent_domain`, structural case-key comparisons, recursive `scalar_projection`, `wide_tolerance`, `normalized_equality`, `joint_path`, `complementary`, `lost_oracle`, `independently_constrains`, `observes_effect`, `independent_expectation`, `isolated_result`, `identity_projection`, and `equivalent`).
- **`replay`** (14 facts): static witness-replay and alternative-answer simulation predicates (including revision-replay `accepts_before`/`accepts_after` and literal-consistency `consistent`).

Total live registered facts: **121** (`84` primitive + `23` derivable + `14` replay).

### Complete Live Registry Inventory

#### 1. Primitive Facts (57)

| Fact | Signature | Unknown Semantics |
| --- | --- | --- |
| `same` | `(T, T)` | Never `unknown` (pointer/node identity) |
| `contains` | `([]T, T)` | `true` if present; `false` if absent (collection incompleteness handled by quantifiers) |
| `flow_kind` | `(FlowEdge, FlowKind)` | Never `unknown` (exact emitted edge kind: `def_use`, `arg_param` [actual argument to call site, not resolved formal parameter], `receiver_member`, `result_consumer`) |
| `flows_to` | `(Value, Value)` | `true` if `Test.Flows` backward slice reaches source; `unknown` if slice hits an unknown value or the 4096-node bound; `false` otherwise |
| `unknown_extent` | `(Unknown, UnknownExtent)` | Never `unknown` (`call`, `variable`, `construct`, `declaration`) |
| `unknown_reaches` | `(Unknown, Value)` | `true` if `Unknown.Reaches(value)` holds; `unknown` if `Unknown.Extent > VariableExtent` (`construct`/`declaration`) or reach traversal hits an unknown value or the 4096-node bound; `false` otherwise |
| `testing_handle` | `(Value)` | Never `unknown` (resolved framework testing handle role, e.g., `*testing.T`; backs YAML `test.closed_checks`) |
| `skipped` | `(Test)` | Never `unknown` (static skip role on declaration) |
| `has_subtests` | `(Test)` | Never `unknown` (structural discovery of nested subtests) |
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
| `same_value` | `(Value, Value)` | `true`/`false` for identical node or both literals; `unknown` otherwise |
| `same_view` | `(Value, Value)` | Never `unknown` (structural text/view equivalence) |
| `message_of` | `(Value, Value)` | Never `unknown` (structural diagnostic message relation) |
| `observations_complete` | `(Operation)` | `unknown` if `Operation` observations field is incomplete; `true` otherwise |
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
| `equality_branch` | `(Path)` | `unknown` if `Path.Unknown`, guard nil/unknown, or non-equality operator |
| `region_kind` | `(Region, RegionKind)` | Never `unknown` (`Region.Kind` matches choice `body`/`branch`/`loop`/`handler`/`cleanup`/`expected_failure`/`detached`/`uninvoked`) |
| `settled` | `(Region)` | Never `unknown` (`Region.Settled`) |
| `region_encloses` | `(Region, Check)` | `true` if `Check` lies in `Region` or a descendant region without crossing a `handler`/`cleanup` boundary; `unknown` if check owner is missing |
| `exit_kind` | `(Exit, ExitKind)` | Never `unknown` (`Exit.Kind` matches choice `return`/`fail`/`skip`/`throw`/`break`/`continue`) |
| `unconditional_exit` | `(Exit)` | Never `unknown` (`Exit.Unconditional`) |
| `exit_caught` | `(Exit)` | Never `unknown` (`Exit.Caught`) |
| `precedes_in_region` | `(Exit, Check)` | `true` if `Exit` executes before `Check` in its region or an enclosing active region (stopping at `handler`/`cleanup`) |
| `on_modeled_path` | `(Test, Check)` | `true` if `Check` executes on a modeled path before any construct unknown; `unknown` if body control flow is incomplete, no paths are modeled, or an unknown path precedes `Check` |
| `all_paths_exit_before` | `(Test, Check)` | `true` if every modeled path terminates via `return`/`fail`/`skip`/uncaught `throw` before `Check`; `unknown` if body control flow is incomplete, no paths are modeled, or any path is unknown |
| `modeled_check` | `(Check)` | `unknown` if `Check.Kind == "condition"` or `Check.Inert`; `true` otherwise |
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

#### 3. Derivable Facts (54) — Predicate Definitions, Unknown Semantics, and Missing Primitives

Every derivation below is audited against its current Go implementation in `internal/engine/` and the live query language in `internal/query/`. Only `call_free` is expressible directly in the live query language today without new primitives; every other entry records the exact primitive(s) needed before FM07 migration.

| Fact | Signature | Current Semantics & Target Predicate Over Primitives | Unknown Semantics | Missing Primitive(s) Before FM07 |
| --- | --- | --- | --- | --- |
| `inert` | `(Check)` | Comparison whose value flows to no failure exit: `none(exit in test.exits: exit_kind(exit, failure) and flows_to_exit(check.value, exit))` | Currently boolean `Check.Inert`; target: `unknown` if enclosing region has construct/declaration unknown | `Exit`, `exit_kind`, `flows_to_exit` |
| `reachable` (migrated in FM02 to `check.reachable` & `check.idle`) | `(Test, Check)` | Derived in `predicates/regions.yaml` from `check.in_uninvoked_region`, `check.after_exit`, `check.in_handler_or_cleanup`, `on_modeled_path`, `all_paths_exit_before`, and `modeled_check` | Preserves `Unknown` on incomplete body control flow, construct-unknown paths, unmodeled conditions, or inert checks | Migrated in FM02 (path-membership and pre-order `<` remain primitives because `Test.paths` is withheld on `DeclarationExtent` and query lacks integer `<` on opaque pre-order indices) |
| `positive_constant` | `(Check)` | `(check_operator(c, constant) and (variant == always_true or true_literal_with_negation)) or (check_operator(c, truthy) and always_truthy(c.subject)) or (check_operator(c, prefix/suffix/contains) and empty_text_arg(c.expected))` | Currently returns `false` on `subject.Unknown` for truthy; target: `unknown` if operand is `Unknown` | `check_operator`, `Check.variant`, `Value.always_truthy`, `Value.text_argument` |
| `pattern_message` | `(Check)` | `Check.Variant == "pattern_message"` (target: `check_role(c, message_arg) and regex_literal(c.message)`) | Currently boolean; target: `unknown` if `c.message` is `Unknown` | `Value.regex_literal`, `check_operator` |
| `broad_failure` | `(Check)` | Expected-failure region catching a broad root type (`exists(r: region_kind(r, expected_failure) and contains(r.checks, c) and role_root_type(r))`) | Currently boolean; target: `unknown` if expected-failure type is unresolved | `Region`, `region_kind`, `role_root_type` |
| `competing_failure` | `(Check)` | Expected-failure region containing another potentially throwing call (`exists(r: region_kind(r, expected_failure) and contains(r.checks, c) and exists(a, b in r.calls: not same(a, b) and not total(a) and not total(b)))`) | Currently boolean; target: `unknown` if call totality in region is `unknown` | `Region`, `region_kind`, `Region.calls` |
| `ambiguous_failure` | `(Check)` | Expected-failure check whose target throw site is ambiguous (`exists(r: region_kind(r, expected_failure) and contains(r.checks, c) and not single_throw_site(r))`) | Currently boolean; target: `unknown` if throwing call resolution is incomplete | `Region`, `region_kind`, `Region.calls` |
| `unsettled` (migrated in FM02 to `check.unsettled`) | `(Check)` | Check inside a detached/async scope without settlement (`exists(r in test.regions: region_kind(r, detached) and contains(r.checks, c) and not region_settled(r))` in `predicates/regions.yaml`) | Preserves region/check unknowns | Migrated in FM02 |
| `tracked_expectation` | `(Check)` | Snapshot check backed by a tracked `.snap` file (`check_role(c, snapshot) and exists(f in repo.tracked: snapshot_file_for(c, f))`) | `unknown` if snapshot target path is dynamic/unresolved | `Role(snapshot)`, `snapshot_file_for` |
| `universal` | `(Check)` | Current (`internal/engine/quantifier.go:8–34`): `c.Operands[0].Kind == "quantifier"` (`all`/`any`), `len(c.Controls) == 0`, and check polarity (`truthy`/`falsy` or `equal`/`not_equal` against boolean literal) matches `(v.Name == "all") == positive` | `false` if not a quantifier; `unknown` if operand `Unknown`, controls present, or non-boolean comparison | `Value.quantifier_kind` (`all`/`any`), `check_operator`, `Check.controls` emptiness |
| `empty_input` | `(Check)` | Current (`internal/engine/quantifier.go:36–45`): requires 2-arg quantifier operand (`c.Operands[0].Kind == "quantifier"` and `len(Args) == 2`) and evaluates `graph.EmptyIteration(Args[0])` — `false` for fixed nonempty iterables (e.g. `[1, 2]`), `true` for dynamic/possibly-empty iterables or empty literals, `unknown` when iteration cardinality is unsupported/unknown. *(Note: this checks static iterable cardinality, NOT absence of a cardinality guard; any future guard-based refinement is a separate proposed rule change.)* | `unknown` if operand is not a 2-arg quantifier or `graph.EmptyIteration` returns `known == false` | `quantifier_iterable(Value, Value)`, `possibly_empty_iterable(Value)` (backed by `graph.EmptyIteration`) |
| `complementary` | `(Check, Value)` | Check paired with an opposing/complementary branch value on a feasible path | Currently boolean; target: `unknown` if guard or path is `Unknown` | `guard_polarity` on `Path.guard` |
| `wide_tolerance` | `(Test, Check)` | Numeric tolerance check whose delta/rtol exceeds strict bound | Currently boolean; target: `unknown` if tolerance argument is non-literal/unknown | `Role(tolerance)`, `tolerance_delta` literal extraction |
| `normalized_equality` | `(Test, Check)` | Equality check comparing normalized/canonicalized forms (`check_kind(c, equality)` with normalization call in slice) | Currently boolean; target: `unknown` if slice operations incomplete | `Role(normalization)` |
| `implies` | `(Check, Check)` | Left check logically entails right check on the same subject | `unknown` if either check is `condition` or subject unknown | `constraint_entails(Check, Check)` |
| `paired` | `(Check, Check)` | `checkKey(a, false) == checkKey(b, false)` (identical normalized check kind and operand value keys) | Never `unknown` (structural key equality) | `check_operator`, structural operand-key equality primitive |
| `lost_oracle` | `(Check, Check)` | Current (`internal/engine/cases.go:186–217`): both checks are `equal` with no controls on `sameSubject`, and `after`'s second operand became either the same binding (`a == b`) or a pure, total, production call with the same target and identical literal arguments | `unknown` if checks are not `equal`, controls present, subject differs, or callee purity/totality/arguments unprovable | `same_subject(Value, Value)` across revisions, pairwise argument-literal equality |
| `independently_constrains` | `(Check, Operation)` | Current (`internal/engine/facts.go:499–543`): `c.Kind != "condition"`, `len(op.Results) > 0`, at least one operand depends on some `r in op.Results`, AND (`len(c.Operands) == 1` or at least one operand does NOT depend on any `r in op.Results`) | `unknown` if `c.Kind == "condition"`, `op.Results` empty, or any `depends_on` is `unknown` | `single_operand(Check)` (query language lacks `len()`), plus empty-sources `unknown` guard |
| `observes_effect` | `(Check, Operation)` | Current (`internal/engine/facts.go:505–542`): `c.Kind != "condition"`, `op.Effects` non-empty with no escaping or subjectless effect, and some operand not in `op.Results` depends on an effect subject | `unknown` if `c.Kind == "condition"`, any effect escapes or has nil subject, `op.Effects` empty, or `depends_on` is `unknown` | `has_subject(Effect)` + non-empty `op.Effects` `unknown` guard |
| `verifies_invocation` | `(Check, Operation)` | Current (`internal/engine/facts.go:512–542`): `c.Kind == "interaction"`, `len(op.Arguments) > 0`, and some check operand depends on an `op` argument | `false` if `c.Kind != "interaction"`; `unknown` if `c.Kind == "condition"`, `op.Arguments` empty, or `depends_on` is `unknown` | `check_operator(interaction)` + non-empty `op.Arguments` `unknown` guard |
| `double_derived` | `(Value)` | `v.Double and v.DoubleAutoMembers and not v.DoubleConfigured and (v.Origin == nil or v.Origin.Configuration == nil)` | `unknown` if `Value.Unknown` | `Role(double)`, `double_auto_members`, `double_configured`, `has_configuration(Operation)` |
| `identity_projection` | `(Value, Value)` | `v.Reversible && len(v.Args) == 1 && len(v.Args[0].Args) == 1 && v.Args[0].Args[0] == target` | `unknown` if `Value.Unknown` | `Value.reversible`, single-arg indexing/arity primitive |
| `projects_from` | `(Value, Value)` | `(v.Kind == "member" or (v.Kind == "call" and len(v.Args) == 0)) and contains(deps(v), target)` | `unknown` if `Value.Unknown` | `Value.zero_arg_call` |
| `equivalent` | `(Operation, Operation)` | Current (`internal/engine/tolerance.go:152–166`): non-empty matching `Target`, equal `WriteState` epoch (`a.WriteState == b.WriteState`), equal argument count, and pairwise `structurallyEqualValue` on all arguments | `unknown` if either target empty or any argument equality is `unknown` | `same_write_epoch(Operation, Operation)` (note: `same_state` checks `closedCall`, not `WriteState`) |
| `replaces` | `(Operation, Operation)` | `a.PatchTarget != "" && b.Target != "" && a.PatchTarget == b.Target` | Currently boolean; target: `unknown` if target unresolved | `patch_target_matches(Operation, Operation)` |
| `overwrites` | `(Operation, Value)` | Current (`internal/engine/facts.go:322`): `v.Killed && slices.Contains(op.Results, v)` *(note: reads `v.Killed` directly without `v.Unknown` check, unlike primitive `killed(v)` which returns `unknown` on `v.Unknown`)* | Never `unknown` in current Go; target YAML `killed(v) and contains(op.results, v)` propagates `unknown` on `v.Unknown` | Alignment of `v.Unknown` semantics before FM07 |
| `iterated_membership` | `(Operation, Loop)` | Loop iterates over an operation's collection and checks membership of the loop element | `unknown` if loop checks or membership target unknown | `Loop.collection` field exposed to query |
| `scalar_projection` | `(Operation, Value)` | `len(op.Results) == 1 && scalarTree(v, op.Results[0], 0)` | `unknown` if `Operation.Unknown` or `len(op.Results) != 1` | `single_result(Operation)`, recursive `scalar_tree_from(Value, Value)` |
| `isolated_result` | `(Observation)` | Observation group whose result is not aliased/written elsewhere | `unknown` if `not closed_checks(test)` or `obs.result` unknown | `Observation` write-isolation over `Effect`/`Unknown` |
| `direct_observation` | `(ConstraintObservation)` | Current (`internal/engine/facts.go:92`): `co.direct` (set during projection traversal in `observation_index.go`), returning `unknown` when `co.uncertain` | `unknown` if `ConstraintObservation.uncertain` | `ConstraintObservation.uncertain` + projection-depth primitive |
| `independent_expectation` | `(ConstraintObservation)` | Current (`internal/engine/observation_index.go:54–82`): `true` if `expected == nil`, `expected.Kind` is `type`/`null`, `expected` is a literal, or `expected` is a sequence of literals; `false` if `depends_on(expected, result)`; `unknown` if `expected` unknown/killed or non-literal non-dependent | `unknown` if `co.uncertain`, `expected` unknown/killed, or independence unprovable | `has_expected(ConstraintObservation)`, `sequence_of_literals(Value)`, `Value.type_ref` |
| `lenient_mark` | `(Test)` | Declaration carries a lenient expected-failure mark role (`Test.LenientMark`) | Never `unknown` (static decorator/annotation role) | `Role(lenient_mark)` on `Declaration` |
| `joint_path` | `(Test)` | All checks share a single joint feasible path covering the test | `unknown` if `Test.Widest() > VariableExtent` | Path-coverage quantifier over `Test.paths` |
| `call_free` | `(Slice)` | `none(op in slice.operations: same(op, op))` | `false` if `len(slice.operations) > 0`; `unknown` if empty and `Slice.Incomplete["operations"]`; `true` otherwise | **Directly definable today** |
| `observable` | `(Effect)` | `e.Subject != nil or e.Escapes` | Never `unknown` | `has_subject(Effect)` (query language lacks list literals / null checks on optional fields) |
| `equality`, `presence`, `membership`, `pattern`, `truthiness`, `interaction`, `excludes`, `ordering`, `boundary` | `(Check)` | 9 operator-specific convenience checks over `Check.Kind` (`equal`, `present`/`variant`, `contains`/`excludes`, `pattern`, `truthy`, `interaction`, `excludes`, `gt`/`ge`/`lt`/`le`, `prefix`/`suffix`) | Currently `false` when `Check.Kind == "condition"`; target: `unknown` when `Check.Kind == "condition"` | `check_operator(Check, OperatorKind)` |
| `nonexact` | `(Case)` | `requirements(case)` succeeds and contains no constraint with `op == "equal"` | `unknown` if `requirements(case)` fails | `Case` lowered-constraint domain exposure |
| `strict_subset` | `(Case, Case)` | **Direction: `strong` (arg 0) ⊂ `weak` (arg 1)** (`internal/engine/collective.go:12–32`): `requirements(strong)` and `requirements(weak)` share `kind`, `preserves(strong, weak, candidates)` holds, AND there exists a candidate `v` (`len(v.Raw) <= 4096`) rejected by `strong` (`False`) and accepted by `weak` (`True`) | `false` if bidirectional `preserves` holds (equivalent domains); `unknown` if requirements unavailable, kinds differ, or inclusion unprovable | Cross-case `Case` constraint domain + `preserves` / witness replay |
| `equivalent_domain` | `(Case, Case)` | (`internal/engine/cases.go:68–80`): requires `Supports(producer)` on both cases, matching `requirements.kind`, and bidirectional `preserves(left, right, values) && preserves(right, left, values)` | `true` if bidirectional inclusion holds; `unknown` otherwise | Cross-case `Case` constraint domain + `preserves` |
| `varying_input` | `(Case, Case)` | (`internal/engine/collective.go:49–85`): same declaration span (`a.Span == b.Span`), non-empty equal-length `Parameters`, equal-length literal `Origin.Arguments` on `producer(a)` and `producer(b)`, and at least one differing argument bound to the same parameter index in both cases | `false` if spans or parameter counts differ (or no parameter varies); `unknown` if origins/arg counts missing or any argument non-literal | `Case.declaration_span`, `Case.producer`, indexed parameter-argument correspondence |
| `same_shape` | `(Case, Case)` | (`internal/engine/cases.go:83–84`): requires `Supports(producer)` on both cases; sorted check-shape keys match (`checksKey(a, true) == checksKey(b, true)` — normalizes literals to shapes while keeping check kinds and operand structure) | `unknown` if `!Supports(producer)` on either case | Normalized `checks_shape_key(Case, Case)` |
| `same_expression` | `(Case, Case)` | (`internal/engine/cases.go:81–82`): requires `Supports(producer)` on both cases; sorted exact check keys match (`checksKey(a, false) == checksKey(b, false)` — compares check kinds and exact operand value keys including literal spellings) | `unknown` if `!Supports(producer)` on either case | Exact `checks_exact_key(Case, Case)` |
| `same_setup` | `(Case, Case)` | (`internal/engine/cases.go:85–89`): requires `Supports(producer)` on both cases; both cases satisfy `isolated(t)` (single closed operation `t.Operations[0] == producer(t).Origin`, single path `len(t.Paths) == 1`, and `requirements(t)` models `producer(t)`) | `true` if both cases are isolated; `unknown` otherwise | `Case.isolated` (single-op, single-path closed producer) |
| `same_slice` | `(Case, Case)` | (`internal/engine/cases.go:90–94`): requires `Supports(producer)` and `isolated(t)` on both cases, matching resolved `Origin.Target`, AND `sameContract(a, b)` (identical multiset of lowered result constraints including expected literals) | `unknown` if not isolated, targets differ, or requirements unavailable; `false` if constraint multisets differ | `Case.isolated` + `same_contract(Case, Case)` multiset equality |
| `same_operation` | `(Case, Case)` | (`internal/engine/cases.go:100–104`): requires `Supports(producer)` on both cases, non-nil `Origin` with non-empty `Target`, and `x.Origin.Target == y.Origin.Target` | `unknown` if `!Supports`, missing producer/origin, or empty target | `Case.producer` field exposed to query |
| `distinct_inputs` | `(Case, Case)` | (`internal/engine/cases.go:105–112`): requires `Supports(producer)` and non-nil `Origin` on both cases; Kleene negation of `equalInputs(x.Origin, y.Origin)` | `true` if `equalInputs == False`, `false` if `equalInputs == True`, `unknown` if `equalInputs == Unknown` or origins missing | `Case.producer` field exposed to query (then `not same_inputs(a.producer.origin, b.producer.origin)`) |

## Missing Primitives Required Before FM07

Attempting to define every `derivable` fact strictly from the live graph and query language exposed nine concrete primitive gaps that must be added to `internal/graph` / `internal/engine` (in FM02–FM06) before migrating `derivable` facts to YAML predicates in FM07:

1. **`Region` and `Exit` entities (`in_region`, `region_kind`, `exits_region`, `exit_kind`, `flows_to_exit`)**: Required by `inert`, `reachable`, `broad_failure`, `competing_failure`, `ambiguous_failure`, and `unsettled`.
2. **Fine-grained `check_operator(Check, OperatorKind)` and `Check.variant`**: Coarse `check_kind(Check, ObservationKind)` merges `contains`/`excludes` into `membership` and `gt`/`lt`/`prefix`/`suffix`/`truthy`/`pattern` into `relationship`; `check_operator` is needed to derive all 9 check-kind convenience predicates plus `positive_constant`, `universal`, `verifies_invocation`, and `paired`.
3. **Quantifier & iteration-cardinality primitives (`Value.quantifier_kind`, `quantifier_iterable`, `possibly_empty_iterable`)**: Required by `universal` and `empty_input` (backed by `graph.EmptyIteration`).
4. **Explicit `Role` bindings on declarations, calls, and values**: Required for `lenient_mark`, `double_derived` (`double_auto_members`, `double_configured`, `has_configuration`), `wide_tolerance` (`tolerance_delta`), `normalized_equality`, `tracked_expectation` (`snapshot_file_for`), and `pattern_message` (`regex_literal`).
5. **Value-shape & optional-field primitives (`Value.always_truthy`, `Value.reversible`, `Value.zero_arg_call`, `Value.text_argument`, `sequence_of_literals`, `has_subject(Effect)`, `has_expected(ConstraintObservation)`, `single_operand(Check)`, `single_result(Operation)`)**: Required by `positive_constant`, `identity_projection`, `projects_from`, `observable`, `independently_constrains`, `observes_effect`, `independent_expectation`, and `scalar_projection`.
6. **Operation, Loop & Write-epoch primitives (`same_write_epoch(Operation, Operation)`, `patch_target_matches(Operation, Operation)`, `Loop.collection`)**: Required by `equivalent` (which compares `WriteState`, not `closedCall`), `replaces`, and `iterated_membership`.
7. **Path guard polarity (`guard_polarity`) & path-coverage quantifier**: Required by `complementary` and `joint_path`.
8. **ConstraintObservation uncertainty & revision-subject primitives (`ConstraintObservation.uncertain`, cross-revision `same_subject`)**: Required by `direct_observation`, `independent_expectation`, and `lost_oracle`.
9. **Cross-case normalized domain & producer primitives (`Case.producer`, `Case.declaration_span`, `Case.isolated`, `same_contract`, `checks_shape_key`, `checks_exact_key`, `constraint_entails`)**: Required by `nonexact`, `strict_subset`, `equivalent_domain`, `varying_input`, `same_shape`, `same_expression`, `same_setup`, `same_slice`, `same_operation`, `distinct_inputs`, and `implies`.
