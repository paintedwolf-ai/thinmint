package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// FactEntry is one evaluated fact on an entity.
type FactEntry struct {
	Name  string      `json:"name"`
	Arg   string      `json:"arg,omitempty"`
	Truth query.Truth `json:"truth"`
}

// EntityFacts holds all evaluated facts for one lowered entity in a test.
type EntityFacts struct {
	Kind  string      `json:"kind"`
	Index int         `json:"index"`
	Label string      `json:"label"`
	Span  graph.Span  `json:"span"`
	Facts []FactEntry `json:"facts"`
}

// UnknownEntry records a limitation observed while lowering the test.
type UnknownEntry struct {
	Reason string     `json:"reason"`
	Span   graph.Span `json:"span"`
}

// FactReport is the complete fact view of one test declaration.
type FactReport struct {
	Path     string         `json:"path"`
	Test     string         `json:"test"`
	Language string         `json:"language"`
	Span     graph.Span     `json:"span"`
	Entities []EntityFacts  `json:"entities"`
	Unknowns []UnknownEntry `json:"unknowns,omitempty"`
}

// FactDiffRow records a single fact whose truth value differs between two tests.
type FactDiffRow struct {
	EntityKind  string      `json:"entity_kind"`
	EntityIndex int         `json:"entity_index"`
	Fact        string      `json:"fact"`
	Arg         string      `json:"arg,omitempty"`
	Left        query.Truth `json:"left"`
	Right       query.Truth `json:"right"`
}

// FactDiff compares two FactReports aligned by entity kind and order.
type FactDiff struct {
	Left     string        `json:"left"`
	Right    string        `json:"right"`
	Warnings []string      `json:"warnings,omitempty"`
	Diffs    []FactDiffRow `json:"diffs"`
}

// InspectFacts evaluates registered facts on one declaration identified as PATH::TEST
// using the production evaluator.
func InspectFacts(o Options, target, entityFilter, factFilter string) (*FactReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	workers := o.Workers
	if workers < 1 {
		workers = 1
	}
	snap, err := buildSnapshot("", []string{filePath}, workers, conventions, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := snap.finish(); err != nil {
		return nil, err
	}
	tests := snap.lower(filePath)
	var match *graph.Test
	for _, t := range tests {
		if t.Name == testName {
			match = t
			break
		}
	}
	if match == nil {
		return nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}

	reg := Registry()
	a := newArena()
	a.domains = fileDomains(tests)
	a.tracked = snap.tracked
	testNode := a.wrap(match)

	rep := &FactReport{
		Path:     filePath,
		Test:     match.Name,
		Language: match.Lang,
		Span:     match.Span,
	}
	for _, u := range match.Unknowns {
		rep.Unknowns = append(rep.Unknowns, UnknownEntry{Reason: u.Reason, Span: u.Site})
	}

	addEntity := func(kind string, idx int, label string, span graph.Span, node *query.Node) {
		if entityFilter != "" && !strings.EqualFold(entityFilter, kind) {
			return
		}
		ef := EntityFacts{Kind: kind, Index: idx, Label: label, Span: span}
		for _, fname := range slices.Sorted(mapsKeys(reg.Facts)) {
			if factFilter != "" && fname != factFilter {
				continue
			}
			sig := reg.Facts[fname]
			switch len(sig) {
			case 1:
				if sig[0] != kind {
					continue
				}
				tr := a.fact(fname, []any{node})
				ef.Facts = append(ef.Facts, FactEntry{Name: fname, Truth: tr})
			case 2:
				if sig[0] != kind {
					continue
				}
				if choices, ok := reg.Choices[sig[1]]; ok {
					for _, ch := range choices {
						tr := a.fact(fname, []any{node, ch})
						if tr == query.True || tr == query.Unknown || factFilter != "" {
							ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: ch, Truth: tr})
						}
					}
				}
			}
		}
		rep.Entities = append(rep.Entities, ef)
	}

	addEntity("Test", 0, match.Name, match.Span, testNode)
	for i, c := range match.Checks {
		addEntity("Check", i, clip(c.Expr), c.Span, a.wrap(c))
	}
	for i, op := range match.Operations {
		addEntity("Operation", i, clip(op.Name), op.Span, a.wrap(op))
	}
	for i, v := range match.Values {
		addEntity("Value", i, clip(v.Raw), v.Span, a.wrap(v))
	}
	for i, p := range match.Paths {
		addEntity("Path", i, fmt.Sprintf("path#%d", i), match.Span, a.wrap(p))
	}
	for i, l := range match.Loops {
		addEntity("Loop", i, fmt.Sprintf("loop#%d", i), l.Span, a.wrap(l))
	}
	return rep, nil
}

