# Front end

The front end turns source text into the [fact model](model.md). Its output is
the model's primitives and nothing else.

| Stage | Package | Reads | Produces |
|---|---|---|---|
| Parse | `internal/syntax` | source, `mappings/<surface>.yaml` | one common tree per file |
| Resolve | `internal/syntax/resolve` | trees, language rules | what each name refers to |
| Discover | `internal/graph/lifecycle` | trees, identities, framework rows | tests with their hooks, inputs and rows |
| Read checks | `internal/graph/checks` | a call, its identity, framework rows | a check with its subject and operands |
| Lower | `internal/graph/lower` | all of the above, language rules | facts |

`internal/language` holds the language rules, one `<surface>.yaml` per surface.
`internal/graph` holds the fact model. `internal/index` owns the files of one
scan and calls the stages. Mappings, rules and built-in tables are embedded in
the binary. None is read from a scanned checkout.

Four things vary, and each has one place:

- how a construct is **written**: the grammar's mapping
- what a construct **means** in a language: a language rule
- what a **library or framework name** means: a table row
- a construct that exists in **one language only**: a [named escape](#named-escapes)

No other code may depend on the language. A stage that needs to know more asks
for a node part, a rule or a row, and never for the surface.

## Common tree

A file is a flat array of nodes. A node has a kind, a span, attributes and
parts. A part holds one node or an ordered list. `syntax.Node` is a small
handle into the array, so a tree has no pointers for each node, can be shared
between goroutines and stays valid after the parser closes. The tree is
immutable.

Every node keeps the span of the source it came from. A node the mapping
creates, such as the member access inside a Java call, has the span of the text
that states it. Text is available for two purposes: the decoded value of a
`name` or `literal`, and showing source to a reader. No stage decides anything
from the text of any other node.

### Node set

The set is closed. A part marked `?` may be absent, `*` is a list. Parts are
listed in the order they are evaluated unless the text says otherwise.

| Kind | Parts | Attributes |
|---|---|---|
| **Declarations** | | |
| `module` | items* | |
| `import` | path, names* (`entry`: key exported name, value local name) | `form`: named, whole, wildcard, static, reexport |
| `function` | annotations*, receiver?, parameters*, result?, body? | `name`, `modifiers` |
| `class` | annotations*, bases* (`type` or `call`), parameters*, members* | `name`, `form`: class, interface, enum, namespace, extension; `modifiers` |
| `field` | annotations*, type?, value?, getter?, setter? | `name`, `modifiers` |
| `parameter` | annotations*, target, type?, default? | `label`, `variadic`, `by`: value, reference, name |
| `annotation` | value (`name` or `call`) | `target`: declaration, enclosing |
| **Statements** | | |
| `block` | items* | `label` |
| `binding` | value?, targets* | `declares`, `scope`: block, function; `constant`, `op` for compound assignment |
| `branch` | subject?, arms* | `breakable`, `label` |
| `arm` | patterns*, test?, body | `falls`: control continues into the next arm |
| `loop` | init?, over?, test?, target?, body, step?, otherwise? | `form`: each, while, until, forever; `tests`: before, after; `binds`: default, key; `label` |
| `exit` | value? | `form`: return, throw, break, continue; `label` |
| `try` | body, handlers*, otherwise?, finally? | |
| `handler` | types*, target?, test?, body | |
| `resource` | items* (`binding` or expression), body | |
| `defer` | body | `until`: block, function |
| `yield` | value? | `form`: one, each |
| **Expressions** | | |
| `call` | callee?, type_arguments*, arguments*, block? | `form`: plain, construct, element, macro; `optional` |
| `argument` | value | `label`, `spread` |
| `lambda` | captures*, parameters*, body | `modifiers`, `returns`: body, explicit |
| `member` | object?, name | `static`, `optional` |
| `index` | object, keys* | `optional` |
| `name` | | `text`, `space`: value, type, macro, instance |
| `literal` | | `form`: text, number, bool, null, pattern, symbol; `value` |
| `template` | parts*, tag? | |
| `collection` | entries* | `form`: list, map, set, tuple, record |
| `entry` | key?, value | `spread` |
| `operator` | operands* | `ops`: one operator, or one for each gap in a comparison chain |
| `conversion` | value, type? | `form`: cast, checked, present, test |
| `range` | from?, to?, step? | `inclusive` |
| `comprehension` | clauses* (`loop` without a body, or a test), entry | `form`: list, map, set, lazy |
| `await` | value | |
| `spawn` | body | |
| **Shared** | | |
| `pattern` | parts*, type?, value? | `form`: any, bind, value, list, record, type, alternatives; `name` |
| `type` | name, arguments* | `nullable` |
| `comment` | | `text` |
| **Not modeled** | | |
| `opaque` | inside* | `reason` |
| `loss` | inside* | `form`: error, missing |

Operators have one spelling in the tree: `eq`, `ne`, `same`, `not_same`,
`loose_eq`, `loose_ne`, `lt`, `le`, `gt`, `ge`, `compare`, `in`, `not_in`,
`matches`, `not_matches`, `and`, `or`, `coalesce`, `not`, `add`, `sub`, `mul`,
`div`, `floor_div`, `mod`, `pow`, `neg`, `bit_and`, `bit_or`, `bit_xor`,
`bit_not`, `shl`, `shr`, `concat`, `address`, `dereference`, `send`, `receive`,
`propagate`, `attempt`, `pipe`. What `eq` compares is a language rule.

Modifiers are also closed: `async`, `generator`, `static`, `abstract`,
`override`, `open`, `private`, `lazy`, `test_only`, `const`.

### What the constructs mean

- **Calls have one form.** A receiver is the `object` of a `member` callee. A
  macro is a call with `form: macro`, which only changes the namespace its name
  is looked up in. A JSX element is a call with `form: element`: it builds a
  value from its arguments and does not enter the component.
- **A trailing block** is the call's `block`, whether a Ruby block, a Kotlin or
  Swift trailing lambda, or the body after a C++ registration macro. Passing the
  same function as an argument is an `argument`.
- **A choice is a `branch`.** `if`, `unless`, a modifier, a ternary, `guard`,
  `switch`, `match` and `when` differ in their parts. Arms are tried in order.
  An arm without patterns or a test is the default and is tried last wherever it
  is written. A branch in an expression has the value of the arm taken.
- **`and`, `or` and `coalesce` evaluate the right operand only when the left
  one requires it.** An optional member, index or call skips the rest of its
  access chain when the object is null. A comparison chain evaluates each
  operand at most once and stops at the first false comparison.
- **`finally` runs on every exit from the body or a handler.** An exit in
  `finally` replaces the exit in progress. `otherwise` runs only when the body
  completes.
- **`resource`** evaluates its items in order, runs the body, then releases
  them in reverse on every exit. A row can say that an item absorbs a failure.
  Without a row, an item that is not known to release only is an unknown over
  the resource's exits.
- **`defer`** evaluates a call's callee and arguments where it is written, runs
  the call when the named scope ends, and runs the last one first. A deferred
  block evaluates everything when it runs.
- **Patterns** test and bind. A bound name depends on the part of the subject it
  names. A name that does not declare compares.
- **`propagate`** is Rust's `?`: it leaves the function with the failure or has
  the unwrapped value. **`attempt`** is Swift's `try?`: a failure becomes null.
  `conversion` with `form: present` is a non-null assertion and may throw.

## Grammar mapping

There is one mapping file for each grammar. It names the grammar and has an
entry for every named node kind the grammar can produce:

```yaml
grammar: java
reserved: []
kinds:
  method_invocation:
    is: call
    parts:
      callee:
        is: member
        parts: {object: {field: object}, name: {field: name}}
      type_arguments: {field: type_arguments, each: true}
      arguments: {field: arguments, each: true}
  parenthesized_expression: {transparent: true}
  line_comment: {transparent: none}
  synchronized_statement: {opaque: a lock can order other threads}
```

### Entries

| Entry | Result |
|---|---|
| `is` with `parts` and `set` | A common node. `set` gives attributes fixed values. |
| `transparent: true` | The node's mapped children take its place. |
| `transparent: none` | Trivia. It has no meaning and no children to keep. |
| `opaque: <reason>` | An `opaque` node. Its mapped descendants are kept in `inside`. |
| `cases` | A list of the entries above, each with `when`. The first that holds is used. The last has no `when`. |
| `escape: <name>` | A [named escape](#named-escapes) of this package. |

### Selectors

A part takes one selector, or a list of selectors of which the first that finds
a node is used:

| Selector | Finds |
|---|---|
| `field: f` | the grammar's field |
| `child: [k]` | the only child of one of these kinds |
| `children: [k]` | all children of these kinds, in source order |
| `after: t`, `before: t` | limits `child` or `children` to one side of an anonymous token or named kind |
| `leading: [k]` | the unbroken run of these kinds immediately before the node, such as Rust attributes |
| `self: true` | the node itself, for a leaf |
| `is: ...` | a new common node from the same grammar node |

`each: true` takes the mapped children of what was found. `as: argument`,
`as: entry`, `as: pattern` and `as: block` wrap what was found when it is not
already that kind. A node in `leading` is removed from its parent's items.

`set` gives an attribute a constant, the text of a field that holds a name, or
`from: {field: f, values: {token: attribute}}` for a closed set of tokens. An
unlisted token makes the node `opaque`.

### Conditions

`when` tests structure only: `has` and `lacks` name a field, token or child
kind; `parent` and `kind` name grammar kinds; `count` compares the number of
nodes a selector finds; `token` gives the values of an anonymous token. A
condition can follow a `path` of fields. The one test on text is `word`. It
accepts only words listed in the file's `reserved` list, each a word of the
language that the grammar parses as an identifier, such as Kotlin's `null`. A
condition cannot name a function, a framework or a user's identifier.

### Checks on a mapping

The loader compares each file with the node kinds, fields and tokens compiled
into the grammar. It fails for a kind without an entry, an entry, field or token
the grammar lacks, a part the common kind does not have, a required part with no
selector, and `cases` without a last default. A grammar upgrade that adds a kind
fails and names it.

Conversion never fails. If a required part is absent the node becomes `opaque`
with the reason `missing <part>`. If a node has a mapped child that no selector
took, that child is added to an `opaque` sibling with the reason
`unread <kind>`, so nothing the parser found is dropped.

## Opaque and loss

`opaque` marks source the front end does not model. `loss` marks source the
parser did not understand. Both keep what could be mapped inside them, and that
decides the extent of the resulting `Unknown`.

| Position | Extent | What becomes unknown |
|---|---|---|
| a value, with no call, binding, exit or `loss` inside | `variable` | that value and everything computed from it |
| a value with a call inside | `call` | also the calls inside and the state they could reach |
| a statement or an arm | `construct` | also names it binds, state it could reach, whether later statements in the block run, and whether it holds a check |
| a parameter, annotation or modifier | `declaration` | how that declaration runs and what it receives |
| a member of a class | `declaration` | the class's members with that name, or all of them if it has no name |
| an item of a module, or an import | `file` | names no other item declares |

The state a construct could reach is the names mentioned inside, the values
those names share by reference, and all shared state if it contains a call that
does not resolve to a pure row.

A `loss` cannot be trusted to end where the parser says. Its extent is at least
the smallest statement or declaration that contains it. If that is an item of a
block, later items of the same block are also in doubt, until a complete
declaration starts. A `missing` token that the grammar requires but that does
not change the parts of the node is recorded and has no extent.

A construct that a language does not have produces nothing. It needs no entry
and no unsupported marker.

## Language rules

A language rule is a named choice with a closed set of values. Each surface
states a value for every rule. The resolver and the lowering read them through
`language.Rules`. No other type describes a language.

| Rule | Values | Question |
|---|---|---|
| `scope.locals` | block, function | How far does a local reach? |
| `scope.assignment` | declares, assigns | Does assigning a name that no enclosing function scope declares create it? |
| `scope.closure` | shares, reads, copies, listed | What may a nested function do with an outer local? `reads`: assigning makes a new local. `listed`: the captures say. |
| `scope.hoists` | set of functions, types, bindings, imports | What is visible before it is declared? |
| `scope.members` | bare, qualified | Can a bare name in a class body refer to a member? |
| `scope.files` | file, package, module, loaded | Which other files share top-level names? |
| `scope.spaces` | set of type, macro, instance | Which kinds of name are separate from values? |
| `import.path` | relative, package, root, include, module | How does an import path name a file? With the file suffixes to try. |
| `import.binds` | last, first, path, members | What local name does a whole import create? |
| `import.conflict` | error, last | What happens when two wildcards supply one name? |
| `import.implicit` | list of modules | What is imported without being written? |
| `member.self` | list of names, or first parameter | What names the current object, and what names its base? |
| `member.open` | yes, no | Can another declaration add members to a type? |
| `member.dynamic` | list of members | Which members answer names that are not declared? |
| `member.accessor` | none, declared, any | Does reading a member without parentheses run code? |
| `name.calls` | yes, no | Is a bare name that is no local a call? |
| `construct.by` | set of keyword, call, member, literal, declaration | How is an instance made? With the constructor's name. |
| `value.falsy` | set of null, zero, nan, empty_text, zero_text, empty_collection | What is false in a condition? Empty means that only a boolean is allowed. |
| `value.eq` | value, identity, primitive, coerces | What does `eq` compare? `primitive`: identity for objects. |
| `value.copies` | set of record, collection | What is copied by assignment? |
| `call.order` | left, unspecified | In what order are arguments evaluated? |
| `call.async` | eager, inline, deferred | When does the body of an async function run? |
| `loop.single` | item, key | What does one loop variable bind for a list? |
| `binding.success` | set of index, conversion, receive | Which values also yield whether they succeeded? |
| `return.last` | none, lambda, single, body | When is the last expression the result? |
| `failure.types` | tree of type names, with the root and the assertion failure | Which failures does a handler accept? |

Surfaces that differ only in what a library offers have the same rule values. A
size function, a text prefix test, an environment read or a promise combinator
is a row of a standard-library table, keyed by resolved identity like any other.

A new rule needs two values used by two surfaces, or a meaning no mapping can
state. A rule never names a framework, a file or a detector.

## Resolver

`resolve.Name` and `resolve.Member` answer one question: which declaration does
this refer to?

| Outcome | Carries |
|---|---|
| `Definite` | the declaration's node |
| `External` | module path and member path, such as `org.junit.jupiter.api.Assertions` `assertEquals` |
| `Unknown` | a reason and the candidates |

A bare name is looked up in this order, and the first tier with an answer wins:
enclosing blocks and functions, members of enclosing classes when
`scope.members` is `bare`, the file, named imports, files that share names,
wildcard imports, implicit imports.

- A local hides every outer meaning from the point `scope.hoists` allows. Before
  that point, the name is unknown if the language gives it no other meaning.
- A binding made by a pattern, parameter, loop, handler, resource or import is a
  local like any other.
- An imported name is followed through re-exports, aliases and constant bindings
  of a module or function to its declaration. An assignment to an exported
  name, or two assignments to an alias, makes it unknown.
- An import path that names no file in the tree is external. A path that could
  name two files is unknown.
- If two wildcard imports could supply a name, the answer depends on
  `import.conflict`. With `last`, the last import that could supply it wins, and
  one whose names are not known makes the answer unknown. With `error`, valid
  source has one supplier, so a module known to export the name supplies it. Two
  known suppliers are unknown. A table can tell the resolver that a module
  exports a name. It cannot tell it that a module does not.
- A bare name that nothing supplies is external only if the surface declares it
  as an ambient name, as Python's builtins are. Otherwise it is unknown.

A member is looked up on the declared or constructed type of its object: own
members, then members added by other declarations, then each base in order. A
base outside the tree makes every member not found before it unknown. So does a
`member.dynamic` declaration. An object whose type is not established has
unknown members. `External` modules and types have external members.

The type of an expression is established by a declaration, a construction, a
literal, a conversion or a definite function's declared result. It is not
inferred from how the value is used.

An identity is never established by spelling, letter case, file name or the
framework a file appears to use.

## Library and framework rows

A table binds rows to identities:

```yaml
framework: junit
surfaces: [java, kt]
bind:
  - import: org.junit.jupiter.api.Assertions
names:
  assertEquals:
    effect: check
    kind: equal
    subject: {argument: 1}
    operands: [{expected: 0}, {tolerance: 2, type: real}, {message: 2, type: text}]
    failure: throw
```

| Binding | The name is reached |
|---|---|
| `import` | through an external module or type |
| `ambient` | as a name the runner supplies without an import |
| `extension` | as a member an imported module adds to other types |
| `base` | as an inherited member of a class with this external base |
| `provided` | as a member of a value the lifecycle supplies, such as Go's testing handle |
| `chain` | as a link on the value another row yields |
| `matcher` | as an operand of a check that accepts this matcher group |

`chain` and `matcher` take a name that only joins tables: a row with
`yields: assertj` produces what a table bound with `chain: assertj` continues.
Code never interprets that name.

A row belongs to one identity. The same method name on `Assert` and on
`StringAssert` has two rows. A table may take the rows of another with `like`
and restate the ones that differ, which is how the snapshot rows of Jest and
Vitest differ only in `failure`. If a name could belong to more than one table,
each field on which the candidate rows agree holds, and each field on which they
differ is unknown.

A row states what a name means. It has no field for a rule, a priority or a
claim of support. Support is shown by a
[conformance pair](#conformance-pairs).

## Check shapes

How a check is written follows from its binding. The remaining choices are
fields of the row, and they are independent of each other.

| Form | Binding | Example |
|---|---|---|
| call | `import`, `ambient`, `base`, `provided` | `assertEquals(3, x)`, `EXPECT_EQ(x, 3)` |
| chain | `chain`, `extension` | `expect(x).toBe(3)`, `x.ShouldBe(3)`, `x shouldBe 3` |
| matcher | `matcher` | `assertThat(x, is(3))`, `expect(x).to eq(3)` |

### Subject

| Source | The subject is |
|---|---|
| `argument: n` | that positional argument, or `argument: label` |
| `receiver` | the value the name was reached through. On a chain this is the chain's subject. |
| `block` | the call's trailing block, or the body of the `resource` the call opens |
| `rest` | the statements that follow in the test, as after PHPUnit's `expectException` |
| `none` | nothing |

A list gives alternatives, and the first one present is used.
`applied: true` on an argument passes the arguments after it to that callable.
So `subject: [block, {argument: 1, applied: true}]` reads both
`with self.assertRaises(E):` and `self.assertRaises(E, f, 1)`.

`view` compares a projection of the subject for this check only: `message`,
`size`, `type`, `text` or `status`. `hasMessage("x")` is an equality with
`view: message`. The next link sees the whole exception again.

### Use

| Use | Meaning |
|---|---|
| `value` | The subject's value is compared. This is the default. |
| `must_fail` | It is run and must fail. An operand can limit how. |
| `must_not_fail` | It is run and any failure fails the check. |
| `must_end` | It is run and must end the process. |
| `must_have` | It is run and must have the named effect: `output`, `symbol`, `change`, `time` or `result`. |
| `holds_checks` | It is run and the checks inside count, each with its own meaning. |

With a use other than `value`, the subject is a callable or a block and is
lowered as a region of the test. An argument that is not a function in the
source and does not resolve to one is an unknown over that region.

### Operands

Each operand has a role and a source. The roles are `expected`, `tolerance`,
`message`, `failure`, `bound`, `matcher`, `operator`, `predicate`, `arguments`
and `call`. The sources are:

| Source | Example |
|---|---|
| argument position or label | `assertEquals(3, x)`, `#expect(throws: E.self)` |
| `rest: n` | every argument from position `n` |
| `type_argument: n` | `Assert.Throws<E>(...)` |
| `link: name` | the 10 in `be_within(1).of(10)` |
| `stream` | what follows `<<` after a C++ assertion |

- `type` limits an operand to arguments whose established type is `text`,
  `integer`, `real` or `callable`. Two operands may share a position if their
  types differ. If the argument's type is not established and the choice changes
  the meaning, the check is unknown.
- A `matcher` operand is read by the matcher's own row. Nesting has no special
  case: `Not(Eq(3))` is a `Not` row with `negates: next` and a `matcher`
  operand, and `is(m)` is a row with a `matcher` operand and no kind of its own.
  When an operand can be a matcher or a value, it is a matcher if it is a call
  with a matcher row, and a value if its type is established as something else.
  Otherwise the check is unknown.
- An `operator` operand is a symbol, text or operator object that names one of
  the tree's operators. `assert_operator x, :<, 3` is the check `x < 3`.
- `predicate` with `arguments` is the check that the call of the predicate with
  those arguments is true. `EXPECT_PRED2(p, a, b)` checks `p(a, b)`.
- A truth check whose subject is a comparison is the check that comparison
  states. This is lowering, not a shape.
- A `call` operand describes a call that is not made: the link after
  `verify(m)`, the lambda body in `Verify(x => x.Run(1))`, the second argument
  of `EXPECT_CALL`. It must be a single `call` on the double. It yields the
  double, the member name and the argument values, and never an operation. The
  check is an `interaction`. Any other expression there is unknown.

### Links

A row on a chain can be a check, a step, or both.

| Field | Values |
|---|---|
| `negates` | `next`: the next check. `rest`: every later check. |
| `settles` | `value` or `failure`: the subject becomes what the promise settles to |
| `joins` | `and` starts another check on the same subject. `or` makes both checks alternatives, reported as one check of unknown kind. |
| `returns` | what the call's value is: `chain` (default on a chain), `subject`, `failure`, `matched`, `nothing` (default for a call) |

`XCTUnwrap(x)` and `#require(x)` are checks with `returns: subject`: the result
is the same value, known to be present. `assertThrows` has `returns: failure`.
FluentAssertions' `Which` is a step with `returns: matched`.

Negation changes the kind through one table in the model. A kind without an
opposite, and a kind whose negation accepts most values, stays that kind with
`negated` set.

**A link without a row makes the check unknown from that link on.** Checks
before it hold. If nothing before it was a check, the whole expression is one
unknown check on the subject. A chain that ends without a check is an incomplete
assertion, a fact in its own right.

A step with its own `subject` replaces the chain's subject. Pest's `and($y)` has
`subject: {argument: 0}`. A step whose row has a list of `words`, as Chai's `to`, `be` and `have`, passes
the subject on.

### Effects that are not checks

`failure`, `skip`, `output`, `double`, `wildcard`, `ambient`, `scoped_state`,
`snapshot`, `none` and the standard-library effects `size`, `text`, `message`,
`quantifier`, `reversible`, `nullable`, `pure`, `completes` and `waits` use the
same bindings and operand sources.

`constrains` applies to the checks of the test rather than to a value: `count`,
`some`, `none` or `ended`. It covers `expect.assertions(2)`,
`expect.hasAssertions()`, Tape's `plan` and `end` and PHPUnit's
`expectNotToPerformAssertions`.

`completes` and `waits` settle detached work. A `spawn`, or a call whose row
detaches its block, is a detached region. It is settled if every path of the
test waits on a value that the region completes, such as a wait group, a
channel, a promise or a task handle. A value that escapes to unmodeled code
leaves it unknown.

### Failure

`failure` is `throw`, `record` or `unknown`. A thrown failure ends the region
and a handler that accepts the assertion failure type catches it. A recorded one
does neither.

## Lifecycle

A test runs in a tree of scopes: file, class, suite and function. Tables say
which declarations open a scope, register a test, run around it, supply its
inputs or supply its rows. One engine builds the scopes and assembles each test.

### Registration

| Field | Values |
|---|---|
| `registers` | `test`, `suite`, `section`, `hook`, `provider`, `rows`, `skip` |
| `by` | `annotation`, `call`, `convention`, `base` |
| `title`, `body` | an operand source |
| `runs` | `all`: each child runs once inside its parent. `one`: the parent runs again for each leaf, as with Catch2 sections. |

`by: call` needs a resolved call with a body, which may be nested in a class
body, an `init` block or an argument to a base constructor. `by: base` makes a
class a suite when a base resolves to the bound identity.

`by: convention` states a documented rule of the runner, and all parts it lists
must hold: `prefix` or `pattern` of the declaration's name, `kind`, `files`,
`parameter` type, enclosing `base`. It is evidence that the runner calls the
declaration. It says nothing about what the declaration means or tests.

A link or an argument can modify a registration: `skip`, `focus`, `lenient`,
`rows`, `tag`. A skip or a lenient mark with a condition keeps the condition as a
value. It is unconditional only if that value is a known constant.

### Hooks

A hook has `when`: `before`, `after` or `around`, and `each`: `test` or `scope`.
Hooks run from the outermost scope inward and from the base class to the derived
one. After-hooks run in reverse, on every exit. An override replaces the base's
hook of the same name. In a scope, hooks run in declaration order when the
framework documents it. Otherwise their order is unknown and matters only if
they touch the same state. The body of an `around` hook is split at its `yield`
or at the call of its parameter.

A constructor is a before-hook when the framework makes an instance for each
test. The table states this with `instance: test` or `instance: scope`.

### Provision

| `through` | A value reaches the test by | Example |
|---|---|---|
| `field` | a member that a hook, constructor or initializer sets | JUnit, xUnit |
| `parameter` | a parameter, matched by `name`, `type` or `position` | pytest, Go's handle |
| `lazy` | a declared name that is evaluated once, on first use | RSpec `let` |
| `context` | an object that a hook fills and the body reads | AVA, Go fixtures |

The value is what a provider returns or yields, what the hook assigns, or a
`provided` value whose members have rows. A provider can take its own inputs the
same way. A cycle or two equal providers is unknown.

State that outlives one test is marked `shared`. This covers scope-level hooks,
static fields, module variables that are written, and providers with a wider
scope. A shared value keeps its origin. Changes made by other tests are never
simulated, so its content is unknown once any test or hook can change it.

### Rows

| Source | Example |
|---|---|
| `values` | literal lists, repeated annotations, a `with([...])` link |
| `product` | several sources combined, as with stacked `parametrize` marks |
| `text` | a table in a literal, with its `separator`: `@CsvSource`, `test.each` templates |
| `member` | a function, field or property found by the name or identity in an operand |
| `loop` | a loop over literal elements whose body registers one test |
| `attached` | a separate declaration that names the suite, as `INSTANTIATE_TEST_SUITE_P` |
| `generated` | the framework makes the values. The rows are unknown and the test is one declaration. |

Row values reach parameters by `position`, by a list of `names`, or as one
value. A source that is not a literal, or a `member` that does not resolve to
one, gives a single test with unknown inputs. A framework that takes the
returned value of a property as its check says `result: truth`.

### When something is missing

A base class, provider, hook or row source outside the tree leaves an unknown
with extent `declaration` on each test it could affect. It names the missing
identity. The body is still lowered. Values set or used only in the body are not
affected.

## Lowering

The lowering walks the common tree of a test body directly. There is no
intermediate program between the tree and the facts.

- A `frame` holds one activation of a function: its bindings, current region,
  receiver and arguments. Entering a definite callee opens a frame on the
  callee's tree. Each row of a table-driven test is a frame with different
  arguments. Depth and work are bounded, and reaching a bound is an unknown.
- Statements produce regions, exits and paths. Expressions produce values,
  operations and flows. Reading a call first asks for its identity, then for a
  row, then for a definite callee. A call with none of these is an external or
  unknown operation.
- A branch that only fails the test, such as `if got != want { t.Fatal() }`, is
  also a check of the condition that avoids it. This holds for any failure row
  or uncaught throw.
- The lowering asks for a node part, a rule, an identity or a row. It has no
  switch on a surface, a framework or a name.

## Conformance pairs

A pair is a set of small projects in `internal/graph/conformance/pairs/<obligation>/<surface>/`:
`positive` must show the claimed fact, `control` differs only in what defeats
it, and `unknown` hides the deciding part. `pairs.tsv` gives the expected result
of each. A mapping, rule value, row field or escape is supported on a surface
only if a pair on that surface shows it.

## Named escapes

An escape is code for a construct that exists in one language and has no
counterpart in another. It is a function in the package of its stage,
registered in `escapes.go` with a name, its construct, the reason nothing else
shares it, and its pair. An escape produces common nodes or a row's parts. It
cannot emit a fact, read a framework name or be called from outside its stage.

| Escape | Stage | Construct | Why no other language shares it |
|---|---|---|---|
| `rust_token_tree` | syntax | A macro's arguments and a `macro_rules!` body are unparsed tokens. | Other grammars parse macro arguments as expressions. The tokens are parsed again as an argument list with the same grammar. A tree that does not parse is `opaque`. A `macro_rules!` with one arm becomes a function in the macro namespace whose parameters are passed by name. |
| `cpp_macro_body` | syntax | `TEST_CASE("x") {}` and `TEST_F(A, B) {}` are not C++ until the preprocessor runs, so the grammar reads a statement with no `;` and a stray block, or a function with no result type. | Only C++ has a macro whose expansion supplies a declaration's head. The call takes the block that follows as its `block`. |
| `php_doc_tag` | syntax | `@test` and `@dataProvider rows` in a documentation comment are annotations. | Elsewhere an annotation is syntax. Tags become `annotation` nodes with an ambient name. |
| `go_example_output` | lifecycle | The comment `// Output:` that ends an `Example` function is its expected output. | No other framework bound here takes an expected value from a comment. |

Difficulty is not a reason for an escape. If a second language needs the same
construct, the escape becomes a selector, a rule or a field.

## Worked examples

Each line shows a construct and the tree or row that expresses it.

**Python**

- `with pytest.raises(E) as e: f()` is a `resource` with a binding. The row for
  `raises` has `subject: [block, {argument: 1, applied: true}]`, `use: must_fail`
  and `returns: failure`.
- `case {"k": [x, *_]} if x > 0:` is an `arm` with a `record` pattern, a `list`
  pattern, a `bind` pattern and a `test`. `x` depends on the subject. `case A:`
  binds, `case m.A:` compares.
- `def test_a(client)` takes `client` through `parameter` by `name`. The provider
  is found in the class, the file, then each `conftest.py` outward. One outside
  the tree is unknown.

**Java**

- `assertThat(xs).as("n").hasSize(2).contains(y)` is nested `call` and `member`
  nodes. `assertThat` yields `assertj`. `as` is a step. Two checks share one
  subject, which is evaluated once.
- `catch (A | B e)` is one `handler` with two types.
- A `@BeforeEach` method in a base class in another file runs first. The field it
  sets reaches the test as a bare name because `scope.members` is `bare`.

**Kotlin**

- `x shouldBe y` is a `call` whose callee is a `member` of `x`.
- `shouldThrow<E> { f() }` can be parsed as comparisons. The mapping's case for a
  comparison whose left side is a comparison and whose right side is a lambda
  gives a `call` with a type argument and a `block`, as the language defines.
- `class T : FunSpec({ test("a") { } })` has a base that is a `call`. The engine
  reads registrations in its lambda.

**C#**

- `[TestCase(1, 2)]` is an `annotation` that registers a test and a row. The
  resolver tries the name with and without `Attribute`, a suffix the rules of
  the language define.
- `Is.Not.EqualTo(3).Within(1)` is a matcher read as a chain: `Not` negates, and
  `Within` is a `link` operand with the role `tolerance`.
- Negating a check with a tolerance has no opposite kind, so it stays the same
  kind with `negated` set.

**Ruby**

- `fail unless ok` is a `branch` whose arm tests `not ok`. `begin/ensure` is a
  `try` with `finally`.
- `user` with no local of that name is a call. In an RSpec block it resolves to
  the nearest `let`, provided lazily.
- `expect { x }.to raise_error(E).and change { y }` has a `block` subject and two
  joined matchers.

**PHP**

- `test('a', fn)->with([1, 2])->skip()` is a registering call followed by links
  that supply rows and a skip.
- `expect($x)->not->toBe(1)->and($y)->toBe(2)`: `not` negates the next check,
  `and` is a step that takes a new subject from its argument.
- `$this->expectException(E::class)` has `subject: rest` and `use: must_fail`.

**Go**

- `for _, c := range cases { t.Run(c.name, func(t *testing.T) { ... }) }`
  registers one test for each literal element. `t` is a `provided` value.
- `if v, ok := m[k]; !ok { t.Fatal() }` is a `block` with a binding and a
  `branch`. `ok` is the success value of an index.
- `go func() { defer wg.Done(); ... }()` is a `spawn` that completes `wg`.
  `wg.Wait()` settles it.

**Rust**

- `assert_eq!(a, b, "m")` is a `call` in the macro namespace after its tokens are
  parsed.
- `#[should_panic(expected = "x")]` is a check on the whole body with
  `use: must_fail`.
- `let Some(x) = f() else { panic!() };` is a `branch` with a pattern. `x` is
  bound after it.

**C++**

- `TEST_CASE("a") { SECTION("b") {} SECTION("c") {} }` registers a test with two
  sections and `runs: one`, giving two paths.
- `EXPECT_EQ(a, b) << "m"` is a `shl` operator over a check with a `stream`
  message.
- `EXPECT_THAT(v, Not(Contains(3)))` is a check with nested matchers.

**Swift**

- `#expect(throws: E.self) { try f() }` is a macro call with a `failure` operand
  and a `block` subject.
- `guard let x = f() else { return }` is a `branch` whose binding reaches the
  rest of the block.
- `let v = try #require(x)` binds the subject, known to be present.

**JavaScript, TypeScript and TSX**

- `await expect(p).rejects.toThrow(E)` settles the subject to a failure. Without
  `await` or a returned promise, the check is in a detached region.
- `const { getByText: q } = render(<App a={1} />)` is a `record` pattern over a
  call. The JSX element is a value that depends on `1`.
- `test.each([[1, 2]])('a', (a, b) => {})` supplies rows by position.
