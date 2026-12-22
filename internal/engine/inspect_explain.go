package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// WhyNotBinding summarizes one candidate binding evaluated for a rule.
type WhyNotBinding struct {
	SubjectID       string         `json:"subject_id"`
	Label           string         `json:"label"`
	Span            graph.Span     `json:"span"`
	Truth           query.Truth    `json:"truth"`
	Emitted         bool           `json:"emitted,omitempty"`
	FindingID       string         `json:"finding_id,omitempty"`
	WithheldReason  string         `json:"withheld_reason,omitempty"`
	Decisive        *query.Step    `json:"decisive,omitempty"`
	Blocking        []UnknownEntry `json:"blocking,omitempty"`
	Steps           []query.Step   `json:"steps,omitempty"`
	ProofTruncated  bool           `json:"proof_truncated,omitempty"`
	BudgetExhausted bool           `json:"budget_exhausted,omitempty"`
}

// WhyNotReport explains why a rule matched or stayed silent on one test.
type WhyNotReport struct {
	RuleID            string          `json:"rule_id"`
	Path              string          `json:"path"`
	Test              string          `json:"test"`
	Skipped           bool            `json:"skipped,omitempty"`
	Incomplete        bool            `json:"incomplete,omitempty"`
	BindingsTruncated bool            `json:"bindings_truncated,omitempty"`
	BudgetExhausted   bool            `json:"budget_exhausted,omitempty"`
	Bindings          []WhyNotBinding `json:"bindings"`
	Unknowns          []UnknownEntry  `json:"unknowns,omitempty"`
}

const maxWhyNotBindings = 64

func unknownEntryFrom(u *graph.Unknown) UnknownEntry {
	e := UnknownEntry{
		Reason: u.Reason,
		Extent: u.Extent.String(),
		Span:   u.Site,
	}
	if u.Call != nil {
		if u.Call.Name != "" {
			e.Call = u.Call.Name
		} else if u.Call.Target != "" {
			e.Call = u.Call.Target
		}
	}
	return e
}

