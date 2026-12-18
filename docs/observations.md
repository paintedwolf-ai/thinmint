# Independent outputs

A test can verify a parsed document and check another serialization only by searching for a field name. A CSV file containing only the word “total” could pass a fragment check even when the test verifies a complete JSON round trip. Parsing the CSV and checking the amount against the right row would rule out that replacement.

## Querying the graph

[Observation groups](../internal/engine/observations.go) partition checks by the value of their first operand. Aliases share a binding. Equivalent conversions can share one until a possible effect intervenes. Separate calls stay separate even when spelled identically.

The [rules](../rules/observations.yaml) combine [named predicates](../predicates/observations.yaml) with isolation and replay. They distinguish a weakly checked output from a test that checks only fragments throughout.

`isolated_result` checks for a joint execution path and rejects known or ambiguous indirect constraints, including a result used on the expected side or through a parser. An earlier check cannot read the result of a later invocation. Independent checks retain their original answers. The partition is bounded to 256 checks per declaration. Graph identity and effect tracking do not resolve every alias or implicit dependency.

`accepts_observation` replays all direct checks after testing isolation. It supports the scalar strategies in [static replacements](substitutions.md) as well as [text replacements](counterexamples.md) and the following strategies.

- **Membership** constructs a text candidate satisfying literal inclusions and exclusions. For an untyped call it also requires a sequence of elements satisfying those checks. The report shows both alternatives. Standard substring or sequence semantics are assumed. Neither example promises a valid serialization. T670 requires a separate operation observed by a non-search check. A field of an aggregate or an unresolved method on an object is insufficient.
- **Zero size** requires both zero and one to satisfy the modeled bounds. T671 excludes direct literals and requires ordering checks. A lower bound requiring a positive size or a check of an element defeats the substitution. The claim concerns size and leaves the purpose of the bound to the reviewer.

Go and Python use standard `len(value)`, Rust uses a direct or bound receiver's `.len()`, and JavaScript, TypeScript and TSX use `.length`. Go byte and rune conversions retain the original input for dependency checks. User-defined size operations, hidden mutations, separate evaluations and unknown callbacks can limit the analysis. These are advisory findings scoped to specific outputs.
