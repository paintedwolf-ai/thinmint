package conformance_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// obligation is one meaning the front end must carry, with a pair for each
// surface that has it.
type obligation struct {
	Obligation string `doc:"obligation"`
	Pairs      []pair `doc:"pairs"`
	file       string
}

// pair holds a positive case, a control that differs only in what carries the
// meaning, and a case the source does not settle.
type pair struct {
	Surface  string    `doc:"surface"`
	Rule     string    `doc:"rule"`
	Target   string    `doc:"target"`
	Positive *pairCase `doc:"positive"`
	Control  *pairCase `doc:"control"`
	Unknown  *pairCase `doc:"unknown"`
	Settled  string    `doc:"settled"` // why no source leaves the meaning open
}

type pairCase struct {
	Rule   string  `doc:"rule"`   // when it is not the rule of the pair
	Target string  `doc:"target"` // when it is not the target of the pair
	Expect string  `doc:"expect"`
	Value  *string `doc:"value"` // the wrong value that a match says the check accepts
	Note   string  `doc:"note"`
	Waits  string  `doc:"waits"` // why the analyzer leaves this case open
	files  map[string]string
}

var pairOutcomes = []string{"match", "clear", "unknown"}

// section starts one fixture file: "-- surface/case/path --".
var section = regexp.MustCompile(`(?m)^-- ([a-z]+)/(positive|control|unknown)/(\S+) --\n`)

// decodeObligation reads a YAML header and the fixture files after it, which
// are plain text so that every source is written as it is.
func decodeObligation(name, text string) (*obligation, error) {
	marks := section.FindAllStringSubmatchIndex(text, -1)
	header := text
	if len(marks) > 0 {
		header = text[:marks[0][0]]
	}
	doc, err := docload.Decode(docload.Source{Name: strings.TrimSuffix(name, ".txt") + ".yaml", Data: []byte(header)})
	if err != nil {
		return nil, err
	}
	// Into also accepts singletons. A fixture must list its surface pairs.
	if pairs, ok := doc.Field("pairs"); ok && !pairs.IsList() {
		return nil, pairs.Errorf("expected a list of pairs")
	}
	o := &obligation{file: strings.TrimSuffix(name, ".txt")}
	if err := docload.Into(doc, o); err != nil {
		return nil, err
	}
	for i, m := range marks {
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		surface, which, path := text[m[2]:m[3]], text[m[4]:m[5]], text[m[6]:m[7]]
		at := slices.IndexFunc(o.Pairs, func(p pair) bool { return p.Surface == surface })
		if at < 0 || o.Pairs[at].cases()[which] == nil {
			return nil, fmt.Errorf("%s: %s/%s/%s belongs to no case", name, surface, which, path)
		}
		c := o.Pairs[at].cases()[which]
		if _, dup := c.files[path]; dup {
			return nil, fmt.Errorf("%s: %s/%s/%s is given twice", name, surface, which, path)
		}
		if c.files == nil {
			c.files = map[string]string{}
		}
		c.files[path] = text[m[1]:end]
	}
	return o, o.check()
}

func (o *obligation) check() error {
	if o.Obligation == "" || len(o.Pairs) == 0 {
		return fmt.Errorf("%s: an obligation needs its meaning and a pair", o.file)
	}
	seen := map[string]bool{}
	for _, p := range o.Pairs {
		at := o.file + "/" + p.Surface
		if seen[p.Surface] {
			return fmt.Errorf("%s: the surface has two pairs", at)
		}
		seen[p.Surface] = true
		cases := p.cases()
		for name, c := range cases {
			switch {
			case c == nil:
				return fmt.Errorf("%s: no %s case", at, name)
			case len(c.files) == 0:
				return fmt.Errorf("%s/%s: no files", at, name)
			case !slices.Contains(pairOutcomes, c.Expect):
				return fmt.Errorf("%s/%s: expect must be one of %v", at, name, pairOutcomes)
			case c.Value != nil && c.Expect != "match":
				return fmt.Errorf("%s/%s: only a match has a value", at, name)
			}
		}
		if p.Positive.Expect == p.Control.Expect {
			return fmt.Errorf("%s: one outcome satisfies the positive and the control", at)
		}
		if p.Unknown != nil && p.Unknown.Expect == "match" {
			return fmt.Errorf("%s: a match is a certain answer to an unsettled case", at)
		}
	}
	return nil
}

func (p pair) cases() map[string]*pairCase {
	cases := map[string]*pairCase{"positive": p.Positive, "control": p.Control, "unknown": p.Unknown}
	if p.Unknown == nil && p.Settled != "" {
		delete(cases, "unknown")
	}
	return cases
}

