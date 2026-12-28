package architecture_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
)

func TestNoDetectorIDsInGo(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "no-detector-ids-in-go"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded rule ID literal fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/special.go": "package engine\n\nfunc special(id string) bool { return id == \"T900\" }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/special.go", 3, 45, invariants.ID{Call: "detector_ids", Finding: "rule_id_literal", Key: "internal/engine/special.go:special:T900"})
	})

	t.Run("concatenated rule ID literal fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/concat.go": "package engine\n\nfunc special(id string) bool { return id == \"T\"+\"900\" }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/concat.go", 3, 45, invariants.ID{Call: "detector_ids", Finding: "rule_id_concat", Key: "internal/engine/concat.go:special:T900"})
	})

	t.Run("rule ID prefix dispatch fails while benign filter passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/prefix.go": "package engine\n\nimport \"strings\"\n\nfunc special(id string) bool { return strings.HasPrefix(id, \"T90\") }\n",
			"internal/engine/filter.go": "package engine\n\nfunc matchesFilter(id, userFilter string) bool { return userFilter == \"\" || id == userFilter }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/prefix.go", 5, 39, invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: "internal/engine/prefix.go:special:T90"})
	})

	t.Run("named constant concat and prefix fail while dynamic filter passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/named_concat.go": "package engine\n\nconst pfx = \"T\"\n\nfunc specialConcat(id string) bool { return id == pfx+\"900\" }\n",
			"internal/engine/named_prefix.go": "package engine\n\nimport \"strings\"\n\nconst pfx90 = \"T90\"\n\nfunc specialPrefix(id string) bool { return strings.HasPrefix(id, pfx90) }\n",
			"internal/engine/dot_prefix.go":   "package engine\n\nimport . \"strings\"\n\nfunc dotPrefix(id string) bool { return HasPrefix(id, pfx90) }\n",
			"internal/engine/local_prefix.go": "package engine\n\ntype localMatcher struct{}\n\nfunc (localMatcher) HasPrefix(a, b string) bool { return false }\n\nfunc unrelatedPrefix(id string) bool { return (localMatcher{}).HasPrefix(id, pfx90) }\n",
			"internal/engine/filter.go":       "package engine\n\nfunc matchesFilter(id, userFilter string) bool { return userFilter == \"\" || id == userFilter }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 3)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/named_concat.go", 5, 51, invariants.ID{Call: "detector_ids", Finding: "rule_id_concat", Key: "internal/engine/named_concat.go:specialConcat:T900"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/named_prefix.go", 7, 45, invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: "internal/engine/named_prefix.go:specialPrefix:T90"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/dot_prefix.go", 5, 41, invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: "internal/engine/dot_prefix.go:dotPrefix:T90"})
	})
}

