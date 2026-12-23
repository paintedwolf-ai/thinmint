package syntax

import (
	"slices"
	"strings"
	"testing"
)

// An import binds a name of one kind, which its word or that of its group says.
func TestPHPImportsSayWhatTheyName(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`use A\b;`:                          "",
		`use function A\b;`:                 "b function",
		`use const A\B;`:                    "B value",
		`use function A\b as c;`:            "c function",
		`use function A\{b, c as d};`:       "b function, d function",
		`use A\{b, function c, const D\E};`: "b , c function, E value",
		`use function A\b, C\d;`:            "b function, d function",
	} {
		var got []string
		each(readWith(t, "php.yaml", leastWork, "<?php\n"+source), func(d *Draft) {
			if d.Kind == Entry && len(d.Parts[PartValue]) == 1 && d.Parts[PartValue][0].Kind == Name {
				got = append(got, d.Parts[PartValue][0].Attrs[AttrText]+" "+d.Attrs[AttrSpace])
			}
		})
		if text := strings.Join(got, ", "); text != want {
			t.Errorf("%s: got %q, want %q", source, text, want)
		}
	}
}

// Several namespaces of a file are read alike with braces and without.
func TestPHPNamespacesEndEachOther(t *testing.T) {
	t.Parallel()
	for source, want := range map[string][]string{
		"namespace A; function f() {}":                                       nil,
		"namespace A; function f() {} namespace B; function g() {} g();":     {"A 1", "B 2"},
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
