# Framework tables

A framework table tells an adapter how to interpret a bound name. It cannot
assign priority or emit findings. The [built-in tables](../internal/graph/frameworks/tables)
ship with the binary. Use `thinmint frameworks` to list them or add a trusted
file or directory with `--frameworks-file`. thinmint never discovers tables
automatically in a scanned checkout. The report identifies the loaded set
with `run.frameworks_digest`.

## Example

Compare [Testify](../internal/graph/frameworks/tables/testify.yaml) and
[Tape](../internal/graph/frameworks/tables/tape.yaml). For equality, Testify takes a testing
handle followed by the expected and actual values. Tape uses the handle as
the receiver and puts the actual value first. Both tables give the engine
the same operand roles. A diagnostic message contributes no evidence about
the result.

## Fields

| Field | Meaning |
|---|---|
| `framework` | Unique table name. |
| `surfaces` | [Language surfaces](analysis.md#supported-surfaces) the table applies to. |
| `bind` | One or more structures that establish the framework. Each names exactly one of `import`, `global`, `qualifier`, `receiver`, `handle`, `member` or `macro`. |
| `names` | Name to entry. A name has no meaning without a binding. |
| `unlisted` | Optional entry for names the table does not list. Receiver and qualifier bindings apply it only to names starting with their `prefix`. |

Choose the narrowest binding that identifies the framework. A broad
receiver convention can also match unrelated project methods. Verify
both a bound call and a similar call with a different or shadowed binding.

An entry describes an effect, such as a check, failure, registration or
change to scoped state. For checks, distinguish the comparison kind,
operand roles and whether failure stops execution. A `replacement` installs a
double over a named binding. The table names the call and the adapter reads its
target, lifetime and delegation from the call itself. For expected failures,
identify which failure types are broad enough to accept unrelated errors.
See the [table loader](../internal/graph/frameworks/frameworks.go) for accepted
fields, effects and validation, and [pytest](../internal/graph/frameworks/tables/pytest.yaml)
for examples of expected failures and lenient marks.

## Structure that stays in code

Adapters resolve imports, receivers, handles, callbacks and macro operands.
They also interpret control flow such as [Tape completion](web.md#tape).
Changing a table alone cannot teach an adapter to parse a new construct.
