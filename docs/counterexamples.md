# Combining counterexamples

A formatter can include both required fields while swapping their order or printing them twice.

```python
def test_convert():
    result = convert()
    assert "start" in result
    assert "finish" in result
```

This selector requires both alternatives to pass the checks on the **same result**. Adding an exact comparison to the expected output defeats both alternatives.

```yaml
schema: thinmint.rules/v1
rules:
- id: PartialText
  title: Reversed and repeated fragments pass
  scope: test
  severity: low
  observation: true
  select:
    from: test.observations
    as: group
    where:
      all:
      - fact: [accepts_observation, group, reversed]
      - fact: [accepts_observation, group, duplicate]
  witness: typed_value
  risk: Reordering and repetition may go undetected.
  advice: Check the order and number of fields if the contract requires them.
```

Save the rule as YAML or the equivalent JSON and use `thinmint scan --all --rules-file file.yaml`. The adapters supply operations and checks. The shared engine builds candidates and replays constraints. The rule chooses which results and strategies warrant review. A strategy that cannot construct or verify a candidate is inconclusive.

Use `test.arguments` for supplied values and `test.results` for outputs. These selectors enumerate distinct bindings in operation order. [Sequence](sequence.md) substitutions use the same query language. Each fact has a typed strategy list in the [catalog](substitutions.md).

## Text

- T689 tries the unchanged literal argument of a unary call against prefix or suffix checks. Supported forms include Go strings.HasPrefix and HasSuffix, Python startswith and endswith, JavaScript startsWith and endsWith, and Rust starts_with and ends_with.
- T690 joins required fragments with newlines, then tries reversing their order and repeating the sequence. Both substitutions must satisfy the constraints, including exclusions. For untyped membership thinmint additionally checks sequence interpretations. Order and multiplicity may be immaterial to the contract.
- Individual text candidates are limited to 4096 bytes.
- T691 identifies a regex literal passed as the diagnostic argument of a JavaScript-style truth assertion. For example, `assert.ok(body, /success/)` accepts any truthy body. thinmint examines the argument roles without executing the regex.
