package core

import (
	"cmp"
	"slices"
)

// CompareResult classifies head findings relative to base findings and base acks.
type CompareResult struct {
	Findings []Finding
	NewCount int
	OldCount int
	AckCount int
}

type textKey struct {
	rule string
	text string
}

type ackKey struct {
	rule string
	path string
	text string
}

type locKey struct {
	rule string
	path string
	fn   string
	text string
}

// Compare classifies head findings against base findings using multiset counts
// per (rule, normalized check text) across all changed files together.
// When only some occurrences match a base count, matches in the same file and
// function are marked old first, then same file, then deterministic order.
// Acknowledgements match on (rule, path, normalized check text).
func Compare(base, head []Finding, acks []Ack) CompareResult {
	baseCounts := map[textKey]int{}
	baseByLoc := map[locKey]int{}
	baseByPath := map[ackKey]int{}
	for _, f := range base {
		nt := NormalizeText(f.CheckText)
		baseCounts[textKey{f.RuleID, nt}]++
		baseByLoc[locKey{f.RuleID, f.Path, f.Function, nt}]++
		baseByPath[ackKey{f.RuleID, f.Path, nt}]++
	}

	ackCounts := map[ackKey]int{}
	for _, a := range acks {
		ackCounts[ackKey{a.Rule, a.Path, NormalizeText(a.Text)}]++
	}

	out := slices.Clone(head)
	// Sort indices deterministically by (path, line, column, rule, check) so ties are stable.
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		a, b := out[i], out[j]
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Line, b.Line); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Column, b.Column); c != 0 {
			return c
		}
		if c := cmp.Compare(a.RuleID, b.RuleID); c != 0 {
			return c
		}
		return cmp.Compare(a.CheckText, b.CheckText)
	})

	assigned := make([]bool, len(out))
	for _, idx := range order {
		if out[idx].Status == "allowed" {
			assigned[idx] = true
		}
	}

	// Pass 1: match same (rule, path, function, text) as old.
	for _, idx := range order {
		f := &out[idx]
		nt := NormalizeText(f.CheckText)
		tk := textKey{f.RuleID, nt}
		lk := locKey{f.RuleID, f.Path, f.Function, nt}
		if baseCounts[tk] > 0 && baseByLoc[lk] > 0 {
			baseCounts[tk]--
			baseByLoc[lk]--
			baseByPath[ackKey{f.RuleID, f.Path, nt}]--
			f.Status = "old"
			assigned[idx] = true
		}
	}

	// Pass 2: match same (rule, path, text) as old.
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		f := &out[idx]
		nt := NormalizeText(f.CheckText)
		tk := textKey{f.RuleID, nt}
		pk := ackKey{f.RuleID, f.Path, nt}
		if baseCounts[tk] > 0 && baseByPath[pk] > 0 {
			baseCounts[tk]--
			baseByPath[pk]--
			f.Status = "old"
			assigned[idx] = true
		}
	}

	// Pass 3: match remaining base count across moved/renamed files by (rule, text).
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		f := &out[idx]
		nt := NormalizeText(f.CheckText)
		tk := textKey{f.RuleID, nt}
		if baseCounts[tk] > 0 {
			baseCounts[tk]--
			f.Status = "old"
			assigned[idx] = true
		}
	}

	// Pass 4a: all old findings consume matching ack entries first (regardless of line order).
	var res CompareResult
	for _, idx := range order {
		if !assigned[idx] || out[idx].Status == "allowed" {
			continue
		}
		f := &out[idx]
		ak := ackKey{f.RuleID, f.Path, NormalizeText(f.CheckText)}
		if ackCounts[ak] > 0 {
			ackCounts[ak]--
		}
		res.OldCount++
	}
	// Pass 4b: remaining head findings are new unless an unused acknowledgement covers them.
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		f := &out[idx]
		ak := ackKey{f.RuleID, f.Path, NormalizeText(f.CheckText)}
		if ackCounts[ak] > 0 {
			ackCounts[ak]--
			f.Status = "acknowledged"
			res.AckCount++
		} else {
			f.Status = "new"
			res.NewCount++
		}
	}
	res.Findings = out
	return res
}
