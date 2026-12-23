package graph

import "slices"

// ValueDependsOn reports whether v transitively depends on target via Deps or Args.
func ValueDependsOn(v, target *Value) bool {
	if v == nil || target == nil {
		return false
	}
	seen := map[*Value]bool{v: true}
	queue := []*Value{v}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == target {
			return true
		}
		for _, next := range cur.Deps {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
		for _, next := range cur.Args {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// IsBroadFailure derives whether c is a root expected-failure check whose
// caught failure value is not inspected by any other reachable non-inert check.
func (t *Test) IsBroadFailure(c *Check) bool {
	if t == nil || c == nil || c.Kind != "throws" || (c.Variant != "root_failure" && c.Variant != "any") {
		return false
	}
	if c.Caught == nil {
		return true
	}
	for _, other := range t.Checks {
		if other == c || t.IsIdle(other) || other.Kind == "inert" {
			continue
		}
		for _, op := range other.Operands {
			if ValueDependsOn(op, c.Caught) {
				return false
			}
		}
	}
	return true
}

// OperationCompatibleFailure reports whether op can satisfy the expected-failure
// contract c. Returns (false, false) when typed compatibility is unresolved.
func OperationCompatibleFailure(op *Operation, c *Check) (compatible, known bool) {
	if op == nil || c == nil || c.Kind != "throws" {
		return false, true
	}
	if op.Total || op.MockSetup {
		return false, true
	}
	switch c.Variant {
	case "root_failure", "any":
		return true, true
	case "warning":
		return false, false
	}
	if len(c.ExpectedFailures) == 0 {
		return false, false
	}
	for _, ft := range op.FailureTypes {
		if slices.Contains(c.ExpectedFailures, ft) {
			return true, true
		}
	}
	return false, false
}

// CompetingFailure derives a second failure site strictly inside c's own
// expected_failure Region from r.Operations and resolved callee FailureExits,
// matching the YAML check.competing_failure predicate without storing detector
// conclusions on Check.
func (t *Test) CompetingFailure(c *Check) (*Span, string) {
	if t == nil || c == nil || c.Kind != "throws" {
		return nil, ""
	}
	for _, r := range t.Regions {
		if r.Kind != "expected_failure" || !slices.Contains(r.Checks, c) {
			continue
		}
		var mayFail []*Operation
		for _, op := range r.Operations {
			if ok, known := OperationCompatibleFailure(op, c); known && ok {
				mayFail = append(mayFail, op)
			}
		}
		if len(mayFail) >= 1 && len(mayFail[0].FailureExits) >= 2 {
			sp := mayFail[0].FailureExits[1]
			return &sp, mayFail[0].Name + " second failure exit"
		}
		if len(mayFail) >= 2 {
			sp := mayFail[0].Span
			return &sp, mayFail[0].Name
		}
	}
	return nil, ""
}
