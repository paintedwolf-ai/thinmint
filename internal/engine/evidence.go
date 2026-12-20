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
			if alt, ok := alternativeForObservation(v); ok {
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
					assumptions := "Replay only the checks on this result, holding independent results fixed."
					groundSite := ""
					if groundSpan.Path != "" {
						related(groundSpan)
						groundSite = fmt.Sprintf("%s:%d", groundSpan.Path, groundSpan.Line)
						assumptions += " Grounded by sibling expectation at " + groundSite + "."
					}
					f.Witness = &Witness{Type: x.Kind, Value: x.Raw, ValidatedValue: x.Raw, Cause: step.Args[1], RejectingKind: rejKind, GroundSite: groundSite, Assumptions: assumptions}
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

func alternativeForObservation(v *constraintObservation) (answer, bool) {
	if v == nil || v.check == nil {
		return answer{}, false
	}
	c := v.check
	switch v.kind {
	case "cardinality", "length", "size":
		for _, op := range c.Operands {
			if op == nil {
				continue
			}
			if n, err := strconv.Atoi(strings.TrimSpace(op.Raw)); err == nil && n >= 0 {
				if n == 0 {
					return answer{Kind: "collection", Raw: "[]"}, true
				}
				if n <= 4 {
					elems := make([]string, n)
					for i := range elems {
						elems[i] = `""`
					}
					return answer{Kind: "collection", Raw: "[" + strings.Join(elems, ", ") + "]"}, true
				}
				return answer{Kind: "collection", Raw: fmt.Sprintf("[%d empty elements]", n)}, true
			}
		}
	case "type":
		for _, op := range c.Operands {
			if op == nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(op.Raw)) {
			case "str", "string":
				return answer{Kind: "text", Raw: `""`}, true
			case "int", "float", "number", "i32", "i64", "u32", "u64":
				return answer{Kind: "number", Raw: "0"}, true
			case "list", "array", "vec", "slice":
				return answer{Kind: "collection", Raw: "[]"}, true
			case "dict", "map", "object":
				return answer{Kind: "object", Raw: "{}"}, true
			case "bool", "boolean":
				return answer{Kind: "bool", Raw: "false"}, true
			}
		}
	case "presence", "present":
		return answer{Kind: "text", Raw: `""`}, true
	}
	return answer{}, false
}
