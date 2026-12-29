package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/display"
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
	case *graph.Check:
		return clip(v.Expr)
	case *graph.Value:
		if v.Kind == "slot" && v.Origin != nil {
			if i := slices.Index(v.Origin.Results, v); i >= 0 {
				return clip(fmt.Sprintf("result %d of %s", i+1, evidence(v.Origin)))
			}
		}
		return clip(v.Key())
	case *graph.Operation:
		return clip(v.Name + "(" + strings.Join(strings.Split(valuesKey(v.Arguments, false), "\x00"), ", ") + ")")
	case *graph.Test:
		return v.Name
	case *casePair:
		if v.a.Path != v.b.Path {
			return clip(v.a.Path + " / " + v.a.Name + " → " + v.b.Path + " / " + v.b.Name)
		}
		return clip(v.a.Name + " → " + v.b.Name)
	case *graph.Loop:
		if source, _ := v.ElementSource(); source != nil {
			return evidence(source)
		}
	case *graph.Path:
		var events []string
		if v.Guard != nil && v.Guard.Raw != "" {
			events = append(events, fmt.Sprintf("branch %s = %t", clip(v.Guard.Raw), v.TookThen))
		}
		for _, i := range v.Visits {
			unit := "iterations"
			if i.Iterations == 1 {
				unit = "iteration"
			}
			events = append(events, fmt.Sprintf("%d modeled %s at %s:%d", i.Iterations, unit, i.Loop.Path, i.Loop.Line))
		}
		if v.HasExit("return") {
			events = append(events, "early return")
		}
		if len(v.Checks) == 0 {
			events = append(events, "no modeled checks")
		}
		return strings.Join(events, ", ")
	}
	return ""
}

// A replay blocked by another use also identifies the site in the report.
func (gap replayGap) limitation(rule, path string) string {
	return rule + " withheld: " + gap.describe(path)
}

func (r *Report) withhold(g *Group, reason string) {
	if !slices.Contains(g.Reasons, reason) {
		g.because(reason, causeUnevaluatedUse)
		r.Run.Unknowns.Causes[causeUnevaluatedUse]++
		r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", display.Path(g.Declaration.Path), g.Declaration.Line, reason))
	}
}

const causeUnevaluatedUse = "unevaluated use of the observed result"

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

// checkOf is the check that a finding is about.
func checkOf(data any) *graph.Check {
	switch v := data.(type) {
	case *graph.Check:
		return v
	case *constraintObservation:
		return v.check
	}
	return nil
}

func (r *Report) collect(g *Group, a *arena, result query.Result) {
	r.undecided(result.Unknown, result.Open...)
	r.collectCuts(g, a, result.Cuts)
	for _, m := range result.Matches {
		reason, use := g.collectMatch(a, m, nil)
		if reason != "" {
			r.undecided(1, query.Gap{Rule: m.Rule.ID, Name: reason})
		}
		if use != nil {
			r.withhold(g, use.limitation(m.Rule.ID, g.Declaration.Path))
		}
	}
}

// Base comparison and explanation need finalized identities without scan totals.
func (g *Group) collectMatches(a *arena, matches []query.Match, transfers *calleeTransfers) {
	for _, m := range matches {
		g.collectMatch(a, m, transfers)
	}
}

