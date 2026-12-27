package engine

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// replayGap is a use of the observed value that replay cannot evaluate.
type replayGap struct {
	at     graph.Span
	reason string
}

// describe names the place, with its file when that is not the test's own.
func (g replayGap) describe(testPath string) string {
	if g.at.Path != testPath {
		return fmt.Sprintf("%s at %s:%d", g.reason, display.Path(g.at.Path), g.at.Line)
	}
	return fmt.Sprintf("%s at line %d", g.reason, g.at.Line)
}

// A candidate that passes the assertions may still fail at another use.
func (a *arena) recordScalar(key string, t *graph.Test, subject *graph.Value, x answer, verdict query.Truth) query.Truth {
	if result := a.checkedReplay(t, subject, x, verdict); result != query.True {
		return result
	}
	a.answers[key] = x
	return query.True
}

func (a *arena) checkedReplay(t *graph.Test, subject *graph.Value, x answer, verdict query.Truth) query.Truth {
	if verdict != query.True {
		return verdict
	}
	if _, blocked := replayGapFor(a, t, subject, x); blocked {
		return query.Unknown
	}
	return query.True
}

// replayGapFor checks uses of subject outside the replayed assertions.
func replayGapFor(a *arena, t *graph.Test, subject *graph.Value, candidate answer) (replayGap, bool) {
	checked := map[*graph.Value]bool{}
	for _, c := range t.Checks {
		if c.Comparison != nil {
			checked[c.Comparison] = true
		}
		for _, v := range c.Operands {
			checked[v] = true
		}
	}
	run := activationOf(t, subject)
	for _, v := range t.Values {
		// Joins carry values. Writes by the producer precede its return.
		// A later possible writer can also read the prior binding.
		if v.Kind == graph.JoinKind || v.Kind == "id" && v.PossibleWriter != nil && v.PossibleWriter == subject.Origin {
			continue
		}
		// The graph records operands before the Boolean expression. A split
		// assertion already accounts for both sides, including nested pairs.
		if v.Kind == "expression" && (v.Name == "and" || v.Name == "or") && len(v.Args) == 2 && checked[v.Args[0]] && checked[v.Args[1]] {
			checked[v] = true
			continue
		}
		if v == subject || run.evaluated(v.Span) || checked[v] || acceptsAnyInput(v, candidate.Kind) || siblingResult(v, subject) || !mayReceive(a, v, subject) {
			continue
		}
		if safeTextIndex(v, subject, candidate) || safeDivision(v, subject, candidate) {
			continue
		}
		return replayGap{v.Span, "an operation that may receive the result and could fail"}, true
	}
	for _, op := range t.Operations {
		if len(op.Results) > 0 || inlinedHelper(op) || run.evaluated(op.Span) {
			continue
		}
		for _, arg := range op.Arguments {
			if mayReceive(a, arg, subject) {
				return replayGap{op.Span, "an effect that may receive the result"}, true
			}
		}
	}
	return replayGap{}, false
}

// An index below the code point count also fits byte indexing. This proves
// only the immediate read. Its consumers still have to accept the result.
func safeTextIndex(v, subject *graph.Value, candidate answer) bool {
	if candidate.Kind != "text" || !v.IndexAccess || v.Unknown || len(v.Args) != 2 || v.Args[0] != subject {
		return false
	}
	key := v.Args[1]
	i, ok := literal(key)
	if !ok || key.NumberKind != graph.IntegerNumber || i.Kind != "number" {
		return false
	}
	n := i.int()
	return n >= 0 && n < int64(utf8.RuneCountInString(candidate.Raw))
}

// activation identifies what ran during the call that computed a result. Such
// values are finished before the result exists.
type activation struct {
	called   []graph.Span
	finished map[graph.Span]bool
}

