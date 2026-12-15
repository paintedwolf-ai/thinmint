package main

import "testing"

func TestShapeChecksOnDistinctInputs(t *testing.T) {
	files := map[string]string{
		"lib.py": "def parse(x):\n return x\n",
		"test_parse.py": `from lib import parse

def test_distinct():
    assert parse("a") is not None
    assert parse("b") is not None

def test_same():
    assert parse("a") is not None
    assert parse("a") is not None

def test_content():
    x=parse("a")
    assert x is not None
    assert x.id == "a"
    assert parse("b") is not None

def test_other():
    assert parse("a") is not None
    assert separate("b") is not None
`,
		"parse.go":      "package parse\nfunc parse(x int) error { return nil }",
		"parse_test.go": "package parse\nfunc TestFailure(t *testing.T){if parse(1)==nil{t.Fatal()}; if parse(2)==nil{t.Fatal()}}",
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T700")
	if len(r.Groups) != 1 || r.Groups[0].Test != "test_distinct" || len(r.Groups[0].Findings) != 2 {
		t.Fatalf("groups %+v", r.Groups)
	}
	for _, f := range r.Groups[0].Findings {
		if f.Witness == nil || f.Witness.Type != "observation_trace" || len(f.Related) == 0 {
			t.Fatalf("evidence %+v", f)
		}
	}
}

func TestProjectedTypesAndContent(t *testing.T) {
	files := map[string]string{}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["test.test."+ext] = `test("types",()=>{const p=read();expect(typeof p).toBe("object");expect(typeof p.name).toBe("string")})
 test("content",()=>{const p=read();expect(typeof p).toBe("object");expect(typeof p.name).toBe("string");expect(p.name).toEqual("Lee")})
 test("separate",()=>{expect(typeof read()).toBe("object");expect(typeof read().name).toBe("string")})`
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T701")
	if len(r.Groups) != 3 {
		t.Fatalf("groups %+v", r.Groups)
	}
	for _, g := range r.Groups {
		if g.Test != "types" || len(g.Findings) != 1 || len(g.Findings[0].Related) < 2 {
			t.Fatalf("unexpected %+v", g)
		}
	}
}
