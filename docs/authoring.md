# Writing a shared rule

Start with the relationship that would let a bad implementation pass. For instance, a function can return an input unchanged and satisfy a check that only looks for that input in the result.

The [echo predicate](../predicates/assertions.yaml) identifies an input repeated in a membership check. That alone says little about other checks. [T301](../rules/assertions.yaml) goes further by requiring the echo across checks and replaying a concrete answer.

## Composition

The early-return example defines a [JSON predicate](../examples/early-return/helper.json) with one Test parameter. It binds each loop in that test and calls `loop.checks_element`. Its [YAML caller](../examples/early-return/rule.yaml) requires a path that returns early, succeeds without a check and belongs to a test that checks loop elements. The result is evidence of a possible bypass. It cannot establish why the author allowed the early return.

Use `thinmint rules --rules-file PATH show ID` or `thinmint predicates --rules-file PATH show NAME` to inspect resolved definitions. Change the helper in one place to change all callers. Predicates are pure and acyclic. Only rules emit findings.

- A module declares `schema: thinmint.rules/v1` and rules, predicates or both. File suffixes are .json, .yaml and .yml. Directory loading is nonrecursive. Use regular files, up to 128 modules, 1 MiB per file and 8 MiB total.
- Both syntaxes use a restricted JSON-compatible data model. Quote ambiguous YAML scalars. Duplicate keys, aliases, tags and multi-document YAML are rejected. Mapping order and syntax do not affect the semantic digest. Diagnostics and proof steps retain source locations.
- Pick a root scope from `test`, `assertion`, `family`, `table` and `change`. Follow the typed fields in the [reference](operators.md). A selector binds one element from a collection with `as`. A rule emits on a proven true `where` expression.
- Compose `fact`, `call`, `all`, `any` and `not`. Quantifiers `exists`, `none` and `every` take selectors. On a complete empty collection only `none` succeeds. Missing facts stay unknown under negation. A known counterexample can still refute a universal. Counts require a complete result.
- Select a compatible witness type. A source span points to the check. A feasible path lists relevant execution steps. A typed value must pass the supported constraints. Review proof limitations before treating a result as evidence about the whole test.
- Evaluation bounds include 10,000 visits per rule per root, 32 displayed matches per rule per root and 256 proof steps. Exceeding a limit is reported. Keep joins narrow and put inexpensive necessary conditions first.

Run `thinmint rules validate PATH` and `thinmint rules test PATH` before scanning. The [JSON Schema](thinmint.rules.schema.json) describes structural syntax. The [compiler](../internal/query/compile.go) additionally checks types, identifiers, references, cycles, witness compatibility and work bounds. Regenerate the vocabulary and schema with `thinmint rules reference` and `thinmint rules schema`.

### Compiler-owned completeness (`about`)

A rule may declare `about` (`result`, `check`, `checks`, `effect`, or `declaration`) so the compiler attaches the required completeness guard automatically over the existing `unknowns`, `unknown_reaches`, `unknown_extent`, and `testing_handle` primitives:

- `about: result` (subject `Value` or `Observation`): abstains (`unknown`) if any unknown in `test.unknowns` reaches the selected result.
- `about: check` (subject `Check`): abstains (`unknown`) if any construct/declaration unknown exists or any unknown reaches an operand of the selected check; unrelated unknowns elsewhere in the test leave an independent proven check intact.
- `about: checks`: abstains (`unknown`) if any construct/declaration unknown exists or any unknown reaches a non-testing-handle value (same compiler-owned check as `complete: [checks, test]`); required for declaration-wide universals over `test.checks`.
- `about: effect` (subject `Effect`): abstains (`unknown`) if any unknown reaches `effect.subject`.
- `about: declaration`: abstains (`unknown`) if any unknown of any extent exists in `test.unknowns` (same compiler-owned check as `complete: [declaration, test]`); required for declaration-wide universals over any other `test.*` collection (such as `test.operations`, `test.paths`, `test.loops`, or `test.flows`).

Incomplete evidence produces `unknown` abstention (visible in `thinmint explain --rule ID PATH::TEST` with the offending `unknown_reaches` or `unknown_extent` step), distinct from a definite `false` control. Incompatible `about` declarations are rejected at compile time with source locations.

### Explicit rule packs (`thinmint.pack/v1`)

Group custom rules and predicates in a local directory with a `pack.yaml` (or `pack.yml` / `pack.json`) manifest declaring `schema: thinmint.pack/v1`, `name`, `vocabulary: thinmint.vocab/v1`, and relative `modules` paths (YAML and JSON may be mixed):

```yaml
schema: thinmint.pack/v1
name: project-rules
vocabulary: thinmint.vocab/v1
modules:
  - predicates.yaml
  - rules.json
```

Validate with `thinmint rules validate PATH` and scan with `thinmint scan --rules-file PATH`. Only manifest-declared modules are loaded; symlinks on any path component and non-canonical duplicate paths are rejected; aggregate module and byte limits apply across the declared pack; manifests inside a scanned checkout are never auto-loaded.

### Combining counterevidence

Use `test.complete(test)` only when a claim needs a declaration with no unknown of any extent. `test.closed_checks(test)` holds when no unknown can hold a check on a value under test, for claims about every check in the test. `test.reached(test, value)` holds when an unknown call or closure assignment may touch the value. It is unknown under any construct or declaration unknown, so `not call: [test.reached, test, item.subject]` supports a claim about every check on one result. A path's `assumptions` are the unknown calls it passes. For a local claim, use the narrowest relation that can refute it. For instance, `consistent(test, check.subject, check.expected)` tests whether the echoed literal survives the other modeled uses of that result. An unresolved dependent check withholds the claim.

For numeric comparisons, `alternatives(test, value)` requires two distinct admissible values. `file_constant(test, value)` requests a concrete common answer across supported direct checks on a resolved production definition. Use the latter with a typed value witness. For families, `accepts_family(family, constant)` replays one answer across the whole family while `accepts_pair` only concerns a pair. These facts are available in either module syntax.

See [replacement strategies](substitutions.md) for replay across cases and [combining counterexamples](counterexamples.md) for trying multiple answers on [one result](observations.md).

A path with one dynamic comparison can expose its expression as `path.guard`, the literal as `path.constant` and the other operand as `path.compared`. Use `equality_branch(path)` to distinguish the equal and unequal sides. Compare the same guard binding across paths. A nested branch or an unsupported guard can leave this relationship unknown. Use `accepts_literal(check, value)` to replay a scalar literal against a single modeled check. Incompatible types can make replay unknown, including under negation.
