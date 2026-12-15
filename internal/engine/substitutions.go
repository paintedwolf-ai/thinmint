package engine

import (
	"fmt"
	"maps"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

// Replay a single strategy across the entire bucket. An argument strategy
// must use the same formal position in every invocation.
func familyReplacement(tests []*graph.Test, mode string) (answer, bool) {
	if len(tests) < 2 || len(tests) > 91 {
		return answer{}, false
	}
	switch mode {
	case "tied_arguments", "fixed_branch", "toggle_boundary":
		return competingBehavior(tests, mode)
	}
	ds := make([]domain, 0, len(tests))
	var first *graph.Operation
	for _, t := range tests {
		d, ok := requirements(t)
		if !ok || d.subject != producer(t) || !isolated(t) {
			return answer{}, false
		}
		op := d.subject.Origin
		if !op.Production {
			return answer{}, false
		}
		if first == nil {
			first = op
		}
		if op.Target != first.Target || len(op.Arguments) != len(first.Arguments) {
			return answer{}, false
		}
		ds = append(ds, d)
	}
	switch mode {
	case "constant":
		return commonAnswer(ds)
	case "argument":
		for i := range first.Arguments {
			valid := true
			for _, d := range ds {
				x, ok := literal(d.subject.Origin.Arguments[i])
				if !ok || d.replay(x) != query.True {
					valid = false
					break
				}
			}
			if valid {
				return answer{"argument", fmt.Sprintf("return argument %d", i+1)}, true
			}
		}
	case "success", "empty":
		x, ok := replacement(tests[0], ds[0].subject, mode)
		if !ok {
			return answer{}, false
		}
		for _, d := range ds[1:] {
			if (mode == "success" && !d.booleanResult()) || d.replay(x) != query.True {
				return answer{}, false
			}
		}
		return x, true
	}
	return answer{}, false
}

func omitWrite(t *graph.Test, op *graph.Operation) (answer, bool) {
	if !jointPath(t) || op.Unknown || len(op.Effects) != 1 || len(op.Results) != 1 || len(t.Operations) != 1 {
		return answer{}, false
	}
	effect := op.Effects[0]
	if effect.Kind != "write" || effect.Escapes || effect.Subject == nil || op.Summary == nil || !op.Summary.Complete {
		return answer{}, false
	}
	x, ok := literal(op.Returned)
	if !ok {
		return answer{}, false
	}
	d, ok := requirements(t)
	if !ok || d.subject != op.Results[0] || d.replay(x) != query.True {
		return answer{}, false
	}
	return answer{"omitted write", fmt.Sprintf("omit write at line %d and return %s %q", effect.Line, x.Kind, x.Raw)}, true
}

// A fresh error carrying only the searched message is a counterexample
// to checking a structured cause. All observations must be either direct
// presence checks or constraints on a recognized message projection.
func messageDomain(t *graph.Test, v *graph.Value) (domain, bool) {
	if !jointPath(t) || len(t.Checks) > 256 {
		return domain{}, false
	}
	present := false
	d := domain{kind: "text"}
	for _, c := range t.Checks {
		if len(c.Operands) == 1 && c.Operands[0] == v && c.Kind == "present" {
			present = true
			continue
		}
		subject, p, ok := lower(c)
		if !ok || subject == nil || subject.Unknown || !graph.MessageOf(subject, v) {
			return domain{}, false
		}
		d.checks = append(d.checks, p)
	}
	if !present || len(d.checks) == 0 {
		return domain{}, false
	}
	return d, true
}

func preserveMessage(t *graph.Test, v *graph.Value) (answer, bool) {
	d, ok := messageDomain(t, v)
	if !ok {
		return answer{}, false
	}
	x, ok := commonAnswer([]domain{d})
	if !ok {
		return answer{}, false
	}
	return answer{"replacement error message", x.Raw}, true
}

// Rows must all observe the same rejection site, including rows with
// different checks. Discarding an unsupported row could invent a witness.
func commonMessage(rows []*graph.Test) (answer, bool) {
	if len(rows) < 2 {
		return answer{}, false
	}
	var domains []domain
	var site graph.Span
	var first map[answer]bool
	varied := false
	for _, row := range rows {
		if row.Skipped || row.Span != rows[0].Span {
			return answer{}, false
		}
		var v *graph.Value
		for _, c := range row.Checks {
			if c.Kind == "present" && len(c.Operands) == 1 {
				v = c.Operands[0]
				break
			}
		}
		if v == nil || v.Origin == nil {
			return answer{}, false
		}
		if len(domains) == 0 {
			site = v.Origin.Span
		}
		if v.Origin.Span != site {
			return answer{}, false
		}
		d, ok := messageDomain(row, v)
		if !ok {
			return answer{}, false
		}
		fragments := map[answer]bool{}
		for _, p := range d.checks {
			if p.op == "contains" && p.want.Kind == "text" {
				fragments[p.want] = true
			}
		}
		if len(fragments) == 0 {
			return answer{}, false
		}
		if first == nil {
			first = fragments
		} else if !maps.Equal(first, fragments) {
			varied = true
		}
		domains = append(domains, d)
	}
	if !varied {
		return answer{}, false
	}
	x, ok := commonAnswer(domains)
	if !ok {
		return answer{}, false
	}
	return answer{"shared error message", x.Raw}, true
}

// A local comparison of two missing lookups survives unless a separate
// assertion reads either binding. Do not infer a runtime path to absence.
func (a *arena) bothMissing(t *graph.Test, c *graph.Check) bool {
	if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0] == c.Operands[1] || len(c.Controls) > 0 {
		return false
	}
	for _, operand := range c.Operands {
		if !graph.NullableLookup(operand) {
			return false
		}
		for _, other := range t.Checks {
			if other == c {
				continue
			}
			if other.Kind == "condition" {
				return false
			}
			for _, arg := range other.Operands {
				// A separate observation of the same lookup may already
				// require a real object, even across repeated evaluations.
				if graph.NullableLookup(arg) && arg.Name == operand.Name {
					x, _ := arg.Args[0].StringValue()
					y, _ := operand.Args[0].StringValue()
					if x == y {
						return false
					}
				}
				if a.depends(arg, operand) != query.False {
					return false
				}
			}
			for _, arg := range other.Controls {
				if a.depends(arg, operand) != query.False {
					return false
				}
			}
		}
	}
	return true
}
