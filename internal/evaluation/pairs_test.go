package evaluation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type fakeFinding struct {
	rule, key   string
	observation bool
}

func report(tests int, groups map[string][]fakeFinding) *PairReport {
	var r PairReport
	r.Run.Tests = tests
	for decl, fs := range groups {
		var g ReportGroup
		g.Test, g.Declaration.Path = decl, "a_test.go"
		for _, f := range fs {
			var rf ReportFinding
			rf.BindingKey, rf.Rule.ID, rf.Rule.Observation = f.key, f.rule, f.observation
			g.Findings = append(g.Findings, rf)
		}
		r.Groups = append(r.Groups, g)
	}
	return &r
}

func pair(lineage, language, commit, decl string) Pair {
	return Pair{Lineage: lineage, Repository: lineage, Language: language, Commit: commit, Parent: commit + "^", Path: "a_test.go", Declaration: decl,
		Delta: Delta{Retained: 1, Added: 1, SourcesChanged: true}, Before: commit + "-before", After: commit + "-after"}
}

func TestScorePairsMatchesByRuleAndBindingKey(t *testing.T) {
	reports := map[string]*PairReport{
		"c1-before": report(4, map[string][]fakeFinding{
			"TestResolved":    {{"T621", "", false}},
			"TestPersisting":  {{"T310", "k1", false}},
			"TestRebound":     {{"T301", "k1", false}},
			"TestObservation": {{"T633", "k2", true}},
		}),
		"c1-after": report(4, map[string][]fakeFinding{
			"TestPersisting":  {{"T310", "k1", false}, {"T670", "k1", false}},
			"TestRebound":     {{"T301", "k9", false}},
			"TestObservation": {{"T633", "k2", true}},
		}),
	}
	var pairs []Pair
	for _, d := range []string{"TestResolved", "TestPersisting", "TestRebound", "TestObservation", "TestQuiet"} {
		pairs = append(pairs, pair("one", "go", "c1", d))
	}
	scores, err := ScorePairs(pairs, func(name string) (*PairReport, error) { return reports[name], nil })
	if err != nil {
		t.Fatal(err)
	}
	row := scores.Surfaces[0].Lineages[0].Outcome
	// Resolved and Rebound lose a finding with its key. Persisting keeps
	// its only parent finding. Observation persists and is not calibrated.
	want := Outcome{Pairs: 5, Flagged: 4, Matched: 2, CalibratedFlagged: 3, CalibratedMatched: 2}
	if row != want {
		t.Fatalf("got %+v, want %+v", row, want)
	}
	if b := scores.Surfaces[0].Lineages[0].Burden; b != 100 {
		t.Errorf("four groups in four tests is 100 per 100, got %v", b)
	}
}

func TestScorePairsWeightsLineagesEqually(t *testing.T) {
	reports := map[string]*PairReport{}
	var pairs []Pair
	add := func(lineage, language string, n, matched int) {
		for i := range n {
			c := fmt.Sprintf("%s-%s-%d", lineage, language, i)
			decl := "TestCase"
			before := map[string][]fakeFinding{decl: {{"T621", "", false}}}
			after := map[string][]fakeFinding{decl: {{"T621", "", false}}}
			if i < matched {
				after = nil
			}
			reports[c+"-before"], reports[c+"-after"] = report(10, before), report(10, after)
			pairs = append(pairs, pair(lineage, language, c, decl))
		}
	}
	add("small", "go", 1, 1)
	add("large", "go", 9, 0)
	add("mixed", "ts", 20, 10)
	add("mixed", "tsx", 20, 0)
	scores, err := ScorePairs(pairs, func(name string) (*PairReport, error) { return reports[name], nil })
	if err != nil {
		t.Fatal(err)
	}
	bySurface := map[string]SurfaceScore{}
	for _, s := range scores.Surfaces {
		bySurface[s.Language] = s
	}
	g := bySurface["go"]
	if g.MatchedRate.Mean != 0.5 || g.Matched != 1 || g.Pairs != 10 {
		t.Errorf("equal lineage weight gives 0.5, not the pooled 0.1: %+v", g.MatchedRate)
	}
	if g.MatchedRate.Interval == nil || !g.Insufficient {
		t.Errorf("two lineages give an interval and ten pairs are insufficient: %+v", g)
	}
	if ts := bySurface["ts"]; ts.MatchedRate.Interval != nil || !ts.Insufficient || ts.MatchedRate.Mean != 0.5 {
		t.Errorf("one lineage has no interval and twenty pairs are insufficient: %+v", ts)
	}
	all := bySurface["all"]
	// mixed combines its ts and tsx pairs: 10 of 40.
	if want := (1.0 + 0.0 + 0.25) / 3; all.MatchedRate.Mean != want || all.Pairs != 50 || all.Insufficient {
		t.Errorf("all surfaces: got mean %v of %d pairs, want %v", all.MatchedRate.Mean, all.Pairs, want)
	}
}

func TestScorePairsRejectsNonStrengthening(t *testing.T) {
	read := func(string) (*PairReport, error) { return report(1, nil), nil }
	cases := map[string]func(*Pair){
		"removed check":     func(p *Pair) { p.Delta.Removed = 1 },
		"no added check":    func(p *Pair) { p.Delta.Added = 0 },
		"tests only":        func(p *Pair) { p.Delta.SourcesChanged = false },
		"absolute path":     func(p *Pair) { p.Path = "/etc/a_test.go" },
		"escaping path":     func(p *Pair) { p.Path = "../a_test.go" },
		"missing lineage":   func(p *Pair) { p.Lineage = "" },
		"commit as parent":  func(p *Pair) { p.Parent = p.Commit },
		"missing reference": func(p *Pair) { p.After = "" },
	}
	for name, mutate := range cases {
		p := pair("one", "go", "c1", "TestA")
		mutate(&p)
		if _, err := ScorePairs([]Pair{p}, read); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := pair("one", "go", "c1", "TestA")
	if _, err := ScorePairs([]Pair{p, p}, read); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate pair accepted: %v", err)
	}
	if _, err := ScorePairs([]Pair{p}, read); err != nil {
		t.Errorf("control: a valid pair is scored: %v", err)
	}
}

func TestPairReportReadsThinmintJSON(t *testing.T) {
	src := `{"run":{"tests":3,"warnings":["x"]},"groups":[{"id":"g","test":"TestA","declaration":{"path":"a_test.go","line":1},"findings":[{"id":"f","binding":"Value3","binding_key":"abc","rule":{"id":"T621","observation":true,"severity":"medium"}}]}]}`
	var r PairReport
	if err := json.Unmarshal([]byte(src), &r); err != nil {
		t.Fatal(err)
	}
	fs, err := findings(&r, "a_test.go", "TestA")
	if err != nil || len(fs) != 1 || fs[0] != (finding{"T621", "abc", true}) || r.Run.Tests != 3 {
		t.Fatalf("got %+v %v", fs, err)
	}
	if fs, _ := findings(&r, "b_test.go", "TestA"); len(fs) != 0 {
		t.Errorf("control: another path has no findings: %+v", fs)
	}
}
