# Sequence substitutions

Suppose the result of `process([1, 2])` is checked by `assert xs[0] == 1`. Both `[1, 2]` and `[1]` satisfy that observation. Adding `assert xs[1] == 2` defeats the latter substitution. The examples describe the constraints on the result. A function that intentionally takes a prefix may already have an appropriate test.

The [shared rules](../rules/sequence.yaml) use `accepts_sequence(test, value, strategy)` on call results. The same selectors work in YAML and JSON.

```yaml
from: test.results
as: item
where:
  all:
  - fact: [complete, test]
  - call: [sequence.supplied, item]
  - fact: [accepts_sequence, test, item, first_only]
```

| Strategy | Rule | Comparison |
| --- | --- | --- |
| `first_only` | T680 | Keep only the first element of a supplied sequence. |
| `duplicate` | T681 | Replace distinct values with copies of the first element. |
| `reversed` | T682 | Reverse the order. The bundled rule requires a positive membership check. |
| `empty` | T683 | Drop all elements. |
| `discard_previous` | T684 | Compare concatenation with the second input alone. At least one earlier element must disappear. |

Thin requires both the reference and the distinct replacement to pass every modeled check. It supports literal membership and exclusions, length comparisons, and comparisons at nonnegative literal positions. An absent position fails replay. Exact whole-sequence equality, unrelated assertions, conditional checks, unsupported writes and ambiguous effects can prevent a finding. Unresolved direct calls use a hypothetical ordered result with standard sequence semantics. The witness does not establish that an input should be preserved or that iteration order matters.

For a declared Go slice result with only exact size checks from 2 through 64, T681 can also construct a same-length slice of zero values without an input sequence. A separate nil check on the paired error slot is held fixed. A content check defeats this size-only substitution.

Go slice literals, Python lists, JavaScript, TypeScript and TSX arrays, and Rust arrays support concrete replay. Each input has at most 64 homogeneous literal elements, restricted to plain strings, Booleans or exact decimal integers. Single-input replay requires at least two elements. Two-input replay requires both inputs to be nonempty. Elided elements, array repetition syntax, keyed literals, dynamic indices and spreads are outside this analysis. Replay considers up to 64 checks and limits serialized witnesses to 4096 bytes.
