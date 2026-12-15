package engine

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

// A complete transfer binds the same definition to a concrete input vector.
// The original result must satisfy every check before testing a replacement.
type invocation struct {
	d      domain
	op     *graph.Operation
	args   []answer
	result *graph.Value
}

func competingBehavior(tests []*graph.Test, mode string) (answer, bool) {
	var rows []invocation
	for _, t := range tests {
		d, ok := requirements(t)
		if !ok || !jointPath(t) || len(t.Operations) != 1 {
			return answer{}, false
		}
		for _, check := range t.Checks {
			for _, operand := range check.Operands {
				if operand.Kind == "number" {
					if _, ok := scalarInput(operand); !ok {
						return answer{}, false
					}
				}
			}
		}
		op := t.Operations[0]
		s := op.Summary
		if op.Unknown || !op.Production || op.Target == "" || d.subject.Origin != op ||
			s == nil || !s.Complete || len(s.Outputs) != 1 || !s.Outputs[0].Complete ||
			s.Outputs[0].Result != d.subject || len(s.Effects)+len(s.Checks) != 0 {
			return answer{}, false
		}
		if len(rows) > 0 && (op.Target != rows[0].op.Target || len(op.Arguments) != len(rows[0].args)) {
			return answer{}, false
		}
		row := invocation{d: d, op: op, result: op.Returned}
		for _, v := range op.Arguments {
			x, ok := scalarInput(v)
			if !ok {
				return answer{}, false
			}
			row.args = append(row.args, x)
		}
		if len(s.Guards) > 0 {
			deps := d.subject.Deps
			if len(s.Guards) != 1 || len(deps) != len(op.Arguments)+1 {
				return answer{}, false
			}
			row.result = deps[len(deps)-1]
			if row.result.Kind != "choice" || len(row.result.Args) != 3 || row.result.Args[0] != s.Guards[0] {
				return answer{}, false
			}
		}
		actual, ok := evaluateReturn(row.result)
		if !ok || d.replay(actual) != query.True {
			return answer{}, false
		}
		rows = append(rows, row)
	}
	switch mode {
	case "tied_arguments":
		return tiedArguments(rows)
	case "fixed_branch":
		return fixedBranch(rows)
	case "toggle_boundary":
		return toggleBoundary(rows)
	}
	return answer{}, false
}

// Limit numeric replay to canonical decimals that are exact on all adapters.
func scalarInput(v *graph.Value) (answer, bool) {
	x, ok := literal(v)
	if ok && x.Kind == "number" {
		ok = v.Raw == x.Raw && x.int() <= 1<<53-1 && x.int() >= -(1<<53-1)
	}
	return x, ok
}

func evaluateReturn(v *graph.Value) (answer, bool) {
	if v == nil || v.Unknown {
		return answer{}, false
	}
	if v.Kind == "choice" && len(v.Args) == 3 {
		guard, ok := comparison(v.Args[0])
		if !ok || guard.Kind != "bool" {
			return answer{}, false
		}
		if guard.Raw == "true" {
			return scalarInput(v.Args[1])
		}
		return scalarInput(v.Args[2])
	}
	return comparison(v)
}

func comparison(v *graph.Value) (answer, bool) {
	if x, ok := scalarInput(v); ok {
		return x, true
	}
	if v.Kind != "expression" || len(v.Args) != 2 || v.Unknown {
		return answer{}, false
	}
	x, ok := scalarInput(v.Args[0])
	y, valid := scalarInput(v.Args[1])
	if !ok || !valid {
		return answer{}, false
	}
	op := map[string]string{"<": "lt", "<=": "le", ">": "gt", ">=": "ge", "==": "equal", "!=": "not_equal"}[v.Name]
	result := (constraint{op: op, want: y}).eval(x)
	return answer{"bool", strconv.FormatBool(result == query.True)}, result != query.Unknown
}

// Replacing one supplied scalar with the other leaves the entire input
// vector unchanged. Both slots must vary together across the examples.
func tiedArguments(rows []invocation) (answer, bool) {
	for i, first := range rows[0].args {
		for j := range rows[0].args {
			if i == j || first != rows[0].args[j] {
				continue
			}
			varied, valid := false, true
			for _, row := range rows {
				if row.args[i] != row.args[j] || !slices.Contains(row.op.Summary.Outputs[0].Inputs, row.op.Arguments[i]) {
					valid = false
					break
				}
				if row.args[i] != first {
					varied = true
				}
			}
			if valid && varied {
				return answer{"tied arguments", fmt.Sprintf("supply argument %d for argument %d in every call", j+1, i+1)}, true
			}
		}
	}
	return answer{}, false
}

func fixedBranch(rows []invocation) (answer, bool) {
	var differs, inputGuard bool
	yes, no := true, true
	for _, row := range rows {
		if row.result.Kind != "choice" {
			return answer{}, false
		}
		guard := row.result.Args[0]
		if len(guard.Args) == 2 && guard.Args[0] != guard.Args[1] {
			inputGuard = inputGuard || slices.Contains(row.op.Arguments, guard.Args[0]) || slices.Contains(row.op.Arguments, guard.Args[1])
		} else if len(guard.Args) == 0 {
			inputGuard = inputGuard || slices.Contains(row.op.Arguments, guard)
		}
		a, ok := scalarInput(row.result.Args[1])
		b, valid := scalarInput(row.result.Args[2])
		if !ok || !valid || a.Kind != b.Kind {
			return answer{}, false
		}
		differs = differs || a != b
		yes = yes && row.d.replay(a) == query.True
		no = no && row.d.replay(b) == query.True
	}
	if !inputGuard || !differs || !yes && !no {
		return answer{}, false
	}
	return answer{"fixed branch", fmt.Sprintf("replace guard at line %d with %t", rows[0].result.Line, yes)}, true
}

func toggleBoundary(rows []invocation) (answer, bool) {
	var original, alternate string
	var less, greater bool
	for _, row := range rows {
		v := row.result
		if v.Kind != "expression" || len(v.Args) != 2 || !row.d.booleanResult() {
			return answer{}, false
		}
		original = v.Name
		alternate = map[string]string{"<": "<=", "<=": "<", ">": ">=", ">=": ">"}[original]
		if alternate == "" {
			return answer{}, false
		}
		a, _ := scalarInput(v.Args[0])
		b, _ := scalarInput(v.Args[1])
		less = less || a.int() < b.int()
		greater = greater || a.int() > b.int()
		changed := *v
		changed.Name = alternate
		value, ok := comparison(&changed)
		if !ok || row.d.replay(value) != query.True {
			return answer{}, false
		}
	}
	if !less || !greater {
		return answer{}, false
	}
	return answer{"comparison boundary", fmt.Sprintf("replace %s with %s at line %d", original, alternate, rows[0].result.Line)}, true
}
