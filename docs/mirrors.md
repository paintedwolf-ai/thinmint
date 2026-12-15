# Comparing implementation and expectation

## Repeated calculation

Suppose a production function returns `n*3+1`. A test sets `x=2`, calls
`calc(x)` and compares the answer to `x*3+1`. Both calculations may encode
the same mistake. T606 identifies that shared calculation. An expectation
of `7` or `2+5` produces no match, even though both happen to agree here.

The rule uses the predicate `oracle.mirrors(result, reference)` in either
operand order. It asks for a production call, an ordered expression match
and a dependence of the returned expression on a bound argument. The
`returned_expression(Operation, Value)` relation compares the scalar return
tree with the reference after binding arguments and local assignments.
`Operation.returned` points to the expression in the implementation.

Go, Python, JavaScript, TypeScript, TSX and Rust share this relation.
The comparison requires a pure, total, straight-line summary and a single
result. It supports literal scalar leaves and the modeled operators
`+`, `-`, `*`, `==` and `!=`, up to 16 levels and 256 visits. It preserves
operand order. It cannot determine whether two authors independently
chose the formula or whether a different assertion protects the behavior.
The finding concerns one comparison.

## Configured responses

T602 requires every modeled check to compare a stub call with its own
configured scalar response. A separate interaction check defeats this
claim. `Operation.configuration` connects the invocation to the setup.
`mock_setup` identifies that setup and `configured_value` compares its
response to the expected operand. Calling `stub("blue")` and expecting
`"blue"` offers no such evidence if the configured response is `"red"`.

Supported forms include Python `stub.return_value = value` and
`Mock(return_value=value)` or `MagicMock(return_value=value)`, and direct
JavaScript, TypeScript and TSX `mockReturnValue` and `mockResolvedValue`
setups including `vi.fn()` and `jest.fn()` chains. Promise responses require
an explicit awaited observation. Direct local aliases share configuration.
Rebinding, divergent branch setups, writes and opaque calls can invalidate
the link.

These adapters model the named APIs under their ordinary framework
semantics. They cannot verify runtime monkey-patching, side effects hidden
in an external fixture or custom classes with the same APIs. Nested receiver
paths, queued responses, Go mock generators and Rust mocking macros have
no configured-response adapter.
