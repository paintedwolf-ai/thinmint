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

Comments are not nodes and no stage sees them. The two
[escapes](#named-escapes) that need one ask the syntax package for the comments
attached to a declaration.

### Node set

The set is closed. A part marked `?` may be absent, `*` is a list. Parts are
listed in the order they are evaluated unless the text says otherwise.

| Kind | Parts | Attributes |
|---|---|---|
| **Declarations** | | |
| `module` | items* | |
| `import` | path, names* (`entry`: key exported name, value local name) | `form`: named, whole, wildcard, static, reexport |
| `function` | annotations*, receiver?, type_parameters*, parameters*, result?, body? | `name`, `modifiers` |
| `class` | annotations*, type_parameters*, bases* (`type` or `call`), parameters*, members* | `name`, `form`: class, interface, enum, object, alias, namespace, extension; `modifiers` |
| `field` | annotations*, type?, value?, getter?, setter? | `name`, `modifiers`, `delegated` |
| `parameter` | annotations*, target, type?, default? | `label`, `variadic`, `by`: value, reference, name |
| `annotation` | value (`name` or `call`) | `target`: declaration, enclosing |
| **Statements** | | |
| `block` | items* | `label` |
| `binding` | values*, targets* | `declares`, `scope`: block, function; `constant`, `delegated`, `op` for compound assignment, `gives`: before, after |
| `branch` | subject?, arms* | `breakable`, `label`, `order`: written, any |
| `arm` | patterns*, test?, body | `falls`: control continues into the next arm |
| `loop` | init?, over?, test?, target?, body, step?, otherwise? | `form`: each, while, until, forever; `tests`: before, after; `binds`: default, key; `label` |
| `exit` | value? | `form`: return, throw, break, continue; `label`, `leaves`: function, lambda |
| `try` | body, handlers*, otherwise?, finally? | |
| `handler` | types*, target?, test?, body | |
| `resource` | items* (`binding` or expression), body | |
| `defer` | body | `until`: block, function |
| `yield` | value? | `form`: one, each |
| **Expressions** | | |
| `call` | callee?, type_arguments*, arguments*, block? | `form`: plain, construct, element, macro; `optional` |
| `argument` | value | `label`, `spread` |
| `lambda` | captures* (`entry` with `by`: reference, copy), parameters*, body | `modifiers`, `value`: last, explicit; `returns`: self, enclosing |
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
| **Not modeled** | | |
| `opaque` | inside* | `reason`, `complete` |
| `loss` | inside* | `form`: error, missing; never `complete` |

Operators have one spelling in the tree: `eq`, `ne`, `same`, `not_same`,
`loose_eq`, `loose_ne`, `lt`, `le`, `gt`, `ge`, `compare`, `in`, `not_in`,
`has_key`, `matches`, `not_matches`, `and`, `or`, `coalesce`, `not`, `add`, `sub`, `mul`,
`div`, `floor_div`, `mod`, `pow`, `neg`, `bit_and`, `bit_or`, `bit_xor`,
`bit_not`, `bit_clear`, `shl`, `shr`, `concat`, `address`, `dereference`, `send`, `receive`,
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
- **An exit names what it leaves.** `return` leaves the nearest function, or the
  nearest lambda whose `returns` is `self`. In a Ruby block or a Kotlin lambda
  it leaves the enclosing function, and Ruby's `next` and Kotlin's
  `return@label` are returns with `leaves: lambda`. A `label` names a `block`,
  and through it the loop or branch that is the block's only item.
- **A `type` may stand where a value is expected**, as in `make([]int, 3)`. An
  embedded Go field is a `field` whose type is also one of the class's `bases`.
- **A `name` key in a collection built from a type** names a field if that type
  resolves to a class. Otherwise the key is evaluated.
- **A choice is a `branch`.** `if`, `unless`, a modifier, a ternary, `guard`,
  `switch`, `match` and `when` differ in their parts. Arms are tried in order.
  An arm without patterns or a test is the default and is tried last wherever it
  is written. With `order: any`, as in Go's `select`, any arm may be taken. A
  branch in an expression has the value of the arm taken. The subject or a test
  may be a `binding`, whose names the arm can use. In a branch without a subject,
  a `value` pattern is a test.
- **A `binding` in an expression** has the value assigned, or the value before
  it if `gives` is `before`, as in `n++`. A `delegated` binding or field has the
  value its delegate supplies. It is unknown unless a row says what that is.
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
  names. Whether a bare name binds or compares is the rule `pattern.name`.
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

A selector finds zero or more grammar nodes. A part takes one selector.

| Selector | Finds |
|---|---|
| `field: f` | the grammar's field |
| `child: [k]` | children of these kinds that have no field. A supertype of the grammar stands for its subtypes, and a quoted name is an unnamed token. |
| `leading: [k]` | the unbroken run of these kinds immediately before the node, such as Rust attributes |
| `self: true` | the node itself |
| `in: [s, t]` | applies `t` inside what `s` finds, and so on |
| `any: [s, t]` | the first selector that finds something |
| `all: [s, t]` | everything the selectors find, joined in the order given |
| `is: kind` | a new common node made from the same grammar node |
| `every: s` with `is: kind` | one new common node for each thing `s` finds. Inside it, `item: true` is that thing. |
| `split: t` | groups of children between the tokens `t`. A group is read like a node, so a Kotlin parameter and the default value beside it become one `parameter`. |

`after: t` and `before: t` limit a selector to one side of a token or kind.
`at: first`, `at: last` and `at: n` pick one match. `where` keeps the matches
that meet a [condition](#conditions). `as: argument`, `as: entry`,
`as: pattern` and `as: block` wrap what was found when it is not already that
kind. A node in `leading` is removed from its parent's items. A part that
expects a list may come from a grammar node that yields several, so Go's
`a, b int` gives two parameters and `if v := f(); v` gives a block that holds a
binding and a branch.

`set` gives an attribute a constant, the decoded text of what a selector finds,
or `from: s` with `values`, a table from the grammar's tokens to values. A token
the table does not list makes the node `opaque`.

`decode` names how a literal's text is read, from a closed list of codecs: its
quotes, its escapes, the prefix and suffix of numbers, and its holes. Some
grammars leave a hole such as Kotlin's `$name` inside plain text, and the codec
splits it out. A literal with a hole is a `template`, and its parts keep their
order. Text a codec cannot read is not `complete`.

### Conditions

`when` tests structure only. `has` and `lacks` take a selector, `kind` tests the
kind a selector finds, `count` compares how many nodes it finds, and `parent`
names grammar kinds. The one test on text is `word`. It
accepts only words listed in the file's `reserved` list, each a word of the
language that the grammar parses as an identifier, such as Kotlin's `null` and
`break`. A
condition cannot name a function, a framework or a user's identifier.

### Checks on a mapping

The loader compares each file with the node kinds, fields and tokens compiled
into the grammar. It fails for a kind without an entry, an entry, field or token
the grammar lacks, a part the common kind does not have, a required part with no
selector, and `cases` without a last default. A grammar upgrade that adds a kind
fails and names it.

A token with no name can stand for a whole statement in some grammars. An
unnamed token that is a word needs an entry too, unless the mapping of its
parent reads it or it only introduces a kind that has an entry.

Conversion never fails. A required part that is absent makes the node `opaque`
with the reason `missing <part>`. Every child of a grammar node is accounted for
once: a selector took it, a condition or `set` read it, the mapping lists it
under `ignores` with a reason, or it is trivia or a token with no meaning of its
own. A parse error among the children becomes a `loss` in the place it was found. A
child that is none of these goes to `inside` of an `opaque` node with the reason
`unread <kind>`, placed where the child was.

## Opaque and loss

`opaque` marks source the front end does not model. `loss` marks source the
parser did not understand. Both keep the mapped nodes found inside them.

`complete` says whether `inside` accounts for all of the source. It is true only
if every descendant was mapped or is a token or trivia. It is false for a
`loss`, for text that was not split into its parts, and for anything that
contains one of these.

A node that is not modeled has two effects. They are computed from `inside` and
the resolver, in one place, for both kinds.

| Fact | Holds |
|---|---|
| `reads` | the bindings that names inside refer to |
| `writes` | the bindings assigned inside, bound by a pattern inside, or changed through a member or element |
| `captures` | outer bindings used in a function inside. They count when that function runs. |
| `reach` | the values that `reads` and `captures` may hold, followed through aliases, containers, fields and unpacking |
| `may_check` | it contains a check, a call not proven free of checks, or a node that `may_check` |
| `may_exit` | it contains an exit, a call or operation not proven total, or a node that `may_exit` |

A node that is not `complete` could contain anything that is legal there. It has
both `may_check` and `may_exit`, and it reads and may write every binding
visible to it. An invoked closure is a call and a body, so its checks count.

From these follow the `Unknown` facts:

- A value computed from the node is unknown. So is a binding in `writes`, from
  that point on.
- "This value has no other check" and "no check rejects this value" are unknown
  if the value is in `reach` and the node `may_check` or `may_exit`, or if a
  binding it wrote is checked later.
- "Nothing in this test can fail" is unknown if the node `may_check` or
  `may_exit`, whatever its reach.
- Whether later code runs is unknown if the node `may_exit`.
- Everything else keeps its answer. A node that no feasible path reaches has no
  effect.

`Unknown.Extent` names the widest of these for a reader. An opaque value is
`call` if it has a call inside or is not `complete`, and `variable` otherwise.
An opaque statement or arm is `construct`. An opaque parameter, annotation,
modifier or class member is `declaration`. An opaque import or module item is
`file`, and names that no other item declares are unknown.

A `loss` cannot be trusted to end where the parser says. It covers at least the
smallest statement or declaration around it, and the later items of the same
block up to the next complete declaration. A missing token that does not change
the parts of its node is recorded and has no effect.

The same facts describe a call that does not resolve. It reads its arguments,
every value given to a call inside its receiver, and shared state. It
`may_check` and `may_exit`, unless a row says otherwise.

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
| `scope.closure` | shares, reads, copies, listed | What does a lambda do with an outer local? `reads`: assigning makes a new local. `listed`: its captures say. |
| `scope.nested` | shares, reads, none | The same question for a named function inside a function. |
| `scope.hoists` | set of functions, types, bindings, imports | What is visible before it is declared? |
| `scope.members` | bare, qualified | Can a bare name in a class body refer to a member? |
| `scope.files` | file, package, module, loaded | Which other files share top-level names? |
| `scope.spaces` | set of type, macro, instance | Which kinds of name are separate from values? |
| `import.path` | relative, package, root, include, module | How does an import path name a file? With the file suffixes to try. |
| `import.binds` | last, first, path, members | What local name does a whole import create? |
| `import.conflict` | error, overloads, last, for each of value, function, type, macro | What happens when two wildcards supply one name? |
| `import.implicit` | list of modules | What is imported without being written, and which names are ambient? |
| `member.self` | list of names, or first parameter | What names the current object, and what names its base? |
| `member.open` | yes, no | Can another declaration add members to a type? |
| `member.dynamic` | list of members | Which members answer names that are not declared? |
| `member.accessor` | none, declared, any | Does reading a member without parentheses run code? |
| `name.calls` | yes, no | Is a bare name that is no local a call? |
| `name.case` | exact, or the spaces that ignore case | Do `Foo` and `foo` name one thing? |
| `name.suffix` | a suffix for annotations, or none | Which other name does `[Foo]` try? |
| `pattern.name` | binds, constant | Does a bare name in a pattern bind, or compare when it resolves to a constant? |
| `construct.by` | set of keyword, call, member, literal, declaration | How is an instance made? With the constructor's name. |
| `value.falsy` | set of null, zero, nan, empty_text, zero_text, empty_collection | What is false in a condition? Empty means that only a boolean is allowed. |
| `value.eq` | value, identity, primitive, coerces | What does `eq` compare? `primitive`: identity for objects. |
| `value.copies` | set of record, collection | What is copied by assignment? |
| `operator.user` | set of operators, with truth, text and iterate | Which operators can a type define? |
| `call.order` | left, unspecified | In what order are arguments evaluated? |
| `call.async` | eager, inline, deferred | When does the body of an async function run? |
| `loop.single` | item, key | What does one loop variable bind for a list? |
| `binding.success` | set of index, conversion, receive | Which values also yield whether they succeeded? |
| `return.last` | none, lambda, single, body | When is the last expression the result? |
| `failure.types` | tree of type names, with the root and the assertion failure | Which failures does a handler accept? |
| `failure.operations` | set of null_member, member, index, key, divide, convert, present, overflow, iterate, unpack, unbound, match | Which operations can fail, apart from calls? |
| `failure.effect` | throw, abort | Does such a failure unwind through handlers and `finally`, or end the process? |

Surfaces that differ only in what a library offers have the same rule values. A
size function, a text prefix test, an environment read or a promise combinator
is a row of a standard-library table, keyed by resolved identity like any other.

A new rule needs two values used by two surfaces, or a meaning no mapping can
state. A rule never names a framework, a file or a detector.

### Operations that can fail

A call or operation may throw unless it is proven total. An operation is total
if one of these holds:

- `failure.operations` does not list it for the surface.
- Its operands prove it: a literal key of a literal collection, a divisor that is
  a nonzero literal, a value known to be present, an unpacking of a literal of
  the same length.
- It is a name read, literal, function, or built-in operator on established
  built-in types that the rules do not list.

A call is total if its row says so, or if its definite body contains only total
operations and calls and ends. Constructors, accessors and conversions are
calls. An operation that may fail is an exit that may happen, with an unknown
failure type unless `failure.types` names it. Null access lists `null_member`.
Reading a member that may not exist lists `member`.

### Operators that run user code

If `operator.user` lists an operator, a type can define it. What the facts say
depends on the operands:

| Operands | Facts |
|---|---|
| The types are established and built in | The built-in meaning. |
| A type resolves to a definition in the tree | The operator is a call, and the lowering enters it. |
| Not established | The result depends on both operands. A check keeps the kind that was written. The operator may throw. |

In the last case the facts also assume that the operator does not change state
and does not contain a check. They record this with the operator's name, as they
do for any [assumption](#assumptions). They do not assume that `x == x` holds,
that `==` implies the same value, or that `<` is an order. A claim that needs one
of these is unknown. A claim about a built-in value the analyzer chose itself,
such as a counterexample `3` for `result == 4`, needs none of them.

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
- A wildcard import supplies a name if the module is in the tree and exports it,
  or if a table lists the name for that module. A table cannot show that a
  module lacks a name. With one known supplier, the name has that identity. For
  each other external wildcard, `import.conflict` decides:

  | Value | Meaning for a second supplier | Used by |
  |---|---|---|
  | `error` | The source would be invalid, so nothing is assumed. | types and values in Java, C#, Kotlin, Swift and C++; C++ macros; every name in Rust and Go; JavaScript re-exports |
  | `overloads` | Both would be candidates and the arguments would choose. The identity carries an assumption that names the other import. | functions in Java, C#, Kotlin, Swift and C++ |
  | `last` | The later import wins. If its names are not known, the name is unknown. | Python, Ruby |

  Two known suppliers are unknown, unless the arguments fit only one.
- A bare name that nothing supplies is external only if the surface declares it
  as an ambient name, as Python's builtins are. Otherwise it is unknown.

A member is looked up on the declared or constructed type of its object: own
members, then members added by other declarations, then each base in order, then
members an imported module adds. A
base outside the tree makes every member not found before it unknown. So does a
`member.dynamic` declaration. An object whose type is not established has
unknown members. `External` modules and types have external members.

The type of an expression is established by a declaration, a construction, a
literal, a conversion or a definite function's declared result. It is not
inferred from how the value is used.

### Functions as values

A function is a value. Its identity follows it through bindings, arguments,
returns, members, entries of a collection, and annotations that take one. For
each function in a test the facts say whether it **runs**, **never runs** or
**may run** because code that is not modeled received it. The checks, writes and
exits of its body apply when it runs, with its captures as they are then. A
capture by copy keeps the value it had where the function was written.

### Assumptions

An identity or an operator can hold on an assumption. The assumption has a
reason, a name and a span, and belongs to the check or operation that relies on
it. A report shows it, and a finding that relies on one cannot fail a build.
Nothing else in the front end may assume.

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

Two more fields say how the check runs. `evaluated: compile` marks a check that
the compiler or type checker makes, such as `expectTypeOf`. It holds without
running, so no path is needed to reach it. `block: function` or `inline` says
what an exit in the check's block leaves. Without it, an exit in a macro's block
is unknown.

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

### Doubles

A replacement writes a binding, not a function. `from shop import price` makes a
second binding of the same function, which `patch("shop.price")` does not
change. Every call records the binding its callee was read from.

| Field | Values |
|---|---|
| `replaces` | an operand that names a binding: a dotted path resolved as an import, or an object and a member. One that does not resolve is unknown. |
| `during` | `block`: the resource, decorated function or class. `test`: until the runner restores it. `until`: a link or call that ends it, such as `stop`, `undo` or `mockRestore`. `open`: until one of these happens. |
| `ends` | on the row that ends it: `this` or `all` |
| `original` | `called`, `not_called`, or `by` an operand: the double calls the original if that function does |
| `sets` | on a row that configures a double: `value`, `once`, `implementation`, `failure` |

The interval is placed on the regions of the test, so it ends on every exit from
its block. At each call the binding is replaced, not replaced, or unknown. It is
unknown if the start or the end is on one path only, or if code that is not
modeled received the double.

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
| `registers` | `test`, `suite`, `section`, `hook`, `provider`, `rows`, `factory`, `skip` |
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

A `factory` returns tests. Each registering call in what it returns is a test
with its own checks. If the returned value cannot be read, the factory is one
test that `may_check`.

A link, an argument or an annotation can modify a registration: `skip`, `focus`,
`lenient`, `rows`, `tag`, or `must_fail`, which makes the whole body the subject
of an expected failure. A skip or a lenient mark with a condition keeps the condition as a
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
same way. A row's `searched` lists where providers are looked for: the class, the
file, or files of a given name in each directory outward. A cycle or two equal
providers is unknown.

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
- A subtest is a test of its own. What it captures from its parent is shared, so
  a check on a shared value in either one counts for that value.
- A branch that only fails the test, such as `if got != want { t.Fatal() }`, is
  also a check of the condition that avoids it. This holds for any failure row
  or uncaught throw.
- The lowering asks for a node part, a rule, an identity or a row. It has no
  switch on a surface, a framework or a name.

## Conformance pairs

An obligation is one meaning the front end must carry. Each has a file in
`internal/graph/conformance/pairs/` with three small projects for every surface
that has the construct:

- `positive` holds the meaning.
- `control` differs only in the part that carries it, so another outcome is right.
- `unknown` hides the deciding part. A match there is always wrong.

A YAML header names a rule that shows the difference, the test it looks at and
the outcomes each case accepts. The sources follow as plain text:

```text
obligation: "A call before the patch starts runs the original."
pairs:
- surface: py
  rule: T609
  target: "test_shop.py::test_price"
  positive: {expect: [match]}
  control: {expect: [clear]}
  unknown: {expect: [unknown], fails: LC03}
-- py/positive/test_shop.py --
...
```

A match can also give the witness `value` it must report. `fails` names the card
that makes a wrong outcome right. A case that holds may not carry it, and it
never covers a project that does not parse or a test that is not found.

A mapping, rule value, row field or escape is supported on a surface only if a
pair on that surface shows it.

## Named escapes

An escape is code for a construct that exists in one language and has no
counterpart in another. It is a function in the package of its stage,
registered in `escapes.go` with a name, its construct, the reason nothing else
shares it, and its pair. An escape produces common nodes or a row's parts. It
cannot emit a fact, read a framework name or be called from outside its stage.

| Escape | Stage | Construct | Why no other language shares it |
|---|---|---|---|
| `rust_token_tree` | syntax | A macro's arguments and a `macro_rules!` body are unparsed tokens. | Other grammars parse macro arguments as expressions. The tokens are parsed again as an argument list with the same grammar. Tokens that do not parse are `opaque` and not `complete`. A `macro_rules!` with one arm becomes a function in the macro namespace whose parameters are passed by name. |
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
  binds because `pattern.name` is `binds`, and `case m.A:` compares.
- `def test_a(client)` takes `client` through `parameter` by `name`. The provider
  is found where the row's `searched` says: the class, the file, then each
  `conftest.py` outward. One outside the tree is unknown.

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

- `[TestCase(1, 2)]` is an `annotation` that registers a test and a row. `name.suffix`
  makes the resolver try `TestCaseAttribute` too.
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
