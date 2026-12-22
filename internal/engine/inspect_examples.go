package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// ExampleFailure records one inline rule example whose outcome differed from its expectation.
type ExampleFailure struct {
	RuleID  string `json:"rule_id"`
	Example string `json:"example"`
	Surface string `json:"surface"`
	Expect  string `json:"expect"`
	Got     string `json:"got"`
	Detail  string `json:"detail,omitempty"`
}

// RuleExampleCoverage reports live-catalog and capability-matrix example
// coverage for one rule.
type RuleExampleCoverage struct {
	RuleID              string            `json:"rule_id"`
	Scope               string            `json:"scope"`
	Examples            int               `json:"examples"`
	HasMatch            bool              `json:"has_match"`
	HasControl          bool              `json:"has_control"`
	HasUnknown          bool              `json:"has_unknown"`
	SupportedSurfaces   []string          `json:"supported_surfaces"`
	UnsupportedSurfaces map[string]string `json:"unsupported_surfaces,omitempty"`
	CoveredSurfaces     []string          `json:"covered_surfaces,omitempty"`
	UnknownSurfaces     []string          `json:"unknown_surfaces,omitempty"`
	MissingSurfaces     []string          `json:"missing_surfaces,omitempty"`
}

// ExampleTestReport summarizes running inline rule examples in memory.
type ExampleTestReport struct {
	Total    int                   `json:"total"`
	Passed   int                   `json:"passed"`
	Failures []ExampleFailure      `json:"failures,omitempty"`
	Coverage []RuleExampleCoverage `json:"coverage,omitempty"`
}