// collectMatch returns the withholding cause and any use that blocked replay.
func (g *Group) collectMatch(a *arena, m query.Match, transfers *calleeTransfers) (string, *replayGap) {
	data := m.Subject.Data
	if c := checkOf(data); c != nil && a.checkOwner[c].OnlyPerhapsRuns(c) {
		return "check may not run", nil
	}
	f := Finding{Binding: a.binding(data), Rule: m.Rule, Proof: m.Proof}
	f.Rule.Examples = nil
	var caught *graph.Exit
	if m.Rule.Witness == "feasible_path" {
		var path *graph.Path
		path, caught = a.pathWitness(m)
		if path == nil {
			return "no path witness for the selected subject", nil
		}
		f.addPath(data, g.Declaration, path, caught)
	} else {
		f.Span, f.Evidence = location(data), evidence(data)
	}
	if f.Span.Path == "" {
		f.Span = g.Declaration
	}
	related := f.addSite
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
		f.Witness = &Witness{Type: "revision_pair", Value: v.candidate, Validated: true, ValidatedValue: v.candidate, RejectingKind: rejKind, CallName: callName, Assumptions: "Under standard value semantics, the original result and this alternative satisfy all revised checks. The base equality rejects the alternative."}
	case *constraintObservation:
		proof, gap, ok := replayConstraintObservation(a, v)
		if !ok {
			if m.Rule.Claim == "admits" {
				if gap.at.Path != "" {
					return gap.reason, &gap
				}
				return gap.reason, nil
			}
			observationSites(v, related)
			break
		}
		observationSites(v, related)
		trace := v.says()
		if v.check != nil {
			trace += ", independent expectation = " + string(v.independent)
		}
		var callName string
		if v.operation != nil {
			callName = v.operation.Name
		}
		alt := proof.first
		if proof.second.Kind != "" {
			f.Witness = proof.witness()
			f.Witness.Value += "; " + trace
			f.Witness.Cause, f.Witness.CallName = v.kind, callName
			break
		}
		assumptions := "Local to this operation and its modeled uses in this test. This alternative satisfies every modeled check on this result."
		if v.part.v != nil {
			assumptions = "Local to this operation and its modeled uses in this test. The alternative stands for " + v.part.v.Raw + " and satisfies every modeled check on it."
		}
		if alt.Kind == "collection" {
			assumptions += " Element kinds follow the literal result, not a declared element type."
		}
		f.Witness = &Witness{Type: "observation_trace", traceText: alt.Kind == "text", Validated: true, ValidatedValue: alt.Raw, Cause: v.kind, CallName: callName, Assumptions: assumptions}
		shown, _ := f.Witness.Example()
		f.Witness.Value = trace + "; alternative " + shown
	case *casePair:
		related(v.a.Span)
	case *graph.Check:
		related(v.CallSite)
		for _, op := range v.Operands {
			related(op.Span)
		}
	}
	subjectCheck, _ := data.(*graph.Check)
	var (
		hasRootFailure bool
		matchedRegions []*graph.Region
		fallibleOps    []*graph.Operation
	)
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
				f.Witness = &Witness{Type: proof.Kind, Value: proof.Raw, Validated: true, ValidatedValue: proof.Raw, CallName: proof.operation, Assumptions: proof.assumption}
				f.Evidence = clip(proof.operation + " can give the same answer for every item")
				f.ReplayScope = "loop"
				f.loopKeys = []string{step.Args[1]}
				for _, c := range l.Checks {
					related(c.Span)
				}
				for _, span := range proof.sites {
					related(span)
				}
			}
		}
		if step.Op == "accepts_empty_collection" && len(step.Args) == 2 {
			if x, ok := a.answers[step.Op+":"+strings.Join(step.Args, ":")]; ok {
				f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Assumptions: "Replayed empty collection [] against every modeled check on this result. Iterations and universal quantifiers over it hold vacuously."}
				t := a.byID[step.Args[0]].Data.(*graph.Test)
				val := a.byID[step.Args[1]].Data.(*graph.Value)
				for _, l := range t.Loops {
					if loopEmptyBehavior(a.depends, l.Guard, val) == loopEmptyOnEmpty {
						related(l.Span)
						for _, c := range l.Checks {
							related(c.Span)
						}
					}
				}
				for _, c := range t.Checks {
					if len(c.Operands) > 0 && c.Operands[0].Kind == "quantifier" && len(c.Operands[0].Args) == 2 && iteratesEmpty(c.Operands[0].Args[0], val, 0) {
						related(c.Span)
					}
				}
			}
		}
		switch step.Op {
		case "root_failure":
			if len(step.Args) == 1 && subjectCheck != nil {
				if n := a.byID[step.Args[0]]; n != nil && n.Data == subjectCheck {
					hasRootFailure = true
				}
			}
		case "region_kind":
			if len(step.Args) == 2 && step.Args[1] == "expected_failure" && subjectCheck != nil {
				if n := a.byID[step.Args[0]]; n != nil {
					if r, ok := n.Data.(*graph.Region); ok && slices.Contains(r.Checks, subjectCheck) && !slices.Contains(matchedRegions, r) {
						matchedRegions = append(matchedRegions, r)
					}
				}
			}
		case "fallible", "compatible_failure":
			if len(step.Args) >= 1 {
				if n := a.byID[step.Args[0]]; n != nil {
					if op, ok := n.Data.(*graph.Operation); ok && !slices.Contains(fallibleOps, op) {
						fallibleOps = append(fallibleOps, op)
					}
				}
			}
		}
		if subjectCheck != nil && f.Witness == nil {
			switch step.Op {
			case "check_operator":
				if len(step.Args) == 2 && step.Args[1] == "constant" && a.byID[step.Args[0]] != nil && a.byID[step.Args[0]].Data == subjectCheck {
					f.Witness = positiveConstantWitness(subjectCheck)
				}
			case "truthy_object":
				if len(step.Args) == 1 && len(subjectCheck.Operands) >= 1 && a.byID[step.Args[0]] != nil && a.byID[step.Args[0]].Data == subjectCheck.Operands[0] {
					f.Witness = positiveConstantWitness(subjectCheck)
				}
			case "empty_value":
				if len(step.Args) == 1 && (subjectCheck.Kind == "prefix" || subjectCheck.Kind == "suffix" || subjectCheck.Kind == "contains") && len(subjectCheck.Operands) >= 2 && a.byID[step.Args[0]] != nil && a.byID[step.Args[0]].Data == subjectCheck.Operands[1] {
					f.Witness = positiveConstantWitness(subjectCheck)
				}
			}
		}
		if step.Op == "iterated_membership" {
			a.membershipSites(step.Args, related)
		}
		if step.Op == "consistent" && len(step.Args) == 3 && f.Witness == nil {
			if x, ok := a.answers[step.Op+":"+step.Args[1]+":"+step.Args[2]]; ok {
				f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Validated: true, ValidatedValue: x.Raw, Cause: "argument", Assumptions: "Replayed against every modeled check that depends on this result (including aliases), holding unrelated checks fixed."}
			}
		}
		if step.Op == "accepts" && len(step.Args) == 3 {
			if x, ok := a.answers[step.Op+":"+step.Args[1]+step.Args[2]]; ok {
				f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Validated: true, ValidatedValue: x.Raw, Cause: step.Args[2], Assumptions: "Replayed on supported predicates. Unknown behavior may add constraints."}
			}
		}
	}
	if len(matchedRegions) > 0 && (hasRootFailure || len(fallibleOps) >= 2) {
		inMatchedRegion := func(op *graph.Operation) bool {
			for _, r := range matchedRegions {
				if slices.Contains(r.Operations, op) {
					return true
				}
			}
			return false
		}
		var scopedFallible []*graph.Operation
		for _, op := range fallibleOps {
			if inMatchedRegion(op) {
				scopedFallible = append(scopedFallible, op)
			}
		}
		if len(scopedFallible) >= 2 {
			// Report both distinct fallible operations inside the matched check's
			// own expected-failure region without guessing which call was intended.
			first, second := scopedFallible[0], scopedFallible[1]
			related(first.Span)
			related(second.Span)
			labelFirst := first.Name
			if labelFirst == "" {
				labelFirst = fmt.Sprintf("line %d", first.Span.Line)
			}
			labelSecond := second.Name
			if labelSecond == "" {
				labelSecond = fmt.Sprintf("line %d", second.Span.Line)
			}
			label := labelFirst + "; " + labelSecond
			assumption := "At least two distinct operations with compatible modeled failure exits share this expected-failure scope."
			if hasRootFailure {
				assumption = "At least two distinct operations with modeled failure exits share this expected-failure scope."
			}
			f.Witness = &Witness{Type: "source_span", Value: label, Assumptions: assumption}
		}
	}
	var subjectKey string
	var revisionInputs []*graph.Value
	if a.comparison != nil {
		subjectKey, revisionInputs = a.revisionEvidence(&f, m)
	}
	if m.Rule.Witness == "typed_value" && f.Witness == nil {
		return "no value is confirmed to pass every check", nil
	}
	if f.Evidence == "" {
		f.Evidence = m.Rule.Risk
	}
	if f.Witness == nil {
		f.Witness = &Witness{Type: m.Rule.Witness, Value: f.Evidence}
	}
	if path, ok := data.(*graph.Path); ok && caught == nil {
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
		return "", nil
	}
	// A revision is identified by the changed checks. Its replayed
	// example illustrates the change but does not identify it.
	var inputs []*graph.Value
	if subjectKey == "" {
		subjectKey = bindingKey(data, f, g.Declaration.Path)
		inputs = subjectInputs(data)
		switch v := data.(type) {
		case *graph.Check:
			f.unkeyed = v.ExpressionHash == [32]byte{}
		case *constraintObservation:
			f.unkeyed = v.check != nil && v.check.ExpressionHash == [32]byte{}
		}
	} else {
		inputs = revisionInputs
	}
	key := findingKey{subject: subjectKey}
	if len(inputs) > 0 {
		key.inputs, _ = operandKey(inputs, nil)
		f.unkeyed = key.inputs == ""
	}
	if g.Change != "" && m.Rule.Scope != "change" {
		f.subject = data
	}
	f.Assumed = a.assumed(data, m.Proof)
	if g.pending != nil {
		g.pending.keys = append(g.pending.keys, key)
	} else {
		key.apply(g.ID, &f)
		if transfers != nil {
			transfers.note(data, f, g.ID, g.Declaration.Path)
		}
	}
	g.Findings = append(g.Findings, f)
	return "", nil
}

