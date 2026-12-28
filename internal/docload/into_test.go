package docload

import (
	"reflect"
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
	for _, c := range []struct {
		name, doc, err string
		want           *sample
	}{
		{
			name: "complete",
			doc:  "name: a\nsize: small\nshades: [light, dark]\ncounts: {x: 2}\nnext: {name: b}\nstrict: true",
			want: &sample{
				Name:   "a",
				Size:   "small",
				Shades: []shade{"light", "dark"},
				Counts: map[string]int{"x": 2},
				Next:   &sample{Name: "b"},
				Strict: true,
			},
		},
		{
			name: "one value for a list",
			doc:  "name: a\nshades: dark",
			want: &sample{
				Name:   "a",
				Shades: []shade{"dark"},
			},
		},
		{name: "missing key", doc: "size: small", err: `m.yaml:1:1: missing "name"`},
		{name: "unknown key", doc: "name: a\nsiez: small", err: `m.yaml:2:7: unknown key "siez"`},
		{name: "value outside the set", doc: "name: a\nsize: huge", err: `m.yaml:2:7: "huge" is not one of small, large`},
		{name: "value outside a closed type", doc: "name: a\nshades: [red]", err: `m.yaml:2:10: "red" is not one of light, dark`},
		{name: "nested error", doc: "name: a\nnext: {size: small}", err: `m.yaml:2:7: missing "name"`},
		{
			name: "quoted shift operator",
			doc:  "name: a\nshades: dark\nlabels: {\"<<\": shl}",
			want: &sample{
				Name:   "a",
				Shades: []shade{"dark"},
				Labels: map[string]string{"<<": "shl"},
			},
		},
		{name: "wrong type", doc: "name: a\ncounts: {x: many}", err: "expected a number"},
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
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !reflect.DeepEqual(got, *c.want) {
					t.Fatalf("got %+v, want %+v", got, *c.want)
				}
			} else if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("got error %v, want %q", err, c.err)
			}
		})
	}
}
