# Tracked text provenance

thinmint follows the origin of text observed by a check. Read evidence identifies the file in the tracked snapshot and the source span of the read. A search can match irrelevant text even when other checks in the same test are meaningful. Review the wording and the purpose of the search, especially for deliberately public text contracts.

A simple helper can return a read or a text projection of its argument. In Go and Python, thinmint carries the read through single-result straight-line helpers, supported conversions, and selected string operations. For instance, splitting a file read and searching a substring of a capture can still be a textual check. A semantic parser such as JSON decoding breaks that chain.

Complex data flow, dynamic paths, arbitrary callback transformations and ambiguous definitions can prevent a link. Unqualified relative paths assume the reader's directory. Library operations assume their standard semantics. No path resolution opens an input outside the scanned snapshot.
