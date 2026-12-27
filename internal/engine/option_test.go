package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A Copy record can be read through either binding. An Option is instead
// examined by matching its constructor.
func TestRustObservationIdentity(t *testing.T) {
	const option = "pub fn load()->Option<i32>{Some(2)}"
	for _, tc := range []struct {
		name, producer, setup, checks string
		want                          []string
	}{
		{"record", "#[derive(Debug,PartialEq,Copy,Clone)] pub struct Order{pub id:i32} pub fn load()->Order{Order{id:2}}", "", "assert_eq!(y.id,2);assert_eq!(x,y);", []string{"projection", "equality"}},
		{"present", option, "", "assert!(matches!(y,Some(_)));assert_eq!(x,y);", []string{"presence", "equality"}},
		{"qualified", option, "", "assert!(matches!(y,std::option::Option::Some(_)));", []string{"presence"}},
		{"named variant", option, "", "assert!(matches!(y,Option::Some(_)));", []string{"presence"}},
		{"absent", "pub fn load()->Option<i32>{None}", "", "assert!(!matches!(y,Some(_)));", []string{"relationship"}},
		{"shadow", "#[derive(Copy,Clone)] pub struct Some(pub i32); pub fn load()->Some{Some(2)}", "use orders::Some;", "assert!(matches!(y,Some(_)));", nil},
		{"guard", option, "", "assert!(matches!(y,Some(_) if y==Some(2)));", nil},
		{"payload", option, "", "assert!(matches!(y,Some(2)));", nil},
		{"custom method", "#[derive(Copy,Clone)] pub struct Order; impl Order{pub fn is_some(&self)->bool {true}} pub fn load()->Order{Order}", "", "assert!(y.is_some());", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := index.New(nil, nil)
			for path, src := range map[string]string{
				"Cargo.toml":     "[package]\nname='orders'\nversion='0.1.0'\nedition='2021'\n",
				"src/lib.rs":     tc.producer,
				"tests/order.rs": tc.setup + "use orders::load; #[test] fn order(){let x=load();let y=x;" + tc.checks + "}",
			} {
				if err := i.Add(path, []byte(src)); err != nil {
					t.Fatal(err)
				}
			}
			lowered, readErr := i.Open().Tests("tests/order.rs", graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			g := lowered[0]
			a := newArena()
			a.wrap(g)
			for _, op := range g.Operations {
				if op.Name != "load" {
					continue
				}
				rows := a.wrap(op).Fields["observations"].([]*node)
				if len(rows) != len(tc.want) {
					t.Fatalf("got %d links, want %v", len(rows), tc.want)
				}
				for k, kind := range tc.want {
					o := rows[k].Data.(*constraintObservation)
					if o.check != g.Checks[k] || o.result != op.Results[0] || o.kind != kind || o.direct != (kind != "projection") || o.independent != truth(kind != "equality") {
						t.Errorf("want %s at link %d, got %+v", kind, k, o)
					}
					if kind == "presence" && (a.fact("establishes", []any{rows[k], "presence"}) != query.True || a.fact("constraint_kind", []any{rows[k], "presence"}) != query.Unknown) {
						t.Error("a constructor establishes presence but needs a value of that variant")
					}
					if kind == "presence" && a.fact("check_operator", []any{a.wrap(o.check), "present"}) != query.True {
						t.Error("presence observation missing operator")
					}
				}
				return
			}
			t.Fatal("no load operation")
		})
	}
}
