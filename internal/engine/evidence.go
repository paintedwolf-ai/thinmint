package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func location(x any) graph.Span {
	switch v := x.(type) {
	case *loss:
		return location(v.after[0])
	case *constraintObservation:
		if v.check != nil {
			return v.check.Span
		}
		return v.operation.Span
	case *graph.Summary:
		return v.Span
	case *graph.Output:
		return v.Span
	case *observation:
		return v.checks[0].Span
	case *projection:
		return v.check.Span
	case *graph.Test:
		return v.Span
	case *graph.Value:
		return v.Span
	case *graph.Check:
		return v.Span
	case *graph.Operation:
		return v.Span
	case *graph.Effect:
		return v.Span
	case *graph.Loop:
		return v.Span
	case *graph.Visit:
		return v.Loop.Span
	case *casePair:
		return v.b.Span
	case *checkPair:
		return v.b.Span
	case *graph.Path:
		if len(v.Steps) > 0 {
			return v.Steps[0]
		}
	}
	return graph.Span{}
}
func clip(s string) string {
	if len(s) <= 4096 {
		return s
	}
	return strings.ToValidUTF8(s[:4096], "") + "…"
}
func evidence(x any) string {
	switch v := x.(type) {
	case *loss:
		return clip(v.evidence())
	case *constraintObservation:
		if v.check != nil {
			return clip(evidence(v.operation) + " → " + v.check.Expr)
		}
		return evidence(v.operation)
	case *observation:
		return clip(v.checks[0].Expr)
	case *[]*graph.Test:
		return fmt.Sprintf("%d cases", len(*v))
	case *graph.Check:
		return clip(v.Expr)
	case *graph.Value:
		if v.Kind == "slot" && v.Origin != nil {
			if i := slices.Index(v.Origin.Results, v); i >= 0 {
				return clip(fmt.Sprintf("result %d of %s", i+1, evidence(v.Origin)))
			}
		}
		if v.Tracked != "" {
			return "Tracked input " + v.Tracked
		}
		return clip(v.Key())
	case *graph.Operation:
		return clip(v.Name + "(" + strings.Join(strings.Split(valuesKey(v.Arguments, false), "\x00"), ", ") + ")")
	case *graph.Test:
		return v.Name
	case *checkPair:
		return clip(v.a.Expr + " → " + v.b.Expr)
	case *casePair:
		if v.a.Path != v.b.Path {
			return clip(v.a.Path + " / " + v.a.Name + " → " + v.b.Path + " / " + v.b.Name)
		}
		return clip(v.a.Name + " → " + v.b.Name)
	case *graph.Loop:
		if len(v.Element.Deps) > 0 {
			return evidence(v.Element.Deps[0])
		}
	case *graph.Path:
		var events []string
		if v.Guard != nil && v.Guard.Raw != "" {
			events = append(events, fmt.Sprintf("branch %s = %t", clip(v.Guard.Raw), v.TookThen))
		}
		for _, i := range v.Visits {
			events = append(events, fmt.Sprintf("loop at line %d modeled with %d iterations", i.Loop.Line, i.Iterations))
		}
		if v.EarlyReturn {
			events = append(events, "early return")
		}
		if v.CaughtFailure {
			events = append(events, "caught failure")
		}
		events = append(events, fmt.Sprintf("%d checks executed", len(v.Checks)))
		for _, op := range v.Assumptions {
			events = append(events, fmt.Sprintf("assuming %s at line %d returns", clip(op.Name), op.Line))
		}
		return strings.Join(events, ", ")
	}
	return ""
}

func observationSites(o *constraintObservation, related func(graph.Span)) {
	related(o.operation.Span)
	if o.check != nil {
		related(o.check.Span)
		related(o.check.CallSite)
	}
	if o.result != nil {
		related(o.result.Span)
	}
	if o.expected != nil {
		related(o.expected.Span)
	}
}

