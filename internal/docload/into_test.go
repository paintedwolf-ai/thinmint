package docload

import (
	"strings"
	"testing"
)

type shade string

func (shade) Values() []string { return []string{"light", "dark"} }

type sample struct {
	Name   string            `doc:"name,required"`
	Size   string            `doc:"size" oneof:"small large"`
	Shades []shade           `doc:"shades"`
	Counts map[string]int    `doc:"counts"`
	Next   *sample           `doc:"next"`
	Raw    *Node             `doc:"raw"`
	Labels map[string]string `doc:"labels"`
	Strict bool              `doc:"strict"`
}

func TestInto(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, doc, err string }{
		{"complete", "name: a\nsize: small\nshades: [light, dark]\ncounts: {x: 2}\nnext: {name: b}\nstrict: true", ""},
		{"one value for a list", "name: a\nshades: dark", ""},
		{"missing key", "size: small", `m.yaml:1:1: missing "name"`},
		{"unknown key", "name: a\nsiez: small", `m.yaml:2:7: unknown key "siez"`},
		{"value outside the set", "name: a\nsize: huge", `m.yaml:2:7: "huge" is not one of small, large`},
		{"value outside a closed type", "name: a\nshades: [red]", `m.yaml:2:10: "red" is not one of light, dark`},
		{"nested error", "name: a\nnext: {size: small}", `m.yaml:2:7: missing "name"`},
		{"quoted shift operator", "name: a\nshades: dark\nlabels: {\"<<\": shl}", ""},
		{"wrong type", "name: a\ncounts: {x: many}", "expected a number"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			n, err := Decode(Source{Name: "m.yaml", Data: []byte(c.doc)})
			if err != nil {
				t.Fatal(err)
			}
			var got sample
			err = Into(n, &got)
			if c.err == "" {
				if err != nil || got.Name != "a" || len(got.Shades) == 0 || got.Shades[len(got.Shades)-1] != "dark" {
					t.Fatalf("got %+v, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("got error %v, want %q", err, c.err)
			}
		})
	}
}
