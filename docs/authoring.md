# Authoring Rules & Packs

This guide walks through writing, testing, and packaging new `thinmint` rules in YAML without changing Go code.

## 1. Inspect the Facts on a Test

Use `thinmint facts` to see the entities and primitive facts extracted for a test:

```bash
thinmint facts path/to/test_file.py::test_example
```

Compare a positive test and its near-identical control with `--diff`:

```bash
thinmint facts --diff path/to/test_file.py::test_weak path/to/test_file.py::test_strong
```

## 2. Browse the Vocabulary by Question

```bash
thinmint rules reference --by question
```

## 3. Write a Rule with Inline Examples

Every rule declares its `scope`, `about`, `severity`, `witness`, `select` expression, and inline `examples` (positive `match` and negative `clear` controls):

```yaml
schema: thinmint.rules/v1
rules:
  - id: MY_RULE
    title: Checks on result admit the empty value
    scope: test
    about: result
    severity: medium
    risk: All modeled checks still pass for an empty value.
    advice: Check the concrete returned value.
    witness: typed_value
    select:
      as: obs
      from: test.observations
      where:
        all:
          - { fact: [closed_checks, test] }
          - { fact: [isolated_result, obs] }
          - { fact: [admits, obs, empty] }
    examples:
      - name: present_only
        surface: py
        expect: match
        files:
          test_ex.py: |
            def test_present():
                res = compute(1)
                assert res is not None
      - name: exact_check
        surface: py
        expect: clear
        files:
          test_ex.py: |
            def test_exact():
                res = compute(1)
                assert res == "ok"
```

## 4. Test and Debug Your Rule

Run inline examples in memory (without writing anything to disk or executing scanned code):

```bash
thinmint rules test path/to/rules.yaml
```

If a rule unexpectedly misses a test, trace every candidate binding with `explain --rule`:

```bash
thinmint explain --rules-file path/to/rules.yaml --rule MY_RULE path/to/test_file.py::test_example
```

## 5. Package as a Rule Pack & Vocabulary Versioning

Group project rules in a directory with a `pack.yaml` manifest declaring the required vocabulary version (`thinmint.vocab/v1`):

```yaml
schema: thinmint.pack/v1
name: my-project-rules
vocabulary: thinmint.vocab/v1
modules:
  - detectors.yaml
```

Packs are loaded only when explicitly passed by the operator (`--rules-file`), never auto-loaded from a scanned checkout.

### Vocabulary Versioning Policy

- The published rule vocabulary (fact names, entity fields, operators, scopes, and candidate kinds) is versioned as `thinmint.vocab/v1`.
- Removing or incompatibly changing a published fact or operator increments the vocabulary version; packs declaring an older version fail fast with both versions named.
- Engine internals, Go APIs, and adapter internals carry no stability promise and follow greenfield rules.
