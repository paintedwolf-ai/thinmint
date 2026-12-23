package syntax

import (
	"slices"
	"testing"
)

// Several namespaces of a file are read alike with braces and without.
func TestPHPNamespacesEndEachOther(t *testing.T) {
	t.Parallel()
	for source, want := range map[string][]string{
		"namespace A; function f() {}":                                         nil,
		"namespace A; function f() {} namespace B; function g() {} g();":       {"A 1", "B 2"},
		"namespace A { function f() {} } namespace B { function g() {} g(); }": {"A 1", "B 2"},
	} {
		var got []string
		root := readWith(t, "php.yaml", leastWork, "<?php\n"+source)
		for _, d := range root.Parts[PartItems] {
			if d.Kind == Class && d.Attrs[AttrForm] == "namespace" {
				got = append(got, d.Attrs[AttrName]+" "+string(rune('0'+len(d.Parts[PartMembers]))))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
}
