# Web assertion bindings

The JavaScript, TypeScript and TSX adapters share a lexical binding pass. thinmint follows direct imports, callback parameters and immutable identifier aliases up to eight steps. Local declarations and writes block inherited bindings. A module's framework label groups diagnostics. It does not establish which runner was invoked.

## Tape

A default import or a direct `const run = require('tape')` binds the test callback. The receiver can be renamed. thinmint recognizes equal, deepEqual, notEqual, ok, notOk and throws. Assertion messages are excluded from the checked values. A message string in the second argument of throws is diagnostic.

A synchronous callback can use a literal plan or a final argument-free end. These statements describe completion only. For example, a plan of two with one equality is incomplete. A plan with no behavioral assertion supplies no evidence about production data. Conditional scheduling, deferred callbacks, dynamic plans, extra statements after end and unsupported operations can leave completion unknown.

## Jest and Vitest

Direct named imports of expect can be renamed. thinmint also recognizes the ambient expect convention when the source contains no conflicting binding. It retains the fulfillment or rejection projection on the checked value for directly awaited and returned matcher chains. An expression-bodied arrow returns its expression. The projection distinguishes a check on the settled payload from a check on the promise object.

A floating matcher does not establish a check. Assigning a matcher promise to a local to await later is outside this direct analysis. Unrecognized matchers, detached callbacks and shadowed handles can invalidate whole-test claims. Type annotations do not establish runtime checks.

## Rendered values

For direct Testing Library imports, a render call can supply the view observed by screen queries. Local member reads and immutable aliases retain the connection from a query to a length or text check. A length check says nothing about the identity of the elements. thinmint never renders a component or executes a DOM query.

Multiple render statements, opaque rerender calls and unresolved hooks can affect the subject. Each hook is scoped to the tests in its enclosing suite, including tests declared earlier. A sibling suite does not inherit that hook. These are source-level relationships. The adapter cannot establish global DOM isolation, exact runner configuration or asynchronous scheduling.
