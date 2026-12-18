# Repeated sequence elements

Suppose a test checks only that `len(process([1, 2])) == 2`. Both `[1, 2]` and `[1, 1]` pass. Adding a check that the second value is present rules out that replacement.

[T681](../rules/sequence.yaml) asks whether a sequence of repeated elements passes. Its selector works in YAML and JSON.

```yaml
from: test.results
as: item
where:
  all:
  - not:
      fact: [reached, test, item]
  - fact: [accepts_sequence, test, item]
```

For a single literal sequence argument, thinmint checks that the input and a distinct same-length repetition of its first element both pass every modeled check, that the result is known to be a sequence (by a declared Go slice type or by a length, index or membership check on the result itself), and that at least one check constrains the result once sibling error checks are set aside. It supports literal membership and exclusions, length comparisons, and comparisons at nonnegative literal positions. An absent position fails replay. Unresolved direct calls assume standard ordered sequence semantics. A witness describes the test's constraints and cannot establish whether duplicates violate the contract.

A declared Go slice result with only exact size checks from 2 through 64 also admits a same-length slice of zero values. A separate nil check on the paired error slot is held fixed. A content check defeats this size-only substitution.

Go slice literals, Python lists, JavaScript, TypeScript and TSX arrays, and Rust arrays support concrete replay. The input must have 2 through 64 homogeneous literal elements, restricted to plain strings, Booleans or exact decimal integers. Elided elements, array repetition syntax, keyed literals, dynamic indices and spreads are outside this analysis. Replay considers up to 64 checks and limits serialized witnesses to 4096 bytes.
