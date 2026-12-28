package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestSubtestOwner(t *testing.T) {
	const caller, helper = "shop_test.go", "helper_test.go"
	const header = "package shop\nimport \"testing\"\n"
	files := func(prefix, condition string) map[string]string {
		return map[string]string{
			"go.mod": "module example.test/m\n\ngo 1.24\n",
			caller:   header + "func TestShop(t *testing.T){check(t)}\n",
			helper: header + prefix + `func check(t *testing.T){
    for _,n := range []int{1,2} {
      t.Run("rate",func(t *testing.T){_ = n; if ` + condition + ` {t.Fatal()}})
    }
   }`,
		}
	}
	repo := newIdentityRepo(t, files("", "false"))
	full := repo.scan(engine.Options{})
	ids := findingIDs(full, "GCONST")
	if full.Run.Tests != 3 || len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("subtests: %d tests, findings %v", full.Run.Tests, ids)
	}
	for _, paths := range [][]string{{caller}, {caller, helper}} {
		r := repo.scan(engine.Options{Paths: paths})
		if r.Run.Tests != 3 || !slices.Equal(findingIDs(r, "GCONST"), ids) {
			t.Fatalf("%v: %d tests, findings %v", paths, r.Run.Tests, findingIDs(r, "GCONST"))
		}
	}
	if r := repo.scan(engine.Options{Paths: []string{helper}}); r.Run.Tests != 0 {
		t.Fatal("the helper cannot register a subtest on its own")
	}
	for _, g := range full.Groups {
		if g.Declaration.Path != helper {
			t.Errorf("%s: wrong declaration %v", g.Test, g.Declaration)
		}
		w, err := engine.ExplainRule(repo.plan, engine.Options{}, "GCONST", caller+"::"+g.Test)
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Bindings) != 1 || !w.Bindings[0].Emitted || w.Bindings[0].FindingID != g.Findings[0].ID {
			t.Errorf("different finding for %s: %v", g.Test, w.Bindings)
		}
	}
}