// activationOf follows the calls made while computing subject. Two activations
// of one definition share their source, so a definition counts only when the
// test calls it once.
func activationOf(t *graph.Test, subject *graph.Value) activation {
	p := activation{finished: map[graph.Span]bool{}}
	if subject.Origin == nil || subject.Origin.Summary == nil {
		return p
	}
	calls := map[string]int{}
	for _, op := range t.Operations {
		calls[op.Target]++
		if op.Summary != nil && !slices.Contains(p.called, op.Summary.Span) {
			p.called = append(p.called, op.Summary.Span)
		}
	}
	todo := []*graph.Operation{subject.Origin}
	for len(todo) > 0 {
		op := todo[0]
		todo = todo[1:]
		if op.Target == "" || calls[op.Target] != 1 || p.finished[op.Summary.Span] {
			continue
		}
		p.finished[op.Summary.Span] = true
		for _, inner := range t.Operations {
			if body, ok := p.body(inner.Span); inner.Summary != nil && ok && body == op.Summary.Span {
				todo = append(todo, inner)
			}
		}
	}
	return p
}

// body returns the innermost called definition that contains s.
func (p activation) body(s graph.Span) (graph.Span, bool) {
	var found graph.Span
	ok := false
	for _, b := range p.called {
		if b.Path == s.Path && b.Start <= s.Start && s.End <= b.End && (!ok || b.End-b.Start < found.End-found.Start) {
			found, ok = b, true
		}
	}
	return found, ok
}

func (p activation) evaluated(s graph.Span) bool {
	if len(p.finished) == 0 {
		return false
	}
	body, ok := p.body(s)
	return ok && p.finished[body]
}

// mayReceive reports whether subject can reach v. An unknown route counts. A
// value that was an input on the way to subject came first and cannot receive it.
func mayReceive(a *arena, v, subject *graph.Value) bool {
	switch a.depends(v, subject) {
	case query.True:
		return true
	case query.False:
		return false
	}
	return !a.mayUse(subject, v)
}

// siblingResult reports another result bound by the statement that produced
// subject. Unpacking subject later is a separate operation and can fail.
func siblingResult(v, subject *graph.Value) bool {
	return v.Kind == "slot" && v.Origin != nil && v.Origin == subject.Origin && v.Path == subject.Path && v.Start <= subject.Start
}

// acceptsAnyInput lists the derived values that every candidate of a kind can
// produce without failing. Their own consumers are examined separately.
func acceptsAnyInput(v *graph.Value, kind string) bool {
	if v.Unknown {
		return false
	}
	switch v.Kind {
	case "id", "collection", "pair", "text":
		return true
	case "element":
		return kind == "text" || kind == "collection"
	case "expression":
		switch v.Name {
		case "interpolate", "==", "!=", "===", "!==", "is", "identity", "not_identity", "not", "!":
			return true
		case "&":
			// One operand takes an address. Two operands are arithmetic.
			return len(v.Args) == 1
		}
	case "call":
		return graph.SizeOf(v) != nil || v.Origin != nil && (inlinedHelper(v.Origin) || !v.Origin.Production && !v.Origin.MayBeProduction && !v.Origin.Unknown && v.Origin.Total)
	}
	return false
}

// inlinedHelper reports a test helper whose checks and values are already part
// of the test. They are examined on their own, so the call adds nothing.
func inlinedHelper(op *graph.Operation) bool {
	return op.Summary != nil && !op.Production && !op.MayBeProduction && !op.Unknown
}

func safeDivision(v, subject *graph.Value, candidate answer) bool {
	if v.Unknown || candidate.Kind != "number" || v.Kind != "expression" || len(v.Args) != 2 || (v.Name != "/" && v.Name != "//" && v.Name != "%") {
		return false
	}
	for i, arg := range v.Args {
		n := candidate
		if arg != subject {
			var ok bool
			n, ok = literal(arg)
			if !ok || n.Kind != "number" {
				return false
			}
		}
		if i == 1 && n.empty() {
			return false
		}
	}
	return true
}