func (r *Report) collect(g *Group, a *arena, result query.Result) {
	r.collectRelated(g, a, result, nil)
}
func (r *Report) collectRelated(g *Group, a *arena, result query.Result, extra []graph.Span) {
	r.Run.Unknown += result.Unknown
	for _, d := range result.Diagnostics {
		r.cut(g, d)
	}
	for _, m := range result.Matches {
		data := m.Subject.Data
		f := Finding{Binding: a.binding(data), Rule: m.Rule, Span: location(data), Proof: m.Proof, Evidence: evidence(data)}
		if f.Span.Path == "" {
			f.Span = g.Declaration
		}
		related := f.addSite
		for _, s := range extra {
			related(s)
		}
		switch v := data.(type) {
		case *loss:
			observationSites(v.before, related)
			for _, o := range v.after {
				observationSites(o, related)
			}
			var rejKind, callName string
			if v.before != nil {
				rejKind = v.before.kind
				if v.before.operation != nil {
					callName = v.before.operation.Name
				}
			}
			f.Witness = &Witness{Type: "revision_pair", Value: v.candidate, ValidatedValue: v.candidate, RejectingKind: rejKind, CallName: callName, Assumptions: "Under standard value semantics, the original result and this alternative satisfy all revised checks. The base equality rejects the alternative."}
		case *constraintObservation:
			observationSites(v, related)
			trace := v.kind
			if v.check != nil {
				trace += ", independent expectation = " + string(v.independent)
			}
			var callName string
			if v.operation != nil {
				callName = v.operation.Name
			}
			if alt, ok := a.validatedAlternativeForObservation(v); ok {
				rejKind, groundSpan := a.rejectingKindForConstraintObservation(v, alt)
				assumptions := "Local to this operation and its modeled uses in this test. This alternative satisfies every modeled check on this result."
				groundSite := ""
				if groundSpan.Path != "" {
					related(groundSpan)
					groundSite = fmt.Sprintf("%s:%d", groundSpan.Path, groundSpan.Line)
					assumptions += " Grounded by sibling expectation at " + groundSite + "."
				}
				f.Witness = &Witness{Type: "observation_trace", Value: trace + "; alternative " + alt.Raw, ValidatedValue: alt.Raw, Cause: v.kind, RejectingKind: rejKind, GroundSite: groundSite, CallName: callName, Assumptions: assumptions}
			} else {
				f.Witness = &Witness{Type: "observation_trace", Value: trace + "; no concrete alternative validated", Cause: "no_witness", CallName: callName, Assumptions: "Local to this operation and its modeled uses in this test. Other operations may have independent checks."}
			}
		case *observation:
			related(v.result.Span)
			for _, c := range v.checks {
				related(c.Span)
				related(c.CallSite)
			}
		case *graph.Path:
			for _, step := range v.Steps {
				related(step)
			}
			for _, op := range v.Assumptions {
				related(op.Span)
			}
		case *checkPair:
			related(v.a.Span)
		case *casePair:
			related(v.a.Span)
		case *graph.Check:
			related(v.CallSite)
			for _, op := range v.Operands {
				for _, read := range op.Reads {
					related(read.At)
					f.Evidence = clip(f.Evidence + " in " + read.Source)
				}
				related(op.Span)
			}
		}
		var substitutions, assumptions []string
		for _, step := range m.Proof {
			for _, arg := range step.Args {
				if n := a.byID[arg]; n != nil {
					related(location(n.Data))
					switch item := n.Data.(type) {
					case *graph.Check:
						related(item.CallSite)
					case *constraintObservation:
						observationSites(item, related)
					}
				}
			}
			if step.Truth != query.True {
				continue
			}
			if step.Op == "accepts_iteration" && len(step.Args) == 2 {
				l := a.byID[step.Args[1]].Data.(*graph.Loop)
				if proof, ok := a.iterations[l]; ok {
					f.Witness = &Witness{Type: proof.Kind, Value: proof.Raw, ValidatedValue: proof.Raw, CallName: proof.operation, Assumptions: proof.assumption}
					f.Evidence = clip(proof.operation + " can give the same answer for every item")
					f.ReplayScope = "loop"
					f.iterationTarget = proof.target
					if proof.target == "" {
						f.Witness.Assumptions += " The call target is unresolved, so companion tests could not be compared."
					}
					f.loopKeys = []string{step.Args[1]}
					for _, c := range l.Checks {
						related(c.Span)
					}
					for _, span := range proof.sites {
						related(span)
					}
				}
			}
			if step.Op == "accepts_sequence" && len(step.Args) == 2 {
				if x, ok := a.answers[step.Op+":"+strings.Join(step.Args, ":")]; ok {
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Assumptions: "Assume standard ordered sequence semantics. Replay concerns the modeled checks on this result."}
					for _, arg := range a.byID[step.Args[1]].Data.(*graph.Value).Args {
						related(arg.Span)
					}
					for _, c := range a.byID[step.Args[0]].Data.(*graph.Test).Checks {
						related(c.Span)
					}
				}
			}
			if step.Op == "competing_failure" && len(step.Args) == 1 {
				if c, ok := a.byID[step.Args[0]].Data.(*graph.Check); ok && c.CompetingFailure != nil {
					related(*c.CompetingFailure)
					label := c.CompetingFailureLabel
					if label == "" {
						label = fmt.Sprintf("line %d", c.CompetingFailure.Line)
					}
					f.Witness = &Witness{Type: "source_span", Value: label, Cause: "competing_failure", SecondSite: label, Assumptions: "A second failure site inside this expected-failure scope can satisfy the broad expectation."}
				}
			}
			if step.Op == "positive_constant" && len(step.Args) == 1 {
				if c, ok := a.byID[step.Args[0]].Data.(*graph.Check); ok {
					f.Witness = &Witness{Type: "source_span", Value: positiveConstantCause(c), Cause: positiveConstantCauseKey(c), CallName: positiveConstantCallName(c), Assumptions: "This check passes unconditionally from its operand structure."}
				}
			}
			if step.Op == "iterated_membership" {
				a.membershipSites(step.Args, related)
			}
			if step.Op == "accepts_observation" && len(step.Args) == 2 {
				if x, ok := a.answers[step.Op+":"+step.Args[0]+step.Args[1]]; ok {
					var obs *observation
					if n := a.byID[step.Args[0]]; n != nil {
						obs, _ = n.Data.(*observation)
					}
					rejKind, groundSpan := a.rejectingKindForObservationWitness(obs, x)
					assumption := "Replay only the checks on this result, holding independent results fixed."
					groundSite := ""
					if groundSpan.Path != "" {
						related(groundSpan)
						groundSite = fmt.Sprintf("%s:%d", groundSpan.Path, groundSpan.Line)
						assumption += " Grounded by sibling expectation at " + groundSite + "."
					}
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Cause: step.Args[1], RejectingKind: rejKind, GroundSite: groundSite, Assumptions: assumption}
					switch step.Args[1] {
					case "identity", "duplicate", "reversed":
						f.Witness.Assumptions += " Assume standard string operations on a text result."
						for _, arg := range a.byID[step.Args[0]].Data.(*observation).result.Args {
							related(arg.Span)
						}
					case "zero_size":
						f.Witness.Assumptions = "Assume standard size semantics. Both zero and one satisfy every bound on this result."
					}
					if x.Kind == "membership" {
						f.Witness.Assumptions += " The result type is unresolved. The alternatives assume standard substring or sequence membership."
					}
					substitutions = append(substitutions, step.Args[1]+" ("+x.Kind+") "+strconv.Quote(x.Raw))
					if !slices.Contains(assumptions, f.Witness.Assumptions) {
						assumptions = append(assumptions, f.Witness.Assumptions)
					}
				}
			}
			if w := a.relationEvidence(step); w != nil {
				f.Witness = w
			}
			if step.Op == "accepts_family" && len(step.Args) == 2 {
				if x, ok := a.answers[step.Op+":"+step.Args[0]+step.Args[1]]; ok {
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Assumptions: "Replayed against all modeled cases in this family."}
					if n := a.byID[step.Args[0]]; n != nil {
						if members, ok := n.Data.(*[]*graph.Test); ok {
							for _, member := range *members {
								related(member.Span)
							}
						}
					}
				}
			}
			if step.Op == "file_constant" && len(step.Args) == 2 {
				if x, ok := a.answers[step.Args[1]+"file_constant"]; ok {
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Assumptions: "Replayed against supported direct checks of this production definition in this file. Indirect and external uses may constrain it further."}
				}
			}
			if (step.Op == "accepts_comparison" || step.Op == "accepts_effect" || step.Op == "accepts" || step.Op == "accepts_pair") && len(step.Args) >= 2 {
				k := len(step.Args)
				if x, ok := a.answers[step.Op+":"+step.Args[k-2]+step.Args[k-1]]; ok {
					rej := ""
					if step.Op == "accepts_comparison" {
						rej = "presence"
					} else if step.Op == "accepts_effect" {
						rej = "effect"
					}
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Cause: step.Args[k-1], RejectingKind: rej, Assumptions: "Replayed on supported predicates. Unknown behavior may add constraints."}
					if step.Op == "accepts_comparison" {
						f.Witness.Assumptions = "Assume standard nullable lookup behavior and both results absent. This witness concerns only the equality."
					}
					if step.Op == "accepts_effect" {
						f.Witness.Assumptions = "Hold the returned value fixed and omit the recorded write. The witness covers this test only."
					}
				}
			}
		}
		if len(substitutions) > 1 {
			values := strings.Join(substitutions, "\n")
			if len(values) > 16384 {
				r.cut(g, "combined replacement evidence exceeds limit")
				continue
			}
			f.Witness = &Witness{Type: "alternatives", Value: values, Assumptions: "Each example passes separately. " + strings.Join(assumptions, " ")}
		}
		if m.Rule.Scope == "change" {
			for key := range a.nodes {
				if c, ok := key.(*change); ok {
					related(c.before.Span)
					if len(c.removed) > 0 {
						f.Evidence += ". Removed " + clip(c.removed[0].Expr)
						related(c.removed[0].Span)
					}
					if len(c.added) > 0 {
						f.Evidence += ". Added " + clip(c.added[0].Expr)
						related(c.added[0].Span)
					}
					if val, ok := data.(*graph.Value); ok {
						if x, ok := literal(val); ok {
							f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Assumptions: "Accepted by current checks and rejected by the base."}
						}
					}
				}
			}
		}
		if m.Rule.Witness == "typed_value" && f.Witness == nil {
			r.Run.Unknown++
			continue
		}
		if f.Evidence == "" {
			f.Evidence = m.Rule.Risk
		}
		if f.Witness == nil {
			f.Witness = &Witness{Type: m.Rule.Witness, Value: f.Evidence, Assumptions: "Scope limited to the matched graph relations."}
		}
		if path, ok := data.(*graph.Path); ok {
			for _, op := range path.Assumptions {
				f.Witness.AssumedCalls = append(f.Witness.AssumedCalls, AssumedCall{Name: clip(op.Name), Span: op.Span})
			}
			if len(path.Visits) > 0 {
				for _, visit := range path.Visits {
					if visit.Iterations == 0 && a.nodes[visit.Loop] != nil {
						f.loopKeys = append(f.loopKeys, a.nodes[visit.Loop].ID)
					}
				}
				f.Witness.Assumptions = "Modeled path. A dynamic iterable may be empty unless an independent invariant rules that out."
			}
		}
		f.dedupKey = digest(m.Rule.ID, m.Rule.Scope, m.Subject.ID, f.Span.Path, strconv.Itoa(f.Span.Start), strconv.Itoa(f.Span.End), f.Witness.Value, f.Evidence)
		if slices.ContainsFunc(g.Findings, func(prev Finding) bool { return prev.dedupKey == f.dedupKey }) {
			continue
		}
		f.ID = digest(m.Rule.ID, g.ID, bindingKey(data, f))
		g.Findings = append(g.Findings, f)
	}
}