func blockingUnknownsForBinding(a *arena, match *graph.Test, raw any, truth query.Truth, decisive *query.Step) []UnknownEntry {
	if truth != query.Unknown || len(match.Unknowns) == 0 {
		return nil
	}
	// Missing references and budget exhaustion are self-contained causes;
	// never blame an unrelated call in the declaration.
	if decisive != nil && (decisive.Op == "ref" || decisive.Op == "budget") {
		return nil
	}
	var out []UnknownEntry
	seen := map[UnknownEntry]bool{}
	add := func(u *graph.Unknown) {
		e := unknownEntryFrom(u)
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	// The unknown that settled the answer is a cause whatever it touches.
	if decisive != nil && len(decisive.Args) > 0 && a.byID[decisive.Args[0]] != nil {
		if u, ok := a.byID[decisive.Args[0]].Data.(*graph.Unknown); ok {
			add(u)
		}
	}
	for _, u := range match.Unknowns {
		switch v := raw.(type) {
		case *constraintObservation:
			if (v.operation != nil && u.Call == v.operation) || valueAffectedByUnknown(a, v.result, u) || valueAffectedByUnknown(a, v.expected, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *graph.Operation:
			if u.Call == v || u.Extent == graph.DeclarationExtent || (v.Unknown && u.Site == v.Span) {
				add(u)
			} else if info := a.insights(match)[v]; info != nil && slices.Contains(info.incompleteCauses, u) {
				add(u)
			} else {
				for _, res := range v.Results {
					if valueAffectedByUnknown(a, res, u) {
						add(u)
						break
					}
				}
			}
		case *graph.Value:
			if valueAffectedByUnknown(a, v, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *observation:
			if valueAffectedByUnknown(a, v.result, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		case *graph.Check:
			affected := u.Extent >= graph.ConstructExtent || (v.Kind == "condition" && u.Site == v.Span)
			if !affected {
				for _, opnd := range v.Operands {
					if valueAffectedByUnknown(a, opnd, u) {
						affected = true
						break
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Path:
			if (u.Call != nil && slices.Contains(v.Assumptions, u.Call)) || (v.Unknown && u.Extent >= graph.ConstructExtent) {
				add(u)
			}
		}
	}
	return out
}

// ExplainRule replays one rule against PATH::TEST using the full repository
// snapshot (including cross-file support definitions) and production evaluation
// semantics, returning each candidate binding with its structural decisive cause.
func ExplainRule(p *query.Plan, o Options, ruleID, target string) (*WhyNotReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	filePath = filepath.ToSlash(filepath.Clean(filePath))

	var matchedRule query.Rule
	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
			matchedRule = r
			ruleScope = r.Scope
			break
		}
	}
	if ruleScope == "" {
		return nil, fmt.Errorf("unknown rule %q", ruleID)
	}
	if ruleScope != "test" && ruleScope != "assertion" {
		return nil, fmt.Errorf("rule %s has scope %s (explain --rule supports test and assertion scopes)", ruleID, ruleScope)
	}

	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	snap, err := snapshotOf("", []string{filePath}, o.Workers, conventions, nil)
	if err != nil {
		return nil, err
	}
	if err := snap.finish(); err != nil {
		return nil, err
	}
	if _, exists := snap.files[filePath]; !exists {
		return nil, fmt.Errorf("file %q not found in tracked sources", filePath)
	}
	tests := snap.lower(filePath)
	match := findTestByName(tests, testName)
	if match == nil {
		return nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}

	rep := &WhyNotReport{
		RuleID:  ruleID,
		Path:    filePath,
		Test:    match.Name,
		Skipped: match.Skipped,
	}
	for _, u := range match.Unknowns {
		rep.Unknowns = append(rep.Unknowns, unknownEntryFrom(u))
	}
	if match.Skipped {
		return rep, nil
	}

	a := newArena()
	a.domains = fileDomains(tests)
	a.fileTests = tests
	a.tracked = snap.tracked
	root := a.wrap(match)

	ids := identify(tests, match.Path)
	finalGroup := &Group{
		ID:          ids.tests[match],
		Test:        match.Name,
		Language:    match.Lang,
		Declaration: match.Span,
		Incomplete:  match.Incomplete(),
	}
	finalRep := &Report{Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}

	var traces []query.TraceResult
	switch ruleScope {
	case "test":
		evalRes, err := p.EvalRule(ruleID, "test", fields{"test": root}, a.fact)
		if err != nil {
			return nil, err
		}
		finalRep.collect(finalGroup, a, evalRes)
		tr, err := p.TraceRule(ruleID, "test", fields{"test": root}, a.fact)
		if err != nil {
			return nil, err
		}
		traces = append(traces, tr)
	case "assertion":
		for _, c := range match.Checks {
			check := a.wrap(c)
			roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
			evalRes, err := p.EvalRule(ruleID, "assertion", roots, a.fact)
			if err != nil {
				return nil, err
			}
			finalRep.collect(finalGroup, a, evalRes)
			tr, err := p.TraceRule(ruleID, "assertion", roots, a.fact)
			if err != nil {
				return nil, err
			}
			traces = append(traces, tr)
		}
	}

	assignFindingOrdinals(finalGroup.Findings)
	emittedByDedup := make(map[string]string, len(finalGroup.Findings))
	for _, f := range finalGroup.Findings {
		emittedByDedup[f.dedupKey] = f.ID
	}
	claimed := map[string]bool{}

	for _, tr := range traces {
		rep.Incomplete = rep.Incomplete || tr.Incomplete
		rep.BindingsTruncated = rep.BindingsTruncated || tr.BindingsTruncated
		rep.BudgetExhausted = rep.BudgetExhausted || tr.BudgetExhausted
		for _, tb := range tr.Bindings {
			if len(rep.Bindings) >= maxWhyNotBindings {
				rep.BindingsTruncated = true
				continue
			}
			b := WhyNotBinding{
				SubjectID:       tb.Subject.ID,
				Label:           clip(evidence(tb.Subject.Data)),
				Span:            location(tb.Subject.Data),
				Truth:           tb.Truth,
				Decisive:        tb.Decisive,
				Blocking:        blockingUnknownsForBinding(a, match, tb.Subject.Data, tb.Truth, tb.Decisive),
				Steps:           tb.Steps,
				ProofTruncated:  tb.ProofTruncated,
				BudgetExhausted: tb.BudgetExhausted,
			}
			if tb.Truth == query.True {
				probeGroup := &Group{
					ID:          finalGroup.ID,
					Test:        finalGroup.Test,
					Language:    finalGroup.Language,
					Declaration: finalGroup.Declaration,
					Incomplete:  finalGroup.Incomplete,
				}
				probeRep := &Report{Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
				probeRep.collect(probeGroup, a, query.Result{
					Matches: []query.Match{{Rule: matchedRule, Subject: tb.Subject, Proof: tb.Steps}},
				})
				if len(probeGroup.Findings) == 0 {
					if n := len(probeGroup.Reasons); n > 0 {
						b.WithheldReason = probeGroup.Reasons[n-1]
					} else if probeRep.Run.Unknown > 0 {
						b.WithheldReason = "witness replay unsupported or unproved for admits claim"
					} else {
						b.WithheldReason = "withheld during finding finalization"
					}
				} else {
					dk := probeGroup.Findings[0].dedupKey
					if id, ok := emittedByDedup[dk]; ok {
						if !claimed[dk] {
							claimed[dk] = true
							b.Emitted = true
							b.FindingID = id
						} else {
							b.WithheldReason = "deduplicated into an earlier matching finding on the same declaration"
						}
					} else {
						b.WithheldReason = "omitted by rule evaluation match limit"
					}
				}
			}
			rep.Bindings = append(rep.Bindings, b)
		}
	}
	return rep, nil
}
