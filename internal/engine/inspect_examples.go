package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// ExampleFailure records one inline rule example whose outcome differed from its expectation.
type ExampleFailure struct {
	// Alternatives contains raw values only when every reported match
	// established an alternative by replay.
	Alternatives []string `json:"-"`
	RuleID       string   `json:"rule_id"`
	Example      string   `json:"example"`
	Surface      string   `json:"surface"`
	Expect       string   `json:"expect"`
	Got          string   `json:"got"`
	Observed     string   `json:"observed,omitempty"`
	Detail       string   `json:"detail,omitempty"`
}

// RuleExampleCoverage says on which surfaces the examples of one rule show it
// to work.
type RuleExampleCoverage struct {
	RuleID     string `json:"rule_id"`
	Scope      string `json:"scope"`
	Examples   int    `json:"examples"`
	HasMatch   bool   `json:"has_match"`
	HasControl bool   `json:"has_control"`
	HasUnknown bool   `json:"has_unknown"`
	// Supported surfaces have a match and a control that hold, and no example
	// there has a wrong outcome.
	Supported []string `json:"supported"`
	Missing   []string `json:"missing,omitempty"`
	excluded  map[string]string
}

// ExampleTestReport summarizes running inline rule examples in memory.
type ExampleTestReport struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	// Facts names the surfaces with an example in which the fact holds.
	Facts    map[string][]string   `json:"facts,omitempty"`
	Failures []ExampleFailure      `json:"failures,omitempty"`
	Coverage []RuleExampleCoverage `json:"coverage,omitempty"`
}

// TestRuleExamples runs every inline example on every rule in p in memory,
// without touching disk or executing scanned code. Outcomes (match, clear,
// unknown) are derived independently for ONLY the selected rule and target
// declaration under production scope (test or change) and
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
	for _, s := range language.Surfaces() {
		measured = append(measured, s.Name)
	}
	factSurfaces, factReasons := factEligibility(measured, conventions)
	rep := &ExampleTestReport{Facts: map[string][]string{}}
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
			RuleID:    rule.ID,
			Scope:     rule.Scope,
			Examples:  len(rule.Examples),
			Supported: []string{},
		}
		if exclusions := p.RuleSurfaceExclusions(rule.ID, measured, factSurfaces, factReasons); len(exclusions) > 0 {
			cov.excluded = exclusions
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
		shown := map[string]bool{} // the surface has an example
		wrong := map[string]bool{} // an example there failed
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
				wrong[ex.Surface] = true
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Example: ex.Name,
					Surface: ex.Surface,
					Expect:  ex.Expect,
					Got:     got,
					Detail:  detail,
				})
			}
			rep.Total++
			shown[ex.Surface] = true
			if !slices.Contains(measured, ex.Surface) {
				fail("invalid_surface", fmt.Sprintf("unknown surface %q", ex.Surface))
				continue
			}

			current, err := readExample(ex.Files, conventions, "", fail)
			if err != nil {
				return nil, err
			}
			if current == nil {
				continue
			}
			if len(current.all) == 0 {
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
				match := findTestByName(current.byFile[tPath], tName)
				if match == nil {
					fail("missing_target", fmt.Sprintf("test %q not found in %s", tName, tPath))
					continue
				}
				targets = []*graph.Test{match}
			} else {
				targets = current.all
			}

			surfaceMismatch := false
			for _, t := range targets {
				if t.Lang != ex.Surface {
					fail("surface_mismatch", fmt.Sprintf("declared surface %q, parsed %q in %s", ex.Surface, t.Lang, display.Path(t.Path)))
					surfaceMismatch = true
					break
				}
			}
			if surfaceMismatch {
				continue
			}

			var findings []Finding
			dummyReport := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			recordEval := func(g *Group, a *arena, res query.Result) {
				dummyReport.collect(g, a, res)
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
					a.fileTests = current.byFile[t.Path]
					root := a.wrap(t)
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "test", fields{"test": root}, holds(a, ex.Surface))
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
				before, err := readExample(ex.Before, conventions, inBase, fail)
				if err != nil {
					return nil, err
				}
				if before == nil {
					continue
				}
				paired := pairExampleTests(before, current)
				for _, t := range targets {
					prev := paired[t]
					if prev == nil {
						fail("unpaired_before", fmt.Sprintf("no matching base test for %s::%s in before files", display.Path(t.Path), t.Name))
						evalErr = true
						break
					}
					a := newArena()
					change, known := a.delta(prev, t)
					if !known {
						evaluated++
						dummyReport.undecided(1, query.Gap{Rule: rule.ID, Name: "what the revision changed"})
						continue
					}
					if change == nil {
						continue
					}
					evaluated++
					a.fileTests = current.byFile[t.Path]
					g := &Group{Declaration: t.Span, Test: t.Name}
					res, err := p.EvalRule(rule.ID, "change", a.revision(change), holds(a, ex.Surface))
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

			var waits []string
			for _, what := range slices.Sorted(maps.Keys(dummyReport.Run.Unknowns.Open)) {
				waits = append(waits, strings.TrimPrefix(what, rule.ID+": "))
			}
			if slices.Contains(waits, query.NoReason) {
				fail("unnamed_unknown", "an answer is unknown, and nothing says what it waits for")
				continue
			}

			// Derive actual outcome independently of ex.Expect.
			got := "clear"
			if len(findings) > 0 {
				got = "match"
			} else if dummyReport.Run.Unknown > 0 {
				got = "unknown"
			}
			if why := cov.excluded[ex.Surface]; why != "" && ex.Expect == "match" {
				detail := why
				if got == "unknown" && len(waits) > 0 {
					detail = why + " (observed unknown: " + strings.Join(waits, ", ") + ")"
				} else {
					detail = why + " (observed " + got + ")"
				}
				wrong[ex.Surface] = true
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:   rule.ID,
					Example:  ex.Name,
					Surface:  ex.Surface,
					Expect:   ex.Expect,
					Got:      "unsupported_surface",
					Observed: got,
					Detail:   detail,
				})
				continue
			}
			if got != ex.Expect {
				detail := ""
				if got == "unknown" {
					detail = "not known: " + strings.Join(waits, ", ")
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
					var gotDesc, alternatives []string
					for _, f := range findings {
						if f.Witness != nil && f.Witness.Validated && f.Witness.Type != "observation_pair" {
							alternatives = append(alternatives, f.Witness.ValidatedValue)
						}
						w := " witness=<nil>"
						if f.Witness != nil {
							w = fmt.Sprintf(" witness=%s:%q", f.Witness.Type, f.Witness.Value)
						}
						gotDesc = append(gotDesc, fmt.Sprintf("%s:%d%s", display.Path(f.Span.Path), f.Span.Line, w))
					}
					wantVal := "<any>"
					if ex.WitnessValue != nil {
						wantVal = fmt.Sprintf("%q", *ex.WitnessValue)
					}
					fail("evidence_mismatch", fmt.Sprintf("want span=%q witness_type=%q witness_value=%s; got [%s]", ex.Span, ex.WitnessType, wantVal, strings.Join(gotDesc, "; ")))
					if len(alternatives) == len(findings) {
						rep.Failures[len(rep.Failures)-1].Alternatives = alternatives
					}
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
			switch {
			case wrong[surface]:
				cov.Missing = append(cov.Missing, surface)
			case surfMatch[surface] && surfControl[surface]:
				cov.Supported = append(cov.Supported, surface)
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
			if cov.excluded[surface] != "" && !wrong[surface] {
				continue
			}
			if o.RequireSurfaces || o.RequireExamples && cov.HasMatch && cov.HasControl && shown[surface] {
				rep.Total++
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID:  rule.ID,
					Surface: surface,
					Expect:  "match+clear",
					Got:     "missing_surface",
					Detail:  fmt.Sprintf("surface %q has no passing match and control, and nothing says why", surface),
				})
			}
		}
		rep.Coverage = append(rep.Coverage, cov)
	}
	for _, surfaces := range rep.Facts {
		slices.Sort(surfaces)
	}
	if rep.Total == 0 {
		return nil, fmt.Errorf("no rule examples were executed")
	}
	return rep, nil
}