func canonicalBinding(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func bindingKey(data any, f Finding) string {
	switch v := data.(type) {
	case *graph.Check:
		return digest("check", v.Kind, v.Variant, canonicalBinding(v.Expr))
	case *graph.Path:
		parts := []string{"path", fmt.Sprint(v.TookThen), fmt.Sprint(v.EarlyReturn), fmt.Sprint(v.CaughtFailure), fmt.Sprint(len(v.Checks))}
		if v.Guard != nil {
			parts = append(parts, canonicalBinding(v.Guard.Raw))
		}
		for _, visit := range v.Visits {
			parts = append(parts, fmt.Sprintf("iter:%d", visit.Iterations))
		}
		for _, op := range v.Assumptions {
			parts = append(parts, "assume:"+canonicalBinding(op.Name))
		}
		return digest(parts...)
	case *graph.Operation:
		return digest("op", canonicalBinding(v.Name), v.Target)
	case *graph.Value:
		return digest("val", v.Kind, canonicalBinding(v.Raw))
	case *graph.Loop:
		elem := ""
		if v.Element != nil {
			elem = canonicalBinding(v.Element.Raw)
		}
		return digest("loop", elem)
	case *graph.Effect:
		subj := ""
		if v.Subject != nil {
			subj = canonicalBinding(v.Subject.Raw)
		}
		return digest("effect", v.Kind, subj)
	case *observation:
		raw := ""
		if v.result != nil {
			raw = canonicalBinding(v.result.Raw)
		}
		return digest("obs", raw)
	case *constraintObservation:
		parts := []string{"cobs", v.kind}
		if v.operation != nil {
			parts = append(parts, canonicalBinding(v.operation.Name))
		}
		if v.check != nil {
			parts = append(parts, canonicalBinding(v.check.Expr))
		}
		return digest(parts...)
	case *checkPair:
		return digest("checkpair", canonicalBinding(v.a.Expr), canonicalBinding(v.b.Expr))
	case *casePair:
		return digest("casepair", v.a.Name, v.b.Name)
	case *loss:
		parts := []string{"loss", canonicalBinding(v.candidate)}
		if v.before != nil && v.before.operation != nil {
			parts = append(parts, canonicalBinding(v.before.operation.Name))
		}
		return digest(parts...)
	}
	return digest(f.Rule.Scope, canonicalBinding(f.Evidence))
}

func (f *Finding) addSite(s graph.Span) {
	if s.Path == "" || s == f.Span || slices.Contains(f.Related, s) {
		return
	}
	if len(f.Related) < 128 {
		f.Related = append(f.Related, s)
	} else {
		f.Omitted++
	}
}

func positiveConstantCauseKey(c *graph.Check) string {
	if c == nil {
		return "constant_condition"
	}
	if c.Kind == "truthy" && len(c.Operands) >= 1 && c.Operands[0] != nil && c.Operands[0].AlwaysTruthy {
		op := c.Operands[0]
		switch {
		case op.Kind == "call" && !op.Awaited && op.Origin != nil:
			return "unawaited_call"
		case op.Kind == "collection":
			return "tuple_literal"
		case op.Kind == "member" || op.Kind == "id":
			return "method_reference"
		default:
			return "always_truthy"
		}
	}
	if (c.Kind == "prefix" || c.Kind == "suffix" || c.Kind == "contains") && len(c.Operands) == 2 {
		if affix, ok := graph.TextArgument(c.Operands[1]); ok && affix == "" {
			return "empty_affix"
		}
	}
	if c.Kind == "constant" && c.Variant == "always_true" {
		if len(c.Operands) == 1 && c.Operands[0] != nil {
			switch c.Operands[0].Kind {
			case "text":
				return "string_literal"
			case "number":
				return "number_literal"
			case "collection":
				return "tuple_literal"
			}
		}
		if strings.Contains(c.Expr, " or ") || strings.Contains(c.Expr, "||") {
			return "disjunction"
		}
		return "constant_condition"
	}
	return "boolean_literal"
}

func positiveConstantCallName(c *graph.Check) string {
	if c == nil || len(c.Operands) == 0 || c.Operands[0] == nil {
		return ""
	}
	op := c.Operands[0]
	if op.Origin != nil && op.Origin.Name != "" {
		return op.Origin.Name
	}
	return ""
}

func positiveConstantCause(c *graph.Check) string {
	if c == nil {
		return "constant condition always passes"
	}
	if c.Kind == "truthy" && len(c.Operands) >= 1 && c.Operands[0] != nil && c.Operands[0].AlwaysTruthy {
		op := c.Operands[0]
		switch {
		case op.Kind == "call" && !op.Awaited && op.Origin != nil:
			return "un-awaited coroutine or async result is always truthy"
		case op.Kind == "collection":
			return "non-empty tuple or collection literal is always truthy"
		case op.Kind == "member" || op.Kind == "id":
			return "function or method reference is always truthy"
		default:
			return "operand is always truthy by construction"
		}
	}
	if (c.Kind == "prefix" || c.Kind == "suffix" || c.Kind == "contains") && len(c.Operands) == 2 {
		if affix, ok := graph.TextArgument(c.Operands[1]); ok && affix == "" {
			return "empty affix matches every string"
		}
	}
	if c.Kind == "constant" && c.Variant == "always_true" {
		if len(c.Operands) == 1 && c.Operands[0] != nil {
			switch c.Operands[0].Kind {
			case "text":
				return "string literal is always truthy"
			case "number":
				return "non-zero number literal is always truthy"
			case "collection":
				return "non-empty tuple or collection literal is always truthy"
			}
		}
		if strings.Contains(c.Expr, " or ") || strings.Contains(c.Expr, "||") {
			return "disjunction contains a constant truthy branch"
		}
		return "constant condition always evaluates to true"
	}
	return "literal boolean constant always passes"
}

const maxReplayCandidateLen = 16

func normalizedTypeKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "str", "string":
		return "text"
	case "int", "float", "number", "i32", "i64", "u32", "u64":
		return "number"
	case "list", "array", "vec", "slice":
		return "collection"
	case "bool", "boolean":
		return "bool"
	}
	return ""
}

