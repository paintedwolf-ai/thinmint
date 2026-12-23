# Framework tables

A framework table says what the names of a library mean: which of them check
something, what they compare, and what registers a test. It cannot assign priority or
emit findings. The [built-in tables](../internal/frameworks/tables) ship with the
binary, and `thinmint frameworks` lists them. The report identifies the set that was
used with `run.frameworks_digest`.

## Adding your own

Pass a file, or a directory with such files directly in it, with `--frameworks-file`.
The files end in `.yaml`, `.yml` or `.json` and are not links. Your tables are added to
the built-in ones. thinmint never looks for tables in a scanned checkout.

```yaml
framework: soup
surfaces: [py]
bind:
- import: soup
names:
  assert_soup: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}
```

With this table, `assert_soup(bowl(1), 3)` counts as a check that the result of
`bowl(1)` equals 3, if `assert_soup` is imported from `soup`. Without it the call is
unresolved.

| Field | Meaning |
|---|---|
| `framework` | A name of your own. Several of your files can share it. |
| `surfaces` | The [language surfaces](analysis.md#supported-surfaces) that the table applies to. |
| `bind` | Where the names come from, for example the module that is imported. |
| `like` | A table of the same kind whose rows this one takes. `names` then holds only what differs. |
| `names` | One row for each name. |

A table whose rows have an `effect` is about checks, any other about how tests are
registered and run. One file holds one kind.

It is an error if a table takes the `framework` or the file name of a built-in one, or
has a row that a built-in table already has for the same binding. Two tables that say
something else of one name would only make it unknown. New names of a module that a
built-in table describes are fine, under a `framework` name of your own.

Choose the narrowest binding that identifies the library. Verify a bound call and a
similar call whose name comes from somewhere else.

[Library and framework rows](frontend.md#library-and-framework-rows) describes every
binding and field, [Check shapes](frontend.md#check-shapes) the rows of checks, and
[Lifecycle](frontend.md#lifecycle) the rows that register tests.
