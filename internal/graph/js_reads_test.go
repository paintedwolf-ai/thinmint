package graph

import (
	"slices"
	"testing"
)

func TestFileBackedText(t *testing.T) {
	const prefix = `import {readFileSync} from "node:fs";
import {dirname, join as combine} from "node:path";
import {fileURLToPath} from "node:url";
const here=dirname(fileURLToPath(import.meta.url))
const root=combine(here,"..")
it("search",()=>{
`
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`const text=readFileSync(combine(here,"../a.txt"),"utf8");`, []string{"ui/a.txt"}},
		{`const input=readFileSync(combine(root,"a.txt"),"utf8"); const fields=/section=(.*)/.exec(input); const text=fields![1]!;`, []string{"ui/a.txt"}},
		{`const contents=["a.txt","b.txt"].map((name)=>readFileSync(combine(root,name),"utf8")).join(" "); const text=contents.slice(start, end);`, []string{"ui/a.txt", "ui/b.txt"}},
		{`const text=JSON.parse(readFileSync(combine(root,"a.txt"),"utf8"));`, nil},
		{`const text=["a.txt","unknown.txt"].map(name=>readFileSync(combine(root,name),"utf8")).join("");`, nil},
		{`const text=readFileSync(combine(root,unknown),"utf8");`, nil},
		{`const root=dynamic();const text=readFileSync(combine(root,"a.txt"),"utf8");`, nil},
	} {
		files := map[string]string{"ui/spec/all.test.ts": prefix + tc.body + `expect(text).toContain("field")})`, "ui/a.txt": "", "ui/b.txt": ""}
		r := tests(t, files)[0]
		v := r.Checks[0].Operands[0]
		var got []string
		for _, read := range v.Reads {
			if read.At.Path != r.Path || read.At.Line != 7 || !slices.Contains(r.Dependencies, read.Source) {
				t.Fatalf("read %+v in %+v", read, r)
			}
			got = append(got, read.Source)
		}
		if !slices.Equal(got, tc.want) || (v.Tracked != "") != (len(tc.want) > 0) {
			t.Errorf("%s: got %v, want %v, %+v", tc.body, got, tc.want, v)
		}
	}
}