func sizeConstraintOp(kind string) (string, bool) {
	switch kind {
	case "equal":
		return "length", true
	case "not_equal":
		return "length_ne", true
	case "gt":
		return "length_gt", true
	case "ge":
		return "length_ge", true
	case "lt":
		return "length_lt", true
	case "le":
		return "length_le", true
	}
	return "", false
}

func flipComparison(kind string) string {
	switch kind {
	case "gt":
		return "lt"
	case "ge":
		return "le"
	case "lt":
		return "gt"
	case "le":
		return "ge"
	default:
		return kind
	}
}

func lowerCheckOnSubject(c *graph.Check, subject *graph.Value) (constraint, bool) {
	if c == nil || subject == nil || len(c.Controls) > 0 || len(c.Operands) == 0 {
		return constraint{}, false
	}
	if c.Kind == "type" && c.Variant != "negated" && len(c.Operands) >= 2 && graph.SameView(c.Operands[0], subject) {
		if k := normalizedTypeKind(c.Operands[1].Raw); k != "" {
			return constraint{op: "type", want: answer{Kind: k}}, true
		}
		return constraint{}, false
	}
	if len(c.Operands) == 2 {
		if s0 := graph.SizeOf(c.Operands[0]); s0 != nil && graph.SameView(s0, subject) {
			if op, ok := sizeConstraintOp(c.Kind); ok {
				if n, ok := literal(c.Operands[1]); ok && n.Kind == "number" {
					return constraint{op: op, want: n}, true
				}
			}
			return constraint{}, false
		}
		if s1 := graph.SizeOf(c.Operands[1]); s1 != nil && graph.SameView(s1, subject) {
			if op, ok := sizeConstraintOp(flipComparison(c.Kind)); ok {
				if n, ok := literal(c.Operands[0]); ok && n.Kind == "number" {
					return constraint{op: op, want: n}, true
				}
			}
			return constraint{}, false
		}
	}
	v, p, ok := lower(c)
	if !ok || !graph.SameView(v, subject) {
		return constraint{}, false
	}
	return p, true
}

