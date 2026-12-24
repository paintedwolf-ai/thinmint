# Function summaries

A test can check only the status of an operation that also writes to its input. A helper can run an assertion on behalf of its caller. thinmint records these relationships on the resolved operation so shared predicates can inspect the call without guessing what the function name means.

Consider a function that returns its first argument unchanged and increments the second. Both arguments are evaluated, but each result depends on only one input. Checking the first result leaves the increment untested.

## Query vocabulary

Rules read call facts through the operation. When thinmint can model the returned expression, `op.returned` gives its value. This can be known even when the call’s effects are uncertain. `returned_expression(op, value)` compares it with a value. `op.effects` lists writes with the source site and affected binding. Checks inside a helper appear in `test.checks`. Use `observes_effect(check, op)` to ask whether a check reads state changed by the call. A check of the return value alone cannot establish that the write happened.

A summary can resolve all calls without listing them individually. When thinmint summarizes a test helper that may contain calls, `test.operations`, `test.arguments`, `test.results` and the affected `path.operations` are incomplete. A visible call can still prove a match. A negative search or count can stay unknown, even if the nested call is pure or in a branch the helper would skip. `region.operations` describes its own structural region. A followed helper has a separate region.

Creating a generator alone does not run its body. Reading its elements can hide a production call or a helper’s inner calls. Thinmint tracks requests for elements through loops, eager comprehensions, quantifiers, unpacking, membership tests and sequence spreads in collections. Indirect consumers without modeled iteration semantics may still hide calls. Conditional use can leave other paths sharing the generator uncertain.

Use the [operator reference](operators.md) for the typed YAML and JSON syntax. Check completeness before interpreting an empty set. A complete structural summary can still receive an unknown argument. It does not establish the runtime value of that argument or imply that an operation is pure.

## How it works

The [summary builder](../internal/graph/lower/summary.go) records what a function can do, including writes, callbacks, exceptions and test actions. Go and Python use the same builder. The analyzer can reuse this information across calls to the same definition in the same test framework context. It binds effects to the arguments at each call.

When a helper runs an assertion, thinmint [follows its body](../internal/graph/lower/call.go) to record the check in the calling test. It can also [read a return expression](../internal/graph/lower/returned.go) without following the entire body. For example, a function may write to an argument and then return an independent literal. A check of that literal still says nothing about the write.

Recursion, unresolved calls and analysis limits can leave the result incomplete. A known return value alone cannot prove that an argument is ignored or a write is absent.
