package graph

import (
	"fmt"
	"slices"
	"testing"
)

func tests(t *testing.T, files map[string]string) []*Test {
	t.Helper()
	var i Index
	tracked := map[string]bool{}
	for path, data := range files {
		tracked[path] = true
		if err := i.Add(path, []byte(data)); err != nil {
			t.Fatal(path, err)
		}
	}
	var tests []*Test
	i.Tests(tracked, func(x *Test) { tests = append(tests, x) })
	return tests
}
func one(t *testing.T, file, code string) *Test {
	t.Helper()
	ts := tests(t, map[string]string{file: code})
	if len(ts) != 1 {
		t.Fatalf("%s: %d tests", file, len(ts))
	}
	return ts[0]
}
func depends(v, source *Value) bool {
	if v == source {
		return true
	}
	for _, d := range v.Deps {
		if depends(d, source) {
			return true
		}
	}
	return false
}

func TestIteration(t *testing.T) {
	cases := map[string][2]string{
		"a_test.go": {`package p
func TestSearch(t *testing.T){results:=search("q"); %s for _, item:=range results{if !strings.Contains(item,"q"){t.Fatal(item)}}}`, `if len(results)==0{t.Fatal()};`},
		"test_a.py": {"def test_search():\n    results=search('q')\n    %s\n    for item in results:\n        assert 'q' in item\n", "assert results"},
		"lib.rs":    {`#[test] fn query(){let results=search("q"); %s for item in results { assert!(item.contains("q")); }}`, `assert!(!results.is_empty());`},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["a.test."+ext] = [2]string{`test("query",()=>{const results=search("q"); %s for(const item of results){expect(item).toContain("q");}})`, `expect(results.length).toBeGreaterThan(0);`}
	}
	for path, c := range cases {
		t.Run(path, func(t *testing.T) {
			for i, guard := range []string{"", c[1]} {
				r := one(t, path, fmt.Sprintf(c[0], guard))
				if len(r.Loops) != 1 || len(r.Loops[0].Checks) != 1 || len(r.Checks) != i+1 {
					t.Fatalf("graph %#v", r)
				}
				l := r.Loops[0]
				if !depends(l.Checks[0].Operands[0], l.Element) {
					t.Fatalf("loop binding %#v -> %#v", l.Element, l.Checks[0].Operands[0])
				}
				var unchecked bool
				for _, p := range r.Paths {
					if p.Successful && len(p.Checks) == 0 && len(p.Visits) > 0 && p.Visits[0].Iterations == 0 {
						unchecked = true
					}
				}
				if unchecked != (i == 0) {
					t.Fatalf("bypass=%t for guard=%q, reasons %v", unchecked, guard, r.Reasons)
				}
			}
		})
	}
}

func TestRows(t *testing.T) {
	for path, src := range map[string]string{
		"test_a.py": "@pytest.mark.parametrize('a,b', [(1,2),(3,4)])\ndef test_data(a,b):\n    assert a == 2\n",
		"a.test.ts": `test.each([[1,2],[3,4]])("check",(a,b)=>{expect(a).toBe(2)})`,
	} {
		ts := tests(t, map[string]string{path: src})
		if len(ts) != 2 {
			t.Fatalf("%s: %d rows", path, len(ts))
		}
		for _, r := range ts {
			if len(r.Parameters) != 2 || r.Parameters[0] != r.Checks[0].Operands[0] {
				t.Fatal(r)
			}
		}
	}
}

func TestBoundaries(t *testing.T) {
	for _, c := range []struct {
		body            string
		exit, swallowed bool
	}{
		{"    if skip:\n        return\n    assert test()", true, false},
		{"    if False:\n        return\n    assert test()", false, false},
		{"    try:\n        assert False\n    except AssertionError:\n        pass", false, true},
		{"    try:\n        assert False\n    except AssertionError:\n        raise", false, false},
		{"    try:\n        return\n    finally:\n        assert True", false, false},
	} {
		r := one(t, "test_a.py", "def test_case():\n"+c.body+"\n")
		var early, swallowed bool
		for _, p := range r.Paths {
			if p.Successful {
				if p.EarlyReturn && len(p.Checks) == 0 {
					early = true
				}
				if p.CaughtFailure {
					swallowed = true
				}
			}
		}
		if early != c.exit || swallowed != c.swallowed {
			t.Fatalf("%+v: early %t, swallowed %t", c, early, swallowed)
		}
	}
}

func TestHelpers(t *testing.T) {
	files := map[string]string{
		"test_a.py": "from lib import wrap\ndef test_result():\n    x=wrap(3)\n    assert x == 4\n",
		"lib.py":    "def plus(x):\n    return x+1\ndef wrap(x):\n    return plus(x)\n"}
	r := tests(t, files)[0]
	if !slices.Contains(r.Dependencies, "lib.py") || len(r.Operations) != 2 || !depends(r.Checks[0].Operands[0], r.Operations[1].Results[0]) || !r.Operations[1].Pure {
		t.Fatalf("graph %+v", r)
	}
}

func TestValueIdentity(t *testing.T) {
	src := `test("ids",()=>{ let first=run(); const copy=first; expect(copy).toBe(first); const other=run();expect(other).toBe(copy); first=42;expect(first).toBe(copy)})`
	r := one(t, "a.test.js", src)
	if len(r.Checks) != 3 {
		t.Fatal(r)
	}
	for i, c := range r.Checks {
		if (c.Operands[0] == c.Operands[1]) != (i == 0) {
			t.Fatal(c)
		}
	}
	if r.Operations[0].Start == r.Operations[1].Start || r.Operations[0].Results[0].Killed {
		t.Fatal(r.Operations)
	}
}

func TestEffectsAndMock(t *testing.T) {
	files := map[string]string{
		"test_it.py": "from lib import mutate\ndef test_it():\n    mutate(obj)\n    mock.return_value = 'yes'\n    assert mock() == 'yes'\n",
		"lib.py":     "def mutate(obj):\n    obj.active = True\n    return True\n"}
	r := tests(t, files)[0]
	if len(r.Operations) != 3 || len(r.Operations[0].Effects) != 1 {
		t.Fatalf("operations %+v", r)
	}
	op := r.Operations[0]
	effect := op.Effects[0]
	if effect.Escapes || effect.Subject != op.Arguments[0] {
		t.Fatal(effect)
	}
	setup := r.Operations[1]
	if !setup.MockSetup || !depends(r.Checks[0].Operands[0], setup.Arguments[0]) {
		t.Fatal(setup)
	}
}
func TestProjection(t *testing.T) {
	r := one(t, "a_test.go", `package p
func TestA(t *testing.T){msg:="yes";if string([]byte(msg))!=msg{t.Fatal()}}`)
	if !r.Checks[0].Operands[0].Reversible {
		t.Fatal(r.Checks[0].Operands)
	}
	r = one(t, "a.test.ts", `it("test",()=>{const config={mode:"test"};expect(config.mode).toBe("test")})`)
	v := r.Checks[0].Operands[0]
	if v.Kind != "member" || len(v.Deps) != 2 || v.Deps[1].Raw != `"test"` {
		t.Fatal(v)
	}
}
