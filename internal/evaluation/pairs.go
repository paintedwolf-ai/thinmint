package evaluation

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// Pair is one strengthened test: a declaration paired by thinmint between a
// non-merge commit and its first parent, where production source changed,
// every parent check was retained and at least one check was added. Before
// and After name full scan reports of the two commits.
type Pair struct {
	Lineage     string `json:"lineage"`
	Repository  string `json:"repository"`
	Language    string `json:"language"`
	Commit      string `json:"commit"`
	Parent      string `json:"parent"`
	Path        string `json:"path"`
	Declaration string `json:"declaration"`
	Delta       Delta  `json:"delta"`
	Before      string `json:"before"`
	After       string `json:"after"`
}

// PairReport is the subset of a thinmint JSON report the scorer reads.
type PairReport struct {
	Run struct {
		Tests int `json:"tests"`
	} `json:"run"`
	Groups []ReportGroup `json:"groups"`
}

type ReportGroup struct {
	Test        string `json:"test"`
	Declaration struct {
		Path string `json:"path"`
	} `json:"declaration"`
	Findings []ReportFinding `json:"findings"`
}

type ReportFinding struct {
	BindingKey string `json:"binding_key"`
	Rule       struct {
		ID          string `json:"id"`
		Observation bool   `json:"observation"`
	} `json:"rule"`
}

// Outcome counts pairs flagged at the parent and matched, meaning at least
// one parent finding has no finding with the same rule and binding key at
// the commit. Calibrated counts ignore observation rules on both sides.
type Outcome struct {
	Pairs             int `json:"pairs"`
	Flagged           int `json:"flagged"`
	Matched           int `json:"matched"`
	CalibratedFlagged int `json:"calibrated_flagged"`
	CalibratedMatched int `json:"calibrated_matched"`
}

type LineageScore struct {
	Lineage string `json:"lineage"`
	Outcome
	// Burden is groups per 100 declarations over the distinct parent
	// reports of this lineage's pairs.
	Burden           float64 `json:"groups_per_100"`
	CalibratedBurden float64 `json:"calibrated_groups_per_100"`
}

// Rates are equal-lineage means with a lineage bootstrap interval.
type Rate struct {
	Mean     float64     `json:"mean"`
	Interval *[2]float64 `json:"lineage_bootstrap95,omitempty"`
}

type SurfaceScore struct {
	Language string `json:"language"`
	Outcome
	Lineages       []LineageScore `json:"lineages"`
	FlaggedRate    Rate           `json:"flagged_rate"`
	MatchedRate    Rate           `json:"matched_rate"`
	CalibratedRate Rate           `json:"calibrated_matched_rate"`
	Burden         Rate           `json:"groups_per_100"`
	Insufficient   bool           `json:"insufficient"`
}

type PairScores struct {
	Pairs    int            `json:"pairs"`
	Surfaces []SurfaceScore `json:"surfaces"`
}

// A surface with fewer pairs is insufficient evidence in either direction.
const minimumPairs = 30

func (p Pair) valid() error {
	for _, v := range []string{p.Lineage, p.Repository, p.Language, p.Commit, p.Parent, p.Declaration, p.Before, p.After} {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("incomplete pair")
		}
	}
	if p.Path == "" || path.IsAbs(p.Path) || path.Clean(p.Path) != p.Path || strings.HasPrefix(p.Path, "../") || p.Path == ".." {
		return fmt.Errorf("invalid path %q", p.Path)
	}
	if p.Commit == p.Parent {
		return fmt.Errorf("commit equals parent")
	}
	if !p.Delta.SourcesChanged || p.Delta.Removed != 0 || p.Delta.Added < 1 {
		return fmt.Errorf("%s %s does not strengthen a test with a production change", p.Commit, p.Declaration)
	}
	return nil
}

type finding struct {
	rule, key   string
	observation bool
}

func findings(r *PairReport, file, declaration string) ([]finding, error) {
	var out []finding
	seen := false
	for _, g := range r.Groups {
		if g.Declaration.Path != file || g.Test != declaration {
			continue
		}
		if seen {
			return nil, fmt.Errorf("duplicate group for %s %s", file, declaration)
		}
		seen = true
		for _, f := range g.Findings {
			out = append(out, finding{f.Rule.ID, f.BindingKey, f.Rule.Observation})
		}
	}
	return out, nil
}

// resolved reports whether a finding at the parent is absent at the commit,
// comparing rule and binding key as multisets.
func resolved(before, after []finding, calibrated bool) (flagged, matched bool) {
	left := map[[2]string]int{}
	for _, f := range after {
		if !calibrated || !f.observation {
			left[[2]string{f.rule, f.key}]++
		}
	}
	for _, f := range before {
		if calibrated && f.observation {
			continue
		}
		flagged = true
		k := [2]string{f.rule, f.key}
		if left[k] > 0 {
			left[k]--
		} else {
			matched = true
		}
	}
	return
}

