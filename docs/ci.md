# CI Integration

`thinmint` is a read-only static analyzer. It never executes scanned code, modifies a checkout, or uploads results.

## Exit Codes

| Exit code | Meaning |
|---|---|
| `0` | Scan completed cleanly (or findings exist without `--gate`). |
| `1` | `--gate` was requested and at least one unacknowledged `cannot_fail` finding is present (in `--changed` mode, only new findings fail the gate). |
| `2` | Invalid arguments, unreadable rules/acknowledgements, or fatal I/O error. |

`admits` findings and unresolved tests never fail `--gate`.

## Acknowledgements

Operators can suppress intended tests by passing an explicit file with `--acknowledged PATH`. `thinmint` never auto-loads acknowledgements from a scanned checkout.

```yaml
schema: thinmint.ack/v1
acknowledged:
  - id: "<stable-finding-id>"
    reason: "Intentional smoke test covering process startup."
```

## SARIF & Markdown Output

- `--format sarif` emits SARIF 2.1.0 with `level: "error"` for findings failing `--gate`, `level: "warning"` for `cannot_fail`, and `level: "note"` for `admits`, keyed by stable `partialFingerprints["thinmint/v1"]`.
- `--format markdown` emits a compact summary table suitable for pull request reviews.

## Example GitHub Actions Step

```yaml
- name: Review changed tests
  run: thinmint scan --changed origin/main --gate --format markdown .
```
