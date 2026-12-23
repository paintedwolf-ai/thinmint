package conformance_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// obligation is one meaning the front end must carry, with a pair for each
// surface that has it.
type obligation struct {
	Obligation string `json:"obligation"`
	Pairs      []pair `json:"pairs"`
	file       string
}

// pair holds a positive case, a control that differs only in what carries the
// meaning, and a case the source does not settle.
type pair struct {
	Surface  string    `json:"surface"`
	Rule     string    `json:"rule"`
	Target   string    `json:"target"`
	Positive *pairCase `json:"positive"`
	Control  *pairCase `json:"control"`
	Unknown  *pairCase `json:"unknown"`
	Settled  string    `json:"settled"` // why no source leaves the meaning open
}

type pairCase struct {
	Rule   string   `json:"rule"`   // when it is not the rule of the pair
	Target string   `json:"target"` // when it is not the target of the pair
	Expect []string `json:"expect"` // any of these outcomes
	Value  *string  `json:"value"`  // the wrong value that a match says the check accepts
	Note   string   `json:"note"`
	Fails  string   `json:"fails"` // the card that makes a wrong case right
	Waits  string   `json:"waits"` // why the common tree does not give this answer yet
	files  map[string]string
}

var (
	pairCard     = regexp.MustCompile(`^LC07$`)
	pairOutcomes = []string{"match", "clear", "unknown"}
)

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
	raw, err := json.Marshal(doc.Plain())
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	o := &obligation{file: strings.TrimSuffix(name, ".txt")}
	if err := dec.Decode(o); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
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
			case len(c.Expect) == 0 || slices.ContainsFunc(c.Expect, func(e string) bool { return !slices.Contains(pairOutcomes, e) }):
				return fmt.Errorf("%s/%s: expect must list outcomes from %v", at, name, pairOutcomes)
			case c.Value != nil && !slices.Equal(c.Expect, []string{"match"}):
				return fmt.Errorf("%s/%s: only a match has a value", at, name)
			case c.Fails != "" && !pairCard.MatchString(c.Fails):
				return fmt.Errorf("%s/%s: %q is not a card that owns front-end work", at, name, c.Fails)
			}
		}
		if slices.ContainsFunc(cases["positive"].Expect, func(e string) bool { return slices.Contains(cases["control"].Expect, e) }) {
			return fmt.Errorf("%s: one outcome satisfies the positive and the control", at)
		}
		if p.Unknown != nil && slices.Contains(p.Unknown.Expect, "match") {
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

// accepts says whether every finding in the detail of an evidence mismatch
// reports value as the alternative that the check lets through.
func accepts(detail, value string) bool {
	_, got, _ := strings.Cut(detail, "; got [")
	reported := strings.Count(got, " witness=")
	return reported > 0 && strings.Count(got, "; alternative "+value+`"`) == reported
}

// judge says what is wrong with a case, given the outcome the engine reported.
// An exemption covers a wrong outcome. A case that could not be evaluated is
// always wrong.
func (c *pairCase) judge(got, detail string) string {
	if got == "evidence_mismatch" && c.Value != nil {
		got = "match with another value"
		if accepts(detail, *c.Value) {
			got, detail = "match", ""
		}
	}
	evaluated := slices.Contains(pairOutcomes, got) || got == "match with another value"
	right := slices.Contains(c.Expect, got)
	switch {
	case !evaluated:
		return fmt.Sprintf("could not be evaluated: %s %s", got, detail)
	case right && c.Fails != "":
		return fmt.Sprintf("holds now, so remove its exemption for %s", c.Fails)
	case !right && c.Fails == "":
		return fmt.Sprintf("got %s %s, want one of %v", got, detail, c.Expect)
	}
	return ""
}

// judgeWaiting is judge for the common tree. A case that waits may be left open. No
// wrong answer is excused, and the mark ends when the case holds.
func (c *pairCase) judgeWaiting(got, detail string) string {
	plain := *c
	plain.Fails = "" // an exemption is for the adapters
	msg := plain.judge(got, detail)
	switch {
	case c.Waits == "":
		return msg
	case msg == "":
		return "holds now, so remove what it waits for: " + c.Waits
	case got == "unknown":
		return ""
	}
	return msg
}

func loadPairs(t *testing.T) []*obligation {
	t.Helper()
	entries, err := os.ReadDir("pairs")
	if err != nil {
		t.Fatal(err)
	}
	var out []*obligation
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join("pairs", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		o, err := decodeObligation(e.Name(), string(data))
		if err != nil {
			t.Error(err) // the others can still say something
			continue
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

// waitsFor returns the language of a surface if it is not supported yet.
func waitsFor(surface string) (language.Unsupported, bool) {
	all := language.Waiting()
	i := slices.IndexFunc(all, func(u language.Unsupported) bool { return u.Name == surface })
	if i < 0 {
		return language.Unsupported{}, false
	}
	return all[i], true
}

func TestConformancePairs(t *testing.T) {
	plan := pairPlan(t)
	surfaces, left := map[string]bool{}, map[string]int{}
	for _, s := range graph.Surfaces() {
		surfaces[s.Name] = true
	}
	examples := map[string][]query.Example{}
	cases := map[string]*pairCase{}
	for _, o := range loadPairs(t) {
		for _, p := range o.Pairs {
			if !surfaces[p.Surface] {
				t.Errorf("%s: unknown surface %q", o.file, p.Surface)
			}
			if _, off := waitsFor(p.Surface); off {
				left[p.Surface]++
				continue
			}
			for name, c := range p.cases() {
				id := o.file + "/" + p.Surface + "/" + name
				cases[id] = c
				ex := query.Example{Name: id, Surface: p.Surface, Expect: c.Expect[0], Files: c.files, Target: p.Target, WitnessValue: c.Value}
				if c.Target != "" {
					ex.Target = c.Target
				}
				rule := p.Rule
				if c.Rule != "" {
					rule = c.Rule
				}
				examples[rule] = append(examples[rule], ex)
			}
		}
	}
	for _, surface := range slices.Sorted(maps.Keys(left)) {
		u, _ := waitsFor(surface)
		t.Run(surface, func(t *testing.T) { t.Skipf("%d pairs wait for %s: %s", left[surface], u.Name, u.Reason) })
	}
	var ids []string
	for i := range plan.Rules {
		if ex, ok := examples[plan.Rules[i].ID]; ok {
			plan.Rules[i].Examples = ex
			plan.Rules[i].Unsupported = nil // it says that the rule has no example that matches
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
	waiting := 0
	for _, u := range language.Waiting() {
		if n := rep.Waiting[u.Name]; n > 0 {
			t.Logf("%d cases wait for %s: %s", n, u.Name, u.Reason)
			waiting += n
		}
	}
	if rep.Total+waiting != len(cases) || rep.Passed+len(rep.Failures) != rep.Total {
		t.Fatalf("evaluated %d of %d cases, and %d wait: %d pass, %d fail", rep.Total, len(cases), waiting, rep.Passed, len(rep.Failures))
	}
	wrong := map[string]engine.ExampleFailure{}
	for _, f := range rep.Failures {
		wrong[f.Example] = f
	}
	for id, c := range cases {
		got, detail := c.Expect[0], ""
		f, ok := wrong[id]
		if !ok && rep.Waiting[strings.Split(id, "/")[1]] > 0 {
			continue // its language is not supported yet
		}
		if ok {
			got, detail = f.Got, f.Detail
		}
		if msg := c.judgeWaiting(got, detail); msg != "" {
			t.Errorf("%s: %s", id, msg)
		}
	}
}

func TestPairExemptions(t *testing.T) {
	clear := &pairCase{Expect: []string{"clear", "unknown"}}
	value := "aa"
	witness := &pairCase{Expect: []string{"match"}, Value: &value}
	exempt := &pairCase{Expect: []string{"clear"}, Fails: "LC07"}
	for _, tc := range []struct {
		name        string
		c           *pairCase
		got, detail string
		ok          bool
	}{
		{"expected outcome", clear, "clear", "", true},
		{"other accepted outcome", clear, "unknown", "", true},
		{"wrong outcome", clear, "match", "", false},
		{"exempt wrong outcome", exempt, "match", "", true},
		{"stale exemption", exempt, "clear", "", false},
		{"exemption hides no broken fixture", exempt, "parse_error", "", false},
		{"exemption hides no missing test", exempt, "missing_target", "", false},
		{"match with the value", witness, "evidence_mismatch", `want x; got [a.py:1 witness=t:"type; alternative aa"]`, true},
		{"match with another value", witness, "evidence_mismatch", `want x; got [a.py:1 witness=t:"type; alternative baa"]`, false},
	} {
		if msg := tc.c.judge(tc.got, tc.detail); (msg == "") != tc.ok {
			t.Errorf("%s: judge = %q", tc.name, msg)
		}
	}
}

func TestPairThatWaits(t *testing.T) {
	missing := &pairCase{Expect: []string{"match"}, Fails: "LC07", Waits: "a reason"}
	control := &pairCase{Expect: []string{"clear"}, Waits: "a reason"}
	for _, tc := range []struct {
		name string
		c    *pairCase
		got  string
		ok   bool
	}{
		{"left open", missing, "unknown", true},
		{"wrong", missing, "clear", false},
		{"found now", missing, "match", false},
		{"control left open", control, "unknown", true},
		{"control that is reported", control, "match", false},
		{"control that holds now", control, "clear", false},
		{"broken fixture", control, "parse_error", false},
		{"open without a reason", &pairCase{Expect: []string{"clear"}}, "unknown", false},
	} {
		if msg := tc.c.judgeWaiting(tc.got, ""); (msg == "") != tc.ok {
			t.Errorf("%s: %q", tc.name, msg)
		}
	}
}

func TestPairMustSeparateItsCases(t *testing.T) {
	const good = `obligation: x
pairs:
- surface: py
  rule: T409
  positive: {expect: [match]}
  control: {expect: [clear]}
  unknown: {expect: [unknown]}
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
		"control like positive": {"[clear]", "[match]", false},
		"certain unknown":       {"[unknown]", "[match]", false},
		"no control":            {"  control: {expect: [clear]}\n", "", false},
		"no fixture":            {"-- py/control/a.py --\n", "", false},
		"fixture of no case":    {"py/control", "go/control", false},
		"unowned exemption":     {"[clear]", "[clear], fails: later", false},
	} {
		_, err := decodeObligation("x.txt", strings.Replace(good, tc.old, tc.new, 1))
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
