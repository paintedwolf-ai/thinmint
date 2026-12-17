# Writing a shared rule

Start with the relationship that would let a bad implementation pass. For instance, a function can return an input unchanged and satisfy a check that only looks for that input in the result.

```python
def test_label():
    assert "wolf" in label("wolf")
```

The bundled predicate `check.echo` checks for positive membership, a literal expected value and an argument of the subject with that same value. The following detector works across adapters without naming a framework matcher.

```yaml
schema: thinmint.rules/v1
rules:
  - id: Review01
    title: An input reappears in the result
    scope: test
    severity: medium
    observation: true
    select:
      from: test.checks
      as: check
      where:
        call: [check.echo, check]
    witness: source_span
    risk: Returning an input unchanged may satisfy this check.
    advice: Verify a property of the computed result.
```

This claim is local to one check. To claim that returning the argument would pass the entire test, T301 additionally requires every relevant check to agree and requests a typed value that survives replay. See [the two rules](../rules/assertions.yaml) and [their predicates](../predicates/assertions.yaml).

## Composition

The [early-return example](../examples/early-return) defines a JSON predicate with one Test parameter. It binds each loop in that test and calls `loop.checks_element`. Its YAML caller requires a path that returns early, succeeds without a check and belongs to a test that checks loop elements. The result is evidence of a possible bypass. It cannot establish why the author allowed the early return.

Use `thinmint rules --rules-file PATH show ID` or `thinmint predicates --rules-file PATH show NAME` to inspect resolved definitions. Change the helper in one place to change all callers. Predicates are pure and acyclic. Only rules emit findings.

- A module declares `schema: thinmint.rules/v1` and rules, predicates or both. File suffixes are .json, .yaml and .yml. Directory loading is nonrecursive. Use regular files, up to 128 modules, 1 MiB per file and 8 MiB total.
- Both syntaxes use a restricted JSON-compatible data model. Quote ambiguous YAML scalars. Duplicate keys, aliases, tags and multi-document YAML are rejected. Mapping order and syntax do not affect the semantic digest. Diagnostics and proof steps retain source locations.
- Pick a root scope from `test`, `assertion`, `family`, `table` and `change`. Follow the typed fields in the [reference](operators.md). A selector binds one element from a collection with `as`. A rule emits on a proven true `where` expression.
- Compose `fact`, `call`, `all`, `any` and `not`. Quantifiers `exists`, `none` and `every` take selectors. On a complete empty collection only `none` succeeds. Missing facts stay unknown under negation. A known counterexample can still refute a universal. Counts require a complete result.
- Select a compatible witness type. A source span points to the check. A feasible path lists relevant execution steps. A typed value must pass the supported constraints. Review proof limitations before treating a result as evidence about the whole test.
- Evaluation bounds include 10,000 visits per rule per root, 32 displayed matches per rule per root and 256 proof steps. Exceeding a limit is reported. Keep joins narrow and put inexpensive necessary conditions first.

Run `thinmint rules validate PATH` before scanning. The [JSON Schema](thinmint.rules.schema.json) describes structural syntax. The compiler additionally checks types, identifiers, references, cycles, witness compatibility and work bounds. Regenerate the vocabulary and schema with `thinmint rules reference` and `thinmint rules schema`.

### Combining counterevidence

Use `complete(test)` only when a claim needs a declaration with no unknown of any extent. `closed_checks(test)` holds when no unknown can hold a check on a value under test, for claims about every check in the test. `reached(test, value)` holds when an unknown call or closure assignment may touch the value. It is unknown under any construct or declaration unknown, so `not reached(test, item.subject)` supports a claim about every check on one result. A path's `assumptions` are the unknown calls it passes. For a local claim, use the narrowest relation that can refute it. For instance, `consistent(test, check.subject, check.expected)` tests whether the echoed literal survives the other modeled uses of that result. An unresolved dependent check withholds the claim.

For numeric comparisons, `alternatives(test, item)` requires two distinct admissible values. `file_constant(test, item)` requests a concrete common answer across supported direct checks on a resolved production definition. Use the latter with a typed value witness. For families, `accepts_family(family, constant)` replays one answer across the whole family while `accepts_pair` only concerns a pair. These facts are available in either module syntax.

See [replacement strategies](substitutions.md) for the distinction between a pair, a whole family and an expanded table.

For result-level selectors, see [observation groups](observations.md).

See [combining counterexamples](counterexamples.md) for a rule that tries two substitutions on one binding.

A path with one dynamic comparison can expose its expression as `path.guard`, the literal as `path.constant` and the other operand as `path.compared`. Use `equality_branch(path)` to distinguish the equal and unequal sides. Compare the same guard binding across paths. A nested branch or an unsupported guard can leave this relationship unknown. Use `accepts_literal(check, value)` to replay a scalar literal against a single modeled check. Incompatible types can make replay unknown, including under negation.
