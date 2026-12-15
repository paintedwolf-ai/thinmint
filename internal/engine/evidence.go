package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

func location(x any) graph.Span {
	switch v := x.(type) {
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
		return strings.Join(events, ", ")
	}
	return ""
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
		f := Finding{Rule: m.Rule, Span: location(data), Proof: m.Proof, Evidence: evidence(data)}
		if f.Span.Path == "" {
			f.Span = g.Declaration
		}
		related := func(s graph.Span) {
			if s.Path == "" || s == f.Span || slices.Contains(f.Related, s) {
				return
			}
			if len(f.Related) < 128 {
				f.Related = append(f.Related, s)
			} else {
				f.Omitted++
			}
		}
		for _, s := range extra {
			related(s)
		}
		switch v := data.(type) {
		case *observation:
			related(v.result.Span)
			for _, c := range v.checks {
				related(c.Span)
			}
		case *graph.Path:
			for _, step := range v.Steps {
				related(step)
			}
		case *checkPair:
			related(v.a.Span)
		case *casePair:
			related(v.a.Span)
		case *graph.Check:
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
				}
			}
			if step.Truth != query.True {
				continue
			}
			if spec, ok := valueStrategies[step.Op]; ok && len(step.Args) == 3 {
				if x, valid := a.answers[step.Op+":"+strings.Join(step.Args, ":")]; valid {
					substitutions = append(substitutions, step.Args[2]+" ("+x.Kind+") "+strconv.Quote(x.Raw))
					if !slices.Contains(assumptions, spec.assumption) {
						assumptions = append(assumptions, spec.assumption)
					}
					f.Witness = &Witness{x.Kind, x.Raw, spec.assumption}
					if input := a.byID[step.Args[1]]; input != nil {
						for _, arg := range input.Data.(*graph.Value).Args {
							related(arg.Span)
						}
					}
					if target := a.byID[step.Args[0]]; target != nil {
						if step.Op == "accepts_state" {
							for _, op := range target.Data.(*graph.Test).Operations {
								for _, effect := range op.Effects {
									related(effect.Span)
								}
							}
						}
						for _, c := range target.Data.(*graph.Test).Checks {
							related(c.Span)
						}
					}
				}
			}
			if step.Op == "accepts_iteration" && len(step.Args) == 2 {
				loop := a.byID[step.Args[0]].Data.(*graph.Loop)
				f.Witness = &Witness{"empty iterable", "[]", "Assume execution reaches the final loop with a successful empty result. Earlier setup and sibling status checks remain unchanged."}
				related(loop.Element.Deps[0].Span)
				for _, c := range loop.Checks {
					related(c.Span)
				}
			}
			if step.Op == "iterated_membership" {
				a.membershipSites(step.Args, related)
			}
			if step.Op == "accepts_observation" && len(step.Args) == 2 {
				if x, ok := a.answers[step.Op+":"+step.Args[0]+step.Args[1]]; ok {
					f.Witness = &Witness{x.Kind, x.Raw, "Replay only the checks on this result, holding independent results fixed."}
					if step.Args[1] == "zero_size" {
						f.Witness.Assumptions = "Assume standard size semantics. Both zero and one satisfy every bound on this result."
					}
					if x.Kind == "membership" {
						f.Witness.Assumptions += " The result type is unresolved. The alternatives assume standard substring or sequence membership."
					}
				}
			}
			if w := a.relationEvidence(step); w != nil {
				f.Witness = w
			}
			if (step.Op == "accepts_messages" || step.Op == "accepts_family") && len(step.Args) == 2 {
				if x, ok := a.answers[step.Op+":"+step.Args[0]+step.Args[1]]; ok {
					f.Witness = &Witness{x.Kind, x.Raw, "Replayed against all modeled cases in this family."}
					if step.Op == "accepts_messages" {
						f.Witness.Assumptions = "The same displayed message satisfies every modeled row at this call site. Error identity is unobserved."
					}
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
					f.Witness = &Witness{x.Kind, x.Raw, "Replayed against supported direct checks of this production definition in this file. Indirect and external uses may constrain it further."}
				}
			}
			if (step.Op == "accepts_comparison" || step.Op == "accepts_effect" || step.Op == "accepts_error" || step.Op == "accepts_result" || step.Op == "accepts" || step.Op == "accepts_pair") && len(step.Args) >= 2 {
				k := len(step.Args)
				if x, ok := a.answers[step.Op+":"+step.Args[k-2]+step.Args[k-1]]; ok {
					f.Witness = &Witness{x.Kind, x.Raw, "Replayed on supported predicates. Unknown behavior may add constraints."}
					if step.Op == "accepts_comparison" {
						f.Witness.Assumptions = "Assume standard nullable lookup behavior and both results absent. This witness concerns only the equality."
					}
					if step.Op == "accepts_error" {
						f.Witness.Assumptions = "Hold the displayed message fixed while changing the rejection reason. No modeled check inspects a separate cause."
					}
					if step.Op == "accepts_effect" {
						f.Witness.Assumptions = "Hold the returned value fixed and omit the recorded write. The witness covers this test only."
					}
					if step.Op == "accepts_result" {
						f.Witness.Assumptions = "Replayed on checks of this binding, holding independent results fixed."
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
			f.Witness = &Witness{"alternatives", values, "Each example passes separately. " + strings.Join(assumptions, " ")}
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
							f.Witness = &Witness{x.Kind, x.Raw, "Accepted by current checks and rejected by the base."}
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
			f.Witness = &Witness{m.Rule.Witness, f.Evidence, "Scope limited to the matched graph relations."}
		}
		if path, ok := data.(*graph.Path); ok && len(path.Visits) > 0 {
			f.Witness.Assumptions = "Modeled path. A dynamic iterable may be empty unless an independent invariant rules that out."
		}
		f.ID = digest(r.Run.Catalog, g.ID, m.Rule.ID, m.Rule.Scope, m.Subject.ID, f.Witness.Value, strconv.Itoa(f.Span.Start-g.Declaration.Start), f.Evidence)
		if slices.ContainsFunc(g.Findings, func(prev Finding) bool { return prev.ID == f.ID }) {
			continue
		}
		g.Findings = append(g.Findings, f)
	}
}
