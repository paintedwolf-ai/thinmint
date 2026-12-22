package engine

import (
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// One arena per root. Pointer equality preserves aliases without equating
// separately evaluated expressions that happen to have the same spelling.
type arena struct {
	iterations       map[*graph.Loop]iterationProof
	indexed          map[*graph.Test]map[*graph.Operation]*operationInsight
	observationLimit bool
	edges            int
	sliceLimit       bool
	domains          map[string][]domain
	fileTests        []*graph.Test
	tracked          map[string]bool
	flowClosure
	nodes      map[any]*node
	byID       map[string]*node
	checkOwner map[*graph.Check]*graph.Test
	answers    map[string]answer
	n          int
	limited    bool
}
type checkPair struct{ a, b *graph.Check }
type casePair struct{ a, b *graph.Test }
type change struct {
	before, after  *graph.Test
	removed, added []*graph.Check
	alternatives   []*graph.Value
}

func newArena() *arena {
	return &arena{nodes: map[any]*node{}, byID: map[string]*node{}, checkOwner: map[*graph.Check]*graph.Test{}, answers: map[string]answer{}}
}

func (a *arena) make(kind string, x any) *node {
	a.n++
	n := &node{Type: kind, ID: fmt.Sprintf("%s%d", kind, a.n), Fields: fields{}, Data: x}
	a.byID[n.ID] = n
	a.nodes[x] = n
	return n
}
func (a *arena) field(n *node, k string, v any) {
	if child := a.wrap(v); child != nil {
		n.Fields[k] = child
	}
}
func many[T any](a *arena, v []*T) []*node {
	var out []*node
	for _, x := range v {
		if w := a.wrap(x); w != nil {
			out = append(out, w)
		}
	}
	return out
}
func incomplete(n *node, names ...string) {
	if n.Incomplete == nil {
		n.Incomplete = map[string]bool{}
	}
	for _, k := range names {
		n.Incomplete[k] = true
	}
}
func (a *arena) wrap(x any) *node {
	if n := a.nodes[x]; n != nil {
		return n
	}
	var n *node
	switch v := x.(type) {
	case *graph.Value:
		if v == nil {
			return nil
		}
		n = a.make("Value", v)
		n.Fields["arguments"] = many(a, v.Args)
		n.Fields["dependencies"] = many(a, v.Deps)
		a.field(n, "origin", v.Origin)
		if v.Kind == "quantifier" && len(v.Args) == 2 {
			a.field(n, "iterable", v.Args[0])
		}
		if v.Unknown {
			incomplete(n, "dependencies", "arguments")
		}
	case *graph.Check:
		if v == nil {
			return nil
		}
		n = a.make("Check", v)
		n.Fields["operands"] = many(a, v.Operands)
		n.Fields["controls"] = many(a, v.Controls)
		if owner := a.checkOwner[v]; owner != nil {
			n.Fields["regions"] = many(a, owner.EnclosingRegions(v))
		}
		n.Fields["slice"] = a.project(v, "all", slices.Concat(v.Operands, v.Controls))
		if len(v.Operands) > 0 {
			a.field(n, "subject", v.Operands[0])
			n.Fields["actual_slice"] = a.project(v, "subject", v.Operands[0:1])
		}
		if len(v.Operands) > 1 {
			expected := v.Operands[1]
			if _, item := graph.MembershipOperands(v); item != nil {
				expected = item
			}
			a.field(n, "expected", expected)
			n.Fields["expected_slice"] = a.project(v, "expected", v.Operands[1:2])
		}
		if v.Message != nil {
			a.field(n, "message", v.Message)
		}
		if v.Kind == "condition" {
			incomplete(n, "operands")
		}
	case *graph.Summary:
		if v == nil {
			return nil
		}
		n = a.make("Summary", v)
		n.Fields["outputs"] = many(a, v.Outputs)
		n.Fields["guards"] = many(a, v.Guards)
		n.Fields["checks"] = many(a, v.Checks)
		n.Fields["effects"] = many(a, v.Effects)
		if !v.Complete {
			incomplete(n, "outputs", "guards", "checks", "effects")
		}
	case *graph.Output:
		if v == nil {
			return nil
		}
		n = a.make("Output", v)
		n.Fields["inputs"] = many(a, v.Inputs)
		a.field(n, "identity", v.Identity)
		a.field(n, "result", v.Result)
		if !v.Complete {
			incomplete(n, "inputs")
		}
	case *constraintObservation:
		n = a.make("ConstraintObservation", v)
		a.field(n, "operation", v.operation)
		a.field(n, "result", v.result)
		a.field(n, "expected", v.expected)
		a.field(n, "check", v.check)
	case *graph.Operation:
		if v == nil {
			return nil
		}
		n = a.make("Operation", v)
		incomplete(n, "observations")
		a.field(n, "summary", v.Summary)
		a.field(n, "returned", v.Returned)
		a.field(n, "configuration", v.Configuration)
		n.Fields["arguments"] = many(a, v.Arguments)
		n.Fields["results"] = many(a, v.Results)
		n.Fields["effects"] = many(a, v.Effects)
		if v.Unknown {
			incomplete(n, "effects")
		}
	case *graph.Effect:
		n = a.make("Effect", v)
		a.field(n, "subject", v.Subject)
	case *graph.Path:
		n = a.make("Path", v)
		if guard := v.Guard; guard != nil {
			a.field(n, "guard", guard)
			if guard.Kind == "expression" && !guard.Unknown && len(guard.Args) == 2 {
				for i, arg := range guard.Args {
					if _, ok := scalarInput(arg); ok {
						a.field(n, "constant", arg)
						a.field(n, "compared", guard.Args[1-i])
						break
					}
				}
			}
		}
		n.Fields["checks"] = many(a, v.Checks)
		n.Fields["visits"] = many(a, v.Visits)
		n.Fields["operations"] = many(a, v.Operations)
		n.Fields["assumptions"] = many(a, v.Assumptions)
		if v.Unknown {
			n.Fields["regions"] = []*node(nil)
			n.Fields["exits"] = []*node(nil)
			incomplete(n, "checks", "operations", "assumptions", "visits", "regions", "exits")
		} else {
			n.Fields["regions"] = many(a, v.Regions)
			n.Fields["exits"] = many(a, v.Exits)
		}
	case *graph.Visit:
		n = a.make("LoopVisit", v)
		a.field(n, "loop", v.Loop)
		if v.Iterations >= 0 {
			n.Fields["iterations"] = v.Iterations
		}
	case *graph.Loop:
		n = a.make("Loop", v)
		a.field(n, "element", v.Element)
		n.Fields["checks"] = many(a, v.Checks)
	case *graph.Region:
		if v == nil {
			return nil
		}
		n = a.make("Region", v)
		a.field(n, "parent", v.Parent)
		n.Fields["checks"] = many(a, v.Checks)
		n.Fields["operations"] = many(a, v.Operations)
		n.Fields["exits"] = many(a, v.Exits)
	case *graph.Exit:
		if v == nil {
			return nil
		}
		n = a.make("Exit", v)
		a.field(n, "region", v.Region)
	case *graph.FlowEdge:
		if v == nil {
			return nil
		}
		n = a.make("FlowEdge", v)
		a.field(n, "from", v.From)
		a.field(n, "to", v.To)
	case *graph.Unknown:
		if v == nil {
			return nil
		}
		n = a.make("Unknown", v)
		a.field(n, "call", v.Call)
		n.Fields["reach"] = many(a, v.Reach)
	case *graph.Test:
		if v == nil {
			return nil
		}
		for _, c := range v.Checks {
			a.checkOwner[c] = v
		}
		a.indexFlows(v)
		n = a.make("Test", v)
		n.Fields["checks"] = many(a, v.Checks)
		var subjects []*node
		seen := map[*graph.Value]bool{}
		for _, c := range v.Checks {
			if len(c.Operands) > 0 && !seen[c.Operands[0]] {
				seen[c.Operands[0]] = true
				subjects = append(subjects, a.wrap(c.Operands[0]))
			}
			if c.Kind == "condition" {
				incomplete(n, "subjects")
			}
		}
		n.Fields["subjects"] = subjects
		a.observations(n, v)
		n.Fields["values"] = many(a, v.Values)
		n.Fields["operations"] = many(a, v.Operations)
		index := a.insights(v)
		var links []*node
		for _, op := range v.Operations {
			links = append(links, many(a, index[op].observations)...)
			if !index[op].complete {
				incomplete(n, "constraints")
			}
		}
		n.Fields["constraints"] = links
		if !v.ChecksClosed() {
			incomplete(n, "constraints")
		}
		n.Fields["arguments"], n.Fields["results"] = a.callBindings(v)
		n.Fields["parameters"] = many(a, v.Parameters)
		n.Fields["loops"] = many(a, v.Loops)
		n.Fields["paths"] = many(a, modeledPaths(v))
		n.Fields["regions"] = many(a, v.Regions)
		n.Fields["exits"] = many(a, v.Exits)
		n.Fields["flows"] = many(a, v.Flows)
		n.Fields["unknowns"] = many(a, v.Unknowns)
		// Hidden checks can exist only on values an unknown reaches.
		switch {
		case v.Widest() > graph.VariableExtent:
			incomplete(n, "arguments", "results", "subjects", "checks", "values", "operations", "loops", "parameters", "pairs", "flows", "regions", "exits")
		case !v.ChecksClosed():
			incomplete(n, "subjects", "checks", "pairs")
		}
		if v.Widest() == graph.DeclarationExtent {
			incomplete(n, "paths")
		}
		// Regions and loops hide what their declaration hides.
		for _, inner := range slices.Concat(n.Fields["regions"].([]*node), n.Fields["loops"].([]*node)) {
			if v.Widest() > graph.VariableExtent {
				incomplete(inner, "operations", "exits")
			}
			if !v.ChecksClosed() {
				incomplete(inner, "checks")
			}
		}
		var pairs []*node
		visited := 0
	outer:
		for i, left := range v.Checks {
			for _, right := range v.Checks[i+1:] {
				visited++
				if visited > 4096 {
					incomplete(n, "pairs")
					a.limited = true
					break outer
				}
				if len(left.Operands) == 0 || len(right.Operands) == 0 || left.Operands[0] != right.Operands[0] {
					continue
				}
				p := a.make("CheckPair", &checkPair{left, right})
				p.Fields["left"], p.Fields["right"] = a.wrap(left), a.wrap(right)
				pairs = append(pairs, p)
			}
		}
		n.Fields["pairs"] = pairs
		populateTestOperationSets(a, n, v)
	}
	return n
}

func populateTestOperationSets(a *arena, n *node, v *graph.Test) {
	var patches []*node
	for _, op := range v.Operations {
		if op.Patch {
			patches = append(patches, a.wrap(op))
		}
	}
	n.Fields["patches"] = patches
	// An unresolved call can install a patch as well as hold a check.
	if !v.ChecksClosed() {
		incomplete(n, "patches")
	}
	var checkedOps []*node
	seenOp := map[*node]bool{}
	checkedIncomplete := !v.ChecksClosed() || v.Widest() > graph.VariableExtent
	if checks, ok := n.Fields["checks"].([]*node); ok {
		for _, cn := range checks {
			sl, ok := cn.Fields["slice"].(*node)
			if !ok || sl == nil {
				checkedIncomplete = true
				continue
			}
			if sl.Incomplete["operations"] {
				checkedIncomplete = true
			}
			if ops, ok := sl.Fields["operations"].([]*node); ok {
				for _, opn := range ops {
					if !seenOp[opn] {
						seenOp[opn] = true
						checkedOps = append(checkedOps, opn)
					}
				}
			}
		}
	}
	n.Fields["checked_operations"] = checkedOps
	if checkedIncomplete {
		incomplete(n, "checked_operations")
	}
}

// Preserve evaluation order and one entry per binding even when several
// operations share an argument.
func (a *arena) callBindings(t *graph.Test) (args, results []*node) {
	seen := map[*graph.Value]bool{}
	for _, op := range t.Operations {
		for _, v := range op.Arguments {
			if v != nil && !seen[v] {
				seen[v] = true
				args = append(args, a.wrap(v))
			}
		}
	}
	clear(seen)
	for _, op := range t.Operations {
		for _, v := range op.Results {
			if v != nil && !seen[v] {
				seen[v] = true
				results = append(results, a.wrap(v))
			}
		}
	}
	return args, results
}

func (a *arena) cases(tests []*graph.Test) ([]*node, []*node) {
	var cases, pairs []*node
	for _, t := range tests {
		a.indexFlows(t)
		c := a.make("Case", &struct{ t *graph.Test }{t})
		c.Data = t
		c.Fields["checks"] = many(a, t.Checks)
		c.Fields["parameters"] = many(a, t.Parameters)
		c.Fields["operations"] = many(a, t.Operations)
		a.insights(t)
		if !t.ChecksClosed() {
			incomplete(c, "checks", "operations", "parameters")
		}
		for _, other := range cases {
			if len(pairs) >= 4096 {
				a.limited = true
				break
			}
			pair := a.make("CasePair", &casePair{other.Data.(*graph.Test), t})
			pair.Fields["left"], pair.Fields["right"] = other, c
			pairs = append(pairs, pair)
		}
		cases = append(cases, c)
	}
	return cases, pairs
}
func (a *arena) family(tests []*graph.Test) *node {
	n := a.make("Family", &tests)
	n.Fields["cases"], n.Fields["pairs"] = a.cases(tests)
	if a.limited {
		incomplete(n, "pairs")
	}
	return n
}
func (a *arena) revision(c *change) fields {
	n := a.make("Change", c)
	n.Fields["before"], n.Fields["after"] = a.wrap(c.before), a.wrap(c.after)
	n.Fields["removed"], n.Fields["added"] = many(a, c.removed), many(a, c.added)
	n.Fields["values"] = many(a, c.alternatives)
	losses, partial := a.lostObservations(c)
	n.Fields["losses"] = losses
	if partial {
		incomplete(n, "losses")
	}
	_, n.Fields["pairs"] = a.cases([]*graph.Test{c.before, c.after})
	if !c.before.ChecksClosed() || !c.after.ChecksClosed() {
		incomplete(n, "added", "removed", "pairs")
	}
	return fields{"change": n, "before": n.Fields["before"], "after": n.Fields["after"]}
}
func deps(v *graph.Value) []*graph.Value {
	if v == nil {
		return nil
	}
	if len(v.Deps) == 0 {
		return v.Args
	}
	if len(v.Args) == 0 {
		return v.Deps
	}
	return slices.Concat(v.Deps, v.Args)
}

// modeledPaths are the paths a claim may use. A declaration unknown
// withholds them all. A path through a construct unknown is never successful.
func modeledPaths(t *graph.Test) []*graph.Path {
	if t.Widest() == graph.DeclarationExtent {
		return nil
	}
	return t.Paths
}
