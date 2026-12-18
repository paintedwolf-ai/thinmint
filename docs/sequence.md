# Repeated sequence elements

If a test requires two items, two copies of the first can pass. Requiring the second distinct item rules out that replacement.

[T681](../rules/sequence.yaml) tries two answers for a single literal sequence argument. One preserves the input. The other repeats its first element to the same length. The answers must differ and both must pass the modeled checks.

[Replay](../internal/engine/sequence.go) requires evidence of a sequence and at least one check on the result itself. It supports membership, exclusions, length and comparisons at nonnegative literal positions. A missing position fails replay. For unresolved direct calls, replay assumes standard ordered sequence semantics.

A declared Go slice result with only exact size checks from 2 through 64 also admits a same-length slice of zero values. A separate nil check on the paired error slot is held fixed. A content check defeats this size-only substitution.

Go slice literals, Python lists, JavaScript, TypeScript and TSX arrays, and Rust arrays support concrete replay. The input must have 2 through 64 homogeneous literal elements, restricted to plain strings, Booleans or exact decimal integers. Elided elements, array repetition syntax, keyed literals, dynamic indices and spreads are outside this analysis. Replay considers up to 64 checks and limits serialized witnesses to 4096 bytes.

## Losing information before comparison

T682 addresses a different risk. Sorting can hide changes in order, and converting to a set can hide duplicates. Check order or length separately when the contract depends on what normalization discards.