// TestRuleExamples runs every inline example on every rule in p in memory,
// without touching disk or executing scanned code. Outcomes (match, clear,
// unknown) are derived independently for ONLY the selected rule and target
// declaration under production scope (test, assertion, family, change) and
// structured witness semantics, checked against the capability matrix.
func TestRuleExamples(p *query.Plan, o Options) (*ExampleTestReport, error) {
	for _, id := range o.Rules {
		if !slices.ContainsFunc(p.Rules, func(r query.Rule) bool { return r.ID == id }) {
			return nil, fmt.Errorf("unknown rule %q", id)
		}
	}
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	reg := Registry()
	allSurfaces := graph.SurfacesWith(conventions)
	allSurfaceNames := make([]string, 0, len(allSurfaces))
	surfaceCaps := map[string]map[string]graph.CapabilityStatus{}
	for _, s := range allSurfaces {
		allSurfaceNames = append(allSurfaceNames, s.Name)
		surfaceCaps[s.Name] = s.Capabilities
	}
	factSurfaces, factReasons := factEligibility(reg.FactDocs, conventions)
	rep := &ExampleTestReport{}
	for _, rule := range p.Rules {
		if len(o.Rules) > 0 && !slices.Contains(o.Rules, rule.ID) {
			continue
		}
		supportedSurfaces, unsupportedSurfaces := p.RuleSurfaceSupport(rule.ID, allSurfaceNames, factSurfaces, factReasons)
		cov := RuleExampleCoverage{
			RuleID:              rule.ID,
			Scope:               rule.Scope,
			Examples:            len(rule.Examples),
			SupportedSurfaces:   supportedSurfaces,
			UnsupportedSurfaces: unsupportedSurfaces,
		}
		if o.RequireExamples && len(rule.Examples) == 0 {
			rep.Total++
			rep.Failures = append(rep.Failures, ExampleFailure{
				RuleID: rule.ID,
				Expect: "examples",
				Got:    "no_examples",
				Detail: "rule has no inline examples",
			})
			cov.MissingSurfaces = append([]string(nil), supportedSurfaces...)
			rep.Coverage = append(rep.Coverage, cov)
			continue
		}
		surfMatch := map[string]bool{}
		surfControl := map[string]bool{}
		surfUnknown := map[string]bool{}
		for _, ex := range rule.Examples {
			switch ex.Expect {
			case "match":
				cov.HasMatch = true
			case "clear":
				cov.HasControl = true
			case "unknown":
				cov.HasUnknown = true
			}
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
			if _, ok := surfaceCaps[ex.Surface]; !ok {
				fail("invalid_surface", fmt.Sprintf("unknown surface %q", ex.Surface))
				continue
			}
			if ex.Expect == "match" && !slices.Contains(supportedSurfaces, ex.Surface) {
				fail("unsupported_surface", fmt.Sprintf("surface %q is not supported for rule %s", ex.Surface, rule.ID))
				continue
			}

			parseFiles := func(raw map[string]string) (*graph.Index, map[string]bool, []string, bool) {
				idx := &graph.Index{Frameworks: conventions}
				tracked := map[string]bool{}
				paths := make([]string, 0, len(raw))
				norm := make(map[string]string, len(raw))
				rawKeys := make([]string, 0, len(raw))
				for k := range raw {
					rawKeys = append(rawKeys, k)
				}
				slices.Sort(rawKeys)
				for _, rawPath := range rawKeys {
					fpath := query.NormalizeExamplePath(rawPath)
					if _, dup := norm[fpath]; dup {
						fail("error", fmt.Sprintf("duplicate normalized example path %q", fpath))
						return nil, nil, nil, false
					}
					norm[fpath] = raw[rawPath]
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
				tPath = query.NormalizeExamplePath(tPath)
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
			recordEval := func(g *Group, a *arena, res query.Result) {
				if res.Unknown > 0 {
					ruleUnknown = true
				}
				if len(res.Matches) > 0 {
					dummyReport.collect(g, a, res)
					if dummyReport.Run.Unknown > 0 {
						ruleUnknown = true
					}
				}
			}

			evalErr := false
			evaluated := 0
			switch rule.Scope {
			case "test":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					evaluated++
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.fileTests = testsByFile[t.Path]
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "test", fields{"test": root}, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
					findings = append(findings, g.Findings...)
				}
			case "assertion":
				for _, t := range targets {
					if t.Skipped {
						continue
					}
					a := newArena()
					a.domains = fileDomains(testsByFile[t.Path])
					a.fileTests = testsByFile[t.Path]
					a.tracked = tracked
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					for _, c := range t.Checks {
						evaluated++
						check := a.wrap(c)
						roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
						res, err := p.EvalRule(rule.ID, "assertion", roots, a.fact)
						if err != nil {
							fail("error", err.Error())
							evalErr = true
							break
						}
						recordEval(g, a, res)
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
					evaluated++
					a := newArena()
					a.fileTests = famTests
					a.tracked = tracked
					family := a.family(famTests)
					g := &Group{Declaration: famTests[0].Span, Test: famTests[0].Name}
					roots := fields{"family": family, "families": []*node{family}}
					res, err := p.EvalRule(rule.ID, "family", roots, a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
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
					evaluated++
					a := newArena()
					a.fileTests = testsByFile[t.Path]
					a.tracked = tracked
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "change", a.revision(change), a.fact)
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
					findings = append(findings, g.Findings...)
				}
			default:
				fail("unsupported_scope", fmt.Sprintf("scope %q not supported by inline rule examples", rule.Scope))
				continue
			}
			if evalErr {
				continue
			}
			if evaluated == 0 {
				fail("no_evaluated_targets", "rule was never evaluated (all targets skipped or no applicable scope inputs)")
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
				wantSpan := ex.Span
				if i := strings.LastIndexByte(wantSpan, ':'); i > 0 {
					wantSpan = query.NormalizeExamplePath(wantSpan[:i]) + wantSpan[i:]
				}
				matchedEvidence := false
				for _, f := range findings {
					spanOK := wantSpan == "" || fmt.Sprintf("%s:%d", f.Span.Path, f.Span.Line) == wantSpan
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
			if ex.Expect == "match" {
				surfMatch[ex.Surface] = true
			} else if ex.Expect == "clear" {
				surfControl[ex.Surface] = true
			} else if ex.Expect == "unknown" {
				surfUnknown[ex.Surface] = true
			}
			rep.Passed++
		}
		for _, s := range supportedSurfaces {
			if surfUnknown[s] {
				cov.UnknownSurfaces = append(cov.UnknownSurfaces, s)
			}
			if surfMatch[s] && surfControl[s] {
				cov.CoveredSurfaces = append(cov.CoveredSurfaces, s)
			} else {
				cov.MissingSurfaces = append(cov.MissingSurfaces, s)
			}
		}
		if o.RequireExamples {
			if !cov.HasMatch {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID,
					Expect: "match",
					Got:    "missing_positive",
					Detail: "rule has no expect: match example",
				})
			}
			if !cov.HasControl {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID,
					Expect: "clear",
					Got:    "missing_control",
					Detail: "rule has no expect: clear example",
				})
			}
		}
		if o.RequireSurfaces {
			for _, surf := range cov.MissingSurfaces {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Surface: surf,
					Expect:  "match+clear",
					Got:     "missing_surface",
					Detail:  fmt.Sprintf("supported surface %q lacks a passing match+clear pair", surf),
				})
			}
		} else if o.RequireExamples && cov.HasMatch && cov.HasControl {
			for _, surf := range supportedSurfaces {
				if (surfMatch[surf] || surfControl[surf] || surfUnknown[surf]) && !(surfMatch[surf] && surfControl[surf]) {
					rep.Total++
					rep.Failures = append(rep.Failures, ExampleFailure{
						RuleID:  rule.ID,
						Surface: surf,
						Expect:  "match+clear",
						Got:     "missing_surface",
						Detail:  fmt.Sprintf("surface %q lacks a passing match+clear pair", surf),
					})
				}
			}
		}
		rep.Coverage = append(rep.Coverage, cov)
	}
	if rep.Total == 0 {
		return nil, fmt.Errorf("no rule examples were executed")
	}
	return rep, nil
}
