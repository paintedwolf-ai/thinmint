# Tracked text provenance

The shared `tracked_read(Value)` fact follows the origin of text observed by a check. Read evidence identifies the file in the tracked snapshot and the source span of the read. A search can match irrelevant text even when other checks in the same test are meaningful. Review the wording and the purpose of the search, especially for deliberately public text contracts.

A simple helper can return a read or a text projection of its argument. In Go, Python, JavaScript, TypeScript, TSX and Rust, thinmint carries the read through single-result straight-line helpers, supported conversions, and selected string operations. For instance, splitting a file read and searching a substring of a capture can still be a textual check. A semantic parser such as JSON decoding breaks that chain.

JavaScript, TypeScript and TSX additionally support:

- Earlier enclosing constant call initializers and tracked paths built from module locations, including `import.meta.dirname`. A path passed to a reader in another module retains the original anchor. Both alternatives of a supported path conditional must agree.
- Optional numeric captures, indexing relative to the same sequence's length, concatenation of two tracked values, and nullish fallbacks to empty text or an empty array.
- A bounded projection of helper returns, including slices selected by branches and loops. All explicit returns must have the same read origins. Replacing the middle of a string between two slices preserves a link to the original read. Replacement text and conditional imports may also contribute. thinmint does not prove that any particular byte survives, that the helper returns on every path, or that the helper is pure.

The extra projection handles statement bodies up to 8 KiB, 16 returns, eight helper levels and 256 expression visits per query. It retains up to 64 enclosing bindings per test within a 512-node scope search. Complex data flow, dynamic paths, arbitrary callback transformations and ambiguous definitions can prevent a link. Unqualified relative paths assume the reader's directory. Library operations assume their standard semantics. No path resolution opens an input outside the scanned snapshot.
