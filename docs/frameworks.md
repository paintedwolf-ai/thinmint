# Framework tables

A framework table tells an adapter how to interpret a bound name. It cannot
assign priority or emit findings. The [built-in tables](../internal/frameworks/tables)
ship with the binary. Use `thinmint frameworks` to list them or add a trusted
file or directory with `--frameworks-file`. thinmint never discovers tables
automatically in a scanned checkout. The report identifies the loaded set
with `run.frameworks_digest`.

Built-in rows for imported names apply to external declarations. When
thinmint resolves a call to project code, it uses the local definition.
This also applies when scanning a framework's own repository. A framework
may therefore have checks or dynamically registered tests that thinmint
recognizes only in projects that import it as a dependency.

The Vitest tables bind both `vitest` and its [Vite+ re-export](https://viteplus.dev/guide/migrate)
`vite-plus/test` on JavaScript, TypeScript and TSX. A local path mapping
to a different implementation does not inherit those bindings.

A trusted table can describe local declarations under a new binding, such
as a new member of a known module. It cannot reuse a built-in framework
name, table filename or row binding to override the bundled interpretation.

## Example

Compare [Testify](../internal/frameworks/tables/checks/testify.yaml) and
[Tape](../internal/frameworks/tables/checks/tape.yaml). For equality, Testify takes a testing
handle followed by the expected and actual values. Tape uses the handle as
the receiver and puts the actual value first. Both tables give the engine
the same operand roles. A diagnostic message contributes no evidence about
the result.

## Fields

| Field | Meaning |
|---|---|
| `framework` | Framework name shared across its check and lifecycle tables. |
| `surfaces` | [Language surfaces](analysis.md#supported-surfaces) the table applies to. |
| `bind` | One or more bindings establishing how code reaches the table's names. Each sets exactly one of `import`, `ambient` (optionally scoped with `from`), `extension`, `base`, `provided`, `chain`, or `matcher` (optionally with `equality: true`), plus optional `space: macro`. |
| `like` | Optional name of an earlier table of the same kind whose rows this table inherits and overrides. |
| `failure`, `recorded`, `throws`, `derives` | Default failure semantics, recorded-failure behavior, thrown exception type, and exception/type hierarchy for checks in the table. |
| `settings`, `marks` | Optional runner configuration files and mark readers (in lifecycle tables). |
| `names` | Name-to-row definitions. A name has no meaning without a binding. |

Choose the narrowest binding that identifies the framework. A broad
receiver convention can also match unrelated project methods. Verify
both a bound call and a similar call with a different or shadowed binding.

An entry describes an effect, such as a check, failure, registration or
change to scoped state. For checks, distinguish the comparison kind,
operand roles and whether failure stops execution. For expected failures,
identify which failure types are broad enough to accept unrelated errors.
See the [table loader](../internal/frameworks/frameworks.go) for accepted
fields, effects and validation, and [pytest](../internal/frameworks/tables/checks/pytest.yaml)
for examples of expected failures and lenient marks.

## Structure that stays in code

Adapters resolve imports, receivers, handles, callbacks and control flow.
Changing a table alone cannot teach an adapter to parse a new construct.