// DiffFacts aligns entities of two FactReports by kind and ordinal and returns
// every fact whose truth value differs (with unknown counted as a value).
func DiffFacts(left, right *FactReport) *FactDiff {
	out := &FactDiff{
		Left:  left.Path + "::" + left.Test,
		Right: right.Path + "::" + right.Test,
	}
	byKey := func(rep *FactReport) map[string]EntityFacts {
		m := map[string]EntityFacts{}
		for _, e := range rep.Entities {
			m[fmt.Sprintf("%s#%d", e.Kind, e.Index)] = e
		}
		return m
	}
	lm := byKey(left)
	rm := byKey(right)

	// Warn when entity counts differ by kind.
	countByKind := func(rep *FactReport) map[string]int {
		c := map[string]int{}
		for _, e := range rep.Entities {
			c[e.Kind]++
		}
		return c
	}
	lc, rc := countByKind(left), countByKind(right)
	allKinds := map[string]bool{}
	for k := range lc {
		allKinds[k] = true
	}
	for k := range rc {
		allKinds[k] = true
	}
	for _, k := range slices.Sorted(mapsKeys(allKinds)) {
		if lc[k] != rc[k] {
			out.Warnings = append(out.Warnings, fmt.Sprintf("alignment warning: %s count differs (%d vs %d)", k, lc[k], rc[k]))
		}
	}

	keys := map[string]bool{}
	for k := range lm {
		keys[k] = true
	}
	for k := range rm {
		keys[k] = true
	}
	for _, k := range slices.Sorted(mapsKeys(keys)) {
		le, lok := lm[k]
		re, rok := rm[k]
		if !lok || !rok {
			continue
		}
		lf := indexFactEntries(le.Facts)
		rf := indexFactEntries(re.Facts)
		fkeys := map[string]bool{}
		for fk := range lf {
			fkeys[fk] = true
		}
		for fk := range rf {
			fkeys[fk] = true
		}
		for _, fk := range slices.Sorted(mapsKeys(fkeys)) {
			lt := lf[fk]
			if lt == "" {
				lt = query.False
			}
			rt := rf[fk]
			if rt == "" {
				rt = query.False
			}
			if lt != rt {
				fname, farg, _ := strings.Cut(fk, "\x00")
				out.Diffs = append(out.Diffs, FactDiffRow{
					EntityKind:  le.Kind,
					EntityIndex: le.Index,
					Fact:        fname,
					Arg:         farg,
					Left:        lt,
					Right:       rt,
				})
			}
		}
	}
	return out
}