type exampleRevision struct {
	all    []*graph.Test
	byFile map[string][]*graph.Test
	snap   *snapshot
}

func pairExampleTests(before, current *exampleRevision) map[*graph.Test]*graph.Test {
	moves := matchFiles(before.snap, current.snap)
	paired := make(map[*graph.Test]*graph.Test, len(current.all))
	for _, path := range slices.Sorted(maps.Keys(current.byFile)) {
		afterTests := current.byFile[path]
		if len(afterTests) == 0 {
			continue
		}
		from := moves.at(path).from
		if from == "" {
			maps.Copy(paired, pairTests(before.all, afterTests, registrationSites{}, nil))
			continue
		}
		sites := moves.sitesBetween(before.snap, current.snap, from, path)
		var settled map[registration]enrollment
		if slices.ContainsFunc(afterTests, positional) {
			settled, _ = sites.inventory()
		}
		maps.Copy(paired, pairTests(before.byFile[from], afterTests, sites, settled))
	}
	return paired
}

// A recovered failure invalidates the whole example, even if the selected
// test survived. A storage refusal stops the run instead.
func readExample(files map[string]string, set *frameworks.Set, prefix string, fail func(string, string)) (*exampleRevision, error) {
	reject := func(got, detail string) (*exampleRevision, error) {
		fail(got, prefix+detail)
		return nil, nil
	}
	// The rule compiler canonicalizes paths and rejects collisions.
	paths := slices.Sorted(maps.Keys(files))
	tracked := make(map[string]bool, len(paths))
	for _, path := range paths {
		tracked[path] = true
	}
	idx := index.New(tracked, set)
	for _, path := range paths {
		if err := idx.Add(path, []byte(files[path])); err != nil {
			return reject("error", fmt.Sprintf("%s: %v", display.Path(path), err))
		}
		if idx.Losses(path) > 0 {
			return reject("parse_error", fmt.Sprintf("syntax error in %s", display.Path(path)))
		}
	}
	open := idx.Open()
	snap := &snapshot{
		files:   map[string]string{},
		tracked: tracked,
		index:   idx,
		code:    map[string]index.Code{},
	}
	out := &exampleRevision{byFile: map[string][]*graph.Test{}, snap: snap}
	for _, path := range paths {
		snap.files[path] = digest(files[path])
		if _, source := language.ForPath(path); source {
			snap.code[path] = open.Code(path, true)
		} else {
			snap.code[path] = index.Code{Known: true}
		}
		tests, err := open.Tests(path, graph.FileLimit)
		if err != nil {
			return nil, fmt.Errorf("%s%w", prefix, err)
		}
		out.byFile[path] = tests
		out.all = append(out.all, tests...)
	}
	if failed := open.Failed(); len(failed) > 0 {
		var reasons []string
		for _, path := range slices.Sorted(maps.Keys(failed)) {
			reasons = append(reasons, display.Path(path)+": "+failed[path].Error())
		}
		return reject("error", strings.Join(reasons, "\n"))
	}
	return out, nil
}