func boundedCandidatesForKind(kind string, checks []constraint) []answer {
	switch kind {
	case "collection":
		out := make([]answer, 0, maxReplayCandidateLen+1)
		out = append(out, answer{Kind: "collection", Raw: "[]"})
		for n := 1; n <= maxReplayCandidateLen; n++ {
			elems := make([]string, n)
			for i := range elems {
				elems[i] = `""`
			}
			out = append(out, answer{Kind: "collection", Raw: "[" + strings.Join(elems, ", ") + "]"})
		}
		return out
	case "text":
		out := make([]answer, 0, maxReplayCandidateLen+1)
		for n := 0; n <= maxReplayCandidateLen; n++ {
			out = append(out, answer{Kind: "text", Raw: strings.Repeat("a", n)})
		}
		return out
	case "number":
		out := []answer{number(0), number(1), number(-1)}
		for _, p := range checks {
			if p.want.Kind == "number" {
				out = append(out, boundaries(p.want.int())...)
			}
		}
		return out
	case "bool":
		return []answer{{Kind: "bool", Raw: "false"}, {Kind: "bool", Raw: "true"}}
	}
	return nil
}

// validatedAlternativeForObservation constructs a bounded candidate and
// replays it against EVERY check referencing or depending on v.result in the
// owning test. Abstains (false) on unmodeled constraints, mixed content checks,
// type mismatches, or unbounded lengths (> maxReplayCandidateLen).
func (a *arena) validatedAlternativeForObservation(v *constraintObservation) (answer, bool) {
	if a == nil || v == nil || v.uncertain || v.operation == nil || v.result == nil || v.result.Unknown || v.result.Killed {
		return answer{}, false
	}
	var owner *graph.Test
	for _, t := range a.fileTests {
		if t != nil && slices.Contains(t.Operations, v.operation) {
			owner = t
			break
		}
	}
	if owner == nil || owner.Skipped || !owner.ChecksClosed() || !owner.Supports(v.result) || len(owner.Checks) > 256 {
		return answer{}, false
	}
	return replayAlternativeForSubject(a, owner, v.result, v.kind)
}

