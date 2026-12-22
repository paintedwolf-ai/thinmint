// Package logic checks compilation of the repository catalog.
package logic

import (
	"slices"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// Family checks whether the bundled catalog depends on source order.
var Family = invariants.Family{
	Name: "logic",
	Invariants: []invariants.Invariant{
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
					r.Expect(len(orig.Rules), "compiled rules")
					span := orig.Rules[0].Span
					r.ReportInput(snib.InputSite{File: span.File, Line: span.Line, Key: "catalog:reversed"}, "forward catalog digest %s != reversed catalog digest %s", orig.Digest, recompiled.Digest)
				}
			},
		},
	},
}
