# Function summaries

A test can check only the status of an operation that also writes to its input. A helper can run an assertion on behalf of its caller. thinmint records these relationships on the resolved operation so shared predicates can inspect the call without guessing what the function name means.

For example, consider a function that returns two results.

```go
func split(a, b int) (int, int) {
    return a, b + 1
}
```

Both arguments are evaluated. The first result depends only on the first argument and returns it unchanged. The second result depends on the second argument, with no unchanged binding. A check of one result does not establish what happened to its sibling.

## Query vocabulary

| Expression | Meaning |
| --- | --- |
| `op.summary` | Summary of a resolved invocation, when available |
| `summarized(op.summary)` | A complete transfer exists for this definition in the supported model |
| `op.summary.outputs` | One output per explicit modeled return slot |
| `out.result` | The caller's binding for this output |
| `out.inputs` | Contributing argument values in parameter order, deduplicated by identity |
| `out.identity` | An argument returned unchanged on every modeled alternative, when established |
| `resolved_output(out)` | The modeled inputs of this result are known |
| `op.summary.guards` | Branch values controlling alternatives |
| `op.summary.checks` | Bound assertions inside the call |
| `op.summary.effects` | Writes with the source site and affected binding |

These are graph relationships. Use the [operator reference](operators.md) for the typed YAML and JSON syntax. Check completeness before interpreting an empty set. A complete structural summary can still receive an unknown argument. It does not establish the runtime value of that argument or imply that an operation is pure.

## How it works

thinmint compiles a small expression graph once per eligible definition in each source snapshot. It reuses the graph across file workers and binds fresh values and checks for every invocation. Formal dependencies include control inputs when a guard selects distinct alternatives. Two identical return bindings can establish identity even when a guard precedes them. A direct store through a parameter is represented as an effect. A subsequent independent literal response can be replayed separately.

Go, Python, JavaScript, TypeScript, TSX and Rust use the same transfer builder for lowered scalar expressions, local aliases and direct helper assertions. Support depends on adapter syntax. For example, Go exposes multiple return slots, and Rust supports simple tail expressions. Production conditionals are limited to an explicit two-way choice between direct scalar returns in supported statement forms. Input dependencies are structural. Algebraic cancellation, overloaded operators and implicit effects may require manual review.

Limits are 64 formals, 64 top-level events, 256 registers and 32 explicit results. Captured values, nested calls, mutation through aliases, recursive helpers and complex branches can prevent a complete transfer. thinmint can retain partial effects and checks from bounded call analysis. Missing information cannot prove that an argument is ignored or that a write is absent.
