# Source bindings

The scan uses only the tracked snapshot for project definitions. The source index resolves direct definitions, rejects duplicate symbols and records selected file dependencies. Bindings add edges to the same graph used by YAML and JSON rules. Resolution does not imply a complete summary.

- Go recognizes same-module assertion helpers with lexical import aliases. With `--compiler`, Go's parser and type checker also identify package qualifiers at call offsets. The importer supplies empty in-memory package scopes. Only lexical package identity is consumed. Missing package members and type errors are expected. Exported same-module functions are then matched against the tracked definition index and nearest leading module directive. Package names must match the import path basename. Build constraints, module replacements, generics, dynamic receivers, external modules and workspaces are outside this pass. A 512 KiB file limit or 100,000 AST traversal events prevents compiler resolution, with a cause on affected uses.
- JavaScript, TypeScript and TSX support relative named, default and namespace imports of direct function exports, including local export aliases. Re-exports, package entry points and path mappings are unsupported.
- Python supports tracked sibling modules through named and module imports, plus direct receiver calls through a single file-local base chain bounded at 16 classes. Decorators, dynamic dispatch and multiple inheritance can obscure targets.
- Rust supports direct calls, parent references and simple `use super::` aliases inside inline modules. Rust macros are limited to the supported assertion forms. No procedural macros, build scripts or cross-crate resolution are invoked.

## Optional TypeScript API

Supply `--typescript /absolute/trusted/typescript/lib/typescript.js` at the checkout root to use an existing, trusted installation and a trusted Node executable on PATH. Both tools must reside outside the scanned checkout. The compiler is executable code. Verify its origin before opting in. No tools are downloaded or auto-selected from the project.

The bridge runs in a new temporary directory with an empty environment, synthetic file names, and an in-memory TypeScript host. It uses the checker for lexical import identities and immutable alias chains up to eight links. It does not read project configuration, plugins or dependency declarations. Files with relative imports are passed on stdin in batches. Each file is limited to 512 KiB and the snapshot to 64 MiB of eligible inputs. Each process has a 512 MiB V8 old-space limit and an 8 MiB output limit. A 60-second timeout applies to the whole pass per snapshot. A failed tool or invalid output stops the scan. Unsupported syntax and unresolved symbols remain opaque.

The TypeScript binding key includes both UTF-8 byte offsets of the call expression. A method invoked on a returned object and the call that produced that object can start at the same position. Only the matching span receives the resolved import.

An active Go test handle travels as a value through helper calls, including functions that return setup data. Passing a different object with a familiar parameter name cannot establish a testing assertion.
