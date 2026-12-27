package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type iterationProof struct {
	answer
	assumption, operation, target string
	sites                         []graph.Span
}

// A replacement describes the output alone. It does not assume that
// changing the output eliminates side effects or alters loop entry.
func iterationAnswer(c *graph.Check, loop *graph.Loop) (*graph.Value, answer) {
	if c.Kind == "contains" && len(c.Operands) == 2 {
		set, result := c.Operands[0], c.Operands[1]
		if set == nil || set.Unknown || set.Killed {
			return nil, answer{}
		}
		// A string is a substring of itself. This requires a text needle,
		// not a character, pattern or collection element.
		if c.Variant == "" && set.Kind == "text" && !set.Mutated && result != nil && result.Type == graph.TextType {
			if x, ok := literal(set); ok && len(x.Raw) > 0 && len(x.Raw) <= 4096 && graph.IsASCII(x.Raw) {
				return result, x
			}
		}
		if items, ok := sequenceItems(set); ok {
			return result, items[0]
		}
		if loop != nil && set.Kind == "call" && set.Path == loop.Path && set.End <= loop.Start {
			return result, answer{"member", "one fixed member of " + set.Raw}
		}
	}
	v, p, ok := lower(c)
	if ok && p.want == number(1) {
		if p.op == "equal" {
			v = graph.SizeOf(v)
			p.op = "length"
		}
		if v != nil && p.op == "length" && p.eval(answer{"collection", `["item"]`}) == query.True {
			return v, answer{"shape", "the same one-item result"}
		}
	}
	return nil, answer{}
}

func (a *arena) constantIteration(t *graph.Test, l *graph.Loop) (iterationProof, bool) {
	var proof iterationProof
	source, mayRepeat := l.ElementSource()
	if !mayRepeat || !t.Supports(l.Element) || len(l.Checks) == 0 || len(t.Checks) > 64 || len(t.Operations) > 128 {
		return proof, false
	}
	if values, ok := sequenceItems(source); ok && !slices.ContainsFunc(values, func(v answer) bool { return v != values[0] }) {
		return proof, false
	}
	for _, c := range l.Checks {
		result, x := iterationAnswer(c, l)
		if result == nil || result.Kind != "call" || result.Origin == nil || result.Killed || result.Unknown || result.Origin.ConfiguredReturn || result.Path != l.Path || result.Start < l.Start || result.End > l.End {
			return proof, false
		}
		if !slices.ContainsFunc(result.Args, func(v *graph.Value) bool { return a.depends(v, l.Element) == query.True }) {
			return proof, false
		}
		op := result.Origin
		if len(proof.sites) > 0 && (proof.answer != x || proof.target != op.Target || proof.operation != op.Name) {
			return proof, false
		}
		proof.answer = x
		proof.operation, proof.target = op.Name, op.Target
		proof.sites = append(proof.sites, result.Span)
		// A second comparison, branch on the returned value, or forwarding
		// the result to an unmodeled consumer can defeat the substitution.
		for _, other := range t.Checks {
			if !slices.Contains(l.Checks, other) {
				for _, v := range other.Operands {
					if a.depends(v, result) != query.False {
						return proof, false
					}
				}
			}
			for _, guard := range other.Controls {
				// An opaque input evaluated before this call cannot consume its
				// return value in the modeled iteration. Keep explicit dependencies.
				earlier := guard.Path == result.Path && guard.End <= result.Start
				if dependency := a.depends(guard, result); dependency == query.True || dependency == query.Unknown && !earlier {
					return proof, false
				}
			}
		}
		for _, call := range t.Operations {
			if call == op || slices.Contains(call.VerdictChecks, c) || len(call.Results) == 1 && slices.Contains(c.Operands, call.Results[0]) {
				continue
			}
			for _, v := range call.Arguments {
				if a.mayUse(v, result) {
					return proof, false
				}
			}
		}
	}
	proof.assumption = "This loop's modeled checks accept the same answer on every iteration. Assume standard operations and unchanged control flow."
	if proof.Kind == "member" {
		proof.assumption += " The allowed collection must stay fixed and nonempty."
	}
	if proof.Kind == "shape" {
		proof.assumption += " Assume a sized result with one valid element. Its type and contents are unspecified."
	}
	return proof, true
}
