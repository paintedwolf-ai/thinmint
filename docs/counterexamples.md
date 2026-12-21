# Combining counterexamples

A formatter can include both required fields while swapping their order or printing them twice.

The [text rules](../rules/text.yaml) and [predicates](../predicates/text.yaml) show how to require both alternatives to pass on the **same result**. An exact comparison can rule out both. If thinmint cannot construct or verify one candidate, the combined claim remains unproven.

For a custom rule, choose the binding first. Use `test.arguments` for inputs, `test.results` for outputs and [observation groups](observations.md) for checks on one value. See [replacement strategies](substitutions.md) for the available choices.

## Text

- T689 tries the unchanged literal argument of a unary call against prefix or suffix checks. Supported forms include Go strings.HasPrefix and HasSuffix, Python startswith and endswith, JavaScript startsWith and endsWith, and Rust starts_with and ends_with.
- T690 joins required fragments with newlines, then tries reversing their order and repeating the sequence. Both substitutions must satisfy the constraints, including exclusions. For untyped membership thinmint additionally checks sequence interpretations. Order and multiplicity may be immaterial to the contract.
- Individual text candidates are limited to 4096 bytes.
- T691 identifies a regex literal passed as the diagnostic argument of a JavaScript-style truth assertion. Any truthy subject passes regardless of the pattern. thinmint examines the argument roles without executing the regex.

## Typed Observation Replay

`admits(observation, candidate_kind)` replays typed candidates against every modeled check on an isolated observation using the shared constraint evaluator in `internal/engine/constraints.go`:

- **Typed generators (`CandidateKind`)**: `empty` (empty value of the resolved subject type: `""`, `[]`, `0`, or `false`), `zero` (`0` for numeric subjects), `false` (`false` for boolean subjects), `different_constant` (type-matched candidates from the shared constraint candidate pool), and `argument_echo` (type-matched literal arguments passed to the subject's originating call).
- **Type preservation**: Candidates are filtered to the subject's resolved type and preserved structurally (`Witness.Type` and `Witness.Value`) through reporting. A presence check on a known collection yields `[]` (`collection`), never `""` (`text`).
- **Three-valued uncertainty**: Returns `true` with the first candidate accepted by every modeled check, `false` only when all candidates in a nonempty, exhaustive set are definitively rejected, and `unknown` when the observation is not isolated, the subject type is unresolved or incompatible, any check is unmodeled, or the candidate search is empty, non-exhaustive, or budget-bounded.
