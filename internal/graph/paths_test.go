package graph

import "testing"

// A listed check has run if the path was taken, unless a jump can lead past it.
func TestChecksNothingOnAsksForChecksBeforeDoubt(t *testing.T) {
	jump := &Unknown{Extent: ConstructExtent, Jumps: true}
	for _, c := range []struct {
		name           string
		checks         []*Check
		doubtful       bool
		unknowns       []*Unknown
		nothing, known bool
	}{
		{name: "check", checks: []*Check{{}}, known: true},
		{name: "check on a doubtful path", checks: []*Check{{}}, doubtful: true, known: true},
		{name: "check behind a jump", checks: []*Check{{}}, doubtful: true, unknowns: []*Unknown{jump}},
		{name: "no check", nothing: true, known: true},
		{name: "no check on a doubtful path", doubtful: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &Path{Checks: c.checks, Unknown: c.doubtful}
			test := &Test{Paths: []*Path{p}, Unknowns: c.unknowns}
			if nothing, known := test.ChecksNothingOn(p); nothing != c.nothing || known != c.known {
				t.Fatalf("got %v %v, want %v %v", nothing, known, c.nothing, c.known)
			}
		})
	}
}
