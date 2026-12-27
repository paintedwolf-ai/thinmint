package index

import "testing"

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
			if _, known := r.scan.TestCode(r.trees[path].Root()); known {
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
