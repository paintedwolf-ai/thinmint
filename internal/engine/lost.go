package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type loss struct {
	before               *constraintObservation
	after                []*constraintObservation
	reference, candidate string
}

func (l *loss) evidence() string {
	var kinds []string
	for _, o := range l.after {
		if !slices.Contains(kinds, o.kind) {
			kinds = append(kinds, o.kind)
		}
	}
	return fmt.Sprintf("%s → %s admits %s as well as %s", l.before.kind, strings.Join(kinds, " + "), l.candidate, l.reference)
}

// Compare a single call and its size projections. The result's local name
// may change. A second call could introduce effects or ambiguous alignment.
func (a *arena) revisionResult(t *graph.Test) (*graph.Value, []*constraintObservation, query.Omission) {
	if t.Skipped || t.HasWrites || !jointPath(t) {
		return nil, nil, 0
	}
	var result *graph.Value
	for _, op := range t.Operations {
		if len(op.Results) != 1 || op.ConfiguredReturn || effectFree(op) != query.True || op.Setup {
			return nil, nil, 0
		}
		v := op.Results[0]
		if input := graph.SizeOf(v); input != nil && input == result {
			continue
		}
		if result != nil || v.Kind != "call" || v.MemberCall || v.Unknown || v.Killed || v.Origin != op {
			return nil, nil, 0
		}
		result = v
	}
	if result == nil {
		return nil, nil, 0
	}
	info := a.insights(t)[result.Origin]
	if info == nil || !info.complete() {
		return nil, nil, a.wrap(result.Origin).Gaps["observations"]
	}
	var observations []*constraintObservation
	for _, o := range info.observations {
		if o.check == nil {
			continue
		}
		if o.result != result || !o.direct || o.independent != query.True {
			return nil, nil, 0
		}
		observations = append(observations, o)
	}
	if len(observations) != len(t.Checks) {
		return nil, nil, 0
	}
	return result, observations, 0
}

func (a *arena) lostObservations(c *change) ([]*node, query.Omission) {
	if len(c.alternatives) != 0 || len(c.removed) == 0 || len(c.added) == 0 {
		return nil, 0
	}
	for _, t := range []*graph.Test{c.before, c.after} {
		if len(t.Checks) > 64 || len(t.Operations) > 65 {
			a.observationLimit = true
			return nil, query.ObservationBound
		}
	}
	old, prior, left := a.revisionResult(c.before)
	now, current, right := a.revisionResult(c.after)
	if len(prior) != 1 || len(current) == 0 || !sameSubject(old, now, a.written) || old.Type != now.Type || !identicalArguments(old, now) {
		return nil, query.Partial | left | right
	}
	check := prior[0].check
	if len(check.Operands) != 2 || !slices.Contains(check.Operands, old) {
		return nil, 0
	}
	want := otherOperand(check, old)
	if check.Kind != "equal" {
		if !sameValue(check) {
			return nil, 0
		}
		// A primitive string fixes content. Reference identity does not.
		subject, p, ok := revisionConstraint(check)
		if !ok || subject != old || p.want.Kind != "text" {
			return nil, query.Partial
		}
	}
	ref, alt, ok := a.replacementPair(c.after, now, want, check.Variant)
	if !ok {
		return nil, query.Partial
	}
	l := &loss{prior[0], current, ref, alt}
	n := a.make("Loss", l)
	a.field(n, "before", l.before)
	n.Fields["after"] = many(a, l.after)
	return []*node{n}, 0
}

func identicalArguments(old, now *graph.Value) bool {
	if len(old.Args) != len(now.Args) {
		return false
	}
	for i, arg := range old.Args {
		other := now.Args[i]
		if arg.Killed || other.Killed {
			return false
		}
		if left, ok := scalarInput(arg); ok {
			if right, ok := scalarInput(other); !ok || left != right {
				return false
			}
			continue
		}
		left, ok := sequenceItems(arg)
		right, valid := sequenceItems(other)
		if !ok || !valid || !sameSequenceType(arg, other) || !slices.Equal(left, right) {
			return false
		}
	}
	return true
}

