# Writing a shared rule

Start with the relationship that would let a bad implementation pass. For instance, a function can return an input unchanged and satisfy a check that only looks for that input in the result.

[T307](../rules/constraints.yaml) selects a result, tries each literal argument as a replacement and requires that argument to pass every check that depends on the result.

## Composition

The early-return example defines a [JSON predicate](../examples/early-return/helper.json) with one Test parameter. It binds each loop in that test and calls `loop.checks_element`. Its [YAML caller](../examples/early-return/rule.yaml) requires a path that returns early, succeeds without a check and belongs to a test that checks loop elements. The result is evidence of a possible bypass. It cannot establish why the author allowed the early return.

Use `thinmint rules --rules-file PATH show ID` or `thinmint predicates --rules-file PATH show NAME` to inspect resolved definitions. Change the helper in one place to change all callers. Predicates are pure and acyclic. Only rules emit findings.

- A module declares `schema: thinmint.rules/v1` and rules, predicates or both. File suffixes are .json, .yaml and .yml. Directory loading is nonrecursive. Use regular files, up to 128 modules, 1 MiB per file and 8 MiB total.
- Both syntaxes use a restricted JSON-compatible data model. Quote timestamps and the words `y`, `n`, `yes`, `no`, `on` and `off`, which some versions of YAML read as booleans. Duplicate keys, aliases, tags and multi-document YAML are rejected. Mapping order and syntax do not affect the semantic digest. Diagnostics and proof steps retain source locations.
- Pick a root scope of `test` for one test or parameter row, or `change` for a revision pair. Follow the typed fields in the [reference](operators.md). A selector binds one element from a collection with `as`. A rule emits on a proven true `where` expression.
- Compose `fact`, `call`, `all`, `any` and `not`. Quantifiers `exists`, `none` and `every` take selectors. On a complete empty collection only `none` succeeds. Missing facts stay unknown under negation. A known counterexample can still refute a universal. Counts require a complete result.
- Select a compatible witness type. A source span points to the check. A feasible path lists relevant execution steps. A typed value must pass the supported constraints. Review proof limitations before treating a result as evidence about the whole test.
- Keep joins narrow and put inexpensive necessary conditions first. See [query evaluation](evaluation.md) for the limits on matching, proof replay and tracing.

Run `thinmint rules validate PATH` and `thinmint rules test PATH` before scanning. The [JSON Schema](thinmint.rules.schema.json) describes structural syntax. The [compiler](../internal/query/compile.go) additionally checks types, identifiers, references, cycles, witness compatibility and work bounds. Regenerate the vocabulary and schema with `thinmint rules reference` and `thinmint rules schema`.

### Completeness

An unknown can hide a check that would refute a claim. The engine marks operations, paths, loops and other collections incomplete when an unknown can hide a member, so quantifiers over them already return unknown. Checks are different. A rule must say which ones its conclusion depends on, so an unrelated unknown does not withhold it:

- `about: result` when the selected `Value` is all that matters. Unknown when an unknown reaches it.
- `about: check` when the selected `Check` is all that matters. Unknown when an unknown reaches one of its operands or hides a construct or the declaration.
- `about: checks` when the claim covers every check in the test. Unknown when an unknown reaches any value under test, can invoke a callback with unseen checks or arguments, or hides a construct or the declaration. A call given only the testing handle does not count.

Such a call can still contain a check, so a rule that says a test checks nothing at runtime also needs `fact: [calls_resolved, test]`. It is unknown while any call is unresolved, including a call inside production code, or while a construct or declaration can hide one. It is never false.

