package main

import "testing"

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