// The old equality admits only the reference. Both the reference and a
// distinct replacement must pass every revised check, including retained ones.
func (a *arena) replacementPair(t *graph.Test, v, want *graph.Value, variant string) (string, string, bool) {
	if x, ok := literal(want); ok && x.Kind == "text" && len(x.Raw) <= 4096 && (v.Type == "" || v.Type == graph.TextType) {
		if alt, ok := a.revisedTextAlternative(t, v, x.Raw); ok {
			expected, _ := json.Marshal(x.Raw)
			candidate, _ := json.Marshal(alt)
			return string(expected), string(candidate), len(expected) <= 4096 && len(candidate) <= 4096
		}
		return "", "", false
	}
	items, ok := sequenceItems(want)
	if !ok || permitsLength(v, len(items)) != query.True || variant == "reference" || v.Type != "" && v.Type != graph.CollectionType {
		return "", "", false
	}
	checks := &graph.Test{}
	for _, c := range t.Checks {
		if subject, p, ok := lower(c); !ok || subject != v || p.op != "present" {
			checks.Checks = append(checks.Checks, c)
		}
	}
	ref, valid := sequenceWitness(items)
	if !valid || a.checkedReplay(t, v, ref, sequencePasses(checks, v, items)) != query.True {
		return "", "", false
	}
	reversed := slices.Clone(items)
	slices.Reverse(reversed)
	candidates := [][]answer{reversed}
	if flexibleResult(v) && permitsLength(want, len(items)+1) == query.True {
		candidates = append(candidates, items[:len(items)-1], append(slices.Clone(items), items[0]))
	}
	for i, x := range items {
		modified := slices.Clone(items)
		switch x.Kind {
		case "bool":
			modified[i] = answer{"bool", "true"}
			if x.Raw == "true" {
				modified[i].Raw = "false"
			}
		case "text":
			modified[i].Raw += "x"
		case "number":
			modified[i] = number(0)
			if x == number(0) {
				modified[i] = number(1)
			}
		}
		candidates = append(candidates, modified)
	}
	for _, candidate := range candidates {
		if slices.Equal(items, candidate) {
			continue
		}
		alt, valid := sequenceWitness(candidate)
		if valid && a.checkedReplay(t, v, alt, sequencePasses(checks, v, candidate)) == query.True {
			return ref.Raw, alt.Raw, true
		}
	}
	return "", "", false
}

// Scalar comparisons have their own replay. Content replay checks a
// projection or a constraint on the contents of a single result.
func contentConstraint(op string) bool {
	switch op {
	case "length", "contains", "excludes", "nonempty", "present":
		return true
	}
	return false
}

func (a *arena) revisedTextAlternative(t *graph.Test, v *graph.Value, original string) (string, bool) {
	if !graph.IsASCII(original) {
		return "", false
	}
	content, size := domain{kind: "text"}, domain{kind: "number"}
	for _, c := range t.Checks {
		subject, p, ok := lowerExact(c)
		if c.Kind == "identity" {
			subject, p, ok = revisionConstraint(c)
		}
		if !ok || subject.Unknown || subject.Killed {
			return "", false
		}
		switch {
		case graph.SizeOf(subject) == v:
			size.checks = append(size.checks, p)
		case subject == v:
			content.checks = append(content.checks, p)
		default:
			return "", false
		}
	}
	if len(size.checks) == 0 && !slices.ContainsFunc(content.checks, func(p constraint) bool { return contentConstraint(p.op) }) {
		return "", false
	}
	passes := func(s string) bool {
		x := answer{"text", s}
		return size.replay(number(int64(len(s)))) == query.True && a.checkedReplay(t, v, x, content.replay(x)) == query.True
	}
	if !passes(original) {
		return "", false
	}
	for i := 0; i < min(len(original), 64); i++ {
		alt := original[:i] + "x" + original[i+1:]
		if alt == original {
			alt = original[:i] + "y" + original[i+1:]
		}
		if passes(alt) {
			return alt, true
		}
	}
	alt := original + "x"
	return alt, passes(alt)
}
