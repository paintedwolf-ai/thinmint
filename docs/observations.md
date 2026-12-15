# Independent outputs

A test can verify a parsed document and check another serialization only by searching for a field name. For example, this test would accept a CSV file consisting solely of the word `total`.

```python
def test_export():
    rows = invoices()
    assert parse(as_json(rows)) == rows
    assert "total" in as_csv(rows)
```

An independent assertion about the first output cannot establish the amount, row association or even the existence of a CSV record. Parsing the second output and checking those relationships would defeat the fragment witness.

## Querying the graph

Use `test.observations` in a test selector. Each `Observation` has a `result` value, the `checks` directly observing that value as their first operand, and the `others` from the same test. Bindings retain identity across aliases. Equivalent supported conversions share a group within one effect epoch. Separate invocations stay separate even when their source text is identical.

```yaml
from: test.observations
as: group
where:
  all:
  - call: [observation.fragments, group]
  - call: [observation.separate_output, group]
  - fact: [isolated_result, group]
  - fact: [accepts_observation, group, membership]
```

This selector illustrates composition. The [bundled rules](../rules/observations.yaml) add exclusions for tracked content, error projections and results handled by whole-test fragment analysis. [Named predicates](../predicates/observations.yaml) work identically in JSON.

`isolated_result` checks for a joint execution path and rejects known or ambiguous indirect constraints, including a result used on the expected side or through a parser. An earlier check cannot read the result of a later invocation. Independent checks retain their original answers. The partition is bounded to 256 checks per declaration. Graph identity and effect tracking do not resolve every alias or implicit dependency.

`accepts_observation` replays all direct checks after testing isolation. It supports the scalar strategies in [static replacements](substitutions.md) plus these two strategies.

- **Membership** constructs a text candidate satisfying literal inclusions and exclusions. For an untyped call it also requires a sequence of elements satisfying those checks. The report shows both alternatives. Standard substring or sequence semantics are assumed. Neither example promises a valid serialization. T670 requires a separate operation observed by a non-search check. A field of an aggregate or an unresolved method on an object is insufficient.
- **Zero size** requires both zero and one to satisfy the modeled bounds. T671 excludes direct literals and requires ordering checks. A lower bound requiring a positive size or a check of an element defeats the substitution. The claim concerns size and leaves the purpose of the bound to the reviewer.

Go and Python use standard `len(value)`, Rust uses a direct or bound receiver's `.len()`, and JavaScript, TypeScript and TSX use `.length`. Go byte and rune conversions retain the original input for dependency checks. User-defined size operations, hidden mutations, separate evaluations and unknown callbacks can limit the analysis. These are advisory findings scoped to specific outputs.
