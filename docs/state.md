# Record state replay

The shared `accepts_state(test, record, mode)` fact starts from an explicit, flat record passed as the first argument of a single call. The remaining arguments must be literal scalars. Thin substitutes a concrete record and replays the jointly executed field checks, including aliases. The witness is JSON and uses the input's keys and scalar types. The representation assumes ordinary record access. It makes no claim about runtime constructibility, validation or hidden state.

For example, consider this test of an update.

```javascript
const result = update({ count: 1, enabled: true }, 4)
expect(result.count).toBe(4)
```

The `discard_previous` strategy keeps the changed count and resets the unchecked flag to false. Checking that the flag remains true defeats this witness. If the sole assertion required only a positive count, `unchanged` would instead demonstrate that the entire original record passes.

- T685 replays the prior fields. Some operations are intentionally idempotent.
- T686 requires an observable change and at least one populated, unobserved field whose value can be reset to zero, false or empty text. A deliberate projection may omit such fields by design.

[The rules](../rules/state.yaml) select from `test.arguments` and use [the shared predicate](../predicates/state.yaml). Both strategies also support an in-place update when a complete [summary](summaries.md) identifies one unconditional member write to the record. The stored scalar must differ from the original. The replay checks the actual write before testing the alternative and holds an independently checked literal return fixed.

Supported shapes are explicit Go map or anonymous struct literals, Python dictionaries, JavaScript, TypeScript and TSX objects and Rust struct expressions. Only direct named fields or supported string indices can be checked. Named Go types, getters, nested records, computed keys, spreads, additional calls and writes outside the summary can prevent analysis. A returned-record substitution concerns the checked result alone, even if the callee body is unavailable. In-place replay requires a resolvable write and is most applicable to JavaScript object arguments. Analysis is bounded to 64 fields and 64 checks.
