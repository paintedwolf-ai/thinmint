# Distinguishing competing behaviors

Suppose a limit function returns the request if it is below the cap and the cap otherwise. Two tests check that limiting 3 to 8 returns 3 and limiting 8 to 8 returns 8. Both branches run, yet always returning the request passes both tests. A request of 9 with the same cap separates these behaviors.

The [shared rules](../rules/alternatives.yaml) combine `family.distinct_fixtures` with [family replay](substitutions.md). For example, this query asks whether the branch can be fixed across distinct inputs.

```yaml
from: families
as: group
where:
  all:
  - fact: [accepts_family, group, fixed_branch]
  - call: [family.distinct_fixtures, group]
```

Three strategies are available in YAML and JSON.

- `tied_arguments` (T665) finds two scalar argument positions that vary in lockstep and are equal in every call. Supplying one in both positions preserves each input vector. At least one position must feed the result. Distinct roles are a review question.
- `fixed_branch` (T666) replaces an exhaustive input-dependent guard with a single Boolean. The two scalar returns must differ for at least one invocation. The same outcome of the guard must satisfy every check across the family.
- `toggle_boundary` (T667) substitutes the inclusive version of a strict integer comparison or vice versa. The function must return the Boolean comparison directly. Inputs must exercise both orderings. A tie with an exact expectation defeats the replacement. A sorting callback or a secondary tie breaker inside a larger computation is outside this model.

All three require one resolved production call per modeled case, a complete single-output [summary](summaries.md), literal scalar inputs and direct result checks that execute together. Replay checks the original return before admitting the alternative. Supported returns include literal or argument values, simple comparisons, and a single guard selecting scalar values. Numbers use canonical decimal integers in the exact JavaScript integer range. Arithmetic, opaque guards, writes and incompatible inputs can prevent a finding.

Go, Python, JavaScript, TypeScript and TSX support a guard with two direct returns. Python conditional expressions, JavaScript and TypeScript ternaries (including TSX) and Rust tail `if` expressions also lower to the same guard when each arm is a single supported expression. Evidence concerns the modeled file-local family. Another file, an indirect check or a runtime constraint may already distinguish the behaviors.
