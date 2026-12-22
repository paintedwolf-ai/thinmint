package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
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
	case "constant":
		raw := candidates(d)
		if raw == nil {
			return nil, false
		}
		out := make([]admitsCandidate, 0, len(raw))
		for _, x := range raw {
			if x.Kind == d.kind {
				out = append(out, admitsCandidate{ans: x})
			}
		}
		return out, false
	default:
		return nil, false
	}
}

// evalAdmitsMembership handles the membership generator for typed text or
// untyped call observations. For untyped calls, both substring and sequence
// interpretations must pass before emitting a dual membership witness.
func evalAdmitsMembership(obs *observation, projected *graph.Test) (answer, query.Truth) {
	v := obs.result
	if v.Type != "" && v.Type != "text" || v.Type == "" && (v.Kind != "call" || v.Origin == nil) {
		return answer{}, query.Unknown
	}
	d, ok := requirementsWithType(projected, "text")
	if !ok || d.subject != v {
		return answer{}, query.Unknown
	}
	text, ok := commonAnswer([]domain{d})
	if !ok {
		return answer{}, query.Unknown
	}
	if v.Type == "text" {
		return text, query.True
	}
	d.kind = "collection"
	elements, ok := commonAnswer([]domain{d})
	if !ok || len(text.Raw)+len(elements.Raw) > 4000 {
		return answer{}, query.Unknown
	}
	return answer{"membership", fmt.Sprintf("text %q or sequence %s", text.Raw, elements.Raw)}, query.True
}

// evalAdmitsTextOrder handles reversed and duplicate fragment generators derived
// solely from concrete literal contains checks on obs, reusing projected subject
// lowering (requirementsWithType) and shared domain.replay truth semantics.
func evalAdmitsTextOrder(obs *observation, projected *graph.Test, mode string) (answer, query.Truth) {
	v := obs.result
	if v.Unknown || v.Killed || v.Origin == nil || (v.Type != "" && v.Type != "text") {
		return answer{}, query.Unknown
	}
	d, ok := requirementsWithType(projected, "text")
	if !ok || d.subject != v {
		return answer{}, query.Unknown
	}
	var parts []string
	size := 0
	for _, p := range d.checks {
		if p.op == "contains" && p.want.Kind == "text" && p.want.Raw != "" {
			size += len(p.want.Raw) + 1
			if size > 2048 {
				return answer{}, query.Unknown
			}
			parts = append(parts, p.want.Raw)
		}
	}
	if len(parts) < 2 || parts[0] == parts[len(parts)-1] {
		return answer{}, query.Unknown
	}
	initial := strings.Join(parts, "\n")
	if len(initial) > 4096 || d.replay(answer{"text", initial}) != query.True {
		return answer{}, query.Unknown
	}
	if mode == "duplicate" {
		parts = append(parts, parts...)
	} else {
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
	}
	changed := strings.Join(parts, "\n")
	if changed == initial || len(changed) > 4096 {
		return answer{}, query.Unknown
	}
	x := answer{"text", changed}
	tr := d.replay(x)
	if v.Type == "text" {
		if tr == query.True {
			return x, query.True
		}
		return answer{}, tr
	}
	if tr != query.True {
		return answer{}, query.Unknown
	}
	encoded, err := json.Marshal(parts)
	candidate := answer{"collection", string(encoded)}
	if err != nil || (domain{kind: "collection", checks: d.checks}).replay(candidate) != query.True {
		return answer{}, query.Unknown
	}
	value := fmt.Sprintf("text %q or sequence %s", changed, encoded)
	if len(value) > 4096 {
		return answer{}, query.Unknown
	}
	return answer{"membership", value}, query.True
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
	if mode == "duplicate" || mode == "reversed" {
		ans, tr := evalAdmitsTextOrder(obs, &projected, mode)
		return ans, graph.Span{}, tr
	}
	if mode == "membership" {
		ans, tr := evalAdmitsMembership(obs, &projected)
		return ans, graph.Span{}, tr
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

// evalAdmitsPair replays a CasePair candidate mode using the shared constraint
// domain. Unsupported modes or incomplete/unmodeled pairs return query.Unknown
// so both positive and negated polarity stay sound.
func evalAdmitsPair(p *casePair, mode string) (answer, query.Truth) {
	if p == nil || mode != "swapped" {
		return answer{}, query.Unknown
	}
	if ans, ok := swapped(p); ok {
		return ans, query.True
	}
	return answer{}, query.Unknown
}

// evalAdmitsComparison replays a Check comparison candidate mode. For
// both_missing, equality of two distinct standard nullable lookups survives
// unless another check reads either lookup or an unresolved call reaches it.
func evalAdmitsComparison(dep func(*graph.Value, *graph.Value) query.Truth, t *graph.Test, c *graph.Check, mode string) (answer, query.Truth) {
	if t == nil || c == nil || mode != "both_missing" {
		return answer{}, query.Unknown
	}
	if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0] == c.Operands[1] || len(c.Controls) > 0 {
		return answer{}, query.Unknown
	}
	for _, operand := range c.Operands {
		if !graph.NullableLookup(operand) || !t.Supports(operand) {
			return answer{}, query.Unknown
		}
		for _, other := range t.Checks {
			if other == c {
				continue
			}
			if other.Kind == "condition" {
				return answer{}, query.Unknown
			}
			for _, arg := range other.Operands {
				if graph.NullableLookup(arg) && arg.Name == operand.Name {
					x, _ := arg.Args[0].StringValue()
					y, _ := operand.Args[0].StringValue()
					if x == y {
						return answer{}, query.Unknown
					}
				}
				if dep(arg, operand) != query.False {
					return answer{}, query.Unknown
				}
			}
			for _, arg := range other.Controls {
				if dep(arg, operand) != query.False {
					return answer{}, query.Unknown
				}
			}
		}
	}
	return answer{"missing pair", "null = null"}, query.True
}

// evalAdmitsEffect replays an Operation effect candidate mode using the shared
// constraint domain. For omit_write, returns True when the literal returned
// value satisfies every modeled check on the operation result, False when
// definitively rejected, and Unknown whenever the path, summary, return value,
// or checks are incomplete.
func evalAdmitsEffect(t *graph.Test, op *graph.Operation, mode string) (answer, query.Truth) {
	if t == nil || op == nil || mode != "omit_write" {
		return answer{}, query.Unknown
	}
	if !jointPath(t) || op.Unknown || len(op.Effects) != 1 || len(op.Results) != 1 || len(t.Operations) != 1 {
		return answer{}, query.Unknown
	}
	effect := op.Effects[0]
	if effect.Kind != "write" || effect.Escapes || effect.Subject == nil || op.Summary == nil || !op.Summary.Complete {
		return answer{}, query.Unknown
	}
	x, ok := literal(op.Returned)
	if !ok {
		return answer{}, query.Unknown
	}
	d, ok := requirements(t)
	if !ok || d.subject != op.Results[0] {
		return answer{}, query.Unknown
	}
	switch d.replay(x) {
	case query.True:
		return answer{"omitted write", fmt.Sprintf("omit write at line %d and return %s %q", effect.Line, x.Kind, x.Raw)}, query.True
	case query.False:
		return answer{}, query.False
	default:
		return answer{}, query.Unknown
	}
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