func replayAlternativeForSubject(a *arena, owner *graph.Test, subject *graph.Value, obsKind string) (answer, bool) {
	if owner == nil || subject == nil || subject.Unknown || subject.Killed || !owner.ChecksClosed() {
		return answer{}, false
	}
	d := domain{subject: subject, kind: subject.Type}
	for _, c := range owner.Checks {
		if c == nil || c.Inert || c.Idle {
			continue
		}
		touches := false
		for _, arg := range c.Operands {
			if arg == nil {
				continue
			}
			if graph.SameView(arg, subject) {
				touches = true
				break
			}
			if sz := graph.SizeOf(arg); sz != nil && graph.SameView(sz, subject) {
				touches = true
				break
			}
			if a != nil {
				dep := a.depends(arg, subject)
				if dep == query.Unknown {
					return answer{}, false
				}
				if dep == query.True {
					touches = true
					break
				}
			}
		}
		if !touches {
			continue
		}
		p, ok := lowerCheckOnSubject(c, subject)
		if !ok {
			// An unmodeled or projection check (e.g. x[0] == "a") constrains
			// subject; withhold any unverified candidate.
			return answer{}, false
		}
		if p.op == "type" {
			if d.kind != "" && d.kind != p.want.Kind {
				return answer{}, false
			}
			d.kind = p.want.Kind
		}
		d.checks = append(d.checks, p)
	}
	if len(d.checks) == 0 {
		return answer{}, false
	}
	if d.kind == "" {
		switch obsKind {
		case "cardinality", "length", "size":
			d.kind = "collection"
		case "presence", "present":
			d.kind = "text"
		default:
			return answer{}, false
		}
	}
	for _, cand := range boundedCandidatesForKind(d.kind, d.checks) {
		if d.replay(cand) == query.True {
			return cand, true
		}
	}
	return answer{}, false
}
