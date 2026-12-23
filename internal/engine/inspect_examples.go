package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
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

// blockers names what was unknown while a rule was evaluated: the answers of
// facts, the parts of the model that are not complete, and why a match was
// withheld.
type blockers map[string]bool

func (b blockers) note(fact func(string, []any) query.Truth) func(string, []any) query.Truth {
	return func(name string, args []any) query.Truth {
		is := fact(name, args)
		if is == query.Unknown {
			b[name] = true
		}
		return is
	}
}

// RuleExampleCoverage says on which surfaces the examples of one rule show it
// to work. A surface that thinmint does not support yet is in none of the lists.
type RuleExampleCoverage struct {
	RuleID     string `json:"rule_id"`
	Scope      string `json:"scope"`
	Examples   int    `json:"examples"`
	HasMatch   bool   `json:"has_match"`
	HasControl bool   `json:"has_control"`
	HasUnknown bool   `json:"has_unknown"`
	// Supported surfaces have a match and a control, and every example there
	// has its expected outcome.
	Supported   []string          `json:"supported"`
	Unsupported map[string]string `json:"unsupported,omitempty"` // the reason that the rule gives
	Missing     []string          `json:"missing,omitempty"`     // neither shown to work nor explained
}

// ExampleTestReport summarizes running inline rule examples in memory.
type ExampleTestReport struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	// Waiting counts by language the examples that wait until it is supported.
	Waiting map[string]int `json:"waiting,omitempty"`
	// Explained examples have another outcome than expected on a surface for
	// which the rule gives a reason.
	Explained int `json:"explained,omitempty"`
	// Facts names the surfaces with an example in which the fact holds.
	Facts    map[string][]string   `json:"facts,omitempty"`
	Failures []ExampleFailure      `json:"failures,omitempty"`
	Coverage []RuleExampleCoverage `json:"coverage,omitempty"`
}

// readsSource returns the first source file that a scan reads.
func readsSource(files map[string]string, conventions *frameworks.Set) (string, bool) {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if _, source := language.ForPath(path); source && input(query.NormalizeExamplePath(path), conventions) {
			return path, true
		}
	}
	return "", false
}

