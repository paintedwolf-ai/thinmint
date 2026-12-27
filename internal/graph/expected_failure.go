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

// IsRootFailure identifies a check accepting the broad failure category.
// Separate observations can still constrain the caught value.
func (c *Check) IsRootFailure() bool {
	return c != nil && c.Kind == "throws" && (c.Variant == "root_failure" || c.Variant == "any")
}

// OperationCompatibleFailure reports whether op can satisfy the expected-failure
// contract c. Returns (false, false) when typed compatibility is unresolved.
func OperationCompatibleFailure(op *Operation, c *Check) (compatible, known bool) {
	if op == nil || c == nil || c.Kind != "throws" {
		return false, true
	}
	if op.Total || op.Setup {
		return false, true
	}
	if c.IsRootFailure() {
		return true, true
	}
	if c.Variant == "warning" {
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

// ExitPrecedes reports whether ex precedes c in c's region or an enclosing
// active region (requiring ex.Unconditional for enclosing regions and stopping
// at handler/cleanup boundaries). An exit that a path caught precedes each later
// check in a block that it left, also if a function raised it that the block calls.
func (t *Test) ExitPrecedes(ex *Exit, c *Check) bool {
	if t == nil || ex == nil || ex.Region == nil || c == nil {
		return false
	}
	ord, hasOrd := t.checkOrder[c]
	if !hasOrd || ex.Order >= ord {
		return false
	}
	if ex.GoesOn != nil {
		return t.leavesBehind(ex, c)
	}
	if slices.Contains(ex.Region.Checks, c) {
		return true
	}
	return ex.Unconditional && t.RegionEncloses(ex.Region, c)
}

// leavesBehind says that a caught exit left a block that c is in, without
// crossing cleanup or handler boundaries where execution still runs.
func (t *Test) leavesBehind(ex *Exit, c *Check) bool {
	at := slices.IndexFunc(t.Regions, func(r *Region) bool { return slices.Contains(r.Checks, c) })
	if at < 0 {
		return false
	}
	for block := t.Regions[at]; block != nil && block != ex.GoesOn; block = block.Parent {
		for from := ex.Region; from != nil && from != ex.GoesOn; from = from.Parent {
			if from == block {
				return true
			}
		}
		if block.Kind == "cleanup" || block.Kind == "handler" {
			break
		}
	}
	return false
}

// ExitWithinCheck reports whether ex's span or an enclosing helper region's
// call-site span is lexically contained within c's source span. This is a
// source-span relation and does not by itself prove that ex and c belong to the
// same dynamic invocation.
func ExitWithinCheck(ex *Exit, c *Check) bool {
	if ex == nil || c == nil || c.Span.Path == "" {
		return false
	}
	within := func(s Span) bool {
		return s.Path == c.Span.Path && c.Span.Start <= s.Start && s.End <= c.Span.End
	}
	if within(ex.Span) {
		return true
	}
	for r := ex.Region; r != nil; r = r.Parent {
		if r.Kind == "helper" && within(r.Span) {
			return true
		}
	}
	return false
}