func indexFactEntries(entries []FactEntry) map[string]query.Truth {
	m := make(map[string]query.Truth, len(entries))
	for _, e := range entries {
		m[e.Name+"\x00"+e.Arg] = e.Truth
	}
	return m
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// WhyNotBinding summarizes one candidate binding evaluated for a rule.
type WhyNotBinding struct {
	SubjectID string       `json:"subject_id"`
	Label     string       `json:"label"`
	Span      graph.Span   `json:"span"`
	Truth     query.Truth  `json:"truth"`
	Decisive  *query.Step  `json:"decisive,omitempty"`
	Steps     []query.Step `json:"steps,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

// WhyNotReport explains why a rule matched or stayed silent on one test.
type WhyNotReport struct {
	RuleID     string          `json:"rule_id"`
	Path       string          `json:"path"`
	Test       string          `json:"test"`
	Incomplete bool            `json:"incomplete,omitempty"`
	Bindings   []WhyNotBinding `json:"bindings"`
	Unknowns   []UnknownEntry  `json:"unknowns,omitempty"`
}

// ExplainRule replays one rule against PATH::TEST and returns each binding
// tried together with the first false/unknown clause and declaration unknowns.
func ExplainRule(p *query.Plan, o Options, ruleID, target string) (*WhyNotReport, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return nil, fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	workers := o.Workers
	if workers < 1 {
		workers = 1
	}
	snap, err := buildSnapshot("", []string{filePath}, workers, conventions, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := snap.finish(); err != nil {
		return nil, err
	}
	tests := snap.lower(filePath)
	var match *graph.Test
	for _, t := range tests {
		if t.Name == testName {
			match = t
			break
		}
	}
	if match == nil {
		return nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}
	a := newArena()
	a.domains = fileDomains(tests)
	a.tracked = snap.tracked
	root := a.wrap(match)

	traces, incomplete, err := p.TraceRule(ruleID, "test", fields{"test": root}, a.fact)
	if err != nil {
		return nil, err
	}
	rep := &WhyNotReport{
		RuleID:     ruleID,
		Path:       filePath,
		Test:       match.Name,
		Incomplete: incomplete,
	}
	for _, u := range match.Unknowns {
		rep.Unknowns = append(rep.Unknowns, UnknownEntry{Reason: u.Reason, Span: u.Site})
	}
	for _, tr := range traces {
		b := WhyNotBinding{
			SubjectID: tr.Subject.ID,
			Label:     clip(evidence(tr.Subject.Data)),
			Span:      location(tr.Subject.Data),
			Truth:     tr.Truth,
			Steps:     tr.Steps,
			Truncated: tr.Truncated,
		}
		for i := range tr.Steps {
			if tr.Steps[i].Truth != query.True {
				s := tr.Steps[i]
				b.Decisive = &s
				break
			}
		}
		rep.Bindings = append(rep.Bindings, b)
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
// without touching disk or executing scanned code.
func TestRuleExamples(p *query.Plan, o Options) (*ExampleTestReport, error) {
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	rep := &ExampleTestReport{}
	for _, rule := range p.Rules {
		if len(o.Rules) > 0 && !slices.Contains(o.Rules, rule.ID) {
			continue
		}
		for _, ex := range rule.Examples {
			rep.Total++
			idx := &graph.Index{Frameworks: conventions}
			tracked := map[string]bool{}
			var paths []string
			for fpath, body := range ex.Files {
				tracked[fpath] = true
				paths = append(paths, fpath)
				if err := idx.Add(fpath, []byte(body)); err != nil {
					rep.Failures = append(rep.Failures, ExampleFailure{
						RuleID: rule.ID, Example: ex.Name, Surface: ex.Surface,
						Expect: ex.Expect, Got: "error", Detail: err.Error(),
					})
					continue
				}
			}
			slices.Sort(paths)
			lower := idx.Lowerer(tracked)
			var tests []*graph.Test
			for _, fpath := range paths {
				tests = append(tests, lower(fpath)...)
			}
			if len(tests) == 0 {
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID, Example: ex.Name, Surface: ex.Surface,
					Expect: ex.Expect, Got: "no_tests", Detail: "no test declarations discovered",
				})
				continue
			}

			matched := false
			sawUnknown := false
			domains := fileDomains(tests)
			for _, t := range tests {
				if len(t.Unknowns) > 0 {
					sawUnknown = true
				}
				a := newArena()
				a.domains = domains
				a.tracked = tracked
				root := a.wrap(t)
				res := p.Eval("test", fields{"test": root}, a.fact)
				for _, m := range res.Matches {
					if m.Rule.ID == rule.ID {
						matched = true
					}
				}
				if res.Unknown > 0 {
					sawUnknown = true
				}
			}

			got := "clear"
			if matched {
				got = "match"
			} else if sawUnknown && ex.Expect == "unknown" {
				got = "unknown"
			}
			if got != ex.Expect {
				rep.Failures = append(rep.Failures, ExampleFailure{
					RuleID: rule.ID, Example: ex.Name, Surface: ex.Surface,
					Expect: ex.Expect, Got: got,
				})
			} else {
				rep.Passed++
			}
		}
	}
	return rep, nil
}
