// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

// EvaluateGrowth compares head measurements against base measurements for
// touched artifacts:
//   - An artifact already over the hard limit in base may stay unchanged or
//     shrink (reported as legacy_debt) unless it has an explicit exception cap.
//   - Growing an already-oversized artifact or introducing a new artifact past
//     the hard limit fails as over_limit.
//   - Explicit exception caps are always enforced as over_cap, even when shrinking.
func EvaluateGrowth(policy Policy, base, head Measurements, touched Touched) []Finding {
	findings := Evaluate(policy, head, touched)
	for i := range findings {
		f := &findings[i]
		if f.Kind != OverLimit {
			continue
		}
		prev, existed := base[f.Category][f.ID]
		if !existed {
			continue
		}
		p := prev
		f.Previous = &p
		if prev > f.Bound && f.Measured <= prev {
			f.Kind = LegacyDebt
		}
	}
	return findings
}