// Keep the coarse identity even when resolved inputs distinguish findings.
// An uncertain base candidate can lack those inputs.
type findingKey struct{ subject, inputs string }

func (k findingKey) apply(owner string, f *Finding) {
	k.subject = digest(f.Rule.ID, owner, k.subject)
	f.key, f.ID = k, k.subject
	if k.inputs != "" {
		f.ID = digest(k.subject, k.inputs)
	}
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '$' || b >= 0x80
}

func canonicalBinding(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	var last byte
	space := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			if out.Len() > 0 {
				space = true
			}
			continue
		}
		if space {
			if (isWordByte(last) && isWordByte(c)) || (last == c && (c == '+' || c == '-')) {
				out.WriteByte(' ')
			}
			space = false
		}
		if c == '"' || c == '\'' || c == '`' {
			quote := c
			out.WriteByte(c)
			for i++; i < len(s); i++ {
				ch := s[i]
				out.WriteByte(ch)
				if ch == '\\' && quote != '`' && i+1 < len(s) {
					i++
					out.WriteByte(s[i])
					continue
				}
				if ch == quote {
					break
				}
			}
			last = quote
			continue
		}
		out.WriteByte(c)
		last = c
	}
	return out.String()
}

// bindingKey identifies a claim's subject within its owner, without line
// numbers. The path is the owner's own file.
func bindingKey(data any, f Finding, path string) string {
	switch v := data.(type) {
	case *graph.Check:
		variant := v.Variant
		if v.Kind == "throws" && (variant == "root_failure" || variant == "unknown_failure") {
			variant = ""
		}
		return digest("check", v.Kind, variant, string(v.ExpressionHash[:]))
	case *graph.Path:
		parts := []string{"path", fmt.Sprint(v.TookThen), fmt.Sprint(v.HasExit("return")), fmt.Sprint(v.HasCaughtFailure()), fmt.Sprint(len(v.Checks))}
		if v.Guard != nil {
			parts = append(parts, canonicalBinding(v.Guard.Raw))
		}
		for _, visit := range v.Visits {
			parts = append(parts, fmt.Sprintf("iter:%d", visit.Iterations))
			if visit.Loop != nil && visit.Loop.Guard != nil {
				parts = append(parts, "loop:"+canonicalBinding(visit.Loop.Guard.Raw))
			}
		}
		for _, op := range v.Assumptions {
			parts = append(parts, "assume:"+canonicalBinding(op.Name))
		}
		return digest(parts...)
	case *graph.Operation:
		return fileMoves(nil).operationKey(v, path)
	case *graph.Value:
		// The operand key includes position and, for an unfixed slot,
		// the binding. The whole assignment is not a result's name.
		if v.Kind == "slot" && v.Origin != nil {
			return digest("val", v.Kind, v.Origin.Name)
		}
		// Keep the origin independent of layout around its arguments.
		if v.Origin != nil && v.Name != "" {
			return digest("val", v.Kind, v.Name)
		}
		return digest("val", v.Kind, canonicalBinding(v.Raw))
	case *graph.Loop:
		elem := ""
		if v.Element != nil {
			elem = canonicalBinding(v.Element.Raw)
		}
		return digest("loop", elem)
	case *constraintObservation:
		parts := []string{"cobs", v.kind}
		if v.operation != nil {
			parts = append(parts, canonicalBinding(v.operation.Name))
		}
		if v.check != nil {
			parts = append(parts, string(v.check.ExpressionHash[:]))
		}
		return digest(parts...)
	case *casePair:
		return digest("casepair")
	case *graph.Test:
		return digest("case")
	case *loss:
		parts := []string{"loss", canonicalBinding(v.candidate)}
		if v.before != nil && v.before.operation != nil {
			parts = append(parts, canonicalBinding(v.before.operation.Name))
		}
		return digest(parts...)
	}
	if f.Evidence == "" {
		f.Evidence = evidence(data)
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

// Custom rules can ask about an operand without proving the assertion
// passes. Keep ordinary source evidence unless the check itself proves it.
func positiveConstantWitness(c *graph.Check) *Witness {
	cause, value := positiveConstantCause(c)
	if cause == "" {
		return nil
	}
	return &Witness{Type: "source_span", Value: value, Cause: cause, CallName: positiveConstantCallName(c), Assumptions: "This check passes unconditionally from its operand structure."}
}

func positiveConstantCallName(c *graph.Check) string {
	if c == nil || len(c.Operands) == 0 || c.Operands[0] == nil {
		return ""
	}
	op := c.Operands[0]
	if op.Kind == "pending" {
		return op.Name
	}
	if op.Origin != nil && op.Origin.Name != "" {
		return op.Origin.Name
	}
	return ""
}

func collectionCause(v *graph.Value) (string, string) {
	if possible, known := graph.EmptyIteration(v); known && !possible {
		return "collection_literal", "non-empty collection literal is always truthy"
	}
	return "collection_literal", "this collection literal is always truthy"
}

func positiveConstantCause(c *graph.Check) (string, string) {
	if c == nil || len(c.Operands) == 0 || c.Operands[0] == nil {
		return "", ""
	}
	// Some operators have no opposite, so negation remains on the check.
	// Only constant checks below interpret a non-default variant.
	if c.Kind != "constant" && c.Variant != "" {
		return "", ""
	}
	op := c.Operands[0]
	if (c.Kind == "prefix" || c.Kind == "suffix" || c.Kind == "contains") && len(c.Operands) == 2 {
		if affix, ok := graph.TextArgument(c.Operands[1]); ok && affix == "" && knownTextValue(op) {
			return "empty_affix", "empty affix matches every string"
		}
	}
	if len(c.Operands) != 1 {
		if c.Kind == "constant" && c.Variant == "always_true" {
			return "constant_condition", "constant condition always evaluates to true"
		}
		return "", ""
	}
	if c.Kind == "truthy" && op.TruthByConstruction() && !op.Unknown {
		if op.Truth == graph.HandleTruth {
			return "async_handle", "the asynchronous handle is truthy regardless of the outcome"
		}
		return "always_truthy", "operand is always truthy by construction"
	}
	if c.Kind != "constant" {
		return "", ""
	}
	if c.Variant != "always_true" {
		x, ok := literal(op)
		if ok && x.Kind == "bool" && ((x.Raw == "true" && c.Variant == "") || (x.Raw == "false" && c.Variant == "negated")) {
			return "boolean_literal", "literal boolean constant always passes"
		}
		return "", ""
	}
	switch op.Kind {
	case "text":
		return "string_literal", "string literal is always truthy"
	case "number":
		return "number_literal", "non-zero number literal is always truthy"
	case "collection":
		return collectionCause(op)
	case "expression":
		if disjunctionOperator(op.Name) {
			return "disjunction", "disjunction contains a constant truthy branch"
		}
	}
	return "constant_condition", "constant condition always evaluates to true"
}
