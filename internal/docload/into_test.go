package docload

import (
	"reflect"
	"strings"
	"testing"
)

type shade string

func (shade) Values() []string { return []string{"light", "dark"} }

type upper string

func (u *upper) DecodeDoc(n *Node) error {
	s, ok := n.Text()
	if !ok {
		return n.Errorf("expected text for upper")
	}
	*u = upper(strings.ToUpper(s))
	return nil
}

type sample struct {
	Name   string            `doc:"name,required"`
	Size   string            `doc:"size" oneof:"small large"`
	Shades []shade           `doc:"shades"`
	Counts map[string]int    `doc:"counts"`
	Next   *sample           `doc:"next"`
	Raw    *Node             `doc:"raw"`
	Custom upper             `doc:"custom"`
	Labels map[string]string `doc:"labels"`
	Strict bool              `doc:"strict"`
}

func TestInto(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, doc, err string
		want           *sample
		wantRawKey     string
		wantRawVal     string
	}{
		{
			name: "complete",
			doc:  "name: a\nsize: small\nshades: [light, dark]\ncounts: {x: 2}\nnext: {name: b}\nraw: {k: v}\ncustom: hello\nstrict: true",
			want: &sample{
				Name:   "a",
				Size:   "small",
				Shades: []shade{"light", "dark"},
				Counts: map[string]int{"x": 2},
				Next:   &sample{Name: "b"},
				Custom: "HELLO",
				Strict: true,
			},
			wantRawKey: "k",
			wantRawVal: "v",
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
		{name: "custom decoder error", doc: "name: a\ncustom: 123", err: "expected text for upper"},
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
				if c.wantRawKey != "" {
					if got.Raw == nil || !got.Raw.IsObject() {
						t.Fatalf("Raw = %+v, want object node", got.Raw)
					}
					v, ok := got.Raw.Field(c.wantRawKey)
					if !ok || v.Scalar != c.wantRawVal {
						t.Fatalf("Raw[%q] = %+v, want %q", c.wantRawKey, v, c.wantRawVal)
					}
					got.Raw = nil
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
