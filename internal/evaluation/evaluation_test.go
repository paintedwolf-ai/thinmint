package evaluation

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
)

func unit(line int, tier string) Unit {
	return Unit{Path: "test.py", Line: line, Declaration: fmt.Sprint("case", line), Language: "py", Framework: "pytest", SourceHash: digest("source"), Tier: tier}
}

func project(name, split string) Project {
	return Project{Repository: name, Revision: "abc", Lineage: name, Split: split, Inventory: name}
}

func draw(t *testing.T, projects []Project, inputs map[string][]Unit, wantError bool) Sample {
	t.Helper()
	result, err := Draw(Plan{Catalog: digest("catalog"), Projects: projects}, func(name string) ([]Unit, error) { return inputs[name], nil })
	if (err != nil) != wantError {
		t.Fatalf("unexpected sample error %v", err)
	}
	return result
}

func TestSamplingFramesAndBlinding(t *testing.T) {
	projects := []Project{project("a", "holdout"), project("b", "development")}
	inputs := map[string][]Unit{}
	for _, p := range projects {
		for _, tier := range []string{"low", "quiet", "unresolved", "medium", "skipped"} {
			for i := 0; i < 120; i++ {
				u := unit(len(inputs[p.Inventory])+1, tier)
				u.SourceHash = digest(p.Repository)
				inputs[p.Inventory] = append(inputs[p.Inventory], u)
			}
		}
	}
	sample := draw(t, projects, inputs, false)
	slices.Reverse(projects)
	slices.Reverse(inputs["a"])
	other := draw(t, projects, inputs, false)
	if !reflect.DeepEqual(other, sample) {
		t.Fatal("input order changed sample")
	}
	if len(sample.Entries) != 3*50+20+2*100+20+120 {
		t.Fatal(len(sample.Entries))
	}
	for _, e := range sample.Entries {
		if e.Population != 120 || e.Tier == "skipped" || e.Tier == "unresolved" && e.Selected != 20 {
			t.Fatal(e)
		}
	}
	inputs["a"][0].Tier = "quiet"
	if draw(t, projects, inputs, false).Digest == sample.Digest {
		t.Fatal("changed population did not invalidate labels")
	}
	encoded, err := json.Marshal(sample.Blind())
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err = json.Unmarshal(encoded, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		for _, k := range []string{"rank", "tier", "rules", "split", "population", "selected"} {
			if _, ok := r[k]; ok {
				t.Errorf("revealed %s", k)
			}
		}
	}
}

func TestLineageAndCopiesCannotCrossSplits(t *testing.T) {
	inputs := map[string][]Unit{"a": {unit(1, "medium")}, "b": {unit(2, "low")}}
	ps := []Project{project("a", "holdout"), project("b", "development")}
	draw(t, ps, inputs, true)
	inputs["b"][0].SourceHash = digest("alternate")
	draw(t, ps, inputs, false)
	ps[0].Lineage = ps[1].Lineage
	draw(t, ps, inputs, true)
	inputs["a"] = append(inputs["a"], unit(1, "quiet"))
	draw(t, ps[:1], inputs, true)
}

func reviews(s Sample, name string) []Review {
	rows := s.Blind()
	for i := range rows {
		rows[i].Reviewer = name
		rows[i].Distinction = "exact output"
		rows[i].Rationale = "ignores extra data"
		rows[i].Context = "filter"
		rows[i].Counterexample = "unchanged input"
		rows[i].Label = "actionable"
	}
	return rows
}

func TestReviewIdentityAndDisagreements(t *testing.T) {
	ins := map[string][]Unit{"a": {unit(1, "medium"), unit(2, "medium"), unit(3, "quiet")}}
	ps := []Project{project("a", "holdout")}
	s := draw(t, ps, ins, false)
	a, b := reviews(s, "a"), reviews(s, "b")
	for i := range b {
		if b[i].Line == 1 {
			b[i].Label = "intentional"
		}
	}
	slices.Reverse(b)
	r, err := Score(s, a, b)
	if err != nil || r.Agreement != 2.0/3 || len(r.Unsettled) != 1 || len(r.QuietActionable) != 1 {
		t.Fatal(r, err)
	}
	for _, c := range r.Matrix {
		if c.Tier == "medium" && (c.Yield != 0.5 || c.Labels["uncertain"] != 1 || math.Abs(c.Interval[0]-0.09453) > 0.001) {
			t.Fatal(c)
		}
	}
	if _, err = Score(s, a, a); err == nil {
		t.Fatal("same reviewer twice")
	}
	if _, err = Score(s, a, b[1:]); err == nil {
		t.Fatal("missing row accepted")
	}
	for i := range ins["a"] {
		ins["a"][i].SourceHash = digest("edited")
	}
	if _, err = Score(draw(t, ps, ins, false), a, b); err == nil {
		t.Fatal("reused stale judgments")
	}
	b[1] = b[0]
	if _, err = Score(s, a, b); err == nil {
		t.Fatal("duplicate review")
	}
}

func TestStratifiedWeightAndClusterUncertainty(t *testing.T) {
	ps := []Project{project("a", "holdout"), project("b", "holdout")}
	inputs := map[string][]Unit{"a": {unit(1, "high")}}
	for i := 1; i <= 100; i++ {
		u := unit(i, "low")
		u.SourceHash = digest("another")
		u.Rules = []string{"X", "Y", "Y"}
		inputs["b"] = append(inputs["b"], u)
	}
	s := draw(t, ps, inputs, false)
	a, b := reviews(s, "a"), reviews(s, "b")
	for i, r := range b {
		if r.Repository == "a" {
			a[i].Label = "intentional"
			b[i].Label = "intentional"
		}
	}
	r, err := Score(s, a, b)
	if err != nil || len(r.Matrix) != 4 || len(r.Estimates) != 1 {
		t.Fatal(r, err)
	}
	e := r.Estimates[0]
	if e.Cases != 51 || e.Yield != 100.0/101 || e.Lineages != 2 || e.Interval == nil || *e.Interval != [2]float64{0, 1} {
		t.Fatal(e)
	}
}
