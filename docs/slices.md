# Following an assertion backward

A formatter returns text and an error. Its test checks the error, then searches the output for “owner” and “Sam”. Holding the error fixed, thinmint can substitute those words on separate lines. Neither search establishes that Sam owns the report. Checking a parsed owner field would protect that distinction. If the purpose is simply to include both words, the observation may be intentional.

## Querying the graph

The full check and its actual and expected operands each have a slice. Assignments preserve binding identity. Repeated calls can yield distinct values.

The query language exposes `values` (including the roots), `leaves` (values with no further modeled dependencies), and `operations` (contributing calls) on each slice. Edges follow arguments and dependencies, including supported receivers and returned values. A leaf can be an external input. Use `literal` to require a known scalar. Check `c.controls` directly to distinguish the guard from its branch. A result that decides whether an assertion runs can matter even when neither operand reads it.

Use the [slice predicates](../predicates/slices.yaml) to ask whether an operation contributes to the subject independently of the expectation. The [operator reference](operators.md) lists the available relationships. Use `test.subjects` to iterate unique checked bindings when selecting a result. This avoids revisiting every intermediate value for every check.

## Evidence and limits

- `slice.literals` requires literal leaves and a call-free slice. T607 also requires a literal collection element matching the expected value and checks for possible intervening effects.
- `slice.disconnected` asks whether a resolved pure, total operation is absent from every modeled assertion slice. T614 additionally follows the same input binding into each check. A mock interaction or observable write can itself be a contract.
- `accepts_observation` replays constraints on one scalar binding while leaving independent results fixed. T203 allows separate null-status checks. It requires the checks to run together and declines alias uncertainty, indirect constraints or incompatible paths. A witness applies at the shown binding. A string conversion can admit a text candidate that a real serializer would never produce.
- Presence and truthiness checks can still be valid contracts when boolean truth or rejection alone is the intended behavior. Early exits remain low priority because a deliberate environment guard can end a test successfully.
- thinmint retains known dependencies through partial projections. Unknown calls and unresolved joins block proofs of absence. Projection traversal is capped at 4,096 distinct values per slice and 65,536 visits per analysis root. Limits appear in diagnostics. Unrecognized syntax, reflection, external state and callbacks can hide additional edges.
- A named incident or an unusual fixture cannot establish that a test is too specific. thinmint reports the actual observation, such as a fragment-only check or a copied expectation. Review whether the underlying invariant needs a broader example.
