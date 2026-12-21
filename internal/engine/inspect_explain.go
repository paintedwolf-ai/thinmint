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

	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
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
	a.tracked = snap.tracked
	root := a.wrap(match)

	appendTrace := func(tr query.TraceResult) {
		rep.Incomplete = rep.Incomplete || tr.Incomplete
		rep.BindingsTruncated = rep.BindingsTruncated || tr.BindingsTruncated
		rep.BudgetExhausted = rep.BudgetExhausted || tr.BudgetExhausted
		for _, tb := range tr.Bindings {
			if len(rep.Bindings) >= maxWhyNotBindings {
				rep.BindingsTruncated = true
				continue
			}
			rep.Bindings = append(rep.Bindings, WhyNotBinding{
				SubjectID:       tb.Subject.ID,
				Label:           clip(evidence(tb.Subject.Data)),
				Span:            location(tb.Subject.Data),
				Truth:           tb.Truth,
				Decisive:        tb.Decisive,
				Blocking:        blockingUnknownsForBinding(a, match, tb.Subject.Data, tb.Truth, tb.Decisive),
				Steps:           tb.Steps,
				ProofTruncated:  tb.ProofTruncated,
				BudgetExhausted: tb.BudgetExhausted,
			})
		}
	}

	switch ruleScope {
	case "test":
		tr, err := p.TraceRule(ruleID, "test", fields{"test": root}, a.fact)
		if err != nil {
			return nil, err
		}
		appendTrace(tr)
	case "assertion":
		for _, c := range match.Checks {
			check := a.wrap(c)
			roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
			tr, err := p.TraceRule(ruleID, "assertion", roots, a.fact)
			if err != nil {
				return nil, err
			}
			appendTrace(tr)
		}
	}
	return rep, nil
}

// ExampleFailure records one inline rule example whose outcome differed from its expectation.
type ExampleFailure struct {
	RuleID  string `json:"rule_id"`
	Example string `json:"example"`
	Surface string `json:"surface"`
	Expect  string `json:"expect"`
	Got     string `json:"got"`
	Detail  string `json:"detail,omitempty"`
}

// ExampleTestReport summarizes running inline rule examples in memory.
type ExampleTestReport struct {
	Total    int              `json:"total"`
	Passed   int              `json:"passed"`
	Failures []ExampleFailure `json:"failures,omitempty"`
}

