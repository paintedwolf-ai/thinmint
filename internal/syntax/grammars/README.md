# Grammar tables

Ordinary builds embed the six compressed tables and their source manifest.
No grammar generation, C compiler or grammar checkout is required.

Run `go generate ./internal/syntax` from the repository root with Go, a
POSIX shell and gzip. The script runs the ts2go generator at the parser
version selected in go.mod. It checks each source module against the Go
module checksum in [sources](sources) and reads its generated parser.c.
TypeScript and TSX come from separate directories in the same module.
Each grammar is distributed under the MIT license of its source module.
The TypeScript notice also covers TSX.

The Go grammar has no external tokens. The other five use the corresponding
scanner from gotreesitter with lexical states from each generated table.
The unmodified upstream grammar.json and node-types.json files go into
compressed test fixtures. They check the mappings independently of table
generation and stay out of the executable.

Release checks regenerate the tables and license files on Linux and compare
them byte for byte. They compare the JSON fixtures after decompression
because gzip output can vary by platform. Releases include the
runtime and grammar licenses in `NOTICES`.

After regeneration inspect the diff and run `go test ./internal/syntax/...`.
A parser update can change recovery behavior even with unchanged grammar
sources.
