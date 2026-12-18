package evaluation

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
)

type Review struct {
	Case
	Frame          string `json:"frame"`
	Reviewer       string `json:"reviewer"`
	Context        string `json:"context"`
	Distinction    string `json:"distinction"`
	Counterexample string `json:"counterexample"`
	Rationale      string `json:"rationale"`
	Label          string `json:"label"`
}

func (s Sample) Blind() []Review {
	rows := make([]Review, len(s.Entries))
	for i, e := range s.Entries {
		rows[i] = Review{Case: e.Case, Frame: s.Digest}
	}
	return rows
}

type Cell struct {
	Split      string `json:"split"`
	Language   string `json:"language"`
	Repository string `json:"repository"`
	Tier       string `json:"tier"`
	Rule       string `json:"rule,omitempty"`
}

type Count struct {
	Cell
	Cases    int            `json:"cases"`
	Agreed   int            `json:"agreed"`
	Labels   map[string]int `json:"labels"`
	Yield    float64        `json:"actionable_rate"`
	Interval [2]float64     `json:"wilson95"`
}

type Estimate struct {
	Split    string      `json:"split"`
	Frame    string      `json:"frame"`
	Lineages int         `json:"lineages"`
	Cases    int         `json:"cases"`
	Yield    float64     `json:"weighted_actionable_rate"`
	Interval *[2]float64 `json:"cluster_bootstrap95,omitempty"`
}

type Report struct {
	Digest          string         `json:"digest"`
	Cases           int            `json:"cases"`
	Agreement       float64        `json:"reviewer_agreement"`
	Disagreements   map[string]int `json:"disagreements"`
	Unsettled       []string       `json:"unsettled"`
	QuietActionable []string       `json:"quiet_actionable"`
	Matrix          []Count        `json:"matrix"`
	Estimates       []Estimate     `json:"estimates"`
}

func labels(s Sample, rows []Review) (string, map[string]string, error) {
	if len(s.Entries) == 0 || len(rows) != len(s.Entries) {
		return "", nil, fmt.Errorf("need one judgment for every sampled case")
	}
	byID := map[string]Case{}
	for _, e := range s.Entries {
		byID[e.ID] = e.Case
	}
	out := map[string]string{}
	var name string
	for _, r := range rows {
		c, ok := byID[r.ID]
		if !ok || c != r.Case || r.Frame != s.Digest || out[r.ID] != "" {
			return "", nil, fmt.Errorf("stale, duplicate or foreign case %q", r.ID)
		}
		reviewer := strings.TrimSpace(r.Reviewer)
		if reviewer == "" || name != "" && name != reviewer {
			return "", nil, fmt.Errorf("each sheet requires a single reviewer ID")
		}
		name = reviewer
		if !slices.Contains([]string{"actionable", "incorrect", "intentional", "uncertain"}, r.Label) || strings.TrimSpace(r.Rationale) == "" || strings.TrimSpace(r.Context) == "" || strings.TrimSpace(r.Distinction) == "" || r.Label == "actionable" && strings.TrimSpace(r.Counterexample) == "" {
			return "", nil, fmt.Errorf("incomplete judgment for %s", r.ID)
		}
		out[c.ID] = r.Label
	}
	return name, out, nil
}

// Score never promotes rules. Disagreement stays uncertain pending a
// documented human decision and contributes to the denominator.
func Score(s Sample, first, second []Review) (Report, error) {
	r := Report{Digest: s.Digest, Cases: len(s.Entries), Disagreements: map[string]int{}}
	one, a, err := labels(s, first)
	if err != nil {
		return r, err
	}
	two, b, err := labels(s, second)
	if err != nil {
		return r, err
	}
	if strings.EqualFold(one, two) {
		return r, fmt.Errorf("two distinct reviewers required")
	}
	cells := map[Cell]int{}
	type group struct{ split, frame string }
	index := map[group]int{}
	var clusters []map[string]weight
	agreed := 0
	for _, e := range s.Entries {
		label := a[e.ID]
		same := label == b[e.ID]
		if same {
			agreed++
		} else {
			r.Disagreements[label+"/"+b[e.ID]]++
			label = "uncertain"
		}
		if label == "uncertain" {
			r.Unsettled = append(r.Unsettled, e.ID)
		}
		if e.Tier == "quiet" && label == "actionable" {
			r.QuietActionable = append(r.QuietActionable, e.ID)
		}
		for _, rule := range append([]string{""}, e.Rules...) {
			key := Cell{e.Split, e.Language, e.Repository, e.Tier, rule}
			i, ok := cells[key]
			if !ok {
				i = len(r.Matrix)
				cells[key] = i
				r.Matrix = append(r.Matrix, Count{Cell: key, Labels: map[string]int{}})
			}
			c := &r.Matrix[i]
			c.Cases++
			if same {
				c.Agreed++
			}
			c.Labels[label]++
		}
		frame := "flagged"
		if e.Tier == "quiet" || e.Tier == "unresolved" {
			frame = e.Tier
		}
		key := group{e.Split, frame}
		i, ok := index[key]
		if !ok {
			i = len(clusters)
			index[key] = i
			clusters = append(clusters, map[string]weight{})
			r.Estimates = append(r.Estimates, Estimate{Split: e.Split, Frame: frame})
		}
		r.Estimates[i].Cases++
		w := float64(e.Population) / float64(e.Selected)
		pair := clusters[i][e.Lineage]
		pair.size += w
		if label == "actionable" {
			pair.hits += w
		}
		clusters[i][e.Lineage] = pair
	}
	r.Agreement = float64(agreed) / float64(r.Cases)
	for i := range r.Matrix {
		c := &r.Matrix[i]
		c.Yield = float64(c.Labels["actionable"]) / float64(c.Cases)
		c.Interval = wilson(c.Yield, float64(c.Cases))
	}
	for i, byLineage := range clusters {
		e := &r.Estimates[i]
		e.Lineages = len(byLineage)
		e.Yield, e.Interval = bootstrap(byLineage)
	}
	return r, nil
}

func wilson(p, n float64) [2]float64 {
	const z = 1.959963984540054
	d := 1 + z*z/n
	mid := (p + z*z/(2*n)) / d
	radius := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n)) / d
	return [2]float64{max(0, mid-radius), min(1, mid+radius)}
}

type weight struct{ hits, size float64 }

// Resample entire lineages. With only one there is no information about
// between-lineage variability, so omit the interval.
func bootstrap(byLineage map[string]weight) (float64, *[2]float64) {
	var names []string
	for name := range byLineage {
		names = append(names, name)
	}
	slices.Sort(names)
	pooled := func(sample []string) float64 {
		var w weight
		for _, name := range sample {
			v := byLineage[name]
			w.hits += v.hits
			w.size += v.size
		}
		return w.hits / w.size
	}
	return pooled(names), resample(names, pooled)
}

// resample draws whole lineages with replacement 2,000 times with a fixed
// seed and returns the 95% percentile interval of stat. With fewer than two
// lineages there is no information about between-lineage variability.
func resample(names []string, stat func([]string) float64) *[2]float64 {
	if len(names) < 2 {
		return nil
	}
	rng := rand.New(rand.NewPCG(2026, 1214))
	var draws [2000]float64
	sample := make([]string, len(names))
	for i := range draws {
		for j := range sample {
			sample[j] = names[rng.IntN(len(names))]
		}
		draws[i] = stat(sample)
	}
	slices.Sort(draws[:])
	return &[2]float64{draws[49], draws[1949]}
}