`test.checks` describes runtime checks. [Compile-time checks](frontend.md#evaluated) count toward recognition in reports but have no path, observation or runtime change comparison.

A paired declaration can still prove a new skip from a known prior check when an unresolved call may hide other checks. In that case the added and removed checks, lost observations and replayed alternatives stay unknown.

A rule that compares two declarations names each one it relies on with `complete: before` or `complete: after`. A gap in one check set leaves the other guard independent. Added and removed checks and replacement values require both sets. This is the condition behind `about: checks`, available in any expression with a `Test`. A failed condition is unknown, including under `not` and inside a called predicate. A conjunct that is definitely false still clears the rule.

`complete:` also takes a `Value` in a rule that has a `test`. It is the condition behind `about: result`, and it guards a conclusion that no check looks at this value:

```yaml
all:
- {complete: item}
- none: {from: test.checks, as: other, where: {fact: [contains, other.operands, item]}}
```

The guard counts only for a conclusion about the same value. Each way for a check to refute the conclusion must tie that check to the value, by facts about both or through variables that such facts or the value's own fields introduce. Another element of the same collection is not tied to it. The compiler reports an error where it cannot show the tie, and `about: checks` is then the condition to use. A predicate has no `test` of its own, so the rule that calls it states this guard.

The compiler rejects a conclusion about every check when nothing requires its owner to be complete. That covers `none`, negated `exists`, and both polarities of `every` and `count` over `checks` on a test, path, region or loop, and over `added` or `removed` on a change. A negated `every` can succeed solely because the collection is empty. To ask for a specific counterexample, use `exists` with a negated condition. The error gives the location, the predicate that draws the conclusion and the condition to add. `thinmint explain --rule ID PATH::TEST` names the unknown that withheld a rule.

### Rule packs

A directory with a `pack.yaml` or `pack.json` manifest is a pack:

```yaml
schema: thinmint.pack/v1
name: project-rules
vocabulary: thinmint.vocab/v1
modules:
  - lib/predicates.yaml
  - rules.json
```

Pass the directory to `rules validate`, `rules test` or `--rules-file`. The
manifest must be a regular file of at most 1 MiB. Only listed modules count
toward the 128-module and 8 MiB loading limits. Each must be a regular file
of at most 1 MiB inside the pack, named by one clean relative path.
Compilation applies the same aggregate limits to the modules together with
the bundled predicates.

Links, a second manifest and a predicate that redefines a bundled one are
errors. The JSON report records the pack's name, vocabulary, digest and
modules. thinmint never searches the scanned checkout for a pack.
Framework tables are separate and need `--frameworks-file`.

`vocabulary` is the contract between a pack and this program: the scopes, types, facts and witnesses in the [reference](operators.md), the expression operators above and the bundled predicates. A pack for another version is rejected. Until the first tagged release, the vocabulary can change without a new version. After that, removing an entry or changing what it means takes a new version. Adding one does not.

### Combining counterevidence

`test.reached(test, value)` holds when an unknown call or closure assignment may touch the value. It is unknown under any construct or declaration unknown, so `not call: [test.reached, test, item.subject]` supports a claim about every check on one result. A path's `assumptions` are the unknown calls it passes. For a local claim, use the narrowest relation that can refute it. For instance, `consistent(test, check.subject, check.expected)` tests whether the expected literal passes the other modeled checks of that result. An unresolved dependent check withholds the claim.

See [replacement strategies](substitutions.md) for scalar and iteration replay.

A merged or uncertain path can establish that a check is reached without establishing how many paths reach it. A count over `test.paths` stays unknown when a matching path represents multiple histories or control flow can hide a path.

When an unresolved call receives a value under test, `path.checks` can still establish a known check. A search that finds none stays open on paths that may include the call. Separate branches remain independent when the call can be placed on one of them. A possible throw alone does not hide explicit exits in `path.exits`.

Use `path.exits` to ask whether an exit was caught and which checks handled it. Use `exit_caught_outside_expectation` to exclude exits accepted by an expected-failure check. That check belongs to `handler_checks` for the exit it accepted. Other interceptions can still verify the error or rethrow it. A handler includes checks reached through helpers and branches on that path, up to a nested handler or cleanup boundary. If a path intercepts an exit, `test.exits` and `region.exits` leave those answers open. When a test may hide checks, the absence of `handler_checks` can remain open even if the unresolved call is outside the handler. A universal claim about `handler_checks` requires the same completeness guard as a claim about `region.checks`.

A path with one dynamic comparison can expose its expression as `path.guard`, the literal as `path.constant` and the other operand as `path.compared`. Use `equality_branch(path)` to distinguish the equal and unequal sides. Reference identity, including a comparison with a singleton or sentinel, leaves value equality unknown. A strict comparison with a text or Boolean literal can identify a direct result as `path.guard_input`. Loose comparison and strict numeric comparison do not supply that proof. Compare the same guard binding across paths. A nested branch or an unsupported guard can leave this relationship unknown. Use `accepts_literal(check, value)` to replay a scalar literal against a single modeled check. When equality requires the same type, distinct scalar types rule out equality even if their numeric spellings normalize to the same value. Other type differences can make replay unknown, including under negation.
