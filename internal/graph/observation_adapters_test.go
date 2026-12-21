package graph

import "testing"

func TestTypeProjectionOperands(t *testing.T) {
	for _, tc := range []struct{ file, code, target string }{
		{"a_test.go", `package a
import "github.com/stretchr/testify/require"
func TestCase(t *testing.T){if _,ok:=load().(*Item);!ok{t.Fatal()};if _,ok:=load().(*Item);ok{t.Fatal()}; require.IsType(t, (*Item)(nil),load(),"message")}`, "*Item"},
		{"test_a.py", "def test_case():\n assert isinstance(load(),Item)\n assert type(load()) is not Item\n self.assertIsInstance(load(),Item,'message')", "Item"},
		{"lib.rs", `#[test] fn check(){assert!(<dyn std::any::Any>::is::<Item>(load())); assert_ne!(std::any::TypeId::of::<Item>(),std::any::Any::type_id(load())); assert_eq!(std::any::Any::type_id(load()),std::any::TypeId::of::<Item>());}`, "Item"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			test := one(t, tc.file, tc.code)
			if len(test.Checks) != 3 {
				t.Fatalf("%d checks %v", len(test.Checks), test.Reasons)
			}
			for i, c := range test.Checks {
				if c.Kind != "type" || (c.Variant == "negated") != (i == 1) || len(c.Operands) != 2 || c.Operands[0].Name != "load" || i < 2 && c.Operands[1].Raw != tc.target {
					t.Fatalf("check %d %#v", i, c)
				}
			}
		})
	}
}

func TestWebObservationPolarity(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		test := one(t, "a.test."+ext, `test("inspect",()=>{
			const x=load();
			expect(x).toBeInstanceOf(Item);
			expect(typeof x).not.toBe("number");
			assert(x instanceof Item);
			expect(x).not.toBe(null);
			expect(x).not.toBeUndefined();
			expect(x).not.toHaveLength(2);
			expect(x).not.toContain(2);
			expect(x).toBe([2]);
			expect(x).toEqual([2]);
		})`)
		want := [][2]string{{"type", ""}, {"type", "negated"}, {"type", ""}, {"present", ""}, {"present", "defined"}, {"not_length", ""}, {"excludes", ""}, {"equal", "reference"}, {"equal", ""}}
		if len(test.Checks) != len(want) {
			t.Fatalf("%s %d checks %v", ext, len(test.Checks), test.Reasons)
		}
		for i, c := range test.Checks {
			if c.Kind != want[i][0] || c.Variant != want[i][1] || len(c.Operands) == 0 || c.Operands[0].Name != "load" || c.Operands[0] != test.Checks[0].Operands[0] {
				t.Fatalf("%s check %d %#v", ext, i, c)
			}
		}
	}
}

func TestTypeBindingBoundaries(t *testing.T) {
	for file, code := range map[string]string{
		"test_a.py": "from custom import type\ndef test_case(isinstance):\n assert isinstance(load(),Item)\n assert type(load()) is Item",
		"lib.rs":    `#[test] fn check(){assert!(load().is::<Item>());assert_eq!(custom::type_id(load()),std::any::TypeId::of::<Item>());}`,
		"a_test.go": `package a
func TestCase(t *testing.T){ if _,ok:=load().(*Item); !other{t.Fatal()}; custom.IsType(t,Item{},load()) }`,
	} {
		for _, c := range one(t, file, code).Checks {
			if c.Kind == "type" {
				t.Fatalf("%s misidentified %v", file, c)
			}
		}
	}
}

func TestComparisonSubjects(t *testing.T) {
	py := one(t, "test_a.py", "def test_items():\n items=load()\n assert None is not items\n assert not (2 not in items)\n assert 2 not in items")
	for i, want := range []string{"present", "contains", "excludes"} {
		if i >= len(py.Checks) || py.Checks[i].Kind != want || py.Checks[i].Operands[0].Name != "load" {
			t.Fatalf("missing %s on collection", want)
		}
	}
	rs := one(t, "lib.rs", `#[test] fn lengths(){let xs: Vec<i32> = load(); assert_eq!(xs.len(), 2); assert!(!load().is_none()); assert!(!load().is_some());}`)
	if len(rs.Checks) != 3 || rs.Checks[1].Variant != "Some" || rs.Checks[2].Variant != "None" {
		t.Fatalf("variant polarity %v", rs.Checks)
	}
	if subject := SizeOf(rs.Checks[0].Operands[0]); subject == nil || subject.Name != "load" {
		t.Fatalf("lost receiver %v", subject)
	}
}

func TestVariadicHelperLiteralRegisters(t *testing.T) {
	test := one(t, "a_test.go", `package a
import "testing"
func verify(tb testing.TB,err error,info ...any){tb.Helper();if err==nil{return};msg:=format(info...);tb.Fatalf("%s",msg)}
func TestCase(t *testing.T){verify(t,load()); verify(t,load(),"message",42)}`)
	if len(test.Checks) != 2 {
		t.Fatalf("checks %d %v", len(test.Checks), test.Reasons)
	}
	for _, c := range test.Checks {
		if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0].Name != "load" || c.Operands[1].Kind != "null" {
			t.Fatalf("lost nil comparison %#v", c)
		}
	}
}

func TestDeepComparisonImportAndPolarity(t *testing.T) {
	g := one(t, "x_test.go", `package x
import cmp "reflect"
func TestX(t *testing.T){if !cmp.DeepEqual(load(),[]int{1}){t.Fatal()}; if cmp.DeepEqual(load(),[]int{}){t.Fatal()}; if !custom.DeepEqual(load(),[]int{}){t.Fatal()}}`)
	if len(g.Checks) != 3 || g.Checks[0].Kind != "equal" || g.Checks[1].Kind != "not_equal" || g.Checks[2].Kind == "equal" || g.Checks[0].Operands[0].Name != "load" {
		t.Fatalf("comparisons %+v", g.Checks)
	}
}
