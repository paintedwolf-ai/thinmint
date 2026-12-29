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

[Packages](#packages) lists what each one owns and exposes. Mappings, rules and
built-in tables are embedded in the binary. None is read from a scanned checkout.

Four things vary, and each has one place:

- how a construct is **written**: the grammar's mapping
- what a construct **means** in a language: a language rule
- what a **library or framework name** means: a table row
- a construct that exists in **one language only**: a [named escape](#named-escapes)

No other code may depend on the language. A stage that needs to know more asks
for a node part, a rule or a row, and never for the surface.

## Packages

The [architecture checks](../test/invariants/architecture/family.go) enforce
the following production imports within this module. Paths are relative to
`internal/`.

| Package | May import |
|---|---|
| `language` | `docload` |
| `syntax` | `docload`, `language` |
| `syntax/resolve` | `syntax`, `language` |
| `frameworks` | `docload`, `language`, `syntax`, `syntax/resolve` |
| `graph` | none |
| `graph/checks` | `syntax`, `syntax/resolve`, `frameworks` |
| `graph/lifecycle` | `syntax`, `syntax/resolve`, `frameworks`, `graph/checks` |

The graph and index packages cannot depend on the query language or engine.
Checks and lifecycle describe the source. Lowering builds the facts.

### Reading a revision

The [index](../internal/index/index.go) collects files for one revision.
Provide the tracked paths and framework tables when creating it. A nil set
selects the built-in tables. Add source and support files, including manifests
and runner settings. A file can serve both roles. Use `Reuse` only for paths
whose contents are unchanged. It shares file-local trees and support data
across revisions. Answers that depend on other files must be computed again.

`Open` takes a snapshot of the files collected so far. Later additions do not
change that revision. The stages below work from the same snapshot.

### Parsing and resolution

- [Language rules](../internal/language/language.go) associate extensions with
  surfaces. Alternative source surfaces with common test registration
  semantics can declare the same `origin_family` for uncertain origins in
  revision comparisons. It defaults to the surface name. Exact transfers
  still require the same surface. The [engine](../internal/engine/support.go) reports the
  [capability matrix](analysis.md#supported-surfaces).
- [Syntax](../internal/syntax/parse.go) owns the parser. It applies a
  [mapping](../internal/syntax/mappings/) to build the
  [common tree](#common-tree). A file can produce a tree even if some source
  did not parse. Check `Losses` on the [tree](../internal/syntax/tree.go)
  separately from errors that prevent the whole file from being read.
- [Resolution](../internal/syntax/resolve/program.go) links the trees using
  support files and the names supplied by the
  [framework tables](../internal/syntax/resolve/resolve.go). Keep unread
  paths in the inventory. A declaration that could belong to an unread or
  unlinked file has an [unknown identity](../internal/syntax/resolve/identity.go).
  Treating it as external could bind it to the wrong framework. Carry
  assumptions and completeness along with [possible callees](../internal/syntax/resolve/bodies.go).

### Framework tables

The [framework matcher](../internal/frameworks/match.go) looks up a resolved
identity in the tables. One binding can have both a
[check row](../internal/frameworks/tables/checks/) and a
[lifecycle row](../internal/frameworks/tables/lifecycle/). Check rows
also describe effects other than checks. See
[Library and framework rows](#library-and-framework-rows),
[Check shapes](#check-shapes), [Kind](#kind) and [Lifecycle](#lifecycle).

[Extended](../internal/frameworks/extended.go) adds tables from a trusted file
or directory. An added table may describe a new name in a known module.
It cannot take a built-in table's file name, framework or binding. Conflicts
are errors because competing meanings would leave a call unresolved.

### Discovery and lowering

- [Lifecycle](../internal/graph/lifecycle/discover.go) returns tests in source
  order and declarations that might be tests. It records the
  [hooks, inputs and rows](../internal/graph/lifecycle/lifecycle.go) that run
  with each test. A discovery error leaves the file unread. An empty list
  alone does not establish that the file has no tests.
- [Checks](../internal/graph/checks/checks.go) reads a call or chain in the
  context of its possible runners and any values known at the call site.
  Preserve evaluation order and gaps in the chain or its operands. A gap
  leaves the affected check unknown.
- [Lowering](../internal/graph/lower/lower.go) combines those descriptions
  into [graph facts](model.md). A failure while reading one test can leave
  usable facts for others. When consuming `Revision.Tests`, inspect
  `Revision.Code` for discovery gaps and `Revision.Failed` for scanner
  failures. `Revision.UnreadSettings` lists runner settings the scan could
  not interpret.

[Conformance pairs](#conformance-pairs) exercise these boundaries on small
projects. The scanner does not load the fixtures.

## Common tree

A file stores nodes in preorder. Each node records the end of its subtree
so a reader can skip directly to the next sibling. A node has a kind, a span,
attributes and parts. A part holds one node or an ordered list. `syntax.Node` is a small
handle into the array, so a tree has no pointers for each node, can be shared
between goroutines and stays valid after the parser closes. The tree is
immutable. The parser chooses 16-bit records when lines, columns, node and
attribute counts and the size of the interned text fit in 16 bits, and byte
offsets fit in 20 bits. If an offset needs more than 16 bits, one extra byte
per node holds the high four bits of each endpoint. Other files and trees
built by hand use 32-bit fields. Each span is independent of its neighbors.
When it saves space, consecutive nodes with the same line and column minus
start offset share that pair. A bit mask per 32 nodes locates the pair
without scanning the source. The parser budgets both the pairs and the masks.
Each attribute stores a name and a text ID. Repeated values share a single
end offset in the tree's text. ID zero needs no text and preserves both
flags and explicitly empty values.

Every node keeps the span of the source it came from. A node the mapping
creates, such as the member access inside a selector, has the span of the text
that states it, as each parameter of a list has its own. An entry that makes several
nodes from one, such as the two arms of `a ? b : c`, can give them the span of all.

Analysis normally uses node kinds, parts and decoded values. Source spans let
the scanner show the original expression and distinguish incomplete syntax
when computing a test digest.

Comments have no nodes of their own. Some [named escapes](#named-escapes)
read source within a span. For a Go example, lifecycle reads the body span
and looks for an output directive in the final comment group after the last
statement. If the body has no statements, it checks the comments inside the
braces. A possible directive elsewhere in the body can leave discovery
undecided.

### Node set

The set is closed. A part marked `?` may be absent, `*` is a list. Parts are
listed in the order they are evaluated unless the text says otherwise.

| Kind | Parts | Attributes |
|---|---|---|
| **Declarations** | | |
| `module` | items* | `name`, where the source states one |
| `import` | path?, names* (`entry`: key exported name, value local name or another `import`) | `form`: named, whole, loaded, wildcard; `space`: type; `external`, `reexport` |
| `function` | annotations*, receiver?, type_parameters*, parameters*, result?, body? | `name`, `modifiers`, `space`: macro; `access`: crate, restricted; `own_self` |
| `class` | annotations*, type_parameters*, bases* (`type` or `call`), underlying?, extends?, parameters*, members* | `name`, `form`: class, interface, enum, alias, namespace, extension; `space`: value, members, type, open; `scope`: self; `modifiers`, `external` |
| `field` | annotations*, type?, value?, getter?, setter? | `name`, `modifiers` |
| `parameter` | annotations*, target, type?, default? | `member`, `variadic`: list, map; `by`: value, reference, mutable_reference, position, name |
| `annotation` | value (`name` or `call`) | `target`: declaration, enclosing |
| **Statements** | | |
| `block` | items* | `label`, `discards_tail` |
| `binding` | type?, values*, targets* | `declares`, `static`, `removes`, `scope`: block, function, module, enclosing; `constant`, `shared_mutable` for storage that may change outside visible writes, `typed_order`, `op` for compound assignment, `gives`: before, after |
| `branch` | subject?, arms* | `breakable`, `binds_after`, `order`: written, any; `decided`: run, build |
| `arm` | build?, patterns*, test?, body | `falls`: control continues into the next arm |
| `loop` | init*, over?, test?, target?, body, step*, otherwise? | `form`: each, while, forever; `tests`: before, after; `binds`: default, key; `label`, `async` |
| `exit` | value?, cause? | `form`: return, throw, break, continue; `label` |
| `try` | body, handlers*, otherwise?, finally? | |
| `handler` | types*, target?, body | |
| `resource` | items* (`binding` or expression), body | `async` |
| `defer` | body | |
| `yield` | value? | `form`: one, each |
| **Expressions** | | |
| `call` | callee?, type_arguments*, arguments* | `form`: plain, construct, element, macro; `optional`, `closed` |
| `argument` | value, pattern?, test? | `label`, `spread`: list, map |
| `lambda` | name?, parameters*, result?, body | `modifiers`, `value`: last, explicit; `others`: copy; `own_self`, `parameters_only` |
| `member` | object?, name | `static`, `optional`, `closed` |
| `index` | object, keys* | `optional`, `closed`, `view` for a range sharing mutable storage (`range` for slicing, `list` only for an established list or its view) |
| `name` | | `text`, `space`: value, type, macro, attribute, keyword |
| `literal` | | `form`: text, bytes, number, bool, null, pattern; `value`, `complete`; `number`: integer, real, character, imaginary; `type` |
| `template` | parts*, tag? | |
| `collection` | type?, entries* | `form`: list, map, set, tuple, record |
| `entry` | key?, value | `spread`: list, map; `space`: type; `computed` |
| `operator` | operands* | `ops`: one operator, or one for each gap in a comparison chain. An address with `view: array` borrows a fixed array literal through a shared reference |
| `conversion` | value, type?, pattern?, spec? | `form`: cast, checked, present, test, format; `erased` |
| `range` | from?, to?, step? | `inclusive` |
| `comprehension` | clauses* (`loop` without a body, or a test), entry | `form`: list, map, set, lazy |
| `await` | value | |
| `spawn` | body | |
| **Shared** | | |
| `pattern` | parts*, type?, value? | `form`: any, bind, value, list, record, type, alternatives; `op`: eq, same; `name` |
| `type` | name?, arguments* | `space`: value; `nullable`, `form`: named, list, array, map, tuple, record, function, pointer, channel, union, intersection |
| **Not modeled** | | |
| `opaque` | inside* | `reason`, `complete`, `jumps` |
| `loss` | inside* | `form`: error, missing; never `complete` |

Every node can also have a part `unread*`. It holds an `opaque` node for each
child that the mapping did not read, and a `loss` for each parse error found
where no part could hold it. They count as evaluated last, after the other parts.
A node with an `unread` part is not complete.

A range index without `view` on a known list makes a shallow copy. Replacing
a known slot in the copy leaves the original slot alone. Writing through
an element can still change an object held in the original list, even after
the original slot is replaced. Without a known list, the absence of `view`
alone does not establish a copy. A write through the selection can then
reach both current and previously held elements.

A `type` with a `form` other than `named` is built into the language and has no
name to resolve: `[]int` is a `list` of `int`. A `function` type holds its
`parameter` nodes and then its result. Several or named results are a `tuple`.
An interface without a name is an `intersection` of its elements, and with none it
accepts anything.

Operators have one spelling in the tree. Strict comparisons use `same` and
`not_same`. Reference identity uses `identity` and `not_identity`. The rest are `eq`, `ne`,
`loose_eq`, `loose_ne`, `lt`, `le`, `gt`, `ge`, `in`, `not_in`,
`has_key`, `and`, `or`, `coalesce`, `not`, `add`,
`sub`, `mul`, `matmul`, `div`, `floor_div`, `mod`, `pow`, `pos`, `neg`,
`bit_and`, `bit_or`, `bit_xor`, `bit_not`, `void`, `type_tag`, `bit_clear`, `shl`, `shr`, `ushr`,
`address`, `dereference`, `send`, `receive`, `propagate`. What `eq` compares is a language rule.

The modifiers are `async`, `generator`, `static`, `abstract`, `private`, `public`
and `const`. In TypeScript, `override` can mark a constructor parameter as a
property. It contributes no separate modifier to a member.

### What the constructs mean

- **A block with `discards_tail`** evaluates its final statement without yielding its
  value. This applies to Rust blocks ending in a semicolon or declaration. An
  explicit return still transfers its own value.
- **Calls have one form.** A receiver is the `object` of a `member` callee. A
  macro is a call with `form: macro`. Its name is looked up in the macro
  namespace. Its arguments are tokens. A known row gives them meaning, or
  a single resolved body can be followed with plain positional literals.
  A label such as `x = 1` can stand for an assignment. With labeled or
  nonliteral inputs, even a resolved wrapper can discard or repeat an
  expression, capture variables or leave the caller. A check in its body
  may be visible without a proven execution at the call site.
  A JSX element is a call with `form: element`: it builds a
  value holding the component reference, attributes and children.
  Construction evaluates their expressions without entering the component.
  Passing the element to unknown code can let that code run the component.
- **A word of the language that acts as a call** is a `call` to a name with
  `space: keyword`, as for Python's `assert`. A declaration cannot replace it.
- **A function used as a value is a `lambda`**, however it is written. `own_self`
  says that it has its own current object, as a JavaScript `function () {}` does, and
  a `function` that is no method can have it too. With `parameters_only`, only
  declared parameters can read arguments supplied to this call. JavaScript
  arrows inherit the outer `arguments` binding. A hook with no parameters
  and this property can run even when runners disagree on the supplied
  parameter but agree on how the hook runs.
  Its `name` is visible in its own body only. A `function` is a declaration or a
  member. With the modifier `generator`, or a `yield` in its own body, it is a
  generator. A constructor without a name of its own is named `<init>`. A
  signature is a `function` without a body.
- **An exit names what it leaves.** `return` leaves the nearest enclosing
  function or lambda. A break or continue can name a block with a label.
- **A `type` may stand where a value is expected**, as in `make([]int, 3)`. An
  embedded Go field is a `field` whose type is also one of the class's `bases`. A
  value where a type stands, as in `typeof x`, means the type of that value.
- **A class** holds in `bases` only what it inherits or embeds. `underlying` is
  the type it is built on, which gives its values and fields but not its
  methods, as in Go's `type ID int`.
- **An `import`** with `names` lists what it binds. An `entry` with only a value
  keeps the exported name. `import a.b.C` is `whole` with the full path.
  With `external`, an import at the crate root supplies a name to nested modules through the extern prelude.
  With `space: type` on the whole import or one entry,
  the affected names are available only as types, including through further
  imports. They cannot establish a framework call. With `reexport` the file also
  exports the names, and without a path they are its own. `export default x` is
  a constant binding named `default`.
- **A name declared elsewhere**, as in `declare const x`, is a binding whose value
  is `opaque`.
- **A `name` key in a collection built from a type** names a field if that type
  resolves to a record. Otherwise the key is evaluated. A collection has a `form` only
  if the source writes the structure out, as in Go's `map[string]int{k: 1}` or
  `struct{ k int }{k: 1}`. `M{k: 1}` has none, since `M` can be a struct or a map, and
  neither has one whose type comes from what is around it.
- **An object literal** is a `record`. A plain property name is a text
  literal. With `computed` the key is an expression evaluated before the value.
  This distinction also applies to methods and accessors and to keys in a
  destructuring pattern. An accessor has a `field` as the entry's value.
- **A choice is a `branch`.** `if`, `unless`, a modifier, a ternary, `guard`,
  `switch`, `match` and `when` differ in their parts. Arms are tried in order.
  An arm without patterns or a test is the default and is tried last wherever it
  is written. With `order: any`, as in Go's `select`, any arm may be taken. A
  branch in an expression has the value of the arm taken. The subject or a test
  may be a `binding`, whose names the arm can use. Without a subject, a
  `value` pattern is a test. A group of `case` labels in C style has
  `falls`, and its branch is `breakable`.
- **A `loop` declares the names in its `target`.** Looping over names that exist has
  a `binding` without `declares` there. Two loop names are one `entry` with key and
  value, and a `list` pattern takes the item apart.
- **An exit can be an expression.** An arm of a Rust `match` can return from the
  enclosing function instead of producing a value. What
  was evaluated before it stays evaluated, and the other arm gives the value.
- **A branch with `decided: build`** is conditional compilation, as in
  Rust's `cfg`. It may stand among items, fields, arguments, annotations
  and entries. A condition on an individual match arm goes in its `build`
  part so the pattern and runtime guard stay together. Complete boolean
  literals and names in `build.names` can settle the condition, including
  through negation, conjunction or disjunction. Otherwise each
  arm may be present: its declarations are candidates, and its statements are
  regions that may run. In an annotation list, as with Rust's `cfg_attr`, a
  selected arm contributes its annotations. An undecided arm can register a
  test or change whether a separately registered test runs. A source variable
  with the same spelling as a build flag cannot settle that choice.
- **A jump** such as `goto` is `opaque` with `jumps` set.
- **A `binding` in an expression** has the value assigned, or the value before
  it if `gives` is `before`, as in `n++`. A `delegated` binding or field has the
  value its delegate supplies. It is unknown unless a row says what that is.
  With `typed_order`, evaluating the right operand can precede reading the
  target depending on the operand types. Where the order matters and the
  types are not established, keep the effects uncertain. If a parsed expression
  cannot be modeled as a write target, reaching the assignment leaves
  subsequent control flow uncertain.
- **A `binding` without values** declares its targets, or with `scope: module` or
  `enclosing` says where existing names live, as Python's `global` and `nonlocal`
  do. With `removes` it takes the targets away, as in `del d[k]` or `delete o.k`.
- **`and`, `or` and `coalesce` evaluate the right operand only when the left
  one requires it.** An optional member, index or call skips the rest of its
  access chain when the object is null. A comparison chain evaluates each
  operand at most once and stops at the first false comparison. `closed` marks
  the last link of a chain that ends at a parenthesis, where the skipping stops:
  `(a?.b).c` can fail and `a?.b.c` cannot.
- **`finally` runs on every exit from the body or a handler.** An exit in
  `finally` replaces the exit in progress. `otherwise` runs only when the body
  completes.
- **`resource`** evaluates its items in order, runs the body, then releases
  them in reverse on every exit. A row can say that an item absorbs a failure.
  Without a row, an item that is not known to release only is an unknown over
  the resource's exits.
- **`defer`** evaluates a call's callee and arguments where it is written.
  Deferred calls run in reverse order when the function exits.
  A `spawn` of a call also evaluates
  the callee and arguments where it is written, and only the call runs elsewhere.
- **Patterns** test and bind. A bound name depends on the part of the subject it
  names. Whether a bare name binds or compares is the rule `pattern.name`. A
  `value` pattern compares with its `op`, or by `eq` without one. A `record`
  pattern has an `entry` for each key, and what is left over is an `entry` with
  `spread`. A default stands in the pattern's `value`. A place to store into is the
  `member` or `index` itself. `conversion` with `form: test` is true if its type or
  pattern matches, and binds the pattern's names.
- **An `argument` with a `pattern`** holds the same source read in a second way, with
  the guard in `test`. Only an escape makes one, for text that the grammar did not
  parse. Everything reads the `value` unless a row says that the operand is a
  pattern.
- **Templates** hold text and substitutions in order. A `conversion` with
  `form: format` holds its format in `spec`. Normalization joins adjacent text
  and flattens nested templates when they have no tag or unread parts.
  A single text becomes a `literal` only when the template also has no tag
  or unread parts. A tag can run code and return a value of any type.
- **`propagate`** is Rust's `?`: it leaves the function with the failure or has
  the unwrapped value. An `erased` cast or non-null assertion
  keeps the same runtime value and storage as its operand, including through
  aliases and member writes. Its syntax still carries type information for
  resolution. An incomplete assertion leaves the location unknown.
- **Where syntax cannot tell a call from a conversion, it is a `call`.** In
  `f[int](x)` and `T(x)` the resolver decides from the callee.

## Grammar mapping

There is one mapping file for each grammar. It names the grammar and has an
entry for every named node kind the grammar can produce:

```yaml
grammar: go
kinds:
  selector_expression: {is: member, parts: {object: {field: operand}, name: {field: field}}}
  parenthesized_expression: {transparent: true}
  comment: {transparent: none}
```

### Entries

| Entry | Result |
|---|---|
| `is` with `parts` and `set` | A common node. `set` gives attributes fixed values. |
| `transparent: true` | The node's mapped children take its place. |
| `transparent: none` | Trivia. It has no meaning. If its kind can hold named children, `ignores` says why each has none either, or another entry reads them. A child that neither covers is `unread`. |
| `opaque: <reason>` | An `opaque` node. Its mapped descendants are kept in `inside`. `jumps: true` says that the construct itself moves control. |
| `cases` | A list of the entries above, each with `when`. The first that holds is used. The last has no `when`. |
| `escape: <name>` | A [named escape](#named-escapes) of this package, as a case with `when`. If the `when` of the entry for a whole file names the kind `ERROR` beside its own, the escape also reads a file whose root is an error. The last case says how the node reads without the construct. |
| `group` | A case with `when` that regroups operators by precedence. The first matching ordinary case provides the expression. |

A `group` case corrects operand boundaries when a grammar gives an operator
the wrong operands. For example, `!a.isEmpty()` must apply the negation to the
call. The mapping lists the expression `kinds` to follow through the first and
last child. It gives operator tokens or kinds in consecutive lists from
`rank_1` (loosest) upwards. Use `right` for right-associative operators.
The outermost expression
regroups once in source order and preserves parentheses.

### Selectors

A selector finds zero or more grammar nodes. A part takes one selector.

| Selector | Finds |
|---|---|
| `field: f` | the grammar's field |
| `child: [k]` | children of these kinds that have no field. A name from `groups` stands for the kinds it lists, and a quoted name is an unnamed token. |
| `leading: [k]` | the unbroken run of these kinds immediately before the node, such as Rust attributes. Comments and `;` do not break it. |
| `following: [k]` | the same after the node. `following: any` takes every later sibling. |
| `self: true` | the node itself |
| `in: [s, t]` | applies `t` inside what `s` finds, and so on |
| `any: [s, t]` | the first selector that finds something |
| `all: [s, t]` | everything the selectors find, joined in the order given |
| `is: kind` | a new common node made from the same grammar node |
| `every: s` with `is: kind` or `cases` | one new common node for each thing `s` finds. Inside it, `item: true` is that thing. |
| `fold: s` with `is: member` | one member of a member for a flat list. A single item stays as it is. |
| `use: name` | the selector of that name under `shared` at the top of the file. A shared selector uses no other. |
| `split: t` | groups of children between the tokens `t`. A group is read like a node. With `holes: true` an empty group, except the last, counts too. If no case reads it, it is a pattern that takes anything. |

`after: t` and `before: t` limit a selector to one side of a token or kind.
`at: first`, `at: last` and `at: n` pick one match. `where` keeps the matches
that meet a [condition](#conditions). `as: argument`, `as: entry`,
`as: pattern` and `as: block` wrap what was found when it is not already that
kind. A node that `leading` or `following` takes is no longer one of its parent's
items. If two nodes could take it, the nearer one before it does. A part that
expects a list may come from a grammar node that yields several, so Go's
`a, b int` gives two parameters and `if v := f(); v` gives a block that holds a
binding and a branch.

`set` gives an attribute one of these:

- a constant
- `from: s`, the text of what a selector finds, decoded if `decode` names a codec
- `from: s` with `values`, a table from the grammar's tokens to values. A token the
  table does not list makes the node `opaque`.
- `has: s` or `lacks: s`, for an attribute that is true or false

On a selector without `is`, `set` adds to the node that was found.

`decode` names how a literal's text is read, from a closed list of codecs: its
quotes, escapes, numeric prefixes and suffixes, and holes. A literal with a hole
is a `template` whose parts keep their order. Text a codec
cannot read is not `complete`. A codec lists the kinds that it reads inside a
literal. A child of another kind is `unread`, and the literal is not `complete`.

**Numbers.** `value` is the exact value the program has, in decimal digits without
an exponent, a suffix or a base, so `0x10`, `1_6` and `16` read the same. A number
that the language holds in binary has the value after rounding.
`number` says which kind it is: `7` is an `integer`, `7.0` a `real`, `'a'` a
`character` with the number of its character, and `2i` `imaginary` with the value `2`.
A language with one kind of number, such
as JavaScript, leaves it out. `type` is the type that the source states, written as in
`value.types`: `bigint` with the kind `integer` for `1n`.
Two literals that differ in the kind or the type are equal only if a language rule
says so, and a computation follows the kind, so `7 / 2` is not `7.0 / 2`. A number
longer than 10,000 characters, or one that the language cannot hold, is not `complete`.

### Conditions

`when` tests structure only. `has` and `lacks` take a selector, `kind` tests the
kind a selector finds, `count` compares how many nodes it finds, `parent` names
grammar kinds, and `nearest: {of, is}` asks whether the closest ancestor among `of`
is one of `is`. In a condition, `leading` and `following` see every sibling,
whichever node takes it. The one test on text is `word`. It
accepts only words listed in the file's `reserved` list, each a word of the language
that the grammar parses as an identifier. A condition cannot name a function,
a framework or a user-defined identifier.

### Checks on a mapping

`groups` names lists of kinds that selectors use often, such as every kind that
can stand where a statement can. A group can list another group, and lists each
kind once.

`like: js` takes the entries, groups and lists of the mapping `js`, and the file
restates the entries that differ. In what is taken from the other file, an entry
for a kind this grammar lacks is dropped, and so is a mention of such a kind,
token or field. What the file states itself must exist in its grammar. A mapping
that is itself `like` another cannot be named.

The loader compares each file with the node kinds, fields and tokens compiled
into the grammar. It fails for a kind without an entry, an entry, field or token
the grammar lacks, a part the common kind does not have, a required part with no
selector, a shared selector that nothing uses, and `cases` without a last default.
It also fails for a key that has no meaning where it stands, such as `where` beside
`is` or `set` beside `opaque`, for a list that is empty where it needs something, for
a selector that would convert the node inside itself, and for a value table with a
token that its selector does not find. A list that is only empty because an inherited
rule names what this grammar lacks finds nothing.
A test compares it with the list of fields and children that the grammar
publishes, and fails for one that no rule reads. A grammar upgrade that adds a kind
fails and names it.

A token can be all that tells two nodes apart. A second test asks the
grammar's own rules whether two nodes of one kind can be equal in everything that the
mapping reads and still differ in a token. It fails and names the token, which the
entry must then read or list in `ignores` with a reason. A `:` that only comes with a
type is no such token, because the type shows it. `separators` lists the signs between
things, which never matter in the language. It cannot hold a word.

The loader rejects a mapping if a codec or an escape names a kind or field that
the grammar lacks. Both register these names for the loader to check. A test
compares the kinds that each codec lists with those the grammar allows, so a
grammar upgrade reveals changes to literals.

Conversion never fails. A source that breaks a codec gives a literal that is not
`complete`. Any other fault of the scanner is an error that names the file, and the
other files are still read. A required part that is absent makes the node `opaque`
with the reason `missing <part>`. Every child of a grammar node is accounted for
once: a selector took it, a `set` read it, the mapping lists it under `ignores`
with a reason, also for children of a node that a selector went through, or it
is trivia or a token that tells nothing. `any` in the `ignores` of a
`transparent: none` stands for all of the node. A condition does not count as
reading. A parse error becomes a `loss` in the place it was found, or in
`unread`, whatever else is said about the source around it. An attribute whose
text has an error is left out. A child that is none of these goes to `inside` of
an `opaque` node in `unread`, with the reason `unread <kind>`.

## Opaque and loss

`opaque` marks source the front end does not model. `loss` marks source the
parser did not understand. Both keep the mapped nodes found inside them.

`complete` says whether `inside` accounts for all of the source. It is true only
if every descendant was mapped or is a token or trivia. It is false for a
`loss`, for text that was not split into its parts, for a node that an escape made
without giving a reason why nothing is left out, and for anything that contains one
of these. No mapping states it.

The tree has a greatest depth, so that every stage can recurse over it. Source that
is nested deeper is an opaque node with that reason, which is not complete. A long
chain of calls or of one operator counts too. So does the length of a number: past a
limit its value is not `complete`.

A node that is not modeled answers two questions, and they are kept apart.
**Value reach:** which values could it have checked or changed? **Declaration
effect:** could it hide a check or end the test? A construct that reads only `n`
says nothing about `r`, yet it can still raise. Both answers are computed from
`inside` and the resolver, in one place, for both kinds.

| Part | Answers | Holds |
|---|---|---|
| `reads` | reach | the bindings that names inside refer to. A member name, label or record key is not a read. |
| `writes` | reach | the bindings assigned inside, bound by a pattern inside, or changed through a member, an element or an operator that stores |
| `captures` | reach | outer bindings used in a function inside. They count when that function runs. |
| `reach` | reach | the values that `reads` and `captures` may hold: through an alias, the matching target of an unpacking, a container or object that holds the value, or a value derived from it. If a step does not resolve, the binding may hold it. |
| `may_check` | effect | it contains a check, a call not proven free of checks, or a node that `may_check` |
| `may_exit` | effect | it `jumps`, or contains a call or operation not proven total, or a node that `may_exit` |
| `jumps` | effect | the mapping says so, or it contains an exit that leaves it, a call whose row says that it can skip or end the test, or a node that `jumps` |

A node that is not `complete` could contain anything that is legal there. It has
all three effects, and it reads and may write every binding visible to it. An invoked
closure is a call and a body, so its checks count.

A callback passed to an opaque operation can check an argument without
capturing a value. Known sites remain in `test.checks`, but the callback can
hide more checks. A direct invocation can already account for the only
check site in a simple callback. Even then, `complete: test` stays unknown
when the callback could check a different argument. An assertion of an
immutable boolean literal has no such dependency. Whether the callback runs
again stays open on paths and loops. `CallbackAt` identifies the operation
when known. An escape without a known operation can affect any path.
A local container by itself establishes no escape. The callable itself
adds no captured subject to `Reach`. The result of the operation has its own
uncertainty at the call site.

`graph.Unknown` carries `Reach`, `MayCheck`, `MayExit`, and `Jumps`.
These facts describe uncertainty about values and control flow.

| Answer | Unknown when |
|---|---|
| This value has no other check | the value is in `reach` and the node `may_check`, or a binding it wrote is checked later |
| No check rejects this value | the value is in `reach` and the node `may_check` or `may_exit`, or a binding it wrote is checked later |
| Nothing in this test can fail | the node `may_check` or `may_exit`, whatever its reach |
| The value of the node, and of a binding in `writes` after it | always. It depends on everything the node read. Before the node, the binding keeps its value. |
| A handler or the extent of an expected failure is entered or left, a replacement started or ended, or cleanup ran | the node `may_exit` and leaving there would change the answer |
| Later code runs | the node `jumps` |

Lowering also tracks whether an earlier operation could have replaced a
function. A chain link without a known meaning or an unresolved `replaces`,
`during` or `ends` instruction can leave the target of a later call unknown.
A row marked `process_state` changes process state without replacing a binding.

**A path states what runs if the calls and operations before it complete.** Almost
any call could raise, so this condition holds for every path. The report states
it once, and it is not an unknown on each check. That a call does not resolve is
therefore no reason to doubt that a later check is reached. A written exit and a
loop that may run no times are part of the path itself.

**A path also assumes that a check passes if the source does not settle its result.**
When it fails the test has failed, and a rule asks what a test that passes has
done. A check that is sure to fail and ends the test ends the path. Where something can
see the failure, as a handler, an expected failure or cleanup, there is a path on which
the check fails as well.

Every other answer stays. A node that no feasible path reaches has no effect. If
reaching it is unknown, its effect applies. When the node is in a called
function, the parts are translated at the call: a parameter becomes the
argument, module storage stays the same binding, and the function's own locals
disappear.

`Unknown.Extent` names the widest of these for a reader. A gap of discovery
is `declaration`, and goes to its own test and not to the one around it or beside
it. The rows of a loop only open the values of its variable, so that gap is
`variable`. So is the one about a call that gets the handle, if the lowering can follow
the call. An opaque value is
`call` if it has a call inside or is not `complete`, and `variable` otherwise.
An opaque statement or arm is `construct`. An opaque parameter, annotation,
modifier or class member is `declaration`. An opaque import or module item is
`file`, and names that no other item declares are unknown.

A `loss` cannot be trusted to end where the parser says. It covers at least the
smallest statement or declaration around it, and the later items of the same
block up to the next complete declaration. A missing token that does not change
the parts of its node is recorded and has no effect.

The same parts describe a call that does not resolve. It `may_check` and
`may_exit` but does not `jump`, unless a row says otherwise. It may change what
it reaches, which is:

- its arguments, its receiver, every value given to a call inside the receiver,
  and what any of these hold
- every value that escaped before the call: stored in module storage or a field,
  captured by a closure that was stored, or passed to an unresolved call

A local value that never escaped is not reached. For records with known named
fields, a call sees the fields held at the call site. Replacing a field leaves
other fields and earlier reads intact. An address follows the current record.
Where a write can affect one of several copies, the field remains uncertain.

A function that is resolved but not entered changes what its summary says: the
variables that it writes, and what is in its receiver, its arguments and the
variables around it. The summary follows local names and the calls inside.
A nested call can reuse a summary from another traversal only if the same
language and runner rules apply, it fits the remaining depth, and it does
not depend on where a cycle was entered.

A loop starts where any iteration before it may have ended, so what its body and
the calls in it change is unknown at its start. What a detached region writes
is unknown to the code beside it.

**A literal collection says what it holds until something changes it.** Then
every variable, member and collection that holds it gets another value, which is
unknown. It keeps the elements that cannot have changed, and how many there are
if only something inside an element did. A structure or collection that the
language copies changes only in what it leads to when it is given to a call.

A bare key can label a field or read a value. For a named or elided Go
literal the resolver follows the underlying type, including the enclosing
element type. If both meanings remain possible, the key is unknown and may
read the local binding. A sequence resumes implicit numbering only from a
known index whose successor fits.

An array's written bound determines how many elements a loop visits.
The same bound applies to a fresh length guard through a named type.
Subtest registration also needs a value for every position. Dense keyed
sequences, including mixed explicit and implicit positions, supply rows
in index order. If a position is missing, the type
or bound is unresolved, or the rows exceed the expansion limit, the
callback remains visible with unknown inputs. A numeric map key does not
imply any other entries.

A registration in the body of a loop over a proven empty typed sequence
cannot run. This also holds through a stable saved sequence or a helper
called from that body. The loop header and any else clause remain outside
the row scope. Framework table arguments have separate runner semantics.

**A part without a value is an unknown in its place,** such as the result of a
call that returns nothing as an element or an operand. It is never left out.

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
| `scope.closure` | shares, reads | What does a lambda do with an outer local? `reads`: assigning makes a new local. |
| `scope.nested` | shares, reads, none | The same question for a named function inside a function. |
| `scope.hoists` | functions, types, bindings, constants and imports per scope | What is visible before declaration? `later` covers a deferred function body. `owns` hides an outer name even before the local has a value. |
| `scope.receiver` | declares, refers | What is a type argument of a receiver, as `T` in `func (l L[T])`? `declares`: the name of a type parameter. |
| `scope.redeclares` | reuses, new | Is a second declaration of a name in one scope the same variable or another one? A closure over the first sees the difference. |
| `scope.types` | declaration, value | What gives a variable its type if it states none? `declaration`: the first value, and later ones have to fit, as in Go. `value`: each value brings its own, so all have to agree. |
| `scope.defaults` | around, inside | Where are the default and the type of a parameter read? `around`: where the function is declared, so a default does not see the other parameters. |
| `scope.table` | function names under file, around and runs | Through which functions can a file get names that no source states? `file` lists those that give its names as a table, as Python's `globals()` does, `around` those that give the names of the module or class around the call, as `locals()` does, and `runs` those that run a text there, as `exec(text)` does. A call that is given another table concerns that one. A file or class that does more than read such a table may have any name, so one that it does not declare is unknown. One that it does declare is taken to keep its meaning. |
| `scope.files` | file, package | Which other files share top-level names? |
| `scope.spaces` | set of method, type, macro | Which kinds of name are separate from values? Rust uses `space: attribute` for an unqualified attribute name and `space: macro` for a bang macro. A local bang macro cannot shadow an attribute, but an import can. With `method`, a call on a receiver looks for a method, as in Rust. With `type`, a class declaration marked `space: value` also binds its name in expressions, as TypeScript classes and enums do. A const enum may be erased, so its name cannot prove a runtime object. With `scope: self` the name of a class expression is local to that class. With `space: members`, the name may bind a value. This requires a function body, a declared class value or an initialized binding in the namespace or a nested namespace. Conversion records `type` for a namespace containing only type declarations and `open` when runtime availability is uncertain. A type-only namespace leaves a separate value binding visible. A qualified type can still resolve. Keyword construction looks for the runtime value. A `type` with `space: value` looks up its name as a runtime expression, as in TypeScript class `extends`. Its arguments, `implements` and interface bases remain type uses. Relative named imports and re-exports preserve which space the use requests. The resolver does not combine members of separate declarations. |
| `import.path` | relative, package, directory, module | How does an import path name a file? See [paths](#paths). |
| `import.binds` | last, first, none | What local name does a whole import create? |
| `import.conflict` | error, last | What happens when two wildcards supply one name? |
| `import.implicit` | list of modules | Which modules and ambient names are visible without an import? |
| `import.calls` | list of function names | Which functions load a relative module, as `require` does? |
| `import.anchors` | words for root, self and parent | Which words start a path at a fixed module, as Rust's `crate`, `self` and `super` do? |
| `import.exports` | the name of a list, a hidden prefix, and an object | What does a wildcard supply, or a file that is loaded? Python's `__all__` lists it, and without a list the names that start with `_` are left out. A list that is not constant makes the wildcard unknown. `capital`: other packages see only names that start with a capital letter. `object` is what a file without stated exports puts them on, as in `exports.price = f`, and `whole` is the member that can put another value in its place, as `module.exports` does. |
| `member.self` | lists of names, or first parameter | What names the current object, its base and its type? Where it is the first parameter, `static` lists the annotations of a method that gets no object. A base call such as Python’s `super()` must resolve to the builtin in a method with a bound receiver. An explicit pair must name that class and receiver. `shares` is the member of a class that holds what its objects have in common, as `prototype` does. `passes` lists types that pass on the members of what they hold, as `Box` does. `required_only` lists fully qualified ambient traits that provide no default methods. `getter` is the member of a value in a class body that gives what reading its name gives, as `__get__` does, and `getters` lists the types of the standard library that have it. |
| `member.dynamic` | list of members | Which members answer names that are not declared? |
| `member.setters` | list of names | Which functions set the member of an object whose name they are given? |
| `member.names` | lists of names for module, scope and object, of reads and of values | What gives all the names of something as a map, through which they can be set? `module` gives those of the file around the call, as `globals()` does, `scope` those of the class or file around it, and `object` those of the object it is given. `reads` lists the members of the map that change nothing, and `values` those that give out what the names hold: a list can then change there, and a number keeps its value. Code in a text, as in `exec("LIMIT = 5")`, is not read: a name that only such code sets keeps the value that the source gives it. |
| `member.enter` | a member, or none | What does a resource bind? With `__enter__`, what that member returns. Otherwise the resource itself. |
| `member.size` | a member, or none | Which property gives the size of a built-in list or primitive string? A string must be decoded ASCII so that byte, code point and UTF-16 lengths agree. A name or type declaration alone cannot establish the receiver. |
| `member.private` | a prefix, or none | Which names can only their own class use? Python renames a member that starts with `__` and does not end with it, so a subclass does not reach it. |
| `member.static` | shared, apart | Does an object also have the static members of its class? `apart`: neither side has those of the other, as in JavaScript. |
| `member.accessor` | none, declared | Does reading a member without parentheses run code? |
| `name.path` | a separator | How is a full name written? |
| `name.replaces` | yes, no | Can an annotation put something else in place of the function or class it marks? What a call of it gives is then known only if the annotation is. |
| `name.assigned` | yes, no | Can assigning to the name of a declared function or type replace it? |
| `element.host` | lower, none | Which element names never refer to a local name? `lower`: a simple one that starts with a lower-case letter or has a hyphen. |
| `pattern.present` | optional full constructor name | Which constructor with one unconstrained payload proves presence? |
| `pattern.name` | binds, constant | Does a bare name in a pattern bind, or compare when it resolves to a constant? |
| `construct.by` | set of keyword, call, literal | How is an instance made? With the constructor's name. `functions` lists functions that give an object of the type they get. `allocator` is a declaration that can give another object, as `__new__` does. `classes` lists the types whose instances are classes. `meta` is the option of a class that names its own type, and `maker` the member of that type which runs when the class is called. `values` lists the types whose classes make an object of themselves of each value that their body names, as an enumeration does. |
| `value.falsy` | set of null, zero, nan, empty_text, empty_collection | What is false in a condition? Empty means that only a boolean is allowed. |
| `value.null_name` | full name | Which ambient binding supplies a distinct null value? A local binding with the same spelling takes precedence. |
| `value.types` | map from type names to text, bytes, integer, float, number, bool, list, map, set, tuple, object, null, pending | What are the values of each built-in type? |
| `value.copies` | set of record, collection | What is copied by assignment? |
| `operator.user` | set of operators, with truth, text, iterate and index | Which operators can a type define? |
| `call.async` | eager, deferred, none | When does the body of an async function run? `none`: the language has no such functions. |
| `loop.single` | item, key | What does one loop variable bind for a list? |
| `binding.success` | set of index, conversion, receive | Which values also yield whether they succeeded? |
| `return.last` | none, body | When is the last expression the result? |
| `member.promotes` | none, embedded | Do the members of an embedded field belong to the type that embeds it? |
| `member.keys` | yes, no | Do keys name members? Then `o["a"]` and `o.a` are one place. Booleans, null, undefined and safe integral keys use their text names, so `o[1]` and `o["1"]` also agree. Other conversions stay unknown. |
| `failure.types` | tree of type names, with the root and the assertion failure. A type can have several parents. `chosen` lists types whose constructor gives one of the types below them if it gets two arguments or more, as `OSError(2, "x")` does. `division` is what a division of whole numbers by zero throws | Which failures does a handler accept? |
| `failure.operations` | set of null_member, member, index, key, divide, convert, present, overflow, iterate, unpack, unbound, match, membership, type_test, operand_type, not_callable | Which operations can fail, apart from calls? |
| `build.names` | names with their values | Which build conditions are known when tests run, such as Rust's `test`? Go's `ignore` is false by convention, and a file that needs it is a program of its own. |
| `failure.effect` | throw, abort | Does such a failure unwind through handlers and `finally`, or end the process? |

Surfaces that differ only in what a library offers have the same rule values. A
size function, a text prefix test, an environment read or a promise combinator
is a row of a standard-library table, keyed by resolved identity like any other.

Write a resolved name in full, such as `builtins.ValueError`. A bare name could
refer to a type of the project. `name.path` gives the separator. `import.implicit` lists the
modules a file sees without an import, and the ambient names. An ambient name is
written in full if several modules supply them, and a file sees its last part.

**What a type says about a value.** `value.types` lists every kind of value that a
built-in type accepts, so Python's `builtins.int` is `[integer, bool]`. `number` is
one type for whole and fractional numbers, as in JavaScript. A test against a type
that is not in the map says nothing about the value's kind, and a type name whose
identity is not established never counts. A type stands there only if
calling it gives such a value or cannot succeed, since a call of a listed type has its kind.

`failure.operations` lists every operation that can fail in some ordinary case. One
that is left out would become a wrong claim that nothing can fail. `operand_type` is
an operator on types it does not take, as `1 < None`, and `not_callable` a call of
what is no function. Both count only where the types are not established, and only as
a condition on a path.

A rule file does not load if a rule contradicts itself: a list that has a value twice,
an operator that does not exist, a built-in type without a kind of value, a failure
type or an assertion failure outside the tree, or a failure type below itself.

A new rule needs two values used by two surfaces, or a meaning no mapping can
state. A rule never names a framework, a file or a detector.

### Paths

| `import.path` | A path names | Used by |
|---|---|---|
| `relative` | a file, from the importing file, if it starts with a dot | JavaScript |
| `package` | a file, by the directories from a source root, with dots between them | Python |
| `directory` | a directory, whose files share one namespace, under a prefix from a manifest | Go |
| `module` | a module in the tree that `mod` declarations build | Rust |

`suffixes` are tried in order after the path. `replaces` says which suffixes a
written one may stand for, as `./x.js` can name `x.ts`. `configured` lists the
starts of paths that a project's configuration gives a meaning, such as `@/`. Such
a path is unknown, and never external. `bundled` names the directories that hold
copies of other packages under their import paths, such as Go's `vendor`. `tests`
lists the ends of file names that are only built with the tests beside them, so an
importer does not see what they declare.

For Python, the source root is the directory containing the outermost package
of the importing file, or the file's own directory outside a package. A lookup
in another root, including a nearby `src` directory, assumes the importer
searches it. Packaging metadata in `pyproject.toml`, `setup.cfg` or `setup.py`
can identify candidate roots. An absolute import in the file's own root or
an ancestor is ambiguous when another nearby root also provides the module
or can hide it behind a package or module. A namespace directory cannot
displace the importer's own regular package. Explicit relative imports stay
within the package. Findings that rely on a search path assumption cannot
block a gate.

`library` lists the modules that come with
the language, and the version the list is from. The name of such a package is known.
With `used`, an import that a file does not use is an error. So the name of a package
outside the tree is among the names that nothing else in the file explains. If the
files that import it have only one of those in common, that is its name. Otherwise it
is an assumption that the path ends with the name. `dynamic` lists the functions that load a module
whose name they are given, so that a file which calls one may load others. `ignored`
lists how the names of files start that no build
reads. With `versioned`, a last part such as `v2`, or its end such as `.v2`, is a
version, and the name stands before it. A file of the tree with such a name
is meant only if it is in the source root of the importing file. Elsewhere the path
is unknown.

A module that is declared without a body is in a file. The file is looked for beside
one that stands for its directory or that no other file names, and otherwise in a
directory with the name of the file that declares it. `stated` is the annotation that
names another file. `macro_use` names the module annotation that extends textual
macro scope past the module's end. An unqualified macro call can see earlier
declarations in enclosing modules, including through a module declared in
another file. A possible shadow prevents assuming the standard macro.
A path starts at a word of `import.anchors`, at a name that the
place sees, or at a library. The library is in the tree if a `Cargo.toml` there has
its name, which is an assumption unless the file belongs to the same package.

For a path without a dot, the nearest `tsconfig.json` or `jsconfig.json` above the
importing file says which files its `paths` and `baseUrl` name, with what it takes from
the files it `extends`. The path is unknown if this inheritance is cyclic,
if only another configuration in the tree maps it, or if an explicit mapping
points to a missing file. The `main` of a `package.json` is the file its
directory stands for. A matching package name in the tree keeps a bare import
uncertain. The resolver does not select between package export conditions.

A `replace` in a `go.mod` holds for the files below it. A local replacement
resolves to its directory in the tree. A replacement outside the tree makes the
identity unknown unless only the version of the same module changes.

A relative path that leads out of the outermost package is unknown. A package can give
one name to a declaration and to a module inside it, and loading the module binds the
name again. The answer is the later of the two. It is unknown if the package does not
load the module and neither does the file that asks.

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

`Program.Identity` answers one question: which declaration does this refer to?

| Outcome | Carries |
|---|---|
| `Definite` | the declaration's node |
| `External` | module path and member path, such as `pytest` `raises` |
| `Unknown` | a reason and the candidates |

A bare name is looked up in this order, and the first tier with an answer wins:
enclosing blocks and functions, the file, named imports, files that share
names, wildcard imports, implicit imports.

- A local hides every outer meaning from the point `scope.hoists` allows. Before
  that point, the name is unknown if the language gives it no other meaning.
  In JavaScript and TypeScript a function declaration is visible throughout
  the enclosing function body, including before its declaration. Parameter
  defaults do not see declarations inside that body.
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
  | `error` | Conflicting imports cannot establish an identity. | Rust, Go and JavaScript re-exports |
  | `last` | The later import wins, also over an earlier declaration. If its names are not known, the name is unknown. One case has an answer with an assumption that names the import: the name surely had a meaning before, the file is in the tree, and neither it nor a file it takes all names from writes the name anywhere. | Python |

  Distinct known suppliers leave the name unresolved unless import order settles it.
- A bare name that nothing supplies is external only if the surface declares it
  as an ambient name, as Python's builtins are. Otherwise it is unknown.

- A declaration in the tree also has a full name, if the source or a manifest
  states one. In Go it comes from `go.mod` and the directory, in Python from the
  packages around the file. Only an explicitly supplied table can give a declaration in the
  tree a framework role. The declaration also has each name through which it was
  reached, so
  `_pytest.raises.raises` is `pytest.raises` too. If only the layout suggests the
  module, as with `tests/mock.py`, `Placed` records that. `example.com/shop/testing`
  is never `testing`.

**A name in the space `keyword`** is never looked up.
**A call with type arguments whose callee is a
value** is a call of an element: Go's grammar reads `handlers[i](x)` as it reads
`f[int](x)`.

A member is looked up on the declared or constructed type of its object: own
members, then members added by other declarations, then each base in order, then
members an imported module adds. A
base outside the tree makes every member not found before it unknown. So does a
`member.dynamic` declaration. An object whose type is not established has
unknown members. `External` modules and types have external members.

For each Rust trait implementation, an explicit method replaces that trait’s
default. If the implementation omits the method and the trait definition is
unavailable, the resolver leaves a competing receiver call unknown. The missing
default could take the receiver at an earlier step. Ruling out such a default
requires an external trait with no assumptions or writes and a `required_only`
declaration. In the standard prelude modeled here,
[Rust 1.101.0’s `std::default::Default`](https://doc.rust-lang.org/1.101.0/std/default/trait.Default.html)
requires `default()` and provides no other method.

A visible inherent method on a non-generic type takes precedence at the same
receiver step. An associated path such as `A::bytes` needs no receiver
adjustment, so a possible trait default does not prevent that choice. The
resolver checks access from the calling module even for a sole candidate.
Private methods require the declaring module or a descendant through
unambiguous module links. `pub(crate)` permits calls within the same crate.
Other restricted forms such as `pub(super)` are only credited where private
access already suffices. Unproved access leaves dispatch open.
A generic owner or a specialized target leaves the implementation's methods
and inherited defaults uncertain, even for a sole candidate. The resolver
cannot prove which type arguments satisfy the bounds or rank different borrows.
Implementations written through a differently named type alias can be missed.

With `member.promotes: embedded`, the members of an embedded field come after the
type's own, the shallowest first. Two at the same depth are unknown. If the
embedded type is external, its members are external members of the type: `m.On()`
on a struct that embeds `mock.Mock` is the external `On` of `mock.Mock`.

A method called through an interface or protocol of the project is looked up on
the value that the receiver holds. In a helper that takes the project's own
`TestingT` interface, `t.Errorf()` reaches the row of the testing handle when the
argument is the handle. If the value is not established, the call is unknown.

The type of an expression is established by a declaration, a construction, a
literal, a conversion or a definite function's declared result. It is not
inferred from how the value is used.

### Functions as values

A function is a value. `Functions` says which ones an expression may be. It
follows:

| Through | Example |
|---|---|
| a binding, argument, return value or alias | `const f = g` |
| a member, written in full or as a shorthand property | `h.onDone = f`, `{ onDone }` |
| an entry of a collection | `[f, g]`, `hooks["a"]` |
| an annotation that takes a function, or replaces the one it is on | `@wrap(f)` |
| an attribute or child of an element | `<App onDone={f} />` |
| a method reference | `Foo.bar` |
| a string that names a declaration, only where a row says that the argument does (`refers: declaration`) | `m.On("Save", x)` |

If a step does not resolve, the list is not complete.

For each function the facts give one of three answers:

| Answer | Evidence |
|---|---|
| **runs** | A resolved call reaches it on this route, or it is given to a callee whose row says that it runs its callback. |
| **never runs** | It is neither called nor handed on: not stored, returned, passed to a callee, or used by a function that may run. |
| **may run** | Everything else, from the point where it is stored, returned or passed to a callee that does not resolve. |

The checks, writes and exits of its body apply when it runs, with its captures
as they are then. From the point where it may run, what its body could check or
change is unknown. The tree records Rust’s `move` on closures and async blocks as
`others: copy`. This distinguishes the syntax without proving how ownership
changes for any captured value.

### Assumptions

An identity or an operator can hold on an assumption. The assumption has a
reason, a name and a span, and belongs to the check or operation that relies on
it. Every answer of the resolver carries what it assumes, also a type, a constant
and the functions that a call can run. A report shows it, and a finding that relies
on one cannot fail a build.

An operand that a check would ask if it were a matcher or a function holds on an
assumption too, when nothing shows what it is. It needs none if it, the constant it
names or its value in the activation is one, or if its type shows that it is none. For a
function that is any built-in type. A matcher can have the type of the value that it
stands for. So the type shows that a value is no
matcher only where the value is made: a literal, an operation, or an object of a class of
the project that has only data and whose bases are all read. A class with functions does
not show it, since several frameworks take any object with the right function. The
assumption is not made, and the check is unknown, if the value comes from a call that a
table says returns a matcher, or from the package of the matchers.

The reasons have the type `resolve.Assumes`, and the list is closed. Only three
packages may assume, and each lists its reasons in one block of constants:
`resolve` for what a name refers to, `lifecycle` for which tests run and with
what, and `checks` for a value of unknown type that could be a matcher or a
function. An assumption never replaces reading: where the project can say it, as in
its configuration, a plugin of its own, a declaration or a type, that decides. It
reaches every claim that relies on it, also through a double or a hook. A claim
that would be the same without the assumption does not carry it.

An identity is never established by spelling, letter case, file name or the
framework a file appears to use.

## Library and framework rows

A table binds rows to identities:

```yaml
framework: metrics
surfaces: [py]
bind: [{import: metrics}]
failure: throw
throws: builtins.AssertionError
names:
  near:
    effect: check
    kind: equal
    compares: [close]
    subject: {argument: 0}
    operands: [{expected: 1}, {tolerance: 2, unit: absolute}]
```

| Binding | The name is reached |
|---|---|
| `import` | through an external module or type |
| `ambient` | as a name the runner supplies without an import |
| `base` | as an inherited member of a class with this external base |
| `provided` | as a member of a value the lifecycle supplies, such as Go's testing handle |
| `chain` | as a link on the value another row yields |
| `matcher` | as an operand of a check that accepts this matcher group |

An `import` binding can name the row for calling a loaded module value itself,
for example `{import: tape, callable: default}`. This requires a resolved loader
call such as `const run = require("tape")` or a `loaded` import such as
`import run = require("tape")`. An ordinary namespace import does not establish
that identity. Member access still uses the member's row.

`chain` and `matcher` take a name that only joins tables: a row with
`yields: jest` produces what a table bound with `chain: jest` continues.
Code never interprets that name. `from` beside `ambient` names the runners, by the
`framework` of their lifecycle tables, that supply the names. If the runner is not
known, or several fit, the rows apply together. A link named `()` is a call of the value itself.
The longest name with a row counts, up to the first call: `expect.soft(x)` has its own
row, and is no link on `expect`.
`equality: true` beside `matcher` says that the group takes part in the equality of
the language, as `unittest.mock.ANY` does in `==`. A matcher of such a group decides
the comparison it stands in, also inside a collection. For an identity check it is an
ordinary object.
A binding of macros has `space: macro` beside it. A macro needs no assumption that
nothing else declares the name.

A row belongs to one identity. The same method name on `Assert` and on
`StringAssert` has two rows. A table may take the rows of another with `like`,
which names the file of an earlier table without its ending, and restate the ones that differ, which is how the snapshot rows of Jest and
Vitest differ only in `failure`. `failure` and `throws` in the header hold for the
rows of checks that do not say, so a table can be `like` another with nothing but its
header changed. A row that is only a text, as in `Equalf: Equal`, is another name of
that row, arguments included. If a name could belong to more than one table,
each field on which the candidate rows agree holds, and each field on which they
differ is unknown.

A list under a name holds alternatives, such as the forms of `toHaveProperty`.
Each alternative can use `takes` to specify the argument `count` and `types` by position.
The types are
`text`, `integer`, `real`, `bool`, `callable`, `pattern`, `class`, `object` for a value with
members, `list` for a list or a tuple, `matcher` for a value with a row in the group that the operand at its place names,
or one that holds such a value, `none` for a parameter without an argument, and `any`.
A table asks for `none` only if the function takes a null there as no argument. A null
that is written there then is none, in every alternative of the name, and a default holds. An object or a map that is
written as a literal is an `object`, since its keys are its members. Any other map only
may be one, and a list is no `object`. If only one alternative is left and it only may fit,
its fields are unknown, since the call can be an overload that the table lacks. If
several may fit, the fields on which they agree hold, so the alternatives of a name
must cover every type that its arguments can have.

`names` in `takes` lists all parameters in order, also for a single row:

```yaml
assertEqual: {takes: {names: [first, second, msg]}, effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}, {message: 2}]}
```

An argument with a label then stands at the position of its name, so operands give only
the position. A label that is not in the list rules the row out. A call that gives one parameter
twice, by place and by name, cannot be made, so its operands are unknown, whatever stands there. A function that takes any label,
such as one with `**kwargs`, has no `names`, and its rows give each place in full:
`[{argument: 0}, {argument: spec}]`.

Of two alternatives that both fit for certain, one takes the place of the other if it
states a type wherever the other does, and at one more place. This is how a language
chooses an overload. If the more exact one only may fit, both stay. Between two tables
that have the name, both always stay.

`options` says what an argument changes:

```yaml
fixture:
  registers: provider
  by: annotation
  options:
  - {at: {argument: autouse}, is: [true], then: {when: before}}
```

The fields in `then` replace those of the row if the place in `at` holds one of the
values in `is` or a value of the type in `type`. With `not` they do for anything there
but the values it lists, which switch the option off: `{at: {argument: match}, not:
[{literal: "null"}]}` for `raises(X, match=None)`. An option on an argument needs one of
these or `matches`, and `not: []` says that every value counts. The values under `not`
come from the framework's source, since an empty text or 0 can switch an option off too.
`{literal: "null"}` is the language's own null, and JavaScript's `undefined` is not. A
value in `is` or `not` can be the full name of a constant, as in `{name:
System.StringComparison.Ordinal}`. Another constant of the same type is another value,
and any other name may hold it. They are unknown if that cannot be decided, or if two
options that apply disagree. The types are those of `takes`, and `failure`: a class of
the failure types or an instance of one, which is then no `class` or `object`. If
options ask for the type of an argument and it has none that they name, the argument has
no meaning. If `callable` is the only type they ask for, the row itself is for every
other value, and a value of no known type is taken for no function. The check records
that assumption.

`matches` stands in place of `is` and is a regular expression, in Go's syntax and not
anchored, that a text must match. It is only for a rule that the runner documents, and
the comment names the place. A text that is not constant leaves the fields unknown.

A key, a list or a text that says nothing where it stands does not load.

A constant in a table keeps its kind, so `true` is not the text `"true"`.
The default of a tolerance is a number, written as text
if it has a fraction.

An argument that no operand, option or subject claims makes a check unknown. A
flag such as `ignoreCase` is never overlooked.

A row states what a name means. It has no field for a rule, a priority or a
claim of support. Support is shown by a
[conformance pair](#conformance-pairs).

## Check shapes

How a check is written follows from its binding. The remaining choices are
fields of the row, and they are independent of each other.

| Form | Binding | Example |
|---|---|---|
| call | `import`, `ambient`, `base`, `provided` | `self.assertEqual(3, x)`, `assert.Equal(t, 3, x)` |
| chain | `chain` | `expect(x).toBe(3)` |
| matcher | `matcher` | `must(x, m.eq(3))` |

### Kind

The kinds are closed. A check rejects every value its kind does not accept.

| Kind | Opposite | Accepts a subject that |
|---|---|---|
| `equal` | `not_equal` | equals the expected value |
| `identity` | `nonidentity` | is the same object |
| `truthy` | `falsy` | is true in a condition, by `value.falsy` |
| `absent` | `present` | is null. Where a language has several null values, `nulls` lists the ones meant. |
| `empty` | `nonempty` | has no elements or text |
| `lt`, `le` | `ge`, `gt` | is on that side of the bound |
| `within` | `outside` | is between two `bound` operands, each with `included`: whether the bound itself is inside |
| `contains` | `excludes` | has the operand as an element or part |
| `has_key` | `lacks_key` | has the operand as a key |
| `one_of` | `none_of` | equals one of the expected values: one operand that is a list, or several |
| `subset`, `superset` | none | has only, or at least, the operand's elements or entries. `proper` excludes equality. |
| `prefix`, `suffix`, `pattern` | none | starts with, ends with or matches the text |
| `type`, `variant` | none | has that type, or is that case of a union |
| `predicate` | none | makes the predicate true |
| `throws` | none | fails when run |
| `interaction` | none | received the described call |
| `snapshot` | none | equals a value stored outside the test |
| `unknown` | none | is not known. It is a check that can fail, and the table says no more. The reading gives the kind as unknown, not as a kind of its own. |

A name needs a row with `kind: unknown` where it would mean something else without
one, above all on a double whose members are doubles themselves (`members: same`).
Such a table gives every check of the framework a row.

`compares` says how elements or values are matched. It is a set of `loose`,
`close`, `ignores_case`, `ignores_space`, `ignores_order`, `in_order`, `parsed`,
`normalized`, `deep`, `partial`, `ignores_absent`, `same_type`, `same_size`, `identical`, `own`, `method` and `elements`. Without it the match is exact,
by the `eq` of the language. With `deep`, members and elements are compared whatever that `eq` does
with objects. With `partial`, on a `superset`,
nested members are compared as `superset` too. A `subset` or `superset` is unknown where
one side holds an element twice, or may, since only some frameworks count them. With `ignores_absent`, a key that holds the absent value of the language
counts as missing. With `same_type`, both values must have the same type. With `identical`, elements are matched by
identity. On `identity` alone, `compares: [same_value]` means object identity
and SameValue for primitives. It distinguishes signed zeros and considers
NaN equal to itself. Only direct, fully decoded scalar literals establish
agreement. Otherwise the `same_value` variant on a positive identity check
records the comparison without claiming that it passes. With `same_size`, on a `superset` or `subset`, lists and sets have the same
number of elements on both sides, however many members an object has. `own` is the
framework's own equality, neither stricter nor looser than the `eq` of the language throughout. Known
of it is only that identical values are equal, unless they may be NaN, and that two
different constants are not if both are integers, both texts or both truth values. With
`method`, the equality method that the type declares decides, whatever that `eq` does: that
of a type in the tree is read, a scalar or a text equals the same value of the same type,
with a boxed NaN equal to itself, an array equals only itself, and
of any other type it is known only that identical values are equal, on an assumption.
Two numbers with the same value are unknown if their types
differ or are not settled, since a compiler can widen one of them, and two reals that
differ are unequal only if their types are the same. Comparing signed zero or
a type with an alternative comparison is uncertain. With `deep` beside `method`, the
elements of lists and arrays are compared, also of those inside, and the members of an
object are not. An array inside a list is unknown. With `elements` instead, only the elements of the outer collection are
compared, each by the other words given, so with `method` an array inside a list equals
only itself. `deep` and `elements` exclude each other.
`loose`, `identical`, `own` and
`method` exclude each other. `loose` says that the match accepts more than the `eq` of the language, and not how much.

`each: true` says that every element of the subject must pass. With an empty subject
nothing is checked. Its negation says that one element fails. Two checks accept
the same values only if their kind, `compares`, `view` and operands agree, or if
the model proves that one implies the other. On a step, `each` holds for the checks after it
in the chain, also after `joins`, until a step has a subject of its own. A negation before
such a step says that one element fails, and one after it belongs to the check. A length check is `equal` with
`view: size`.

On a `pattern` row, `syntax` specifies whether the pattern is a `regex` or a `wildcard`. `accepts_type` on a `type` row is
`exact`, `subtype` or `supertype`. Without it the check is unknown wherever the
difference matters.
`zero: true` on `empty` and `nonempty` counts null, false, zero and a text that
`value.falsy` lists as empty too.

### Subject

| Source | The subject is |
|---|---|
| `argument: n` | that positional argument, or `argument: label` |
| `receiver` | the value the name was reached through. On a chain this is the chain's subject. The subject of a chain that a double begins is the double: the call that made it, or the member that was reached. |
| `block` | the body of the `resource` the call opens |
| `rest` | the statements that follow in the test |
| `rest: n` | with `use: holds_checks`, every function from position `n`. All run in order, and the check fails after the last one if any failed. |
| `none` | nothing |

A list gives alternatives, and the first one present is used.
`applied: true` on an argument passes the arguments after it to that callable.
So `subject: [block, {argument: 1, applied: true}]` reads both
`with self.assertRaises(E):` and `self.assertRaises(E, f, 1)`. With `applied: known`
the check calls the argument if it is a function and looks at what it returns, and at the
argument itself if not. A comparison, a negation or a
literal shows that it is a value. If its type is not known, it is a value on the
[assumption](#assumptions) "no function is passed here".

`view` compares a projection of the subject for this check only: `message`,
`size`, `type`, `type_tag`, `text`, `status` or `file`. The `type_tag` view compares
the string returned by the unary `type_tag` operator, as in JavaScript `typeof`.
`hasMessage("x")` is an equality with
`view: message`. The next link sees the whole exception again. On a step, `view` holds for
the checks after it, until a step with `joins` or one with a subject of its own.

### Use

| Use | Meaning |
|---|---|
| `value` | The subject's value is compared. This is the default. |
| `must_fail` | It is run and must fail. An operand or a snapshot can limit how. External snapshots still constrain the failure without the analyzer reading snapshot files. Negating this check rejects a matching failure and permits normal completion or an unrelated failure. `accepts_type: exact` takes no subtype of the failure. |
| `must_not_fail` | It is run and any failure fails the check. |
| `must_have` | It is run and must have the named effect: `output`, `change`, `time`, `result` or `warning`. |
| `holds_checks` | The checks inside the subject retain their own meanings. |

With a use other than `value`, the subject is a callable or a block and is
lowered as a region of the test. An argument that is not a function in the
source and does not resolve to one is an unknown over that region.

With `use: holds_checks`, set `open_completion: true` when a callback's
failure alone does not decide how the wrapper ends. Vitest's `vi.waitFor`
can retry after a throw. Testify's `EventuallyWithT` gives each attempt a
fresh `CollectT`. A failure on that handle can end an attempt and a later
attempt can still succeed. thinmint recognizes the failure of a resolved
assertion such as `assert.New(c).FailNow(...)`. It does not resolve methods
on the bare collector or infer which attempt succeeds.

This option is for a check whose callback comes from an argument, the
receiver or a previous link. It accepts ordinary limit, handle and message
operands. A block or a description of a call cannot stand in for a callback.
The receiver and arguments run in source order, even if only certain
options are named. A deferred call captures these inputs before it runs.

thinmint examines the callback once when it can resolve it. It marks the
call's effects as uncertain because it does not model failure collection or
retries. A failed check inside the callback alone cannot establish whether
the outer assertion fails or whether control reaches the next check.

An expected failure has an extent: the block, the rest of the test after it, or
the whole body. It covers every path from where the extent begins to where it
ends. `never_accepts` lists failure types that pass through, though an accepted type
covers them, as the framework's own assertion failure often does. It does not
apply if the expected type is one of them or derives from one. It is satisfied only on a path where a failure it accepts leaves the
extent. A path that leaves in another way, by reaching the end, by a return or
with another failure, fails the check. A failure caught inside the extent does
not leave it.

### Operands

A message argument normally runs before the check. For an immediate throwing
check of a value, `message_on_failure: true` defers its message arguments until
the check fails. Python's assert statement and the standard Rust assertion
macros use this timing. If evaluating a message throws, that exception escapes
instead of the assertion failure. A check can still show the first message's
source when the expression did not run. A message that can run on failure
may read a result before it is overwritten. That read does not check the
result or change the passing path.

Each operand has a role and a source. The roles are `expected`, `tolerance`,
`message`, `failure`, `bound`, `condition`, `handler`, `matcher`, `operator`,
`predicate`, `arguments`, `call`, `handle`, `key`, `count`, `position`,
`limit`, `result` and `member`. The sources
are:

| Source | Example |
|---|---|
| argument position or label | `self.assertEqual(3, x)`, `self.assertTrue(expr=x)` |
| `argument: n` with `member: name` | the `skip` in `test("x", {skip: true}, f)` |
| `rest: n` | every argument from position `n` |
| `labeled` | every argument with a label that no other operand takes |
| `assigned` | the value assigned to the member that the row names: the 3 in `m.return_value = 3`. The row means nothing where the member is only read. An assignment to several targets, or with an operator, gives no value. |
| `type_argument: n` | `the `T` in `assertType<T>(x)`. An inferred argument provides no written type. |
| `link: name` | the 1 in `near(10).by(1)` |
| `value: v` | a constant supplied by the row, such as the minimum count of 1 for `m.On("Save", x)` |

- `type` limits an operand to arguments whose established type is `text`,
  one of the types that `takes` knows. Two operands may share a position if their
  types differ. If the argument's type is not established and the choice changes
  the meaning, the check is unknown.
- An operand can have a list of places, and the first one present is used.
- A `member` is absent if its argument is, or if that is a constant or an object
  written there without it. A spread or a computed key hides it, and of any other
  argument nothing is known. The members that no operand or option claims make the
  check unknown, as arguments do.
- A `handle` is the argument through which the check fails the test. If it holds no
  testing handle, the check does not fail this test. If that is not known, neither is
  the effect.
- A `key` is compared for its presence, beside an `expected` value for what it holds.
  With `path: true` it is a text that names a key inside a key.
- `{member: labeled}` belongs to what makes a double. Each argument with a label that
  nothing else takes sets the member of that name, and the other members are what
  `members` says.
- A `limit` is a time limit or an interval, and says nothing of what is accepted.
- `count` and `position` say how many calls, or which one, an `interaction` accepts.
  `counts` on a `count` is `exactly`, which is meant without it, `least` or `most`.
  On a link, `{count: none, counts: unknown}` leaves the number unknown. With
  `once: true`, the first such link preserves the usual count and a second makes
  it unknown. An explicit count takes precedence anywhere in the chain.
  With `constrains: count`, `count` is the number of checks.
- `group` on a `count` names the calls that give one, as in `times(least(2))`.
  Their rows are steps with a `count` and `counts`, and a range has
  two of them. An argument that is a number is the count itself. Of any other argument
  without a row in the group the count is not known.
- `group` on a `matcher` names the group of matchers that it can be. On `arguments` and on
  a `call` it says the same of each argument of the expected call. Those are also asked
  for matchers that take part in the language's equality, as with Python's `ANY`.
- `others` on the `arguments` of an expected call, or on the `call` that holds them, says
  what a call with other arguments does. With `fail` it fails the check. With
  `expected` another expectation must accept the call. Otherwise it is ignored.
  With `expected`, negation rejects only the described calls. With `fail` it
  rejects the others too. Uncertain argument matching stays unknown.
  A double can say it for all its members: `others: expected`, `fail` or `ignored` on the
  row that makes it, or on a step that changes it, goes before what the expected call says.
  If the double leaves it open, a check that covers later calls is unknown.
- With two operands `tolerance`, `combines` on the row is `max` or `sum`. Without it the
  limit is unknown, and so is that of a `tolerance` without a `unit`.
- `group` on a `tolerance` names the calls that give one, as in `nearly(x, 3.0, offset(0.1))`.
  Their rows are steps with a `tolerance`.
- `unit` on a `tolerance` is `absolute`, `relative`, `places` or `ulps`. `default` is
  the documented value when the argument is left out.
- `pattern: true` reads the operand as a pattern, as Rust's `matches!` does.
  A Rust macro argument that is a literal can supply both readings directly.
  An expression that could bind a name needs a separate pattern reading.
- `refers: declaration` says that a text operand names a declaration.
- A `matcher` operand is read by the matcher's own row. Nesting has no special
  case: `Not(Eq(3))` is a `Not` row with `negates: next` and a `matcher`
  operand, and `is(m)` is a row with a `matcher` operand and no kind of its own.
  When an operand can be a matcher or a value, it is a matcher if it is a call
  with a matcher row, and a value if its type is established as something else.
  A value that holds a matcher of the group in any part, such as an entry of a
  collection or the start of a longer expression, leaves the check unknown.
  Otherwise it is a value on an [assumption](#assumptions).
- An `operator` operand is text or an operator object that names a tree operator.
- `predicate` with `arguments` is the check that the call of the predicate with
  those arguments is true.
- A truth check whose subject is a comparison is the check that comparison
  states. This is lowering, not a shape.
- A `call` operand describes a call that is not made. It must be a single `call` on the double, or a property of it that is
  read, which has no arguments. It yields the double, the member name and the argument
  values, and never an operation. The check is an `interaction`. Any other expression
  there is unknown, and so is a call that has a row of its own.

### Evaluated

| `evaluated` | Meaning |
|---|---|
| `run` | The check happens when control reaches it. This is the default. |
| `compile` | The compiler or type checker makes the check. |
| `end` | The check is made when the test ends, and covers the calls after its statement. |
| `verified` | As `end`, but only if a `verify` runs. |

A compile-time check protects the build. It holds wherever it is written, so it
has no region, no path and no order among the other checks, and an exit before it
does not skip it. It rejects types and never a value, so it is not a check of a
result at run time. The field belongs to the row that starts a chain and holds
for all its links. Only a terminal check counts. Value arguments of ordinary
function calls can still run. A recognized compile-time check counts toward
test recognition even when it is the only check. This does not enable any
[surface](analysis.md#supported-surfaces) or verify that a build runs its type checker.

A check with `evaluated: end` expects a call before it is made. A path that does not
reach the statement does not make the check. If something in the source ends it early
or keeps it from being made, a row says so, and without that row the check is unknown.
In the chain that such a check yields, or any check of one `call`, each link belongs to
the one expected call: a step with `call`, `arguments` or `count` limits which calls
count, and one with `sets` says what they give. A `count` in a link takes the place of
one that the row states as a `value`. `call: replaced` is what the double of the
chain replaces, for a number that follows it: the member, as in `shouldReceive("save")->once()`, or
the `call` that its row describes, as in `Setup(x => x.Save(1)).Verifiable()`. The
links between the two belong to the expected call as well. A `call` with `refers: declaration` is the name of
the member, as in `method("save")`. A name that is not constant, no name, two numbers that are
not a range, or a
link without a row leave the whole check unknown.

**`effect: verify`** makes the checks with `evaluated: verified`. Its subject is one
double or `none` for every double of the framework. On a type it holds for each test of a class that has the type as
a base or takes it in as a trait. A check for which no `verify` is known to run is unknown:
it is neither a check that passes nor one that is missing. Some frameworks fail at the
call itself if there are too many. A row does not say so, and such a check is unknown too.
A project that expects calls and never verifies them is a candidate for a rule.

### Links

A row on a chain can be a check, a step, or both.

| Field | Values |
|---|---|
| `gives` | the chain of what a resource binds or a decorator passes on, where that is not what the call returns. `with patch(...) as m` gives a mock, and `patch(...)` returns a patcher. With `sets: binding` the value itself is given. |
| `members` | beside `yields`, or about the chain in `gives` if there is one. `same`: a member without a row is another value of the chain, as with Python's `Mock().save`. `fixed`: it has no meaning, as without the field, for an option such as `spec`. |
| `negates` | `next`: the next check. `rest`: every later check. |
| `settles` | `value` or `failure`: the subject becomes what the promise settles to. `failure` beside `use: must_fail` and `yields`: the links after the check are about what was thrown. |
| `joins` | `and` starts another check on the same subject. `or` marks alternatives. The scanner leaves their combined effect unknown. |
| `returns` | what the call's value is: `chain` (default on a chain), `subject`, `failure`, `matched`, `nothing` (default for a call), `holder`, `passed`: whether the check held, `result`: what the function that was run returned, `difference`: a value that is empty if it held, `given`: what `gives` names, as `patcher.start()` does, or `record`: what a double has recorded of its calls, whose content is not known |

With `returns: holder` the
value holds what the check caught, and `yields` names the chain that reads it, as
`pytest.raises` does. The holder is empty until its block has ended.

`negates` on a row that is itself a check negates that check.

A step that leaves its `effect`, `negates`, `settles`, `joins`, `subject`, `view` or
`each` open, or
that has an argument without a meaning, leaves every later check of the chain unknown.

Negation changes a kind to its [opposite](#kind). A kind without one stays that
kind with `negated` set, and so does a check with a `close` comparison or a
tolerance. An order (`lt`, `le`, `gt`, `ge`, `within`, `outside`) also stays, unless
the subject is known to be an integer or text, since NaN is on neither side. `negated: each` on a `contains` row says that its negation finds none of
several values, and not only that one is missing.

A snapshot row with `negated: unsupported` rejects negation before it invokes
the subject. Its arguments are evaluated and the outcome remains unknown.

**A link without a row makes the check unknown from that link on.** Checks
before it hold. If nothing before it was a check, the whole expression is one
unknown check on the subject. A chain that ends without a check is an incomplete
assertion, a fact in its own right.

A step with its own `subject` replaces the chain's subject. A step whose row has a list of `words`, as Chai's
`to`, `be` and `have`, passes the subject on.

### Effects that are not checks

**`comparison`** has the fields of a check and fails nothing. It `returns` whether it
`passed`, or the `difference`. A branch on that value which fails the test is a check
with this meaning: `if diff := cmp.Diff(want, got); diff != "" { t.Errorf(…) }`.

`verify`, `failure`, `skip`, `output`, `double`, `wildcard`, `ambient`, `resource`,
`resource_factory`, `scoped_state`, `snapshot`, `protects`, `none` and the standard-library effects `size`, `text`, `message`,
`quantifier`, `reversible`, `nullable`, `pure`, `completes`, `waits` and `recovers` use the
same bindings and operand sources.

A row with `dispatches: true` may invoke user code. Python's `len` and
`str` can call a method on the input, and `zip` obtains iterators from
its inputs without advancing them. `enumerate` and `reversed` can also
invoke a method while obtaining an iterator. The start of `enumerate` and
the bounds of `range` can invoke an integer conversion. A quantifier such as `all` or `any`
can also invoke a truth method on each element it visits. A list literal
alone proves nothing about the truth methods of its elements.

The analyzer retains the operation's projection and withholds purity and
totality when a receiver may supply a method. A type annotation cannot
rule out an override. Function summaries must hold for all callers,
even when one caller supplies a literal.

**`resource`** makes something that is used and then given back, such as a file or
a directory. It may fail, and it is not pure. The end of its block closes it, makes
no check and lets every failure through. **`resource_factory`** wraps a generator
into a factory that makes a resource when called, as Python's
`contextlib.contextmanager` does; calling it directly gives a factory rather than
an open resource. **`scoped_state`** changes something that
other code sees until a block or the test ends: an environment variable, an entry of
a dictionary, how warnings are treated. The lowering follows neither yet, so a call
with such a row is unknown.

**`recovers`** says that what a call gives depends on how the code before it ended,
as Go's `recover` does. The value is unknown. Neither side of a condition on it is
certain to be possible, and either may be the handler of a panic. A path that a panic
was leaving is unknown after the call.

**`skip`** ends the test without a verdict. `skip_when: true`, `false` or
`unknown` says which value of the operand with the role `condition` skips.
Without the field the call always skips. The operand is found by its role, since a
message may come first. A constant decides the skip. Anything else leaves both
paths, and the checks after the call stay live. A callable is judged by its body,
not by its presence. The row of an exception type can have `effect: skip`, which
makes a throw of that type a skip. A test is skipped only if every path skips
before it reaches a check. Every skip has a [`failure`](#failure) that says how it
leaves, and `throws` if it throws. It does not take them from the header. After a skip
with `end_function` in a helper, the test goes on.

**`protects`** makes a call the same region as a `try`. The subject runs,
`accepts` names the failure types, and an operand with the role `handler` is the
handler. It covers `contextlib.suppress`, `catch_unwind` and
`promise.catch`.

`result_type` on a row of any effect is the full name of the type that a call of
the name gives, for a function outside the tree: `s.T()` in a suite of testify gives
`testing.T`. It says nothing of the value. A table with `provided` must describe the
type on every surface of the row. The resolver uses it, so a declaration in the tree
always comes first, and an option cannot change it.

**`iterates`** says how a value that a `pure` call returns goes through the arguments:
`first`, through the first one as it is, as `enumerate` does, `shortest`, through all of
them side by side until one ends, as `zip` does, `equal`, side by side and failing if one ends
before the others, as `zip(…, strict=True)` does, or `numbers`, through the whole numbers that
they bound, as `range` does. What is not known is how the value iterates, not the call.

**`holds`** belongs to `quantifier` and says of how many elements a condition must
hold: `all` or `any`. The subject is a comprehension with the condition as its entry, or the
elements, with the function that decides as an operand `arguments`. If neither is there, only
the call is known.

`constrains` applies to the checks of the test rather than to a value: `count`,
`some`, `none` or `ended`. It covers `expect.assertions(2)`,
`expect.hasAssertions()` and Tape's `plan` and `end`.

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
| `replaces` | a source for a dotted path resolved as an import, or `{object: 0, member: 1}`, a source for each. Without `member` every member is replaced. One that does not resolve is unknown. A double without `replaces` is a value that the call gives. |
| `during` | `block`: the resource, decorated function or class. On a link of a chain that a resource gave, it is the block of that resource. `test`: until the runner restores it. `provider`: as long as the value it is called on. That is until the test ends if a fixture makes the value for each test, and otherwise the end is unknown. `until`: a link or call that ends it, such as `stop`, `undo` or `mockRestore`. `open`: until one of these happens. |
| `ends` | on the row that ends it: `this` or `all` |
| `original` | `called`, `not_called`, or `by` an operand: the double calls the original if that function does |
| `sets` | on a row that configures a double: `value`, `implementation`, `failure`, `results`: a sequence of answers, `original`: a call runs what is replaced, or `binding`: the replaced name holds the value itself, and is no double unless the value is one. The operand `result` is what is set. For `results`, the next answer and exhaustion are unknown. Control flow after the call or observation of its deferred result is uncertain, including inside a handler. |
| `once` | beside `sets`: it holds for one call. Several in a row are used in order. |
| `clears` | the calls made before it no longer count. A reset that also takes away what the double was given has `sets` as well, without an operand `result`. When combined with `ends: this`, saved references lose the configured and queued answers while the binding is restored. If the reset may not run, the count is unknown |
| `settles` | beside `sets`, or on the row that makes the double: `value` or `failure`. A call gives a promise that is already settled that way, and only an await gives the value or the failure. |

The interval is placed on the regions of the test, so it ends on every exit from
its block. An exit can also skip the statement that starts or ends it. After a
failure that a handler catches, the interval is what the skipped statements
left. At each call the binding is replaced, not replaced, or unknown. It is
unknown if the start or the end is on one path only, if a call that may raise
could have skipped one of them and a handler lets the test go on, or if code
that is not modeled received the double.

What a double does can be set later, through the variable that holds it, the
member it replaced, or the parameter a decorator passes it to. These are one
value. What is set with `once` covers one call, and the calls after it use what was set
before. A configured value wins over the original. A function that a double runs
calls the original only if it reaches it, through any binding, including one that
was read before the replacement began.

An `interaction` check reads a fresh record of the calls to a double. Each call
that the double answered contributes to that record. Passing the double to
another function leaves its history open. So can an impure call after the first
installation of a replacement, even after restoration if a reference could
survive. Neither possibility by itself establishes a dependency on that call.
A clear on that double leaves earlier calls uncertain because it can be
conditional. Calls answered afterward can still be traced.

The record describes the history as a whole. A projection such as
`call_args` can therefore trace back to earlier calls too. A link alone cannot
identify which invocation supplied a particular argument. The other operands
of an interaction check describe its arguments. A matcher that accepts
everything is a wildcard. A check that accepts any number of calls, and one
whose row says that other calls make it fail, is unknown.

An expected call with `evaluated: verified` is a check where a `verify` of its double
runs. If the double may expect it on some paths only, that check is unknown. Where a
test can end without a `verify`, the expected call leaves it unknown whether the test
checks anything.

A member of a double with `members: same` and the result of a call that the double was
told nothing about are doubles like it. Two reads of one member give the same double, as
do two calls. A member whose row says what is `set` by writing it gives, when it is read,
what a call of the double gives.

### Failure

`failure` says what a failed check, or a call with the effect `failure`, does. For a call
with the effect `skip` it says how that leaves:

| Value | Meaning | Example |
|---|---|---|
| `throw` | It unwinds. A handler that accepts the assertion failure type catches it. | most frameworks |
| `record` | The test fails and continues. | `t.Error` |
| `end_function` | The test fails and only the current function ends. | |
| `end_test` | The test ends, and deferred calls run. No handler stops it. | `t.Fatal` |
| `end_process` | The test fails and no deferred call runs. | `log.Fatal` |
| `unknown` | One of these. | |

The Go tables assume the standard `go test` runner, which makes
[`os.Exit(0)` panic](https://go.dev/src/os/proc.go). A known nonzero
status ends the process. An unresolved status leaves the transfer uncertain.

A row with `effect: failure` and `failure: throw` can mark a runtime exception
with `runtime_failure: true`, as for Go's `panic` and Python's `sys.exit`.
In production code its guard controls execution. In test code the same guard
can state a check. An explicit framework failure such as `pytest.fail` still
signals a test failure in a helper defined outside the test file.

`throws` is the full name of the type that is thrown. A table states it for all its
rows, and a row can have its own. Whether a handler catches the failure follows from
the bases of that type, and without `throws` it is unknown. `derives` in the header gives
the bases of the framework's own failure types, in the form of `failure.types`, up to
ones that the language lists. A type without an entry stays unknown. It also gives the
bases of the type of a [receiver](#effects-that-are-not-checks), up to a `provided` type
that the table binds.

An exit is one fact with a kind, the region it leaves, a certainty and a span.
Which spelling produced it is not part of the fact. Where routes join, each keeps
its own exits and the values it set, and one certain route does not make the
others certain. A loop runs at least once only over a literal that is not empty.

### New versions of a framework

`internal/frameworks/testdata/names/<framework>.yaml` holds the names that a framework
itself offers: its `version`, the `source` they are taken from, the `command` that prints
them, and the tables that cover them. A name without a row stands under `without`, with
the reason. `TestNames` compares both ways, so a new check shows up as missing, and a row
for a check that is gone does too.

To move the tables of a framework to another version:

1. Fetch the `source` of the new version and run each `command` in it. Put what it prints
   in `names`, and set `version`. If the command prints nothing sensible, the source has
   changed its layout. Correct the command first, against the old version.
2. Run `go test ./internal/frameworks -run TestNames`. For each name that is missing, read
   what it does in the source and add a row, or a reason under `without`. If no row can say
   what it does, `kind: unknown` keeps it a check. Remove the rows that are gone only if no
   supported version still has them.
3. Compare the source of the two versions at the places that the comments of the tables
   name. A check whose meaning has changed between two supported versions leaves the field
   that differs unknown, since the source of a project does not say which one it uses.
4. Add a reading of each new or changed row on real source to the tests of the tables in
   `internal/graph/checks`, with a near-identical one that has another meaning.

A decorator belongs in a table only if a call of the marked function still runs its body,
once. Otherwise it needs a reason under `without`.

## Lifecycle

A test runs in a tree of scopes: file, class, suite and function. Tables say
which declarations open a scope, register a test, run around it, supply its
inputs or supply its rows. One engine builds the scopes and assembles each test.

### Registration

| Field | Values |
|---|---|
| `registers` | `test`, `suite`, `section`, `hook`, `provider`, `rows`, `factory`, `skip`, `none` |
| `by` | `annotation`, `call`, `convention`, `base` |
| `fixed_method` | A test or cleanup registered by call on a `provided` receiver, with a body argument. The method binds at selection and writes to the receiver cannot change it. Go’s testing handles have this guarantee. A replaceable function field does not. |
| `title`, `body` | an operand source |

A row with only `by: annotation` and `registers: none` says a resolved
annotation has no effect on the test lifecycle. It leaves all other
annotations on that declaration to be considered independently. A different
binding with the same spelling does not inherit this meaning.

`by: call` needs a resolved call with a body, which may be nested in a class
body, an `init` block or an argument to a base constructor. `by: base` makes a
class a suite when a base resolves to the bound identity.

`by: convention` states a documented rule of the runner, and all parts it lists
must hold: `prefix` or `pattern` of the declaration's name, `kind`, `files` and
`parameter` type. An enclosing base is stated by the table's `bind: base`. With `kind: field` the documented name
is that of a variable or member whose value has the meaning, as with pytest's
`pytestmark`. A convention is evidence that the runner calls the
declaration. It says nothing about what the declaration means or tests.

The [Go testing table](../internal/frameworks/tables/lifecycle/go-testing.yaml)
excludes benchmarks and their sub-benchmarks. A Go example needs an expected
output comment at the end of its body. Both `// Output:` and
`// Unordered output:` qualify, even when the expected output is empty.
An example without an output comment is omitted. If code follows an apparent
output comment, thinmint can leave the example unresolved.

`escape` on a convention names a [lifecycle escape](#named-escapes) that must hold
too, and that can state the output a test must have.

Whether a test runs is `runs`, `never` or a condition. Skip marks, focus on
another test, class and suite flags, a `decided: build` branch around the
declaration and a skip in a hook all give one of these. A hook's answer holds for
every test it covers.

A convention without `prefix` and `pattern` is about a declaration with the row's own
name. `without` lists members that rule the declaration out, as `__init__` does for
a pytest class. Such a row is bound by `ambient`, and it does not make the name one
that code can use.

`title` takes places, and each one present is a name of the test. Any
other key that takes places uses the first one present, since one argument can
be passed by position or by label. An argument of a registering call that no row reads
changes nothing. That rests on the assumption that nothing chooses tests by it, which
the test records. `within` names the class around the test.
`yields` names the chain that continues from what the registering call returns.
A saved wrapper such as `const run = test.each(rows)` keeps the rows and
conditions on its chain. The later `run(title, body)` registers the test.
If the binding can change, the registration remains open. Passing the
wrapper to another call leaves its direct use intact, but the recipient
can change members such as `run.only`. Member calls then remain open.

`marks` on an annotation row says that a member of its name without a row is a mark
that only the project gives a meaning, as with pytest's `mark`. By itself it changes
nothing, and the test runs on the assumption that no installed plugin acts on it.

How marks are read is stated once for a framework, as `marks` beside the names of one of
its tables. `read_by` lists the members that read them. Any module of the project can be
loaded as a plugin, so each is searched. Such a name can be common, so the object
counts. `objects` lists the types that have these members or lead to an object that has
them. If the type is not known, the object counts where the runner calls the code, where
such code can hand it on by a call, and where it can keep it under a name that the
object is read from. If the runner's code sets a member whose name is not constant, that
can be any. `files` lists the names of the files that the runner loads as its own code,
and `hooks` how the names of the functions begin that it calls. `configured` lists the
options of the runner that select tests by marks. A mark that one of these reads leaves
unknown whether the test runs. So does any mark if a name there is not constant.

`declared` on `marks` says how a project declares a mark as its own, which needs no
assumption: `option` names the option of the runner that lists them, one to a line, in
the settings of any directory around the test. `by` is a member that code calls with
that option and a line, in one of the `files` around the test. The name ends at the first
`:` or `(`. A line that is not constant declares nothing. What the project's own code does with the mark stays as unknown as before.

A table can state once for its framework the `settings`: the files that the runner reads
its configuration from. They stand in the order in which it looks for them in one
directory, each with the `sections` that hold its options. With `needed: true` a file
without such a section does not count. The files are read as data.

`given` on `marks` applies a mark to every async test when the named `option`
equals the stated `value`. The first file that counts in the nearest directory
decides. An optional `override` names an `arguments` setting and a `flag`.
Only that setting supplies command-line arguments. A string uses whitespace
and simple quotes to separate arguments. Each string in a TOML list is one
argument. The last occurrence of the flag before `--` wins over the file
option, with its value after `=` or in the next argument. Unreadable settings,
unsupported quoting or a missing flag value leave the mark unknown.
A test that is not async gets nothing from it. If a file
further out says something else, the test records the assumption that the tests are
started at the nearest one.

On a `convention`, `files` supplies the default filename patterns. Set
`file_option` to the runner option that replaces them, such as pytest's
`python_files`. See [supported patterns](analysis.md#selected-declarations).

A `factory` returns tests. Each registering call in what it returns is a test
with its own checks. If the returned value cannot be read, the factory is one
test that `may_check`.

A link, an argument or an annotation can modify a registration: `skip`, `focus`,
`lenient`, `rows`, `tag`, or `must_fail`, which makes the whole body the subject
of an expected failure. On a `must_fail` annotation, `message_argument` names
the optional text argument that restricts the failure message. The argument must
be a single nonempty literal with that label. Rust name-value attributes use
the label `=` for their assigned value. Other supplied arguments leave
the breadth unknown. A skip or a lenient mark with a condition keeps the condition as a
value. It is unconditional only if that value is a known constant.

### Hooks

A hook has `when`: `before`, `after` or `around`, and `each`: `test` or `scope`.
Hooks run from the outermost scope inward and from the base class to the derived
one. An override replaces the base's
hook of the same name. Within a scope, `order: first` puts a row's hooks ahead
of others with the same `when` and `each`, even if registered later. For example,
a trusted table loaded with `--frameworks-file` can put a reset hook before
a setup hook. After-hooks run in reverse registration order unless the row
specifies `order: written`. Use `order: reversed` for explicit reverse cleanup.

The analyzer follows after-hooks when the test body returns or throws.
A setup failure can leave before that cleanup region begins. For example,
Jest still runs `afterEach` after a rejected `beforeEach`, but the modeled
failure path can omit its checks. A failing after-hook can also leave later
cleanup checks off the path.

When the runner leaves order unspecified, analysis follows one schedule.
If independent hooks write the same state, that choice can change whether
a check appears to run. A hook can also skip the test from its body. The
body of an `around` hook, and of a provider that also cleans up, is split where it runs
the test. `runs_at` says where: at its `yield`, as in a fixture of pytest, or where it
uses its only `parameter`, as in Go's `TestMain`. A provider
without such a place runs before the test. A delegated yield (Python
`yield from` or JavaScript and TypeScript `yield*`) can produce zero or more
values. Even if the same function also contains a plain yield, the scanner
leaves the supplied value and setup and cleanup effects unknown and reads
the consumer once.

A constructor is a before-hook when the framework makes an instance for each
test. The table states this with `instance: test` or `instance: scope`.

### Provision

| `through` | A value reaches the test by | Example |
|---|---|---|
| `field` | a member that a hook, constructor or initializer sets | initializers on class instances |
| `parameter` | a parameter, matched by `name`, `type` or `position` | pytest, Go's handle |
| `context` | the surrounding context supplies the value without filling a parameter | an explicit replacement in `unittest.mock.patch` |

The value is what a provider returns or yields, what the hook assigns, or a
`provided` value whose members have rows. If the name of the provided value has a row
of its own, as `unittest.mock.MagicMock` does, the value is what a call of that name gives. A provider can take its own inputs the
same way. A row's `searched` lists where providers are looked for: the class, the
file, or files of a given name in each directory outward. A cycle or two equal
providers is unknown. A provider with `when: before` also runs for tests that do not
ask for it. `asks` on an annotation holds the names of providers that the test needs
without a parameter for them, as pytest's `usefixtures` does. They are looked for in the
same way. If a name is not constant, the setup is unknown.

Within one test row, a parameter provider runs once even when it also runs
automatically or by annotation. Later consumers see mutations to the result
before cleanup. Rebinding a local parameter leaves the shared result alone.
When alternative branches end in a yield, the scanner joins their
values and setup effects before reading the test. A branch may end with a
bare return just after yielding. A missing handoff, repeated yields or
alternative sites requiring cleanup leave the declaration unresolved.

An output call writes a message. A comparison used to decide whether to
write has a consumer. Neither the call nor a capture fixture establishes an
assertion. A check of the captured result and the expected output of a Go
example are separate checks.

State that outlives one test is marked `shared`. This covers scope-level hooks,
static fields, module variables that are written, and providers with a wider
scope. A shared provider requested by name runs before per-test setup, even
when another provider requests it. Shared scopes have one priority, so the
scanner cannot order them by their relative lifetimes. A test can change
shared state between requests without asking for the provider itself.
A shared value keeps its origin. Changes made by other tests are never
simulated, so its content is unknown once any test or hook can change it.

### Rows

| Source | Example |
|---|---|
| `values` | literal lists passed to `test.each` |
| `product` | several sources combined, as with stacked `parametrize` marks |
| `generated` | values the framework creates for the test, as with Hypothesis |

Each readable row counts as a separate test. Its name includes the row index,
starting at zero. This applies to annotations and to loops that register
subtests. When a subtest itself starts other tests, thinmint keeps its own
rows together. For a dense typed sequence, an explicit index and the
same implicit position identify the same literal row. A loop that binds
the index includes its position in that identity. Map keys remain part
of the row even when the loop discards the key.

In a Go range over a dense array or slice, a single variable receives
the position. The row retains the item for identity. A key alone over a
map or a JavaScript `for…in` leaves the rows unknown, as does iteration
over an integer or string. A proven empty typed sequence rules out
registration before any binding. The key convention describes keyed
collections only. The scanner does not specialize values from Go channels
or iterator functions.

For a framework table supplied as a collection, thinmint reads a list or
tuple. Some runners require a list. Text, dictionaries and sets used as
tables leave the rows unknown. For example, pytest iterates characters
of a string and keys of a dictionary. Both can still be whole values
inside a list of cases.

To determine which rows a saved table registers, the resolver follows
writes and escapes across files, including direct uses of individual rows.
A call or function in a constant list can occupy a known slot without its
value being known. Once the runner passes a mutable value to a test or
fixture, thinmint does not track changes to it across tests.

The selected framework row must explain a call that receives the table.
It can read rows, parameter names or a list or tuple of display labels
through `labels`, as with pytest's `ids`. A callback's effects stay unknown.
Display labels do not establish row identity. Registration calls still
assume the project does not select tests by label.

For pytest, an absent or explicitly false `indirect` allows direct cells.
With `indirect=True` or a sequence of fixture names, a fixture can transform
the supplied value. Thinmint leaves the table unresolved as a whole,
including direct columns in a mixed table and even an empty name list.
Known column names still reserve those inputs before fixture setup. A fixture
requesting such a column gets an unknown value. A direct column also
replaces a same-named fixture requested through `autouse` or `usefixtures`.
Unrelated fixtures can still run. Unknown column names can replace even
automatic or explicitly requested fixtures, so their checks and exits stay
uncertain. For inputs matched by name, generated columns with explicit
`names` also leave provider checks and exits open. Generators that simply
label their own arguments do not imply a provider request.
Direct uses of the same shared table can also become unresolved.

The limit is 256 rows per declaration, including combinations of sources.
If a table exceeds the limit or a source cannot be read, thinmint counts
the declaration once and records that its rows are unknown. A table becoming
readable can change the count without adding any declarations.

With `reach: position`, a list row supplies positional arguments. With
`reach: value`, the first parameter receives the whole row. With
`reach: arrays`, as in Jest and Vitest `each`, the table must be a list.
The runner unpacks rows only if every row is an array. One non-array
means every row passes whole, including empty arrays and objects.
If the choice cannot be proved, the rows stay unknown.
A row binding takes precedence over a runner input even when the parameter
has the runner's type. On a `registers: rows` call, `row_arguments_only: true`
means the wrapper forwards only the row arguments to the callback. Vitest
`test.each` does this. An extra required parameter remains unresolved.
Vitest `test.for` passes the whole row and then the test context.
An unread loop or suite table does not occupy the child test's arguments.
An unread whole row still occupies the first position. When the number
of row arguments is unknown, a parameter type alone cannot establish
where a runner input goes.
A rest parameter collects arguments into a sequence. The analyzer leaves
that binding unknown. Formatting the title does not decide the arguments.

With `names`, comma-separated text trims whitespace and omits empty
names. A single name in that text takes each ordinary row whole. A list
or tuple of names keeps each name as written and unpacks a list or tuple
of values, even for one name. A row helper with explicit positional
arguments supplies those values directly.

For `generated` rows, `at` lists what the values are made from. By
`position` there must be one argument per parameter. By `names` the argument
labels identify the parameters. Generated values stay unknown without adding
extra cases. They can accompany readable rows for other parameters. If the
parameter mapping is unclear or the generator applies to a whole class,
thinmint records that the rows are unknown.

### Result

`result` says how the framework judges what the body returns: `ignored`, `truth`
(a property must return true), `failure` (a `Result`, an error or a process
status can fail the test), `settles` (a returned promise that rejects fails it)
or `unknown` (the framework judges the value but the row cannot say how).
Rows on one test that disagree give `unknown` too.
From it nothing definite follows, neither that nothing is checked nor that a
returned value passes. With any value but `ignored`, a test without a written
check can still fail.

A runner can supply a completion callback through a parameter. For example,
[Jest](https://jestjs.io/docs/asynchronous) distinguishes calling it with an
error from calling it with no arguments. The built-in rows identify the
provided value but do not settle the test from that call. The parameter name
alone cannot establish which convention applies.

Where a call only prepares an async body (`call.async: deferred`), the body of an
async test runs only if something waits for it. If no row on the test or around it
has a `result` other than `ignored`, whether the test runs is unknown.

For `call.async: eager`, a helper without an internal suspension runs at
the call. An escaping throw rejects its result. An await observes that failure
at the await site. A test or hook with `result: settles` observes a returned
rejection at its own runner boundary. Observation follows cleanup, including
a return overridden in a finally block. A result that may still reject leaves
the exits open on its own return path. Detached or conditionally observed failures
leave the test open. Helpers containing an await have uncertain effects across
the suspension. The analysis does not schedule continuations.

For a hook or test with `result: settles`, `completion_parameter` gives the zero-based
position at which a parameter can switch it to callback completion.
For example, Jest uses position 0 and Node uses position 1 after the test
context. When that parameter is present, the body still runs but its
completion stays open. The built-in rows cover tests, setup for a suite or test
and teardown for one test. A rejection from suite teardown is outside the
individual test's result. Returning a cleanup function is a separate,
unresolved effect.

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
  a check on a shared value in either one counts for that value. An ordinary
  child failure can return control to its parent. A possible process exit or
  escaping panic leaves continuation after that registration uncertain. The
  child sees only facts shared by the incoming paths, so one returning child
  path cannot establish that a particular parent path resumes.
- A branch that only fails the test, such as `if got != want { t.Fatal() }`, is
  also a check of the condition that avoids it. A process exit in production
  code does not turn the production guard into a test assertion.
- The lowering asks for a node part, a rule, an identity or a row. It has no
  switch on a surface, a framework or a name.

## Conformance pairs

Each file in [pairs](../internal/graph/conformance/pairs/) describes one
obligation, a meaning the front end must preserve. Its YAML header names a
bundled rule or a [probe](../internal/graph/conformance/probes.yaml), the
surface and the expected outcomes. The source files follow the header.
Use `target` to select a particular test.

The [patch pairs](../internal/graph/conformance/patches/) use the same
fixture format without a rule. They check which replacement answered a call
in the graph. In the [module example](../internal/graph/conformance/patches/identity-module-attribute.txt),
calling through the module uses the active replacement. A local import
captured before patching still calls the original. A patch target supplied
by unavailable settings leaves the binding unknown.

A [callback](../internal/graph/conformance/patches/patch-delegation.txt) can
invoke the original. A production summary can hide that delegation, so it
cannot establish that the replacement supplied the result.

The [pair checker](../internal/graph/conformance/pairs_test.go) requires
one verdict per case. Set `expect` to `match`, `clear` or `unknown`. The positive
and control must differ. An unknown case cannot accept a match.
If the language always settles the meaning, give the reason in
`settled` in place of the unknown case. Only a case expecting a match
can specify the witness `value`.

Use `waits` to explain why a case that expects a definite answer still returns
`unknown`. It permits only that outcome. Remove it as soon as the case meets
its expectation. A wrong definite answer or a case that cannot be evaluated
still fails.

A mapping, rule value, row field or escape is supported on a surface only if a
pair on that surface shows it.

## Named escapes

An escape is code for a construct that exists in one language and has no
counterpart in another, or for a grammar that reads valid source wrongly. It is
a function in the package of its stage, registered in `escapes.go` with a name,
its construct, the reason nothing else shares it, and its pair. A syntax escape gets
the grammar node and the ordinary reading.
It can parse a changed copy of the file with the same grammar if every byte
offset stays the same, or a part of it by itself. Parsing again is counted as work,
in bytes and parses and never in time, and the limit grows with the file. Past it
the source stays an opaque node with that reason, which is not complete.

An escape produces common nodes or a row's parts. It cannot emit a fact, read a
framework name or be called from outside its stage.

| Escape | Stage | Construct | Why no other language shares it |
|---|---|---|---|
| `rust_token_tree` | syntax | A macro's arguments and a `macro_rules!` body are unparsed tokens. | Other grammars parse macro arguments as expressions. The tokens are parsed again as an argument list with the same grammar. Tokens that do not parse are `opaque` and not `complete`. A `macro_rules!` with one arm becomes a function in the macro namespace whose parameters are passed by name. |
| `python_spread` | syntax | The star in `[*f().items]` unpacks the result of the whole expression. | The Python grammar can attach the star to the name `f` inside the call. The collection entry receives the spread and the operand keeps its own span. |
| `python_parameters` | syntax | Python's `/` and `*` parameter separators mark surrounding parameters as positional-only or keyword-only. | Other grammars attach passing modes directly to each parameter. Parameters before `/` receive `by: position` and parameters after `*` or `*args` receive `by: name`. |
| `go_build_line` | syntax | A `//go:build` line, or without one the `// +build` lines, and a file name such as `a_linux_arm64_test.go` decide whether the file is built. | No other language states this in comments and in the name of the file. All conditions together become a `decided: build` branch around the items of the file. |
| `go_new_value` | syntax | Since Go 1.26 `new` takes a value, as in `new("x")` and `new(f())`. The grammar accepts only a type there and loses the code around it. | Only Go has a built-in function whose argument is a type or a value. In a file with a parse error, `new` is spelled as a common name of the same length before each argument that cannot be a type, and the file is parsed again. `new(x)` with a name can be either. It keeps its `type` argument, and the resolver decides from what `x` is. |
| `go_example_output` | lifecycle | The comment `// Output:` that ends an `Example` function is its expected output. | No other framework bound here takes an expected value from a comment. |

Difficulty is not a reason for an escape. If a second language needs the same
construct, the escape becomes a selector, a rule or a field.

## Worked examples

See the [capability matrix](analysis.md#supported-surfaces) for rule coverage by surface.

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
- `#[should_panic(expected = "x")]` and `#[should_panic = "x"]` both check
  the whole body with `use: must_fail` and restrict the panic message to
  one containing `x`.
- `let Some(x) = f() else { panic!() };` is a `branch` with a pattern. `x` is
  bound after it.

**JavaScript, TypeScript and TSX**

- `await expect(p).rejects.toThrow(E)` settles the subject to a failure. Without
  `await` or a returned promise, the check is in a detached region.
- `const { getByText: q } = render(<App a={1} />)` is a `record` pattern over a
  call. The JSX element is a value that depends on `1`.
- `test.each([[1, 2]])('a', (a, b) => {})` supplies rows by position.