func TestSingleOwnerRegistryConstruction(t *testing.T) {
	t.Parallel()
	rule := snibtest.Rule(t, architecture.Family, "single-owner-registry-construction")

	typedBase := snibtest.With(cleanArchTree, map[string]string{
		"internal/query/plan.go": "package query\n\ntype Registry struct{ Facts map[string][]string }\ntype Plan struct{}\n",
		"internal/engine/registry.go": `package engine

import "example.com/fixture/internal/query"

func Registry() query.Registry { return query.Registry{} }
`,
	})

	t.Run("allowed consumer passing registry through and unrelated same-named declaration pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

func passThrough(r query.Registry, p *query.Registry) (query.Registry, *query.Registry) { return r, p }
func main() {
	r := engine.Registry()
	new := func(existing *query.Registry) *query.Registry { return existing }
	_, _ = passThrough(r, new(&r))
	_, _ = passThrough(r, (new)(&r))
}
`,
			"internal/graph/unrelated.go": `package graph

type Registry struct {
	Name  string
	Facts map[string][]string
}

func RegistryHelper() Registry {
	r := Registry{Name: "local", Facts: map[string][]string{}}
	r.Facts["ok"] = nil
	return r
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("renamed unauthorized query.Registry constructor fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/query"

func buildAlt() *query.Registry { return &query.Registry{} }
func main() { _ = buildAlt() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "main.go", 5, 43, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildAlt:query.Registry"})
	})

	t.Run("aliased unauthorized query.Registry constructor and new fail", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/query"

type regAlias = query.Registry

func buildAlias() regAlias   { return regAlias{} }
func buildNew() *regAlias    { return new(regAlias) }
func buildParen() *regAlias  { return (new)(regAlias) }
func main()                  { _, _, _ = buildAlias(), buildNew(), buildParen() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 3)
		snibtest.ExpectSite(t, res.Violations, "main.go", 7, 39, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildAlias:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 8, 39, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildNew:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 9, 39, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildParen:query.Registry"})
	})

	t.Run("nonowner indexed registry field write fails while owner write passes", func(t *testing.T) {
		t.Parallel()
		nestedBase := snibtest.With(typedBase, map[string]string{
			"internal/query/query.go": `package query

type Registry struct {
	Facts  map[string][]string
	Fields map[string]map[string]string
	Scopes map[string]map[string]string
}
`,
			"internal/engine/registry.go": `package engine

import "example.com/fixture/internal/query"

func Registry() query.Registry {
	r := query.Registry{
		Facts:  map[string][]string{},
		Fields: map[string]map[string]string{"Test": {}},
		Scopes: map[string]map[string]string{"Test": {}},
	}
	r.Facts["ok"] = nil
	r.Fields["Test"]["checks"] = "Check"
	r.Scopes["Test"]["checks"] = "Check"
	return r
}
`,
		})
		cOwner := snibtest.Fixture(t, invariants.Layout, "", nestedBase)
		defer cOwner.Close()
		snibtest.Expect(t, invariants.Evaluate(cOwner, rule), snibtest.Passes, 0)

		nonOwnerReadAndUnrelated := snibtest.With(nestedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/engine"

type localHolder struct {
	Fields map[string]map[string]string
	Scopes map[string]map[string]string
}

func readOnly() string {
	r := engine.Registry()
	other := localHolder{
		Fields: map[string]map[string]string{"Test": {}},
		Scopes: map[string]map[string]string{"Test": {}},
	}
	other.Fields["Test"]["checks"] = "Local"
	other.Scopes["Test"]["checks"] = "Local"
	return r.Fields["Test"]["checks"] + r.Scopes["Test"]["checks"]
}
`,
		})
		cRead := snibtest.Fixture(t, invariants.Layout, "", nonOwnerReadAndUnrelated)
		defer cRead.Close()
		snibtest.Expect(t, invariants.Evaluate(cRead, rule), snibtest.Passes, 0)

		nonOwner := snibtest.With(nestedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/engine"

func mutate() {
	r := engine.Registry()
	r.Facts["evil"] = nil
	r.Fields["Test"]["checks"] = "Value"
	r.Scopes["Test"]["checks"] = "Value"
}
`,
		})
		cBad := snibtest.Fixture(t, invariants.Layout, "", nonOwner)
		defer cBad.Close()
		res := invariants.Evaluate(cBad, rule)
		snibtest.Expect(t, res, snibtest.Violates, 3)
		snibtest.ExpectSite(t, res.Violations, "main.go", 7, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:mutate:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 8, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:mutate:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 9, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:mutate:query.Registry"})
	})

	t.Run("second engine constructor fails", func(t *testing.T) {
		files := snibtest.With(typedBase, map[string]string{
			"internal/engine/alt.go": `package engine
import "example.com/fixture/internal/query"
func alternate() query.Registry { return query.Registry{} }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alt.go", 3, 42, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "internal/engine/alt.go:alternate:query.Registry"})
	})
	t.Run("unauthorized query.Registry construction inside internal/query fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"internal/query/alt.go": "package query\n\nfunc defaultRegistry() Registry { return Registry{} }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})

	t.Run("zero-value var query.Registry fails while initialized var passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

func bad()  { var r query.Registry; _ = r }
func good() { var r = engine.Registry(); _ = r }
func main() { bad(); good() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "main.go", 8, 19, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:bad:query.Registry"})
	})

	t.Run("named-result field initialization fails while forwarding, alias, and struct storage pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

type regAlias = query.Registry
type holder struct{ reg query.Registry }

func buildNamed() (r query.Registry) {
	r.Facts = map[string][]string{"k": nil}
	return
}

func buildNamedAlias() (r regAlias) {
	r.Facts = map[string][]string{"k": nil}
	return
}

func passThroughNamed(in query.Registry) (out query.Registry) {
	out = in
	return
}

func passThroughAlias(in regAlias) (out regAlias) {
	out = in
	return
}

func storeInStruct() holder {
	var h holder
	h.reg = engine.Registry()
	return h
}

func main() {
	r := engine.Registry()
	_ = passThroughNamed(r)
	_ = passThroughAlias(r)
	_ = storeInStruct()
	_ = buildNamed()
	_ = buildNamedAlias()
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "main.go", 12, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildNamed:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 17, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildNamedAlias:query.Registry"})
	})
}