// TestRuleExamples runs every inline example on every rule in p in memory,
// without touching disk or executing scanned code. Outcomes (match, clear,
// unknown) are derived independently for ONLY the selected rule and target
// declaration under production scope (test, assertion, family, change) and
// structured witness semantics, checked against the capability matrix.
func TestRuleExamples(p *query.Plan, o Options) (*ExampleTestReport, error) {
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	reg := Registry()
	surfaceCaps := map[string]map[string]graph.CapabilityStatus{}
	for _, s := range graph.SurfacesWith(conventions) {
		surfaceCaps[s.Name] = s.Capabilities
	}
	rep := &ExampleTestReport{}
	for _, rule := range p.Rules {
		if len(o.Rules) > 0 && !slices.Contains(o.Rules, rule.ID) {
			continue
		}
		if o.RequireExamples && len(rule.Examples) == 0 {
			rep.Total++
			rep.Failures = append(rep.Failures, ExampleFailure{
				RuleID: rule.ID,
				Expect: "examples",
				Got:    "no_examples",
				Detail: "rule has no inline examples",
			})
			continue
		}
		reqCaps := map[string]bool{}
		for _, f := range p.RulePositiveFacts(rule.ID) {
			if meta, ok := reg.FactDocs[f]; ok && meta.Capability != "" {
				reqCaps[meta.Capability] = true
			}
		}
		for _, ex := range rule.Examples {
			rep.Total++
			fail := func(got, detail string) {
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Example: ex.Name,
					Surface: ex.Surface,
					Expect:  ex.Expect,
					Got:     got,
					Detail:  detail,
				})
			}
			caps, ok := surfaceCaps[ex.Surface]
			if !ok {
				fail("invalid_surface", fmt.Sprintf("unknown surface %q", ex.Surface))
				continue
			}
			if ex.Expect == "match" {
				unsupported := false
				for _, capID := range slices.Sorted(mapsKeys(reqCaps)) {
					if st, ok := caps[capID]; ok && !st.Supported {
						fail("unsupported_surface", fmt.Sprintf("surface %q lacks capability %q: %s", ex.Surface, capID, st.Reason))
						unsupported = true
						break
					}
				}
				if unsupported {
					continue
				}
			}

			parseFiles := func(raw map[string]string) (*graph.Index, map[string]bool, []string, bool) {
				idx := &graph.Index{Frameworks: conventions}
				tracked := map[string]bool{}
				paths := make([]string, 0, len(raw))
				norm := make(map[string]string, len(raw))
				for rawPath, body := range raw {
					fpath := filepath.ToSlash(filepath.Clean(rawPath))
					norm[fpath] = body
					tracked[fpath] = true
					paths = append(paths, fpath)
				}
				slices.Sort(paths)
				for _, fpath := range paths {
					if err := idx.Add(fpath, []byte(norm[fpath])); err != nil {
						fail("error", fmt.Sprintf("%s: %v", fpath, err))
						return nil, nil, nil, false
					}
					if idx.HasParseError(fpath) {
						fail("parse_error", fmt.Sprintf("syntax error in %s", fpath))
						return nil, nil, nil, false
					}
				}
				return idx, tracked, paths, true
			}

			idx, tracked, paths, ok := parseFiles(ex.Files)
			if !ok {
				continue
			}

			lower := idx.Lowerer(tracked)
			testsByFile := map[string][]*graph.Test{}
			var allTests []*graph.Test
			for _, fpath := range paths {
				ft := lower(fpath)
				testsByFile[fpath] = ft
				allTests = append(allTests, ft...)
			}
			if len(allTests) == 0 {
				fail("no_tests", "no test declarations discovered")
				continue
			}

			var targets []*graph.Test
			if ex.Target != "" {
				tPath, tName, ok := strings.Cut(ex.Target, "::")
				if !ok || tPath == "" || tName == "" {
					fail("invalid_target", fmt.Sprintf("expected PATH::TEST, got %q", ex.Target))
					continue
				}
				tPath = filepath.ToSlash(filepath.Clean(tPath))
				match := findTestByName(testsByFile[tPath], tName)
				if match == nil {
					fail("missing_target", fmt.Sprintf("test %q not found in %s", tName, tPath))
					continue
				}
				targets = []*graph.Test{match}
			} else {
				targets = allTests
			}

			surfaceMismatch := false
			for _, t := range targets {
				if t.Lang != ex.Surface {
					fail("surface_mismatch", fmt.Sprintf("declared surface %q, parsed %q in %s", ex.Surface, t.Lang, t.Path))
					surfaceMismatch = true
					break
				}
			}
			if surfaceMismatch {
				continue
			}

			var findings []Finding
			ruleUnknown := false
			dummyReport := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			recordTrace := func(g *Group, a *arena, tr query.TraceResult) {
				if tr.Incomplete || tr.BudgetExhausted {
					ruleUnknown = true
				}
				for _, tb := range tr.Bindings {
					switch tb.Truth {
					case query.True:
						dummyReport.collect(g, a, query.Result{
							Matches: []query.Match{{Rule: rule, Subject: tb.Subject, Proof: tb.Steps}},
						})
					case query.Unknown:
						ruleUnknown = true
					}
					if tb.BudgetExhausted {
						ruleUnknown = true
					}
				}
			}

			evalErr := false
			switch rule.Scope {
			case "test":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					tr, err := p.TraceRule(rule.ID, "test", fields{"test": root}, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordTrace(g, a, tr)
					findings = append(findings, g.Findings...)
				}
			case "assertion":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					for _, c := range t.Checks {
						check := a.wrap(c)
						roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
						tr, err := p.TraceRule(rule.ID, "assertion", roots, a.fact)
						if err != nil {
							fail("error", err.Error())
							evalErr = true
							break
						}
						recordTrace(g, a, tr)
					}
					if evalErr {
						break
					}
					findings = append(findings, g.Findings...)
				}
			case "family":
				targetSet := map[*graph.Test]bool{}
				for _, t := range targets {
					targetSet[t] = true
				}
				families := map[string][]*graph.Test{}
				for _, t := range allTests {
					if key := bucket(t); key != "" {
						families[key] = append(families[key], t)
					}
				}
				for _, key := range slices.Sorted(mapsKeys(families)) {
					famTests := families[key]
					if len(famTests) < 2 {
						continue
					}
					if ex.Target != "" && !slices.ContainsFunc(famTests, func(t *graph.Test) bool { return targetSet[t] }) {
						continue
					}
					a := newArena()
					a.tracked = tracked
					family := a.family(famTests)
					g := &Group{Declaration: famTests[0].Span, Test: famTests[0].Name}
					roots := fields{"family": family, "families": []*node{family}}
					tr, err := p.TraceRule(rule.ID, "family", roots, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordTrace(g, a, tr)
					findings = append(findings, g.Findings...)
				}
			case "change":
				if len(ex.Before) == 0 {
					fail("missing_before", "change-scope example requires before files")
					continue
				}
				beforeIdx, beforeTracked, beforePaths, ok := parseFiles(ex.Before)
				if !ok {
					continue
				}
				beforeLower := beforeIdx.Lowerer(beforeTracked)
				var beforeTests []*graph.Test
				for _, fpath := range beforePaths {
					beforeTests = append(beforeTests, beforeLower(fpath)...)
				}
				paired := pairTests(beforeTests, allTests)
				for _, t := range targets {
					prev := paired[t]
					if prev == nil {
						fail("unpaired_before", fmt.Sprintf("no matching base test for %s::%s in before files", t.Path, t.Name))
						evalErr = true
						break
					}
					change := delta(prev, t)
					if change == nil {
						continue
					}
					a := newArena()
					a.tracked = tracked
					g := &Group{Declaration: t.Span, Test: t.Name}
					tr, err := p.TraceRule(rule.ID, "change", a.revision(change), a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordTrace(g, a, tr)
					findings = append(findings, g.Findings...)
				}
			default:
				fail("unsupported_scope", fmt.Sprintf("scope %q not supported by inline rule examples", rule.Scope))
				continue
			}
			if evalErr {
				continue
			}

			// Derive actual outcome independently of ex.Expect.
			got := "clear"
			if len(findings) > 0 {
				got = "match"
			} else if ruleUnknown {
				got = "unknown"
			}
			if got != ex.Expect {
				fail(got, "")
				continue
			}
			needWitness := ex.WitnessType != "" || ex.WitnessValue != nil
			if got == "match" && (ex.Span != "" || needWitness) {
				matchedEvidence := false
				for _, f := range findings {
					spanOK := ex.Span == "" || fmt.Sprintf("%s:%d", f.Span.Path, f.Span.Line) == ex.Span
					witnessOK := true
					if needWitness {
						if f.Witness == nil {
							witnessOK = false
						} else {
							if ex.WitnessType != "" && f.Witness.Type != ex.WitnessType {
								witnessOK = false
							}
							if ex.WitnessValue != nil && f.Witness.Value != *ex.WitnessValue {
								witnessOK = false
							}
						}
					}
					if spanOK && witnessOK {
						matchedEvidence = true
						break
					}
				}
				if !matchedEvidence {
					var gotDesc []string
					for _, f := range findings {
						w := " witness=<nil>"
						if f.Witness != nil {
							w = fmt.Sprintf(" witness=%s:%q", f.Witness.Type, f.Witness.Value)
						}
						gotDesc = append(gotDesc, fmt.Sprintf("%s:%d%s", f.Span.Path, f.Span.Line, w))
					}
					wantVal := "<any>"
					if ex.WitnessValue != nil {
						wantVal = fmt.Sprintf("%q", *ex.WitnessValue)
					}
					fail("evidence_mismatch", fmt.Sprintf("want span=%q witness_type=%q witness_value=%s; got [%s]", ex.Span, ex.WitnessType, wantVal, strings.Join(gotDesc, "; ")))
					continue
				}
			}
			rep.Passed++
		}
	}
	return rep, nil
}
