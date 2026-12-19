# thinmint Fact Model

Every adapter lowers inert source into a small set of primitive entities and relations. Adapters emit no detector conclusions, no severity, and no rule-specific flags. Derived concepts live in the YAML predicate library, and static replay produces validated witnesses.

## Entities

| Entity | Meaning |
| --- | --- |
| `Declaration` | One test function, method, callback, or statically expanded table row. |
| `Region` | A lexical/control-flow scope: test body, branch, loop, handler, expected-failure scope, callback, detached scope, or cleanup. |
| `Exit` | A control-flow transfer leaving a region: `return`, `throw`, `failure`, `skip`, or `process_exit`. |
| `Call` | One invocation of a local helper, production definition, double, or framework API. |
| `Value` | A literal, parameter, binding, projection, or call result with provenance and dependencies. |
| `Effect` | A state mutation, mock configuration, or interaction observable across calls. |
| `Role` | A framework table binding attaching typed semantics (check kind, expected failure, settlement, double, wildcard, snapshot, tolerance, normalization, ambient read, lenient mark, skip) to a call or attribute. |
| `Unknown` | A first-class limitation with `reason`, `site`, `extent` (`value`, `call`, `construct`, `declaration`, `file`), and affected entities. |

## Three-Valued Semantics Under Unknown

- Every primitive relation returns `true`, `false`, or `unknown`.
- Absence of a positive fact never becomes `false` when an `Unknown` covers the relevant extent (`closed_checks`, `observations_complete`, `reached`).
- Conjunction, disjunction, negation, and bounded quantifiers follow Kleene three-valued logic so refinement of any `unknown` to either definite value is monotone.

## Fact Classification

Every fact registered in [internal/engine/registry.go](../internal/engine/registry.go) declares one of three classes:

- **`primitive`**: structural facts emitted directly by adapters or the graph builder (operands, origins, dependencies, regions, exits, roles, unknowns).
- **`derivable`**: detector-oriented facts currently computed in Go that are definable as YAML predicates over primitives (for example `inert`, `broad_failure`, `competing_failure`, `unsettled`, `lenient_mark`, `positive_constant`, `reachable`).
- **`replay`**: static witness-replay predicates (`accepts`, `accepts_observation`, `accepts_iteration`, `accepts_sequence`, `accepts_pair`, `accepts_family`, `accepts_effect`, `accepts_comparison`, `accepts_literal`, `file_constant`, `alternatives`).
