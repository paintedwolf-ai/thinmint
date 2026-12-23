package graph

import (
	"fmt"
	"slices"
	"sync"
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
					if p.IsSuccessful() && len(p.Checks) == 0 && len(p.Visits) > 0 && p.Visits[0].Iterations == 0 {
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
		"test_a.py": "import pytest\n@pytest.mark.parametrize('a,b', [(1,2),(3,4)])\ndef test_data(a,b):\n    assert a == 2\n",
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
			if p.IsSuccessful() {
				if p.HasExit("return") && len(p.Checks) == 0 {
					early = true
				}
				if p.HasCaughtFailure() {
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
	r := one(t, "a.test.ts", `it("test",()=>{const config={mode:"test"};expect(config.mode).toBe("test")})`)
	v := r.Checks[0].Operands[0]
	if v.Kind != "member" || len(v.Deps) != 2 || v.Deps[1].Raw != `"test"` {
		t.Fatal(v)
	}
}

func TestTableRecordSlots(t *testing.T) {
	ts := tests(t, map[string]string{"a_test.go": `package p
func TestTable(t *testing.T){
 cases := []struct {name string; arg int; other int}{{name:"one",arg:1,other:2},{name:"two",arg:2,other:3}}
 for _,tc:=range cases{t.Run(tc.name,func(t *testing.T){if tc.arg==1{t.Fatal()}})}
}`})
	for _, r := range ts {
		if r.Name == "TestTable" {
			continue
		}
		if len(r.Parameters) != 3 || !r.Parameters[1].Used || r.Parameters[2].Used {
			t.Fatalf("%+v", r)
		}
	}
	if len(ts) != 3 {
		t.Fatal(len(ts))
	}
}

func TestParallelSnapshots(t *testing.T) {
	i := new(Index)
	var wg sync.WaitGroup
	for n := range 24 {
		path := fmt.Sprintf("lib%d/test_a.py", n)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := i.Add(path, []byte("def test_case():\n    assert run() == 4\n")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			count := 0
			i.Tests(nil, func(r *Test) { count++; r.Values[0].Raw = "mutation" })
			if count != 24 {
				t.Errorf("visited %d", count)
			}
		}()
	}
	wg.Wait()
}

// A path through an unknown call holds if the call returns. A construct
// unknown leaves no successful path.
func TestUncertainScopes(t *testing.T) {
	for path, source := range map[string]string{
		"test_a.py": "def test_a():\n    run()\n    assert 1 == 1\n",
		"lib.rs":    `#[test] fn test_a(){match run(){Ok(v) if v > 0 => {} _ => {}}}`,
		"a.test.js": `it('case',()=>{const expect = () => 1; expect(3).toBe(3)})`,
	} {
		r := one(t, path, source)
		if !r.Incomplete() || len(r.Reasons) == 0 {
			t.Fatal(r)
		}
		call := r.Widest() == CallExtent
		for _, p := range r.Paths {
			if p.IsSuccessful() != call || call && (len(p.Assumptions) != 1 || p.Assumptions[0].Name != "run") {
				t.Fatalf("%s: successful %v, assumptions %v", path, p.IsSuccessful(), p.Assumptions)
			}
		}
	}
}

func TestTruncatedSource(t *testing.T) {
	for path, source := range map[string]string{
		"test_a.py": "from lib import wrap\ndef test_a():\n    assert wrap(1) == 1\n",
		"lib.rs":    `#[test] fn test_a(){assert_eq!(f("x"),"x");}`,
		"a.test.js": `it('case',()=>{expect(3).toBe(3)})`,
		"a_test.go": `package p
func TestA(t *testing.T){ if x() != 4 { t.Fatal() } }`,
	} {
		for end := range len(source) {
			var i Index
			_ = i.Add(path, []byte(source[:end]))
			i.Tests(nil, func(r *Test) {
				if r.Path != path {
					t.Fatal(r)
				}
			})
		}
	}
}

func TestBranchProvenance(t *testing.T) {
	r := one(t, "test_a.py", `def verify(input):
    assert input == 1
def test_control():
    x = produce()
    allowed = accept(x)
    mock.return_value = 1
    if allowed:
        verify(x)
        mock.return_value = 2
    assert mock() == 1
`)
	if len(r.Checks) != 2 || len(r.Checks[0].Controls) != 1 || !depends(r.Checks[0].Controls[0], r.Checks[0].Operands[0]) {
		t.Fatalf("control edges on helper call %+v", r)
	}
	c := r.Checks[1]
	if len(c.Controls) != 0 || !c.Operands[0].Origin.Unknown {
		t.Fatalf("conditional setup leaked to join %+v", c)
	}
}

func TestBlockScope(t *testing.T) {
	for _, c := range []struct {
		declaration string
		join        bool
	}{{"let ", false}, {"", true}} {
		r := one(t, "a.test.ts", fmt.Sprintf(`it("branch",()=>{
			let result=run()
			if(flag){ %sresult=other(); expect(result).toBe(1) }
			expect(result).toBe(2)
		})`, c.declaration))
		before := r.Operations[0].Results[0]
		inside := r.Checks[0].Operands[0]
		after := r.Checks[1].Operands[0]
		if inside == before || depends(after, inside) != c.join || !depends(after, before) {
			t.Fatalf("branch %q: before=%v, inside=%v, after=%v", c.declaration, before, inside, after)
		}
	}
}

func TestEscapedStorage(t *testing.T) {
	for _, allocation := range []string{"obj:=Thing{Status:&zero}; *clone(obj).Status=1", "write(&zero)", "pointer:=&zero; zero=0; *pointer=1"} {
		r := one(t, "a_test.go", fmt.Sprintf(`package p
func TestA(t *testing.T){
 zero:=0; copy:=zero
 %s
 if zero!=0 { t.Fatal() }
 if copy!=0 { t.Fatal() }
}`, allocation))
		if len(r.Checks) != 2 {
			t.Fatalf("checks: %+v", r)
		}
		load, copy := r.Checks[0].Operands[0], r.Checks[1].Operands[0]
		if !load.Unknown || copy.Unknown || copy.Kind != "number" || load == copy {
			t.Fatalf("%s: load=%+v copy=%+v", allocation, load, copy)
		}
	}
}

func TestPartialPathsCannotResolveTrackedReads(t *testing.T) {
	leaf := &Value{Kind: "text", Raw: "'notes.md'"}
	parent := &Value{Kind: "path", Name: "__dirname"}
	for _, v := range []*Value{
		{Kind: "path", Name: "join", Args: []*Value{parent}},
		{Kind: "path", Name: "resolve"},
		{Kind: "path", Name: "parent"},
		{Kind: "path", Name: "join", Args: []*Value{parent, leaf}, Unknown: true},
	} {
		read := &Value{Kind: "call", Name: ".read_text", Args: []*Value{v}}
		if name, _ := trackedRead(read, map[string]bool{"notes.md": true}); name != "" {
			t.Fatal(name)
		}
	}
}

func TestLoopBoundDepthExhaustionStaysOpaque(t *testing.T) {
	// Direct traversal check: a 20-hop dependency chain exceeding the depth-16
	// budget must conservatively report dependence (true), whereas a known
	// independent constant reports false.
	param := &Value{Kind: "id", Raw: "x"}
	cur := param
	for i := 0; i < 20; i++ {
		cur = &Value{Kind: "expression", Name: "+", Args: []*Value{cur, {Kind: "number", Raw: "1"}}}
	}
	deepRet := &Value{Kind: "collection", Args: []*Value{cur}}
	if !valueMayDependOnAny(deepRet, []*Value{param}, 0) {
		t.Fatalf("expected depth-exhausted dependency chain to conservatively return true")
	}
	constRet := &Value{Kind: "collection", Args: []*Value{{Kind: "number", Raw: "1"}, {Kind: "number", Raw: "2"}}}
	if valueMayDependOnAny(constRet, []*Value{param}, 0) {
		t.Fatalf("expected known independent constant collection to return false")
	}

	// End-to-end paired behavioral check: deep_dep chains >16 hops from x and
	// must stay conservatively opaque (EmptyIteration known=false), while
	// fixed_const returns an independent constant [1, 2] (possible=false, known=true).
	ts := tests(t, map[string]string{
		"app.py": `def deep_dep(x):
    v0 = x + 1
    v1 = v0 + 1
    v2 = v1 + 1
    v3 = v2 + 1
    v4 = v3 + 1
    v5 = v4 + 1
    v6 = v5 + 1
    v7 = v6 + 1
    v8 = v7 + 1
    v9 = v8 + 1
    v10 = v9 + 1
    v11 = v10 + 1
    v12 = v11 + 1
    v13 = v12 + 1
    v14 = v13 + 1
    v15 = v14 + 1
    v16 = v15 + 1
    v17 = v16 + 1
    return [v17]

def fixed_const(x):
    return [1, 2]
`,
		"test_app.py": `from app import deep_dep, fixed_const

def test_deep_dep():
    for item in deep_dep(1):
        assert item > 0

def test_fixed_const():
    for item in fixed_const(1):
        assert item > 0
`,
	})
	if len(ts) != 2 {
		t.Fatalf("expected 2 tests, got %d", len(ts))
	}
	byName := map[string]*Test{}
	for _, tc := range ts {
		byName[tc.Name] = tc
	}
	deepLoop := byName["test_deep_dep"].Loops[0]
	if possible, known := EmptyIteration(deepLoop.Guard); known {
		t.Fatalf("deep_dep exceeded depth budget and must remain opaque, got possible=%t known=%t", possible, known)
	}
	fixedLoop := byName["test_fixed_const"].Loops[0]
	if possible, known := EmptyIteration(fixedLoop.Guard); !known || possible {
		t.Fatalf("fixed_const independent constant should prove nonempty (possible=false, known=true), got possible=%t known=%t", possible, known)
	}
}

func hasPathWithEqualCheck(tests []*Test) bool {
	for _, x := range tests {
		for _, p := range x.Paths {
			for _, c := range p.Checks {
				if c.Kind == "equal" {
					return true
				}
			}
		}
	}
	return false
}

func hasEqualCallLiteral(tests []*Test, callName, literal string) bool {
	return hasCheckCallLiteral(tests, "equal", callName, literal)
}

func hasCheckCallLiteral(tests []*Test, checkKind, callName, literal string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind != checkKind || len(c.Operands) < 2 {
				continue
			}
			a, b := c.Operands[0], c.Operands[1]
			if a != nil && b != nil && a.Name == callName && b.Raw == literal {
				return true
			}
		}
	}
	return false
}
