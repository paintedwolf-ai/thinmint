# Substituting a different outcome

A rejection test can catch a completely different failure. A lookup test can receive the wrong object and still see a non-null result. The [outcome predicates](../predicates/failure.yaml) replay these substitutions against direct status checks.

For example, a range check might throw because its dependencies were never initialized. The following assertion accepts that error.

```js
expect(() => atIndex(-1)).toThrow()
```

Checking a specific range error defeats the unrestricted exception witness. Some contracts intentionally promise only rejection. Both [observations](../examples/contract-audit/failure.yaml) are low priority and require the [optional bundle](counterexamples.md#targeted-contract-audit).

## Scope

Use `accepts_outcome(test, value, wrong_failure)` for T687 and `accepts_outcome(test, value, unrelated)` for T688. The value is drawn from `test.subjects`. A callback matcher observes the exceptional exit at the callback span. A return status uses its original result binding. All checks must execute together. An earlier null check on a separate call can establish successful setup. An earlier successful control on the same resolved target or identical unresolved callee suppresses the wrong-failure observation. Other direct outcomes of the same kind can remain fixed if independent of the substituted result.

Constraints on a message, payload, cause, or later state prevent these witnesses. [Error text replay](substitutions.md) addresses the narrower case where a different failure carries the checked message. The replay limit is 64 checks per test.

| Adapter | Wrong failure | Unrelated result |
| --- | --- | --- |
| Go | Declared `error` results tested for non-nil, Testify Error and Errorf, bare Panics | A pointer to a zero value, or another non-nil value in an unresolved multiple-return slot if the type allows one |
| Python | One call in a bare Exception or BaseException context using pytest.raises or self.assertRaises | A fresh object for a direct non-None check |
| JavaScript, TypeScript and TSX | Unrestricted throw matchers and a narrow explicit try/catch form | A defined result may be null. A non-null check permits a different object |
| Rust | An Err payload for is_err or negated is_ok | Another Some payload for is_some |

The supported explicit catch form declares one empty local, calls a single function on simple literals inside the try block, assigns the caught exception to the local, then asserts its truthiness. A second statement, another catch binding, a finally clause or a test of the exception type can change the outcome.

Go uses the selected result position of the resolved declaration. An unresolved slot establishes only a non-nil check. Thin never infers an error from a variable name. The Rust and unresolved-slot examples are conditional on a second valid inhabitant. The analysis assumes standard framework and built-in type semantics. It cannot establish which failures actually occur or which values the full application contract permits.
