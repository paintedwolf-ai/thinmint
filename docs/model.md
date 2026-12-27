# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

## Core Entities

| Entity | Meaning |
| --- | --- |
| `Test` | One test function, method, callback, or statically expanded table row (with per-test lowering `Cost` metadata: work, helper work, reached limits, and unread-row status; no detector conclusions). |
| `Region`, `Path`, `Loop`, `LoopVisit` | Lexical and control-flow structure: test body, branch, loop, handler, expected-failure scope, helper, detached scope, uninvoked closure, cleanup, modeled paths, and loop iteration visits. |
| `Exit` | A control-flow transfer leaving a region: `return`, `throw`, `fail`, `skip`, `break`, or `continue`. |
| `Operation`, `Check` | Invocations of local helpers, production definitions, doubles, or framework checks (bound through [framework tables](frameworks.md)). |
| `Value` | Literals, parameters, bindings, projections, and call results with provenance and direct value dependencies (`Receiver`, `Args`, `Deps`). |
| `Effect` | A write by an operation. Its subject identifies a modeled target value, which can represent several possible objects after a branch. |
| `Unknown` | A first-class limitation with `Reason`, `Site`, `Extent` (`call`, `variable`, `construct`, `declaration`), optional `Call`, and `Reach` values. |

The engine constructs query-time views over these lowered facts: `Slice` (backward value-flow slice of a check), `ConstraintObservation` (link between an operation and a check on its result), `CasePair` (one declaration before and after a change), and `Change` and `Loss` (revision comparisons).

For calls, `Operation.arguments` and the result’s `Value.arguments` describe supplied values. A spread supplies an unknown number of values. Its source remains a dependency of the call, but the argument list is incomplete. For example, `f("a", *xs)` has a known text input and may have others. `Test.arguments` gathers the distinct argument bindings across calls. A count measures distinct bindings even if a call uses one twice.

## Three-Valued Semantics Under Unknown

- Every relation returns `true`, `false`, or `unknown`.
- Absence of a positive fact never collapses to `false` when an `Unknown` covers the relevant extent: quantifiers over incomplete collections (`Test.checks`, `Operation.observations`, `Slice.operations`, etc.) and reachability queries (`check.reachable`) return `unknown` rather than `false`.
- Completeness conditions (`complete` and `about`) are `true` or `unknown` and never `false`. An unknown that could hide a check leaves the claim `unknown` under any negation or predicate call.
- Conjunction (`all`), disjunction (`any`), negation (`not`), and bounded quantifiers (`exists`, `every`, `none`) follow Kleene three-valued logic so refining any `unknown` to `true` or `false` is monotone.

## Fact Classification

[The registry test](../internal/engine/registry_test.go) checks that every [registered fact](../internal/engine/registry.go) has metadata with one of the following classes and that every metadata entry names a registered fact.

- **`primitive`**: structural facts emitted directly by lowering, framework tables, or completeness/unknown tracking.
- **`derivable`**: composite, recursive, arithmetic, or constraint-domain derivations kept in Go where revision comparison, multi-check dependency proofs, or tolerance arithmetic are evaluated directly.
- **`replay`**: static witness-replay and alternative-answer simulation predicates (including scalar, sequence, iteration, effect, literal, and revision replay).

## Vocabulary Reference

The complete, authoritative list of scopes, entity fields, enum types, and registered facts — including each fact's signature, description, unknown semantics, and supported surfaces — is generated directly from the registry into [docs/operators.md](operators.md) (`thinmint rules reference`). The structural rule schema is generated into [docs/thinmint.rules.schema.json](thinmint.rules.schema.json) (`thinmint rules schema`).
