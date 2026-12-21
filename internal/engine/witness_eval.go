package engine

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type admitsCandidate struct {
	ans  answer
	span graph.Span
}

// admitsCandidates generates typed concrete replacement answers for mode that
// match d.kind, reusing the shared constraint replay model in constraints.go.
// Returns exhaustive=true only when the returned set covers every in-domain
// candidate for mode so all-rejected yields query.False rather than Unknown.
func admitsCandidates(mode string, d domain) (values []admitsCandidate, exhaustive bool) {
	if d.kind == "" {
		return nil, false
	}
	switch mode {
	case "empty":
		x, ok := emptyCandidate(d.kind)
		if !ok {
			return nil, false
		}
		return []admitsCandidate{{ans: x}}, true
	case "zero":
		if d.kind != "number" {
			return nil, false
		}
		return []admitsCandidate{{ans: number(0)}}, true
	case "one":
		if d.kind != "number" {
			return nil, false
		}
		return []admitsCandidate{{ans: number(1)}}, true
	case "false":
		if d.kind != "bool" {
			return nil, false
		}
		return []admitsCandidate{{ans: answer{"bool", "false"}}}, true
	case "argument_echo":
		if d.subject == nil || d.subject.Kind != "call" || len(d.subject.Args) > 256 {
			return nil, false
		}
		exhaustive = true
		var out []admitsCandidate
		for _, arg := range d.subject.Args {
			x, ok := literal(arg)
			if !ok {
				if s, okText := graph.TextArgument(arg); okText {
					x, ok = answer{"text", s}, true
				}
			}
			if !ok {
				exhaustive = false
				continue
			}
			if x.Kind == d.kind {
				out = append(out, admitsCandidate{ans: x, span: arg.Span})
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
//   - (ans, srcSpan, True) when a typed candidate satisfies every modeled check;
//   - (answer{}, graph.Span{}, False) only when all candidates in a nonempty,
//     exhaustive set are definitively rejected;
//   - (answer{}, graph.Span{}, Unknown) when the observation is not isolated,
//     the subject is unsupported or untyped/incompatible, any check is
//     unmodeled, or the candidate search is empty, non-exhaustive, or
//     budget-bounded.
func evalAdmits(isolated query.Truth, obs *observation, mode string) (answer, graph.Span, query.Truth) {
	if isolated != query.True || obs == nil || obs.test == nil || obs.result == nil || len(obs.checks) == 0 {
		return answer{}, graph.Span{}, query.Unknown
	}
	if !obs.test.Supports(obs.result) {
		return answer{}, graph.Span{}, query.Unknown
	}
	if input := graph.SizeOf(obs.result); input != nil {
		if input.Unknown || input.Killed || input.Kind == "text" || input.Kind == "collection" {
			return answer{}, graph.Span{}, query.Unknown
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
		return answer{}, graph.Span{}, query.Unknown
	}
	values, exhaustive := admitsCandidates(mode, d)
	if len(values) == 0 {
		return answer{}, graph.Span{}, query.Unknown
	}
	sawUnknown := false
	for _, cand := range values {
		if len(cand.ans.Raw) > 4096 {
			sawUnknown = true
			continue
		}
		switch d.replay(cand.ans) {
		case query.True:
			return cand.ans, cand.span, query.True
		case query.Unknown:
			sawUnknown = true
		}
	}
	if exhaustive && !sawUnknown {
		return answer{}, graph.Span{}, query.False
	}
	return answer{}, graph.Span{}, query.Unknown
}

type provenAnswer struct {
	op         string
	obsID      string
	mode       string
	ans        answer
	assumption string
}

const maxCombinedReplacementBytes = 16384

func compareTypedAnswer(a, b provenAnswer) int {
	if a.ans.Kind == "number" && b.ans.Kind == "number" {
		if c := cmp.Compare(a.ans.int(), b.ans.int()); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(a.ans.Raw, b.ans.Raw); c != 0 {
		return c
	}
	return cmp.Compare(a.mode, b.mode)
}

// provenAnswerWitness turns one or more proven replacement answers into a
// bounded Witness without depending on proof evaluation order. Multiple
// same-type admits answers on a single observation pick the smallest typed
// value as representative and retain the rest as evidence; distinct
// observations or mixed evidence combine into an alternatives witness.
func provenAnswerWitness(entries []provenAnswer) (*Witness, bool) {
	if len(entries) == 0 {
		return nil, true
	}
	if len(entries) == 1 {
		e := entries[0]
		return &Witness{Type: e.ans.Kind, Value: e.ans.Raw, Assumptions: e.assumption}, true
	}
	var uniqAssumptions []string
	sameAdmitsObsAndKind := true
	for _, e := range entries {
		if e.assumption != "" && !slices.Contains(uniqAssumptions, e.assumption) {
			uniqAssumptions = append(uniqAssumptions, e.assumption)
		}
		if e.op != "admits" || e.obsID != entries[0].obsID || e.ans.Kind != entries[0].ans.Kind {
			sameAdmitsObsAndKind = false
		}
	}
	if sameAdmitsObsAndKind {
		ordered := slices.Clone(entries)
		slices.SortFunc(ordered, compareTypedAnswer)
		rep := ordered[0]
		rest := make([]string, 0, len(ordered)-1)
		for _, e := range ordered[1:] {
			rest = append(rest, e.mode+" ("+e.ans.Kind+") "+strconv.Quote(e.ans.Raw))
		}
		assump := strings.Join(uniqAssumptions, " ")
		if assump != "" {
			assump += " "
		}
		assump += "Also admitted: " + strings.Join(rest, ", ") + "."
		if len(rep.ans.Raw)+len(assump) > maxCombinedReplacementBytes {
			return nil, false
		}
		return &Witness{Type: rep.ans.Kind, Value: rep.ans.Raw, Assumptions: assump}, true
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.mode+" ("+e.ans.Kind+") "+strconv.Quote(e.ans.Raw))
	}
	values := strings.Join(lines, "\n")
	if len(values) > maxCombinedReplacementBytes {
		return nil, false
	}
	return &Witness{
		Type:        "alternatives",
		Value:       values,
		Assumptions: "Each example passes separately. " + strings.Join(uniqAssumptions, " "),
	}, true
}