// TestRuleExamples runs every inline example on every rule in p in memory,
// without touching disk or executing scanned code. Outcomes (match, clear,
// unknown) are derived independently for ONLY the selected rule and target
// declaration under production scope (test, assertion, family, change) and
// structured witness semantics.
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
	var measured []string
	waits := map[string]bool{}
	for _, l := range language.Waiting() {
		waits[l.Name] = true
	}
	for _, s := range language.Surfaces() {
		if !waits[s.Name] {
			measured = append(measured, s.Name)
		}
	}
	rep := &ExampleTestReport{Facts: map[string][]string{}, Waiting: map[string]int{}}
	holds := func(a *arena, surface string) func(string, []any) query.Truth {
		return func(name string, args []any) query.Truth {
			truth := a.fact(name, args)
			if truth == query.True && !slices.Contains(rep.Facts[name], surface) {
				rep.Facts[name] = append(rep.Facts[name], surface)
			}
			return truth
		}
	}
	for _, rule := range p.Rules {
		if len(o.Rules) > 0 && !slices.Contains(o.Rules, rule.ID) {
			continue
		}
		cov := RuleExampleCoverage{
			RuleID:      rule.ID,
			Scope:       rule.Scope,
			Examples:    len(rule.Examples),
			Supported:   []string{},
			Unsupported: map[string]string{},
		}
		if o.RequireExamples && len(rule.Examples) == 0 {
			rep.Total++
			rep.Failures = append(rep.Failures, ExampleFailure{
				RuleID: rule.ID,
				Expect: "examples",
				Got:    "no_examples",
				Detail: "rule has no inline examples",
			})
			cov.Missing = slices.Clone(measured)
			rep.Coverage = append(rep.Coverage, cov)
			continue
		}
		surfMatch := map[string]bool{}
		surfControl := map[string]bool{}
		shown := map[string]bool{}   // the surface has an example
		differs := map[string]bool{} // an example there has another outcome than expected
		for _, surface := range slices.Sorted(maps.Keys(rule.Unsupported)) {
			if !slices.Contains(measured, surface) && !waits[surface] {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{RuleID: rule.ID, Surface: surface, Expect: "surface", Got: "invalid_surface", Detail: fmt.Sprintf("unknown surface %q", surface)})
			}
		}
		for _, ex := range rule.Examples {
			switch ex.Expect {
			case "match":
				cov.HasMatch = true
			case "clear":
				cov.HasControl = true
			case "unknown":
				cov.HasUnknown = true
			}
			fail := func(got, detail string) {
				differs[ex.Surface] = true
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Example: ex.Name,
					Surface: ex.Surface,
					Expect:  ex.Expect,
					Got:     got,
					Detail:  detail,
				})
			}
			if waits[ex.Surface] {
				rep.Waiting[ex.Surface]++
				if path, read := readsSource(ex.Files, conventions); read {
					fail("not_waiting", fmt.Sprintf("a scan reads %s, but %q is not supported yet", path, ex.Surface))
				}
				continue
			}
			rep.Total++
			shown[ex.Surface] = true
			if !slices.Contains(measured, ex.Surface) {
				fail("invalid_surface", fmt.Sprintf("unknown surface %q", ex.Surface))
				continue
			}

			parseFiles := func(raw map[string]string) (*index.Revision, map[string]bool, []string, bool) {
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
				idx := index.New(tracked, conventions)
				for _, fpath := range paths {
					if err := idx.Add(fpath, []byte(norm[fpath])); err != nil {
						fail("error", fmt.Sprintf("%s: %v", fpath, err))
						return nil, nil, nil, false
					}
					if idx.Losses(fpath) > 0 {
						fail("parse_error", fmt.Sprintf("syntax error in %s", fpath))
						return nil, nil, nil, false
					}
				}
				return idx.Open(), tracked, paths, true
			}

			open, tracked, paths, ok := parseFiles(ex.Files)
			if !ok {
				continue
			}

			testsByFile := map[string][]*graph.Test{}
			var allTests []*graph.Test
			for _, fpath := range paths {
				ft := open.Tests(fpath)
				testsByFile[fpath] = ft
				allTests = append(allTests, ft...)
			}
			if failed := open.Failed(); len(failed) > 0 {
				fail("error", errors.Join(slices.Collect(maps.Values(failed))...).Error())
				continue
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
			blocked := blockers{}
			dummyReport := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			recordEval := func(g *Group, a *arena, res query.Result) {
				for _, name := range res.Open {
					blocked[name] = true
				}
				if res.Unknown > 0 {
					ruleUnknown = true
				}
				if len(res.Matches) > 0 {
					dummyReport.collect(g, a, res)
					if dummyReport.Run.Unknown > 0 {
						ruleUnknown = true
						for _, reason := range g.Reasons {
							blocked[reason] = true
						}
						if len(g.Reasons) == 0 && len(blocked) == 0 {
							blocked["whether another result passes every check"] = true
						}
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
					res, err := p.EvalRule(rule.ID, "test", fields{"test": root}, blocked.note(holds(a, ex.Surface)))
					if err != nil {
						fail("error", err.Error())
						evalErr = true
						break
					}
					recordEval(g, a, res)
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
					res, err := p.EvalRule(rule.ID, "family", roots, blocked.note(holds(a, ex.Surface)))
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
				earlier, _, beforePaths, ok := parseFiles(ex.Before)
				if !ok {
					continue
				}
				var beforeTests []*graph.Test
				for _, fpath := range beforePaths {
					beforeTests = append(beforeTests, earlier.Tests(fpath)...)
				}
				paired := pairTests(beforeTests, allTests)
				for _, t := range targets {
					prev := paired[t]
					if prev == nil {
						fail("unpaired_before", fmt.Sprintf("no matching base test for %s::%s in before files", t.Path, t.Name))
						evalErr = true
						break
					}
					change, known := delta(prev, t)
					if !known {
						evaluated++
						ruleUnknown = true
						continue
					}
					if change == nil {
						continue
					}
					evaluated++
					a := newArena()
					a.fileTests = testsByFile[t.Path]
					a.tracked = tracked
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "change", a.revision(change), blocked.note(holds(a, ex.Surface)))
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
			if got != ex.Expect && got != "match" && rule.Unsupported[ex.Surface] != "" {
				// A match is never excused, since it would be a false finding.
				differs[ex.Surface] = true
				rep.Explained++
				continue
			}
			if got != ex.Expect {
				detail := ""
				if got == "unknown" {
					detail = "not known: " + strings.Join(slices.Sorted(maps.Keys(blocked)), ", ")
				}
				fail(got, detail)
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
			}
			rep.Passed++
		}
		for _, surface := range measured {
			works := surfMatch[surface] && surfControl[surface] && !differs[surface]
			reason := rule.Unsupported[surface]
			switch {
			case works && reason != "":
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{RuleID: rule.ID, Surface: surface, Expect: "unsupported", Got: "supported", Detail: "the examples pass, so remove the reason " + strconv.Quote(reason)})
				cov.Supported = append(cov.Supported, surface)
			case works:
				cov.Supported = append(cov.Supported, surface)
			case reason != "":
				cov.Unsupported[surface] = reason
			default:
				cov.Missing = append(cov.Missing, surface)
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
		// A bundled rule answers for every surface, a rule of a user for those
		// that its examples name.
		for _, surface := range cov.Missing {
			if o.RequireSurfaces || o.RequireExamples && cov.HasMatch && cov.HasControl && shown[surface] {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Surface: surface,
					Expect:  "match+clear",
					Got:     "missing_surface",
					Detail:  fmt.Sprintf("surface %q has no passing match and control, and no reason under unsupported", surface),
				})
			}
		}
		rep.Coverage = append(rep.Coverage, cov)
	}
	for _, surfaces := range rep.Facts {
		slices.Sort(surfaces)
	}
	if rep.Total == 0 && len(rep.Waiting) == 0 {
		return nil, fmt.Errorf("no rule examples were executed")
	}
	return rep, nil
}