// ScorePairs reads each pair's parent and commit reports and scores the
// pairs by surface and lineage. It never reads source or runs a scan.
func ScorePairs(pairs []Pair, read func(string) (*PairReport, error)) (PairScores, error) {
	if len(pairs) == 0 {
		return PairScores{}, fmt.Errorf("no pairs")
	}
	cache := map[string]*PairReport{}
	load := func(name string) (*PairReport, error) {
		if r, ok := cache[name]; ok {
			return r, nil
		}
		r, err := read(name)
		if err != nil {
			return nil, err
		}
		cache[name] = r
		return r, nil
	}
	type key struct{ language, lineage string }
	outcomes := map[key]*Outcome{}
	parents := map[key]map[string]bool{}
	identities := map[string]bool{}
	for _, p := range pairs {
		if err := p.valid(); err != nil {
			return PairScores{}, err
		}
		id := strings.Join([]string{p.Repository, p.Commit, p.Path, p.Declaration}, "\x00")
		if identities[id] {
			return PairScores{}, fmt.Errorf("duplicate pair %s %s", p.Commit, p.Declaration)
		}
		identities[id] = true
		before, err := load(p.Before)
		if err != nil {
			return PairScores{}, err
		}
		after, err := load(p.After)
		if err != nil {
			return PairScores{}, err
		}
		b, err := findings(before, p.Path, p.Declaration)
		if err != nil {
			return PairScores{}, err
		}
		a, err := findings(after, p.Path, p.Declaration)
		if err != nil {
			return PairScores{}, err
		}
		k := key{p.Language, p.Lineage}
		o := outcomes[k]
		if o == nil {
			o = &Outcome{}
			outcomes[k] = o
			parents[k] = map[string]bool{}
		}
		parents[k][p.Before] = true
		o.Pairs++
		if f, m := resolved(b, a, false); f {
			o.Flagged++
			if m {
				o.Matched++
			}
		}
		if f, m := resolved(b, a, true); f {
			o.CalibratedFlagged++
			if m {
				o.CalibratedMatched++
			}
		}
	}
	bySurface := map[string][]LineageScore{}
	for k, o := range outcomes {
		ls := LineageScore{Lineage: k.lineage, Outcome: *o}
		tests, groups, calibrated := 0, 0, 0
		for _, name := range slices.Sorted(maps.Keys(parents[k])) {
			r := cache[name]
			tests += r.Run.Tests
			for _, g := range r.Groups {
				groups++
				if slices.ContainsFunc(g.Findings, func(f ReportFinding) bool { return !f.Rule.Observation }) {
					calibrated++
				}
			}
		}
		if tests > 0 {
			ls.Burden = 100 * float64(groups) / float64(tests)
			ls.CalibratedBurden = 100 * float64(calibrated) / float64(tests)
		}
		bySurface[k.language] = append(bySurface[k.language], ls)
	}
	var all []LineageScore
	out := PairScores{Pairs: len(pairs)}
	for _, language := range slices.Sorted(maps.Keys(bySurface)) {
		rows := bySurface[language]
		all = append(all, rows...)
		out.Surfaces = append(out.Surfaces, surface(language, rows))
	}
	out.Surfaces = append(out.Surfaces, surface("all", all))
	return out, nil
}

// surface averages rates with equal weight per lineage. In the "all" row a
// lineage with pairs on two surfaces is combined into one lineage first.
func surface(language string, rows []LineageScore) SurfaceScore {
	slices.SortFunc(rows, func(a, b LineageScore) int { return strings.Compare(a.Lineage, b.Lineage) })
	s := SurfaceScore{Language: language, Lineages: rows}
	type combined struct {
		Outcome
		burden float64
		rows   int
	}
	byName := map[string]*combined{}
	for _, r := range rows {
		s.Pairs += r.Pairs
		s.Flagged += r.Flagged
		s.Matched += r.Matched
		s.CalibratedFlagged += r.CalibratedFlagged
		s.CalibratedMatched += r.CalibratedMatched
		c := byName[r.Lineage]
		if c == nil {
			c = &combined{}
			byName[r.Lineage] = c
		}
		c.Pairs += r.Pairs
		c.Flagged += r.Flagged
		c.Matched += r.Matched
		c.CalibratedMatched += r.CalibratedMatched
		c.burden += r.Burden
		c.rows++
	}
	names := slices.Sorted(maps.Keys(byName))
	rate := func(value func(*combined) float64) Rate {
		mean := func(sample []string) float64 {
			total := 0.0
			for _, name := range sample {
				total += value(byName[name])
			}
			return total / float64(len(sample))
		}
		return Rate{mean(names), resample(names, mean)}
	}
	s.FlaggedRate = rate(func(c *combined) float64 { return float64(c.Flagged) / float64(c.Pairs) })
	s.MatchedRate = rate(func(c *combined) float64 { return float64(c.Matched) / float64(c.Pairs) })
	s.CalibratedRate = rate(func(c *combined) float64 { return float64(c.CalibratedMatched) / float64(c.Pairs) })
	s.Burden = rate(func(c *combined) float64 { return c.burden / float64(c.rows) })
	s.Insufficient = s.Pairs < minimumPairs
	return s
}
