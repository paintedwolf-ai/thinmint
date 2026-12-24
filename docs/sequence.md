# Repeated sequence elements

If a test requires two items and checks only the first, two copies of the first can pass. Requiring the second distinct item rules out that replacement.

[T681](../rules/sequence.yaml) tries two answers for a single literal sequence argument. One preserves the input. The other repeats its first element to the same length. The answers must differ and both must pass the modeled checks.

[Replay](../internal/engine/sequence.go) requires evidence of a sequence and at least one check on the result itself. It supports membership, exclusions, length and comparisons at nonnegative literal positions. A missing position fails replay. A declared Go slice result or a known returned list or tuple establishes the sequence. An unresolved call alone cannot establish it.

A declared Go slice result with only exact size checks from 2 through 64 also admits a same-length slice of zero values. A separate nil check on the paired error slot is held fixed. A content check defeats this size-only substitution.

Concrete replay accepts Go slice literals and Python lists or tuples. The input must have 2 through 64 homogeneous literal elements, restricted to plain strings, Booleans or exact decimal integers. Elided elements, array repetition syntax, keyed literals, dynamic indices and spreads are outside this analysis. Replay considers up to 64 checks and limits serialized witnesses to 4096 bytes.
