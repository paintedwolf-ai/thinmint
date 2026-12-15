package graph

import (
	"slices"
	"strings"
	"testing"
)

func TestTextProjectionAcrossHelpers(t *testing.T) {
	cases := map[string]string{
		"test_a.py": `def source(path):
    return Path(path).read_text().strip()
def test_body():
    assert "x" in source("a.txt")
`,
		"a_test.go": `package fixture
func source(path string) string {v,_:=os.ReadFile(path); return strings.TrimSpace(string(v))}
func TestBody(t *testing.T){if !strings.Contains(source("a.txt"),"x"){t.Fatal()}}`,
		"a.rs": `fn source(path: &str) -> String {std::fs::read_to_string(path).unwrap()}
#[test] fn body(){let v=source("a.txt"); assert!(v.contains("x"));}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["a.test."+ext] = `function source(path) {return readFileSync(path,"utf8").trim()}
 it("body",()=>{expect(source("a.txt")).toMatch(/x/)})`
	}
	for path, src := range cases {
		for _, known := range []bool{true, false} {
			file := "a.txt"
			if !known {
				file = "b.txt"
			}
			got := tests(t, map[string]string{path: src, file: ""})
			if len(got) != 1 || len(got[0].Checks) != 1 || len(got[0].Checks[0].Operands) == 0 {
				t.Fatalf("%s missing test/check", path)
			}
			v := got[0].Checks[0].Operands[0]
			if (len(v.Reads) > 0) != known || known && (v.Reads[0].At.Line <= 0 || v.Reads[0].At.Path != path || v.Tracked != file || !slices.Contains(got[0].Dependencies, file)) {
				t.Errorf("%s known=%v %+v", path, known, v)
			}
		}
	}
}

func TestPathAcrossProjectionBoundaries(t *testing.T) {
	const reader = `import {resolve} from "node:path"
 import {fileURLToPath} from "node:url"
 import {readFileSync} from "node:fs"
 export function read(p) {
  const name = p instanceof URL ? fileURLToPath(p) : resolve(p)
  const data = readFileSync(name, "utf8")
  if (ready()) return data
  let edited=data
  for (const patch of patches) edited=edited.slice(0,patch.i)+patch.v+edited.slice(patch.j)
  return edited
 }
 export function section(v){if(begin())return v.slice(1);return v.substring(2)}
 `
	const body = `import {read,section} from "../support/util"
 import {join} from "node:path"
 describe("input",()=>{
 const input=read(join(import.meta.dirname,"a.txt"))
 it("field",()=>{const value=section(input).match(/code=(.*)/)?.[1] ?? "";expect(value).toMatch(/abc/)})
 })
 `
	for _, tc := range []struct {
		util, src string
		want      bool
	}{
		{reader, body, true},
		{strings.Replace(reader, "return data", "return parsed(data)", 1), body, false},
		{strings.Replace(reader, "return edited", "edited=external();return edited", 1), body, false},
		{strings.Replace(reader, "return v.slice(1)", "return parse(v)", 1), body, false},
		{strings.Replace(reader, "resolve(p)", "resolve(other)", 1), body, false},
		{reader, strings.Replace(body, `?? ""`, `?? "abc"`, 1), false},
		{reader, strings.Replace(body, "const value", "const input=fixture();const value", 1), false},
	} {
		const lib = "support/util.ts"
		x := tests(t, map[string]string{"suite/a.test.ts": tc.src, lib: tc.util, "suite/a.txt": "", "support/a.txt": ""})[0]
		v := x.Checks[0].Operands[0]
		if (len(v.Reads) > 0) != tc.want || tc.want && (v.Tracked != "suite/a.txt" || v.Reads[0].At.Path != lib || v.Reads[0].At.Line != 6 || !slices.Contains(x.Dependencies, lib)) {
			t.Errorf("want %v, got %+v with %s %s", tc.want, v, tc.util, tc.src)
		}
	}
}
