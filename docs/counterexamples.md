# Witness Engine & Counterexamples

`thinmint` validates every `admits` finding with a concrete, statically replayed witness rather than heuristics.

## Unified Check Evaluator (`WE01`)

`EvaluateCheck(check, candidate)` in `internal/engine/witness_eval.go` answers whether a typed `CandidateValue` satisfies a modeled check under Kleene three-valued logic (`true`, `false`, `unknown`):

- Supported check kinds: `present`, `truthy`, `equal`, `allclose` (tolerance), `gt`, `ge`, `lt`, `le`, `prefix`, `suffix`, `contains`, `excludes`, `length`, plus the `negated` modifier.
- Unmodeled check kinds (`condition`), unknown operands, or incompatible types always return `unknown`.

## Typed Candidate Generators (`WE02`)

`GenerateCandidates(kind, subject, test)` produces grounded concrete values without executing scanned code:

| Generator | Candidates |
|---|---|
| `empty` | `""`, `[]` |
| `zero` | `0` |
| `false` | `false` |
| `null` | `null` |
| `different_constant` | Typed constant differing from every literal in the test's checks |
| `argument_echo` | Literal arguments passed to the subject's originating call |

## Unified Replay (`WE03`)

`admits(observation, candidate_kind)` replays every generated candidate against all checks on the observation:

- Returns `true` with the first candidate accepted by every check.
- Returns `false` when every candidate is rejected by at least one check.
- Returns `unknown` when any check returns `unknown` or an unknown reaches the subject.