// judge says what is wrong with a case, given the outcome the engine reported.
// A case that waits may be left open; no wrong answer is excused, and the wait
// ends when the case holds. A case that could not be evaluated is always wrong.
func (c *pairCase) judge(got, detail string, alternatives ...string) string {
	if got == "evidence_mismatch" && c.Value != nil {
		got = "match with another value"
		if len(alternatives) > 0 && !slices.ContainsFunc(alternatives, func(v string) bool { return v != *c.Value }) {
			got, detail = "match", ""
		}
	}
	evaluated := slices.Contains(pairOutcomes, got) || got == "match with another value" || got == "unsupported_surface"
	right := c.Expect == got
	switch {
	case !evaluated:
		return fmt.Sprintf("could not be evaluated: %s %s", got, detail)
	case right && c.Waits != "":
		return "holds now, so remove what it waits for: " + c.Waits
	case c.Waits != "" && got == "unknown":
		return ""
	case !right:
		return fmt.Sprintf("got %s %s, want %s", got, detail, c.Expect)
	}
	return ""
}

func loadPairs(t *testing.T, dir string) []*obligation {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	surfaces := map[string]bool{}
	for _, s := range language.Surfaces() {
		surfaces[s.Name] = true
	}
	var out []*obligation
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		o, err := decodeObligation(e.Name(), string(data))
		if err != nil {
			t.Error(err) // the others can still say something
			continue
		}
		for _, p := range o.Pairs {
			if !surfaces[p.Surface] {
				t.Errorf("%s: unknown surface %q", o.file, p.Surface)
			}
		}
		out = append(out, o)
	}
	return out
}

