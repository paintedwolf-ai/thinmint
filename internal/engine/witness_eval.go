package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// admitsCandidates generates typed concrete replacement answers for mode that
// match d.kind, reusing the shared constraint replay model in constraints.go.
// Returns exhaustive=true only when the returned set covers every in-domain
// candidate for mode so all-rejected yields query.False rather than Unknown.
func admitsCandidates(mode string, d domain) (values []answer, exhaustive bool) {
	if d.kind == "" {
		return nil, false
	}
	switch mode {
	case "empty":
		x, ok := emptyCandidate(d.kind)
		if !ok {
			return nil, false
		}
		return []answer{x}, true
	case "zero":
		if d.kind != "number" {
			return nil, false
		}
		return []answer{number(0)}, true
	case "one":
		if d.kind != "number" {
			return nil, false
		}
		return []answer{number(1)}, true
	case "false":
		if d.kind != "bool" {
			return nil, false
		}
		return []answer{{"bool", "false"}}, true
	case "argument_echo":
		if d.subject == nil || len(d.subject.Args) > 256 {
			return nil, false
		}
		exhaustive = true
		var out []answer
		for _, arg := range d.subject.Args {
			x, ok := literal(arg)
			if !ok {
				exhaustive = false
				continue
			}
			if x.Kind == d.kind {
				out = append(out, x)
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, exhaustive
	default:
		return nil, false
	}
}

// evalAdmits replays typed candidates from mode against every check in obs
// using the shared constraint domain in constraints.go. It returns:
//   - (ans, True) when a typed candidate satisfies every modeled check;
//   - (answer{}, False) only when all candidates in a nonempty, exhaustive set
//     are definitively rejected;
//   - (answer{}, Unknown) when the observation is not isolated, the subject is
//     unsupported or untyped/incompatible, any check is unmodeled, or the
//     candidate search is empty, non-exhaustive, or budget-bounded.
func evalAdmits(isolated query.Truth, obs *observation, mode string) (answer, query.Truth) {
	if isolated != query.True || obs == nil || obs.test == nil || obs.result == nil || len(obs.checks) == 0 {
		return answer{}, query.Unknown
	}
	if !obs.test.Supports(obs.result) {
		return answer{}, query.Unknown
	}
	if input := graph.SizeOf(obs.result); input != nil {
		if input.Unknown || input.Killed || input.Kind == "text" || input.Kind == "collection" {
			return answer{}, query.Unknown
		}
	}
	projected := graph.Test{
		Checks: make([]*graph.Check, 0, len(obs.checks)),
	}
	for _, c := range obs.checks {
		cp := *c
		cp.Operands = append([]*graph.Value{obs.result}, c.Operands[1:]...)
		projected.Checks = append(projected.Checks, &cp)
	}
	d, ok := requirements(&projected)
	if !ok || d.subject != obs.result || d.kind == "" {
		return answer{}, query.Unknown
	}
	values, exhaustive := admitsCandidates(mode, d)
	if len(values) == 0 {
		return answer{}, query.Unknown
	}
	sawUnknown := false
	for _, x := range values {
		if len(x.Raw) > 4096 {
			sawUnknown = true
			continue
		}
		switch d.replay(x) {
		case query.True:
			return x, query.True
		case query.Unknown:
			sawUnknown = true
		}
	}
	if exhaustive && !sawUnknown {
		return answer{}, query.False
	}
	return answer{}, query.Unknown
}
