package index

import (
	"maps"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestDiscoveryWithUncertainOwnership(t *testing.T) {
	const path = "src/util.rs"
	const helper = "pub fn count() -> usize { 2 }\n"
	for _, tc := range []struct {
		name, extra string
		loss        bool
	}{
		{"helper", "", false},
		{"partial declaration", "fn another(", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := revision(t, files{path: helper + tc.extra}, nil, nil)
			r := x.Open()
			if _, known := r.scan.TestCode(x.trees[path].Root()); known {
				t.Fatal("module ownership settled without a library root")
			}
			if (x.Losses(path) > 0) != tc.loss {
				t.Fatalf("unexpected syntax losses: %d", x.Losses(path))
			}
			for _, selected := range []bool{false, true} {
				c := r.Code(path, selected)
				if c.Tests || c.Known == tc.loss || (c.Why != "") != tc.loss || len(c.OpenSites) != 0 {
					t.Errorf("selected %t: %+v", selected, c)
				}
			}
		})
	}
}

type faultyNames struct{ *frameworks.Set }

func (n faultyNames) Ambient(surface, name string) bool {
	if name == "missing" {
		panic(name)
	}
	return n.Set.Ambient(surface, name)
}

func TestRevisionUsesLinkedFiles(t *testing.T) {
	t.Parallel()
	const test = "suite/broken_test.go"
	const helper = "other/helper.go"
	fs := files{
		"go.mod":       goMod,
		"rate.go":      goRate,
		"rate_test.go": goTest,
		test:           "package shop\nimport \"testing\"\nimport \"x.org/check\"\nfunc TestLost(t *testing.T) { check.Do(); missing.Do() }\n",
		helper:         "package other\nimport \"x.org/check\"\nfunc Helper() { check.Do(); missing.Do() }\n",
	}
	x := revision(t, fs, nil, nil)
	p := resolve.New(slices.Collect(maps.Values(x.trees)), x.support, faultyNames{x.set}, nil)
	r := x.revision(p, x.support)
	failed := r.Failed()
	if len(failed) != 2 || failed[test] == nil || failed[helper] == nil {
		t.Fatalf("link failures before discovery: %v", failed)
	}
	for _, path := range []string{test, helper} {
		for _, selected := range []bool{true, false} {
			if c := r.Code(path, selected); c.Tests || c.Known || c.Why != failed[path].Error() {
				t.Errorf("%s selected %t: %+v", path, selected, c)
			}
		}
		if tests, err := r.Tests(path, graph.FileLimit); err != nil || len(tests) != 0 {
			t.Errorf("failed file %s: %d tests, %v", path, len(tests), err)
		}
	}
	if tests, err := r.Tests("rate_test.go", graph.FileLimit); err != nil || len(tests) != 1 || tests[0].Failed() {
		t.Errorf("healthy sibling: %d tests, %v", len(tests), err)
	}
	again := revision(t, fs, x, fs).Open()
	if c := again.Code(test, true); c.Discovered != 1 || len(again.Failed()) != 0 {
		t.Errorf("reused originals: %+v, %v", c, again.Failed())
	}
}
