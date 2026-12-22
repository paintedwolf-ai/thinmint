// Package logic holds property-based invariants over thinmint's three-valued
// Kleene query evaluator and determinism guarantees.
package logic

import (
	"math/rand"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

const propertySeed = 20261219

func miniRegistry() query.Registry {
	return query.Registry{
		Fields: map[string]map[string]string{
			"Test":    {"checks": "[]Check", "unknowns": "[]Unknown"},
			"Unknown": {"reach": "[]Value"},
		},
		Scopes: map[string]map[string]string{
			"test": {"test": "Test"},
		},
		Facts: map[string][]string{
			"p": {"Check"},
			"q": {"Check"},
			// Quantifying over every check requires the guard behind about: checks.
			"unknown_extent": {"Unknown", "UnknownExtent"},
			"testing_handle": {"Value"},
		},
		Choices: map[string][]string{"UnknownExtent": {"construct", "declaration"}},
		Witnesses: map[string][]string{
			"source_span": {"Check"},
		},
	}
}

func evalRuleTruth(r *invariants.Run, whereYAML string, checks []*query.Node, incomplete bool, fact func(string, []any) query.Truth) bool {
	src := `schema: thinmint.rules/v1
rules:
  - id: P1
    title: Property probe
    scope: test
    about: checks
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
` + whereYAML + `
    witness: source_span
    risk: Probe risk.
    advice: Probe advice.
`
	plan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(src)}}, miniRegistry())
	if err != nil {
		r.Fatalf("compile probe rule: %v", err)
	}
	testNode := &query.Node{
		ID:     "t1",
		Type:   "Test",
		Fields: map[string]any{"checks": checks, "unknowns": []*query.Node{}},
	}
	if incomplete {
		testNode.Incomplete = map[string]bool{"checks": true}
	}
	res := plan.Eval("test", map[string]any{"test": testNode}, fact)
	return len(res.Matches) > 0
}

// Family is the three-valued logic property table.
var Family = invariants.Family{
	Name: "logic",
	Invariants: []invariants.Invariant{
		{
			Name:  "three-valued-truth-tables",
			Claim: "Boolean operators preserve uncertainty so missing facts cannot become evidence.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Plan.Eval"),
			},
			Check: func(r *invariants.Run) {
				c1 := &query.Node{ID: "c1", Type: "Check"}
				c2 := &query.Node{ID: "c2", Type: "Check"}
				truths := []query.Truth{query.True, query.False, query.Unknown}

				// 1. not: only False becomes True; Unknown stays Unknown (does not emit).
				for _, t := range truths {
					got := evalRuleTruth(r, "        not:\n          fact: [p, item]", []*query.Node{c1}, false, func(string, []any) query.Truth { return t })
					want := t == query.False
					if got != want {
						r.Report("not(%s): emitted=%v, want %v", t, got, want)
					}
				}

				// 2. all: emits iff both are True.
				for _, a := range truths {
					for _, b := range truths {
						got := evalRuleTruth(r, "        all:\n          - fact: [p, item]\n          - fact: [q, item]", []*query.Node{c1}, false, func(name string, _ []any) query.Truth {
							if name == "p" {
								return a
							}
							return b
						})
						want := a == query.True && b == query.True
						if got != want {
							r.Report("all(%s, %s): emitted=%v, want %v", a, b, got, want)
						}
					}
				}

				// 3. any: emits iff at least one is True (even when the other is Unknown).
				for _, a := range truths {
					for _, b := range truths {
						got := evalRuleTruth(r, "        any:\n          - fact: [p, item]\n          - fact: [q, item]", []*query.Node{c1}, false, func(name string, _ []any) query.Truth {
							if name == "p" {
								return a
							}
							return b
						})
						want := a == query.True || b == query.True
						if got != want {
							r.Report("any(%s, %s): emitted=%v, want %v", a, b, got, want)
						}
					}
				}

				// 4. every over an incomplete collection cannot prove True even when all seen items are True.
				gotIncomplete := evalRuleTruth(r, "        every:\n          from: test.checks\n          as: c\n          where:\n            fact: [p, c]", []*query.Node{c1, c2}, true, func(string, []any) query.Truth { return query.True })
				if gotIncomplete {
					r.Report("every over incomplete collection emitted True without seeing unseen members")
				}
			},
		},
		{
			Name:  "refinement-is-monotone",
			Claim: "Adding missing facts cannot reverse a definite verdict.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Plan.Eval"),
			},
			Check: func(r *invariants.Run) {
				rng := rand.New(rand.NewSource(propertySeed))
				exprs := []string{
					"        all:\n          - fact: [p, item]\n          - fact: [q, item]",
					"        any:\n          - fact: [p, item]\n          - fact: [q, item]",
					"        all:\n          - fact: [p, item]\n          - not:\n              fact: [q, item]",
					"        any:\n          - not:\n              fact: [p, item]\n          - fact: [q, item]",
				}
				c1 := &query.Node{ID: "c1", Type: "Check"}
				truths := []query.Truth{query.True, query.False, query.Unknown}
				checkedWithUnknown := 0

				for trial := 0; trial < 40; trial++ {
					expr := exprs[rng.Intn(len(exprs))]
					pVal := truths[rng.Intn(3)]
					qVal := truths[rng.Intn(3)]
					if pVal != query.Unknown && qVal != query.Unknown {
						pVal = query.Unknown
					}
					checkedWithUnknown++

					baseEmit := evalRuleTruth(r, expr, []*query.Node{c1}, false, func(name string, _ []any) query.Truth {
						if name == "p" {
							return pVal
						}
						return qVal
					})
					if !baseEmit {
						continue
					}
					// If baseEmit is True despite an Unknown, every concrete refinement must remain True.
					for _, rp := range []query.Truth{query.True, query.False} {
						if pVal != query.Unknown && rp != pVal {
							continue
						}
						for _, rq := range []query.Truth{query.True, query.False} {
							if qVal != query.Unknown && rq != qVal {
								continue
							}
							refEmit := evalRuleTruth(r, expr, []*query.Node{c1}, false, func(name string, _ []any) query.Truth {
								if name == "p" {
									return rp
								}
								return rq
							})
							if !refEmit {
								r.Report("trial %d: base(%s,%s) emitted True but refinement(%s,%s) retracted finding", trial, pVal, qVal, rp, rq)
							}
						}
					}
				}
				r.Expect(checkedWithUnknown, "generated cases containing Unknown")
			},
		},
		{
			Name:  "catalog-compile-is-order-independent",
			Claim: "Catalog compilation is independent of source order, so a directory traversal cannot change rule meaning.",
			Anchors: []invariants.Anchor{
				invariants.Dir("rules"),
				invariants.Dir("predicates"),
			},
			Check: func(r *invariants.Run) {
				orig := invariants.Catalog(r.Corpus)
				var sources []query.Source
				for _, dir := range []string{"predicates", "rules"} {
					for _, f := range r.Tree(dir, ".yaml", ".yml", ".json") {
						sources = append(sources, query.Source{Name: dir + "/" + f.Rel, Data: f.Bytes()})
					}
				}
				r.Expect(len(sources), "catalog source files")
				reversed := slices.Clone(sources)
				slices.Reverse(reversed)
				recompiled, err := query.Compile(reversed, invariants.Registry(r.Corpus))
				if err != nil {
					r.Fatalf("compile reversed catalog: %v", err)
				}
				if orig.Digest != recompiled.Digest {
					r.Report("forward catalog digest %s != reversed catalog digest %s", orig.Digest, recompiled.Digest)
				}
			},
		},
	},
}
