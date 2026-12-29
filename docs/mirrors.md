# Comparing implementation and expectation

## Repeated calculation

The `returned_expression(Operation, Value)` relation compares the scalar
return tree with the reference after binding arguments and local assignments.
`Operation.returned` points to the expression in the implementation.

Go and Python share this relation.
The comparison requires a pure, total, straight-line summary and a single
result. It supports literal scalar leaves and the modeled operators
`+`, `-`, `*`, `==` and `!=`, up to 16 levels and 256 visits. It preserves
operand order. It cannot determine whether two authors independently
chose the formula or whether a different assertion protects the behavior.
The finding concerns one comparison.
