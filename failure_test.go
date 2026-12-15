package main

import (
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
)

func failurePairs() []rulePair {
	return []rulePair{
		{"T687", "reject.test.js", "", `it("reject",()=>{expect(()=>read(0)).toThrow()})`, `it("reject",()=>{expect(()=>read(0)).toThrow(RangeError)})`},
		{"T688", "test_presence.py", "", "def test_value():\n    assert lookup(1) is not None\n", "def test_value():\n    v=lookup(1)\n    assert v is not None\n    assert v.key==1\n"},
	}
}

func TestOutcomeReplay(t *testing.T) {
	files := map[string]string{
		"registry.go": `package p
 type Record struct{ID int}
 func lookup(id int)(*Record,error){return nil,nil}
 func validate(id int) error{return nil}`,
		"registry_test.go": `package p
 func TestCheckOnly(t *testing.T){if validate(1)==nil{t.Fatal()}}
 func TestFailed(t *testing.T){_,problem:=lookup(1);if problem==nil{t.Fatal()}}
 func TestPointer(t *testing.T){record,_:=lookup(2);if record==nil{t.Fatal()}}
 func TestUnresolved(t *testing.T){_,status:=external(); if status==nil{t.Fatal()}}
 func TestChecked(t *testing.T){_,status:=external(); if status==nil{t.Fatal()};if !errors.Is(status,missing){t.Fatal()}}
 func TestContrast(t *testing.T){if validate(1)!=nil{t.Fatal()};if validate(0)==nil{t.Fatal()}}
 func TestSetup(t *testing.T){first:=validate(0);if first!=nil{t.Fatal()};_,status:=external(); if status==nil{t.Fatal()}}
 func TestAssert(t *testing.T){require.Error(t,external())}
 func TestPanic(t *testing.T){require.Panics(t,func(){read()})}
 func TestCause(t *testing.T){_,problem:=lookup(1);if problem==nil{t.Fatal()};if !errors.Is(problem,ErrMissing){t.Fatal()}}
 func TestText(t *testing.T){_,problem:=lookup(1);if problem==nil{t.Fatal()};if !strings.Contains(problem.Error(),"missing"){t.Fatal()}}
 func TestData(t *testing.T){record,_:=lookup(2);if record==nil{t.Fatal()};if record.ID!=2{t.Fatal()}}`,
		"test_lookup.py": `def test_broad():
    with pytest.raises(Exception):
        read(1)
def test_typed():
    with pytest.raises(IndexError):
        read(1)
def test_pattern():
    with pytest.raises(Exception, match='x'):
        read(1)
def test_only():
    assert lookup(2) is not None
def test_id():
    result=lookup(2)
    assert result is not None
    assert result.id==2
`,
		"lib.rs": `#[test] fn rejected(){assert!(read(1).is_err());}
 #[test] fn many(){assert!(read(1).is_err()); assert!(!read(2).is_ok());}
 #[test] fn typed(){assert_eq!(read(1),Err(Code::Missing));}
 #[test] fn found(){assert!(lookup(1).is_some());}
 #[test] fn matched(){assert_eq!(lookup(1),Some(1));}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["lookup.test."+ext] = `it("generic",()=>{expect(()=>parse(1)).toThrow()})
 it("caught",()=>{let why; try {read(7)} catch(problem){why=problem} assert(why,"expected rejection")})
 it("narrow",()=>{let why; try {read(7)} catch(problem){why=problem} assert(why instanceof RangeError)})
 it("shadow",()=>{let why; try {read(7)} catch(why){why=why} assert(why)})
 it("multi",()=>{let why; try {setup();read(7)} catch(problem){why=problem} assert(why)})
 it("specific",()=>{expect(()=>parse(1)).toThrow(TypeError)})
 it("defined",()=>{expect(read(2)).toBeDefined()})
 it("exact",()=>{const x=read(2);expect(x).toBeDefined();expect(x.id).toBe(2)})
 it("negated",()=>{expect(()=>parse(1)).not.toThrow()})`
	}
	p, err := compile(contractAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	scanRevisions(t, files, files)
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T687", "T688"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{
		"TestCheckOnly": "error", "TestUnresolved": "non-nil slot", "TestSetup": "non-nil slot", "TestFailed": "error", "TestPointer": "pointer", "TestAssert": "error", "TestPanic": "panic",
		"test_broad": "exception", "test_only": "object", "rejected": "error variant", "many": "error variant", "found": "option",
		"generic": "exception", "caught": "exception", "defined": "defined value",
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			want := expected[g.Test]
			if want == "" || f.Witness == nil || f.Witness.Type != want || f.Witness.Value == "" {
				t.Errorf("%s unexpected outcome %+v", g.Test, f.Witness)
			}
			seen[g.Test]++
		}
	}
	for name := range expected {
		n := 1
		if name == "defined" || name == "generic" || name == "caught" {
			n = 3
		}
		if name == "many" {
			n = 2
		}
		if seen[name] != n {
			t.Errorf("%s want %d, got %d", name, n, seen[name])
		}
	}
}
