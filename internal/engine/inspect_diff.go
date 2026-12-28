package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// EntityAlignment records how one entity in the left report was paired with the right report.
type EntityAlignment struct {
	Kind       string `json:"kind"`
	LeftIndex  int    `json:"left_index"`
	RightIndex int    `json:"right_index"`
	LeftLabel  string `json:"left_label,omitempty"`
	RightLabel string `json:"right_label,omitempty"`
	Shifted    bool   `json:"shifted,omitempty"`
}

// UnmatchedEntity records an entity present in only one side or not structurally alignable.
type UnmatchedEntity struct {
	Side  string `json:"side"`
	Kind  string `json:"kind"`
	Index int    `json:"index"`
	Label string `json:"label,omitempty"`
}

// FactDiffRow records a single fact whose truth value differs between two aligned entities.
type FactDiffRow struct {
	EntityKind  string      `json:"entity_kind"`
	EntityIndex int         `json:"entity_index"`
	RightIndex  int         `json:"right_index,omitempty"`
	Shifted     bool        `json:"shifted,omitempty"`
	Fact        string      `json:"fact"`
	Arg         string      `json:"arg,omitempty"`
	Left        query.Truth `json:"left"`
	Right       query.Truth `json:"right"`
}

// FactDiff compares two FactReports aligned structurally by entity kind, role, and shape.
type FactDiff struct {
	Left       string            `json:"left"`
	Right      string            `json:"right"`
	Alignments []EntityAlignment `json:"alignments,omitempty"`
	Unmatched  []UnmatchedEntity `json:"unmatched,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
	Diffs      []FactDiffRow     `json:"diffs"`
}

// InspectFactsDiff inspects both declarations with full entity metadata, aligns
// them structurally, and projects the resulting diff to the requested filters.
func InspectFactsDiff(o Options, leftTarget, rightTarget, entityFilter, factFilter string) (*FactDiff, error) {
	if err := validateInspectFilters(entityFilter, factFilter); err != nil {
		return nil, err
	}
	left, err := InspectFacts(o, leftTarget, "", "")
	if err != nil {
		return nil, err
	}
	right, err := InspectFacts(o, rightTarget, "", "")
	if err != nil {
		return nil, err
	}
	return FilterFactDiff(DiffFacts(left, right), entityFilter, factFilter), nil
}

// FilterFactDiff projects a full FactDiff onto the requested entity kind and/or
// fact name without losing cross-kind alignment computed on the full reports.
func FilterFactDiff(diff *FactDiff, entityFilter, factFilter string) *FactDiff {
	if diff == nil || (entityFilter == "" && factFilter == "") {
		return diff
	}
	effectiveEntity := entityFilter
	if effectiveEntity == "" && factFilter != "" {
		if sig := Registry().Facts[factFilter]; len(sig) > 0 {
			effectiveEntity = sig[0]
		}
	}
	keepKind := func(kind string) bool {
		return effectiveEntity == "" || strings.EqualFold(kind, effectiveEntity)
	}
	out := &FactDiff{
		Left:  diff.Left,
		Right: diff.Right,
	}
	for _, a := range diff.Alignments {
		if keepKind(a.Kind) {
			out.Alignments = append(out.Alignments, a)
		}
	}
	for _, u := range diff.Unmatched {
		if keepKind(u.Kind) {
			out.Unmatched = append(out.Unmatched, u)
		}
	}
	for _, d := range diff.Diffs {
		if !keepKind(d.EntityKind) {
			continue
		}
		if factFilter != "" && d.Fact != factFilter {
			continue
		}
		out.Diffs = append(out.Diffs, d)
	}
	for _, w := range diff.Warnings {
		if keepDiffWarning(w, effectiveEntity) {
			out.Warnings = append(out.Warnings, w)
		}
	}
	return out
}

func keepDiffWarning(w, effectiveEntity string) bool {
	if effectiveEntity == "" {
		return true
	}
	if rest, ok := strings.CutPrefix(w, "alignment note: shifted "); ok {
		kind, _, hasHash := strings.Cut(rest, "#")
		return hasHash && strings.EqualFold(kind, effectiveEntity)
	}
	if rest, ok := strings.CutPrefix(w, "alignment warning: unmatched "); ok {
		kind, _, hasSpace := strings.Cut(rest, " ")
		return hasSpace && strings.EqualFold(kind, effectiveEntity)
	}
	return true
}

// fact whose truth value differs (with unknown counted as a value).
func DiffFacts(left, right *FactReport) *FactDiff {
	out := &FactDiff{
		Left:  left.Path + "::" + left.Test,
		Right: right.Path + "::" + right.Test,
	}

	groupByKind := func(rep *FactReport) map[string][]EntityFacts {
		m := map[string][]EntityFacts{}
		for _, e := range rep.Entities {
			m[e.Kind] = append(m[e.Kind], e)
		}
		return m
	}
	lg := groupByKind(left)
	rg := groupByKind(right)

	type alignedPair struct {
		left  EntityFacts
		right EntityFacts
	}
	var pairs []alignedPair
	alignedLeftOfRight := map[string]string{} // rightRef -> leftRef
	alignedRightOfLeft := map[string]string{} // leftRef -> rightRef
	alignedOpSigs := map[string]bool{}
	alignedValSigs := map[string]bool{}

	recordPair := func(l, r EntityFacts) {
		lref := fmt.Sprintf("%s#%d", l.Kind, l.Index)
		rref := fmt.Sprintf("%s#%d", r.Kind, r.Index)
		alignedLeftOfRight[rref] = lref
		alignedRightOfLeft[lref] = rref
		pairs = append(pairs, alignedPair{left: l, right: r})
		shifted := l.Index != r.Index
		out.Alignments = append(out.Alignments, EntityAlignment{
			Kind:       l.Kind,
			LeftIndex:  l.Index,
			RightIndex: r.Index,
			LeftLabel:  l.Label,
			RightLabel: r.Label,
			Shifted:    shifted,
		})
		if shifted {
			out.Warnings = append(out.Warnings, fmt.Sprintf("alignment note: shifted %s#%d -> %s#%d (%s vs %s)", l.Kind, l.Index, r.Kind, r.Index, l.Label, r.Label))
		}
		if l.Kind == "Operation" && l.Signature != "" {
			alignedOpSigs[l.Signature] = true
		}
		if l.Kind == "Value" && l.Signature != "" {
			alignedValSigs[l.Signature] = true
		}
	}

	type matchCandidate struct {
		li, ri int
		score  int
		dist   int
	}
	matchKind := func(kind string, minScore int, scoreFn func(l, r EntityFacts) int) (unmatchedL, unmatchedR []EntityFacts) {
		ls := lg[kind]
		rs := rg[kind]
		var cands []matchCandidate
		for li, l := range ls {
			for ri, r := range rs {
				sc := scoreFn(l, r)
				if sc >= minScore {
					d := l.Index - r.Index
					if d < 0 {
						d = -d
					}
					cands = append(cands, matchCandidate{li: li, ri: ri, score: sc, dist: d})
				}
			}
		}
		slices.SortFunc(cands, func(a, b matchCandidate) int {
			if a.score != b.score {
				return b.score - a.score
			}
			if a.dist != b.dist {
				return a.dist - b.dist
			}
			if a.li != b.li {
				return a.li - b.li
			}
			return a.ri - b.ri
		})
		usedL := make([]bool, len(ls))
		usedR := make([]bool, len(rs))
		for _, c := range cands {
			if usedL[c.li] || usedR[c.ri] {
				continue
			}
			usedL[c.li] = true
			usedR[c.ri] = true
			recordPair(ls[c.li], rs[c.ri])
		}
		for i, l := range ls {
			if !usedL[i] {
				unmatchedL = append(unmatchedL, l)
			}
		}
		for i, r := range rs {
			if !usedR[i] {
				unmatchedR = append(unmatchedR, r)
			}
		}
		return unmatchedL, unmatchedR
	}

	recordUnmatched := func(kind string, ul, ur []EntityFacts) {
		for _, l := range ul {
			out.Unmatched = append(out.Unmatched, UnmatchedEntity{Side: "left", Kind: kind, Index: l.Index, Label: l.Label})
		}
		for _, r := range ur {
			out.Unmatched = append(out.Unmatched, UnmatchedEntity{Side: "right", Kind: kind, Index: r.Index, Label: r.Label})
		}
		if len(ul) > 0 || len(ur) > 0 {
			out.Warnings = append(out.Warnings, fmt.Sprintf("alignment warning: unmatched %s entities (%d left, %d right)", kind, len(ul), len(ur)))
		}
	}

	// 1. Test (always align singleton Test#0 <-> Test#0).
	if len(lg["Test"]) > 0 && len(rg["Test"]) > 0 {
		recordPair(lg["Test"][0], rg["Test"][0])
	}

	// 2. Operation: align by target/name signature and label.
	uOpL, uOpR := matchKind("Operation", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("Operation", uOpL, uOpR)

	// 3. Value (Pass 1): align by variable name, aligned origin, or exact label.
	uValL, uValR := matchKind("Value", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature && !strings.HasPrefix(l.Signature, "kind=") {
			sc += 8
		}
		ln, lo := sigToken(l.Signature, "name="), sigToken(l.Signature, "origin=")
		rn, ro := sigToken(r.Signature, "name="), sigToken(r.Signature, "origin=")
		if ln != "" && ln == rn {
			sc += 5
		}
		if lo != "" && lo == ro {
			sc += 5
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role && l.Role != "literal" {
			sc += 2
		}
		return sc
	})

	sharedContext := len(alignedOpSigs) > 0 || len(alignedValSigs) > 0 || (len(lg["Operation"]) == 0 && len(rg["Operation"]) == 0 && len(lg["Value"]) > 0 && len(rg["Value"]) > 0 && len(pairs) > 1)

	// 4. Check: align by exact expression, aligned subject/operation relation, or subject root.
	uChkL, uChkR := matchKind("Check", 5, func(l, r EntityFacts) int {
		sc := 0
		if l.Label != "" && l.Label == r.Label {
			sc += 10
		}
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 6
		}
		if checkSharesAlignedTarget(l, r, alignedRightOfLeft) {
			sc += 5
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	// Fallback: if both tests share aligned setup (operations/values) and have a
	// single remaining check on each side (e.g., assert True vs assert x == 1),
	// align them so the diff surfaces the weak-vs-strong check contrast.
	if sharedContext && len(uChkL) == 1 && len(uChkR) == 1 {
		recordPair(uChkL[0], uChkR[0])
		uChkL, uChkR = nil, nil
	}
	recordUnmatched("Check", uChkL, uChkR)

	// 4b. Value (Pass 2): align unmatched operand Values only when aligned Checks
	// induce a strictly unique 1-to-1 correspondence across all aligned slots.
	if len(uValL) > 0 && len(uValR) > 0 {
		uValLByRef := make(map[string]EntityFacts, len(uValL))
		for _, v := range uValL {
			uValLByRef[fmt.Sprintf("Value#%d", v.Index)] = v
		}
		uValRByRef := make(map[string]EntityFacts, len(uValR))
		for _, v := range uValR {
			uValRByRef[fmt.Sprintf("Value#%d", v.Index)] = v
		}
		rightCands := map[string]map[string]bool{}
		leftCands := map[string]map[string]bool{}
		for _, p := range pairs {
			if p.left.Kind != "Check" || len(p.left.Operands) == 0 || len(p.left.Operands) != len(p.right.Operands) {
				continue
			}
			for slot := range p.left.Operands {
				lref := p.left.Operands[slot]
				rref := p.right.Operands[slot]
				if lref == "" || rref == "" {
					continue
				}
				if _, alreadyL := alignedRightOfLeft[lref]; alreadyL {
					continue
				}
				if _, alreadyR := alignedLeftOfRight[rref]; alreadyR {
					continue
				}
				if _, okL := uValLByRef[lref]; !okL {
					continue
				}
				if _, okR := uValRByRef[rref]; !okR {
					continue
				}
				if rightCands[lref] == nil {
					rightCands[lref] = map[string]bool{}
				}
				rightCands[lref][rref] = true
				if leftCands[rref] == nil {
					leftCands[rref] = map[string]bool{}
				}
				leftCands[rref][lref] = true
			}
		}
		ambiguousSlots := false
		for _, v := range uValL {
			lref := fmt.Sprintf("Value#%d", v.Index)
			rc := rightCands[lref]
			if len(rc) == 0 {
				continue
			}
			if len(rc) > 1 {
				ambiguousSlots = true
				continue
			}
			var rref string
			for k := range rc {
				rref = k
			}
			if len(leftCands[rref]) != 1 {
				ambiguousSlots = true
				continue
			}
			recordPair(uValLByRef[lref], uValRByRef[rref])
			delete(uValLByRef, lref)
			delete(uValRByRef, rref)
		}
		if ambiguousSlots {
			out.Warnings = append(out.Warnings, "alignment warning: ambiguous operand-slot correspondence left unmatched")
		}
		var remL, remR []EntityFacts
		for _, v := range uValL {
			if _, still := uValLByRef[fmt.Sprintf("Value#%d", v.Index)]; still {
				remL = append(remL, v)
			}
		}
		for _, v := range uValR {
			if _, still := uValRByRef[fmt.Sprintf("Value#%d", v.Index)]; still {
				remR = append(remR, v)
			}
		}
		uValL, uValR = remL, remR
	}
	recordUnmatched("Value", uValL, uValR)

	uUnkL, uUnkR := matchKind("Unknown", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("Unknown", uUnkL, uUnkR)

	nonTestAligned := 0
	for _, a := range out.Alignments {
		if a.Kind != "Test" {
			nonTestAligned++
		}
	}

	// 5. ConstraintObservation, Effect, Loop, Path.
	uCoL, uCoR := matchKind("ConstraintObservation", 6, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("ConstraintObservation", uCoL, uCoR)

	uEffL, uEffR := matchKind("Effect", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 8
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	recordUnmatched("Effect", uEffL, uEffR)

	uLoopL, uLoopR := matchKind("Loop", 4, func(l, r EntityFacts) int {
		sc := 0
		if l.Signature != "" && l.Signature == r.Signature {
			sc += 6
		}
		if l.Label != "" && l.Label == r.Label {
			sc += 4
		}
		if l.Role != "" && l.Role == r.Role {
			sc += 2
		}
		return sc
	})
	if nonTestAligned > 0 && len(uLoopL) == 1 && len(uLoopR) == 1 {
		recordPair(uLoopL[0], uLoopR[0])
		uLoopL, uLoopR = nil, nil
	}
	recordUnmatched("Loop", uLoopL, uLoopR)

	// Only align paths if the two tests share at least one aligned non-Test entity
	// (or neither test has any operations/values/checks/unknowns at all).
	hasBody := len(lg["Operation"])+len(lg["Value"])+len(lg["Check"])+len(lg["Unknown"])+
		len(rg["Operation"])+len(rg["Value"])+len(rg["Check"])+len(rg["Unknown"]) > 0
	if !hasBody || nonTestAligned > 0 {
		uPathL, uPathR := matchKind("Path", 4, func(l, r EntityFacts) int {
			sc := 0
			if l.Signature != "" && l.Signature == r.Signature {
				sc += 4
			}
			if l.Role != "" && l.Role == r.Role {
				sc += 2
			}
			return sc
		})
		recordUnmatched("Path", uPathL, uPathR)
	} else {
		recordUnmatched("Path", lg["Path"], rg["Path"])
	}

	if hasBody && nonTestAligned == 0 {
		out.Warnings = append(out.Warnings, "alignment warning: tests appear structurally unrelated (0 aligned entities)")
	}

	if left.Truncated || right.Truncated {
		out.Warnings = append(out.Warnings, "alignment warning: fact comparison is incomplete because one or both reports were truncated")
	}

	// Sort alignments deterministically for stable diff output.
	slices.SortFunc(pairs, func(a, b alignedPair) int {
		if a.left.Kind != b.left.Kind {
			return strings.Compare(a.left.Kind, b.left.Kind)
		}
		if a.left.Index != b.left.Index {
			return a.left.Index - b.left.Index
		}
		return a.right.Index - b.right.Index
	})

	leftRefs := entityRefSet(left.Entities)
	rightRefs := entityRefSet(right.Entities)
	alignedLeftIdentity := make(map[string]string, len(alignedRightOfLeft))
	for lref := range alignedRightOfLeft {
		alignedLeftIdentity[lref] = lref
	}

	for _, p := range pairs {
		le, re := p.left, p.right
		lf := indexFactEntries(le.Facts, alignedLeftIdentity, "left:", leftRefs)
		rf := indexFactEntries(re.Facts, alignedLeftOfRight, "right:", rightRefs)
		fkeys := map[string]bool{}
		for fk := range lf {
			fkeys[fk] = true
		}
		for fk := range rf {
			fkeys[fk] = true
		}
		for _, fk := range slices.Sorted(maps.Keys(fkeys)) {
			lt, lok := lf[fk]
			if !lok {
				lt = TruthAbsent
			}
			rt, rok := rf[fk]
			if !rok {
				rt = TruthAbsent
			}
			if lt != rt {
				fname, farg, _ := strings.Cut(fk, "\x00")
				row := FactDiffRow{
					EntityKind:  le.Kind,
					EntityIndex: le.Index,
					Fact:        fname,
					Arg:         farg,
					Left:        lt,
					Right:       rt,
				}
				if le.Index != re.Index {
					row.RightIndex = re.Index
					row.Shifted = true
				}
				out.Diffs = append(out.Diffs, row)
			}
		}
	}
	return out
}

func sigToken(sig, prefix string) string {
	for _, part := range strings.Split(sig, ";") {
		if v, ok := strings.CutPrefix(part, prefix); ok {
			return v
		}
	}
	return ""
}

func checkSharesAlignedTarget(l, r EntityFacts, alignedRightOfLeft map[string]string) bool {
	lTargets := map[string]bool{}
	for _, f := range l.Facts {
		if f.Truth != query.True || f.Arg == "" {
			continue
		}
		if mapped, ok := alignedRightOfLeft[f.Arg]; ok {
			lTargets[mapped] = true
		}
	}
	for _, f := range r.Facts {
		if f.Truth == query.True && lTargets[f.Arg] {
			return true
		}
	}
	return false
}

func entityRefSet(entities []EntityFacts) map[string]bool {
	m := make(map[string]bool, len(entities))
	for _, e := range entities {
		m[fmt.Sprintf("%s#%d", e.Kind, e.Index)] = true
	}
	return m
}

func indexFactEntries(entries []FactEntry, remap map[string]string, unmatchedPrefix string, sideRefs map[string]bool) map[string]query.Truth {
	m := make(map[string]query.Truth, len(entries))
	for _, e := range entries {
		arg := canonicalizeArg(e.Arg, remap, unmatchedPrefix, sideRefs)
		m[e.Name+"\x00"+arg] = e.Truth
	}
	return m
}

func isEntityRef(s string) bool {
	kind, idx, ok := strings.Cut(s, "#")
	if !ok || idx == "" {
		return false
	}
	if !inspectableKinds[kind] && kind != "Region" && kind != "Exit" {
		return false
	}
	for i := 0; i < len(idx); i++ {
		if idx[i] < '0' || idx[i] > '9' {
			return false
		}
	}
	return true
}

func canonicalizeArg(arg string, remap map[string]string, unmatchedPrefix string, sideRefs map[string]bool) string {
	if arg == "" {
		return arg
	}
	rewrite := func(part string) (string, bool) {
		if mapped, ok := remap[part]; ok {
			return mapped, mapped != part
		}
		if unmatchedPrefix != "" && (sideRefs[part] || isEntityRef(part)) {
			return unmatchedPrefix + part, true
		}
		return part, false
	}
	if !strings.Contains(arg, ", ") {
		out, _ := rewrite(arg)
		return out
	}
	parts := strings.Split(arg, ", ")
	changed := false
	for i, p := range parts {
		if out, ok := rewrite(p); ok {
			parts[i] = out
			changed = true
		}
	}
	if changed {
		return strings.Join(parts, ", ")
	}
	return arg
}