// pairPlan holds the bundled rules and the probes.
func pairPlan(t *testing.T) *query.Plan {
	t.Helper()
	var src []query.Source
	for _, path := range []string{"../../../rules", "../../../predicates", "probes.yaml"} {
		modules, err := query.LoadModules(filepath.FromSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, modules...)
	}
	plan, err := query.Compile(src, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

type expectedPairCase struct {
	rule    string
	surface string
	c       *pairCase
}

// reconcilePairReport validates report accounting and evaluates every expected
// pair case without silently normalizing unverified unsupported_surface matches.
func reconcilePairReport(rep *engine.ExampleTestReport, cases map[string]expectedPairCase) (errs []string) {
	if rep.Total != len(cases) {
		return []string{fmt.Sprintf("evaluated %d of %d live cases", rep.Total, len(cases))}
	}
	if rep.Passed+len(rep.Failures) != rep.Total {
		return []string{fmt.Sprintf("incomplete report accounting: passed=%d failures=%d total=%d", rep.Passed, len(rep.Failures), rep.Total)}
	}
	wrong := map[string]engine.ExampleFailure{}
	for _, f := range rep.Failures {
		exp, known := cases[f.Example]
		if !known {
			return []string{fmt.Sprintf("unexpected failure for unknown case %q: %+v", f.Example, f)}
		}
		if _, dup := wrong[f.Example]; dup {
			return []string{fmt.Sprintf("duplicate failure for case %q: %+v", f.Example, f)}
		}
		if f.RuleID == "" || f.RuleID != exp.rule || f.Surface == "" || f.Surface != exp.surface || f.Expect == "" || f.Expect != exp.c.Expect {
			return []string{fmt.Sprintf("failure metadata mismatch for %q: got (rule=%q surface=%q expect=%q), want (%q, %q, %q)",
				f.Example, f.RuleID, f.Surface, f.Expect, exp.rule, exp.surface, exp.c.Expect)}
		}
		wrong[f.Example] = f
	}
	for id, exp := range cases {
		got, detail := exp.c.Expect, ""
		if f, ok := wrong[id]; ok {
			got, detail = f.Got, f.Detail
			// Preserve unsupported_surface distinct from observed result unless
			// a waiting case explicitly observed unknown (never accept an
			// unverified unsupported_surface match as proven).
			if got == "unsupported_surface" && exp.c.Waits != "" && f.Observed == "unknown" {
				got = f.Observed
			}
		}
		if msg := exp.c.judge(got, detail, wrong[id].Alternatives...); msg != "" {
			errs = append(errs, fmt.Sprintf("%s: %s", id, msg))
		}
	}
	return errs
}

func TestConformancePairs(t *testing.T) {
	plan := pairPlan(t)
	examples := map[string][]query.Example{}
	cases := map[string]expectedPairCase{}
	for _, o := range loadPairs(t, "pairs") {
		for _, p := range o.Pairs {
			for name, c := range p.cases() {
				id := o.file + "/" + p.Surface + "/" + name
				ex := query.Example{Name: id, Surface: p.Surface, Expect: c.Expect, Files: c.files, Target: p.Target, WitnessValue: c.Value}
				if c.Target != "" {
					ex.Target = c.Target
				}
				rule := p.Rule
				if c.Rule != "" {
					rule = c.Rule
				}
				cases[id] = expectedPairCase{rule: rule, surface: p.Surface, c: c}
				examples[rule] = append(examples[rule], ex)
			}
		}
	}
	var ids []string
	for i := range plan.Rules {
		if ex, ok := examples[plan.Rules[i].ID]; ok {
			plan.Rules[i].Examples = ex
			ids = append(ids, plan.Rules[i].ID)
		}
	}
	if len(ids) != len(examples) {
		t.Fatalf("pairs name rules that do not exist: have %v of %d", ids, len(examples))
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{Rules: ids})
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range reconcilePairReport(rep, cases) {
		t.Error(msg)
	}
}

func TestPairReportReconciliation(t *testing.T) {
	t.Parallel()
	val := "aa"
	matchCase := expectedPairCase{rule: "T703", surface: "go", c: &pairCase{Expect: "match", Value: &val}}
	waitCase := expectedPairCase{rule: "T703", surface: "go", c: &pairCase{Expect: "match", Waits: "open"}}
	clearCase := expectedPairCase{rule: "T703", surface: "go", c: &pairCase{Expect: "clear"}}

	// Incomplete accounting (Passed + len(Failures) != Total) must fail even with no failures.
	if errs := reconcilePairReport(&engine.ExampleTestReport{Total: 2, Passed: 1}, map[string]expectedPairCase{
		"a": matchCase, "b": clearCase,
	}); len(errs) == 0 {
		t.Error("expected incomplete report (Passed+len(Failures) != Total) to fail")
	}

	// Unknown failure key and duplicate failure key must fail.
	if errs := reconcilePairReport(&engine.ExampleTestReport{
		Total: 1, Passed: 0,
		Failures: []engine.ExampleFailure{{RuleID: "T703", Example: "foreign", Surface: "go", Expect: "clear", Got: "match"}},
	}, map[string]expectedPairCase{"a": clearCase}); len(errs) == 0 {
		t.Error("expected unknown failure example key to fail")
	}
	if errs := reconcilePairReport(&engine.ExampleTestReport{
		Total: 2, Passed: 0,
		Failures: []engine.ExampleFailure{
			{RuleID: "T703", Example: "a", Surface: "go", Expect: "clear", Got: "match"},
			{RuleID: "T703", Example: "a", Surface: "go", Expect: "clear", Got: "clear"},
		},
	}, map[string]expectedPairCase{"a": clearCase, "b": matchCase}); len(errs) == 0 {
		t.Error("expected duplicate failure example key to fail")
	}

	// Waiting case on unsupported surface observing unknown remains allowed;
	// supported passing control succeeds cleanly.
	validWaitFail := engine.ExampleFailure{
		RuleID: "T703", Example: "w", Surface: "go", Expect: "match",
		Got: "unsupported_surface", Observed: "unknown",
	}
	validWaitCases := map[string]expectedPairCase{"w": waitCase, "ok": clearCase}
	if errs := reconcilePairReport(&engine.ExampleTestReport{
		Total: 2, Passed: 1,
		Failures: []engine.ExampleFailure{validWaitFail},
	}, validWaitCases); len(errs) != 0 {
		t.Errorf("expected waiting unsupported unknown + supported control to pass, got %v", errs)
	}

	// Mutating any single metadata field (empty or nonempty mismatch) on the
	// otherwise accepted waiting report must fail on metadata validation alone.
	for _, tc := range []struct {
		name   string
		mutate func(*engine.ExampleFailure)
	}{
		{"wrong_rule", func(f *engine.ExampleFailure) { f.RuleID = "T405" }},
		{"empty_rule", func(f *engine.ExampleFailure) { f.RuleID = "" }},
		{"wrong_surface", func(f *engine.ExampleFailure) { f.Surface = "py" }},
		{"empty_surface", func(f *engine.ExampleFailure) { f.Surface = "" }},
		{"wrong_expect", func(f *engine.ExampleFailure) { f.Expect = "clear" }},
		{"empty_expect", func(f *engine.ExampleFailure) { f.Expect = "" }},
	} {
		mutated := validWaitFail
		tc.mutate(&mutated)
		if errs := reconcilePairReport(&engine.ExampleTestReport{
			Total: 2, Passed: 1,
			Failures: []engine.ExampleFailure{mutated},
		}, validWaitCases); len(errs) == 0 {
			t.Errorf("%s: expected missing/mismatched failure metadata to fail", tc.name)
		}
	}

	// Unsupported surface with observed match must NOT be normalized to proven pass!
	if errs := reconcilePairReport(&engine.ExampleTestReport{
		Total: 1, Passed: 0,
		Failures: []engine.ExampleFailure{{RuleID: "T703", Example: "a", Surface: "go", Expect: "match", Got: "unsupported_surface", Observed: "match"}},
	}, map[string]expectedPairCase{"a": matchCase}); len(errs) == 0 {
		t.Error("expected unsupported_surface with observed match to fail rather than pass unverified")
	}
}

func TestPairJudging(t *testing.T) {
	clear := &pairCase{Expect: "clear"}
	value := "aa"
	witness := &pairCase{Expect: "match", Value: &value}
	missing := &pairCase{Expect: "match", Waits: "a reason"}
	control := &pairCase{Expect: "clear", Waits: "a reason"}
	for _, tc := range []struct {
		name        string
		c           *pairCase
		got, detail string
		ok          bool
	}{
		{"expected outcome", clear, "clear", "", true},
		{"unresolved without a wait", clear, "unknown", "", false},
		{"wrong outcome", clear, "match", "", false},
		{"surface without support", clear, "unsupported_surface", "", false},
		{"left open", missing, "unknown", "", true},
		{"waiting case on unsupported surface", missing, "unsupported_surface", "reason", false},
		{"wrong while waiting", missing, "clear", "", false},
		{"found now", missing, "match", "", false},
		{"control left open", control, "unknown", "", true},
		{"control that is reported", control, "match", "", false},
		{"control that holds now", control, "clear", "", false},
		{"broken fixture", control, "parse_error", "", false},
		{"missing target", control, "missing_target", "", false},
	} {
		if msg := tc.c.judge(tc.got, tc.detail); (msg == "") != tc.ok {
			t.Errorf("%s: judge = %q", tc.name, msg)
		}
	}
	for _, values := range [][]string{nil, {"aa"}, {"aa", "aa"}, {"baa"}, {"aa", "baa"}} {
		want := len(values) != 0 && !slices.Contains(values, "baa")
		if msg := witness.judge("evidence_mismatch", "", values...); (msg == "") != want {
			t.Errorf("alternatives %v: %s", values, msg)
		}
	}
}

func TestPairMustSeparateItsCases(t *testing.T) {
	const good = `obligation: x
pairs:
- surface: py
  rule: T409
  positive: {expect: match}
  control: {expect: clear}
  unknown: {expect: unknown}
-- py/positive/a.py --
x = "${1}"
-- py/control/a.py --
-- py/unknown/a.py --
`
	for name, tc := range map[string]struct {
		old, new string
		ok       bool
	}{
		"complete":              {"", "", true},
		"singleton":             {"- surface: py", "  surface: py", false},
		"unknown header key":    {"obligation: x", "obligation: x\nextra: x", false},
		"unknown pair key":      {"rule: T409", "rule: T409\n  rules: T409", false},
		"unknown case key":      {"expect: clear", "expect: clear, notes: x", false},
		"boolean note":          {"expect: clear", "expect: clear, note: true", false},
		"numeric witness":       {"expect: match", "expect: match, value: 0", false},
		"list":                  {"expect: clear", "expect: [clear]", false},
		"two verdicts":          {"expect: clear", "expect: [clear, unknown]", false},
		"invalid":               {"expect: clear", "expect: ambiguous", false},
		"missing":               {"expect: clear", "note: no verdict", false},
		"witness on control":    {"expect: clear", "expect: clear, value: x", false},
		"control like positive": {"clear", "match", false},
		"unknown case name":     {"unknown", "match", false},
		"certain unknown":       {"expect: unknown", "expect: match", false},
		"no control":            {"  control: {expect: clear}\n", "", false},
		"no fixture":            {"-- py/control/a.py --\n", "", false},
		"fixture of no case":    {"py/control", "go/control", false},
	} {
		_, err := decodeObligation("x.txt", strings.Replace(good, tc.old, tc.new, 1))
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	for _, value := range []string{"", "0", "true"} {
		text := strings.Replace(good, "expect: match", fmt.Sprintf("expect: match, value: %q", value), 1)
		o, err := decodeObligation("x.txt", text)
		if err != nil {
			t.Fatal(err)
		}
		if got := o.Pairs[0].Positive.Value; got == nil || *got != value {
			t.Errorf("lost text witness %q", value)
		}
	}
}
