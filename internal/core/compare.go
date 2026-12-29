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

type baseBucket struct {
	byText map[textKey]int
	byLoc  map[locKey]int
	byPath map[ackKey]int
}

func newBaseBucket() baseBucket {
	return baseBucket{
		byText: map[textKey]int{},
		byLoc:  map[locKey]int{},
		byPath: map[ackKey]int{},
	}
}

func (b *baseBucket) add(f Finding) {
	nt := NormalizeText(f.CheckText)
	b.byText[textKey{f.RuleID, nt}]++
	b.byLoc[locKey{f.RuleID, f.Path, f.Function, nt}]++
	b.byPath[ackKey{f.RuleID, f.Path, nt}]++
}

func (b *baseBucket) consume(f Finding) bool {
	nt := NormalizeText(f.CheckText)
	tk := textKey{f.RuleID, nt}
	lk := locKey{f.RuleID, f.Path, f.Function, nt}
	pk := ackKey{f.RuleID, f.Path, nt}
	if b.byText[tk] <= 0 {
		return false
	}
	if b.byLoc[lk] > 0 {
		b.byText[tk]--
		b.byLoc[lk]--
		b.byPath[pk]--
		return true
	}
	if b.byPath[pk] > 0 {
		b.byText[tk]--
		b.byPath[pk]--
		return true
	}
	b.byText[tk]--
	return true
}

func (b *baseBucket) consumeExact(f Finding) bool {
	nt := NormalizeText(f.CheckText)
	tk := textKey{f.RuleID, nt}
	lk := locKey{f.RuleID, f.Path, f.Function, nt}
	pk := ackKey{f.RuleID, f.Path, nt}
	if b.byText[tk] > 0 && b.byLoc[lk] > 0 {
		b.byText[tk]--
		b.byLoc[lk]--
		b.byPath[pk]--
		return true
	}
	return false
}

func (b *baseBucket) consumePath(f Finding) bool {
	nt := NormalizeText(f.CheckText)
	tk := textKey{f.RuleID, nt}
	pk := ackKey{f.RuleID, f.Path, nt}
	if b.byText[tk] > 0 && b.byPath[pk] > 0 {
		b.byText[tk]--
		b.byPath[pk]--
		return true
	}
	return false
}

// Compare classifies head findings against base findings using multiset counts
// per (rule, normalized check text) across all changed files together.
// When only some occurrences match a base count, matches in the same file and
// function are marked old first, then same file, then deterministic order.
// Allowed head findings stay allowed, consume matching base allowed findings
// first and then base open findings, and never consume acknowledgements.
// Base allowed findings never make an unallowed head finding old.
// Acknowledgements match on (rule, path, normalized check text).
func Compare(base, head []Finding, acks []Ack) CompareResult {
	baseOpen := newBaseBucket()
	baseAllowed := newBaseBucket()
	for _, f := range base {
		if f.Status == "allowed" {
			baseAllowed.add(f)
		} else {
			baseOpen.add(f)
		}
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
	// Pass 0: allowed head findings stay allowed and consume base allowed first,
	// then base open, so they cannot mask a duplicate or moved unallowed finding.
	var allowedIdx []int
	for _, idx := range order {
		if out[idx].Status == "allowed" {
			assigned[idx] = true
			allowedIdx = append(allowedIdx, idx)
		}
	}
	matchedAllowed := make([]bool, len(allowedIdx))
	for k, idx := range allowedIdx {
		if baseAllowed.consumeExact(out[idx]) {
			matchedAllowed[k] = true
		}
	}
	for k, idx := range allowedIdx {
		if !matchedAllowed[k] && baseAllowed.consumePath(out[idx]) {
			matchedAllowed[k] = true
		}
	}
	for k, idx := range allowedIdx {
		if !matchedAllowed[k] && baseAllowed.consume(out[idx]) {
			matchedAllowed[k] = true
		}
	}
	for k, idx := range allowedIdx {
		if !matchedAllowed[k] && baseOpen.consumeExact(out[idx]) {
			matchedAllowed[k] = true
		}
	}
	for k, idx := range allowedIdx {
		if !matchedAllowed[k] && baseOpen.consumePath(out[idx]) {
			matchedAllowed[k] = true
		}
	}
	for k, idx := range allowedIdx {
		if !matchedAllowed[k] {
			baseOpen.consume(out[idx])
		}
	}

	// Pass 1: match same (rule, path, function, text) against remaining base open as old.
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		if baseOpen.consumeExact(out[idx]) {
			out[idx].Status = "old"
			assigned[idx] = true
		}
	}

	// Pass 2: match same (rule, path, text) against remaining base open as old.
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		if baseOpen.consumePath(out[idx]) {
			out[idx].Status = "old"
			assigned[idx] = true
		}
	}

	// Pass 3: match remaining base open count across moved/renamed files by (rule, text).
	for _, idx := range order {
		if assigned[idx] {
			continue
		}
		if baseOpen.consume(out[idx]) {
			out[idx].Status = "old"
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
