# Combining counterexamples

What if a converter simply returns its input? What if it drops everything after the first line? This test accepts both answers.

```python
def test_convert():
    result = convert("first\nsecond")
    assert result.startswith("first")
```

The following custom rule asks both questions about the **same result**. Each candidate independently has to satisfy the modeled checks. Adding `assert "second" in result` defeats the first-line candidate and prevents this rule from matching. The unchanged input still passes.

```yaml
schema: thin.rules/v1
rules:
- id: PartialText
  title: Both unchanged input and the first line pass
  scope: test
  severity: low
  observation: true
  select:
    from: test.results
    as: result
    where:
      all:
      - fact: [accepts_text, test, result, identity]
      - fact: [accepts_text, test, result, first_only]
  witness: typed_value
  risk: The test permits both answers under standard text semantics.
  advice: Check a transformation on the second line.
```

Save the rule as YAML or the equivalent JSON and use `thin scan --all --rules-file file.yaml`. The adapters supply operations and checks. The shared engine builds candidates and replays constraints. The rule chooses which results and strategies warrant review. A strategy that cannot construct or verify a candidate is inconclusive.

Use `test.arguments` for supplied values and `test.results` for outputs. These selectors enumerate distinct bindings in operation order. [Sequence](sequence.md), [record](state.md) and [outcome](failure.md) substitutions use the same query language. Each fact has a typed strategy list in the [catalog](substitutions.md).

## Text

- T689 tries the unchanged literal argument of a unary call against prefix or suffix checks. Supported forms include Go strings.HasPrefix and HasSuffix, Python startswith and endswith, JavaScript startsWith and endsWith, and Rust starts_with and ends_with.
- T690 joins required fragments with newlines, then tries reversing their order and repeating the sequence. Both substitutions must satisfy the constraints, including exclusions. For untyped membership Thin additionally checks sequence interpretations. Order and multiplicity may be immaterial to the contract.
- Custom rules can also try empty text or the first line of a supplied multiline literal. First-line replay requires nonempty text before and after the first newline. Individual text candidates are limited to 4096 bytes.
- T691 identifies a regex literal passed as the diagnostic argument of a JavaScript-style truth assertion. For example, `assert.ok(body, /success/)` accepts any truthy body. Thin examines the argument roles without executing the regex.

## Targeted contract audit

Run `thin scan --all --rules-file /path/to/thin/examples/contract-audit` from the repository under review. This loads only [three optional rules](../examples/contract-audit) alongside the bundled predicates. A separate run without `--rules-file` uses the ordinary catalog. Use the audit when your contract requires a specific [failure or payload](failure.md) or guarantees nonempty results. In exploratory reviews these rules frequently matched intentional rejection checks and loops with independent controls.

## Final loop

T692 asks whether an empty result would skip equality checks on the elements of a final loop. It holds earlier setup fixed, even when parts of it are opaque. The producer must directly precede the top-level loop apart from supported success checks on sibling results. Writes can invalidate this reasoning. The rule covers dynamic iteration with earlier checks and declared Go slice results. It describes a bypass of the loop checks alone. Earlier checks can still fail, and an empty result may be valid.
