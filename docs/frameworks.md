# Framework tables

thinmint learns what test framework names mean from typed tables, not from
code. A table states how a framework is bound and gives each name one effect.
The builtin tables live in
[`internal/graph/frameworks/tables`](../internal/graph/frameworks/tables) and
are compiled into the binary. `thinmint frameworks` lists what is loaded.

Tables use the same restricted YAML and JSON loader as rules. They cannot name
a rule, set a severity or carry advice. A table inside a scanned checkout is
never loaded. Add tables only from a trusted path:

```sh
thinmint scan --frameworks-file ./conventions/
```

The report records `run.frameworks_digest`, which identifies the loaded tables.

## Example

A project's own helper `assertSoup(actual, expected)` becomes an equality check
in every Python test that imports it from `soup`:

```yaml
framework: soup
surfaces: [py]
bind:
  - import: soup
names:
  assertSoup: {effect: check, kind: equal, operands: {actual: 0, expected: 1}}
```

`from soup import assertSoup` and `import soup as s; s.assertSoup(...)` bind
it. The same name without that import, imported from another module, or
reassigned in the test stays an unknown call.

## Fields

| Field | Meaning |
|---|---|
| `framework` | Unique table name. |
| `surfaces` | Surfaces the table applies to: `go`, `py`, `js`, `ts`, `tsx`, `rs`, `java`, `kt`, `cs`, `rb`, `php`, `swift`, `cpp`. |
| `bind` | One or more structures that establish the framework. Each names exactly one of `import`, `global`, `qualifier`, `receiver`, `handle`, `member` or `macro`. |
| `names` | Name to entry. A name has no meaning without a binding. |
| `unlisted` | Optional entry for names the table does not list. Receiver and qualifier bindings apply it only to names starting with their `prefix`. |

A binding may also set `prefix`, `export` with `role` for an imported or
ambient name that has a structural role such as `expect`, `label` for the
file's grouping label, `fatal` when every check stops the test, and
`handle_first` when the first argument is the test handle rather than an
operand, and `message_first` when an optional diagnostic message may appear as
the leading argument when one extra argument is given.

An entry has an `effect`:

| Effect | Meaning |
|---|---|
| `check` | An assertion of `kind` over operands. |
| `interaction` | A check on calls made to a test double. |
| `output` | Reads its arguments and does nothing else. |
| `failure` | Fails the test, stopping it when `fatal`. |
| `skip` | Skips the test. |
| `setup`, `teardown` | Runs around each contained test. |
| `expected_failure` | A block or call whose failure is the check. |
| `scoped_state` | Changes ambient state without suppressing failure. |
| `registration` | Declares a `test`, `suite`, `rows` or a `skip`. |
| `double` | A constructor whose result is a test double. Set `auto_members: true` when attribute access creates further doubles. |
| `wildcard` | A matcher that accepts every value. |
| `none` | No runtime effect. |

Checks and interactions take a `kind` from the check vocabulary and either
`operands`, mapping `actual`, `expected`, `message` and `tolerance` to argument
positions, or `rest: true` for every argument in order. Operand order belongs
to the framework: Testify's `Equal(t, expected, actual)` maps `expected: 0,
actual: 1`, and Tape's `t.equal(actual, expected)` maps `actual: 0,
expected: 1`. Further entry fields are `literal` (`null` or `undefined`
as the expected operand), `negate`, `variant`, `bare`, `callable` (a sole
callable argument whose failure is the check), `positional` (keyword or
unpacked operands are not modeled), `short` (`condition` or `unknown` when
operands are missing), `context` (the effect when the name opens a block) and
`arity`.

An unknown effect, kind or field, a duplicate name or binding, a role
position out of range and a table without a binding fail the load with a
file, line and column.

## Structure that stays in code

Tables say what names mean. How a surface finds imports, receivers, handles,
callbacks and macro operands is parser structure. Test declarations found by
name pattern, Tape plan and end, mock constructors and their stubbed returns,
and the Node `assert` catch pattern are not yet table entries.
