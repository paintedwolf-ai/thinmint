package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func TestDistinctObservationAlternative(t *testing.T) {
	for _, tc := range []struct {
		result, check string
		distinct      bool
	}{
		{"'ok'", "len(v) == 2", true},
		{"'aa'", "len(v) == 2", true},
		{"''", "len(v) == 0", false},
		{"''", "isinstance(v, str)", true},
		{"[]", "len(v) == 0", false},
		{"[]", "isinstance(v, list)", true},
		{"[1,2]", "len(v) == 2", true},
		{"['', '']", "len(v) == 2", true},
		{"0", "isinstance(v, int)", true},
		{"False", "isinstance(v, bool)", true},
	} {
		t.Run(tc.result+" "+tc.check, func(t *testing.T) {
			idx := index.New(nil, nil)
			for file, source := range map[string]string{
				"prod.py":      "def load():\n    return " + tc.result + "\n",
				"test_read.py": "from prod import load\ndef test_read():\n    v = load()\n    assert " + tc.check + "\n",
			} {
				if err := idx.Add(file, []byte(source)); err != nil {
					t.Fatal(err)
				}
			}
			tests, readErr := idx.Open().Tests("test_read.py", graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatal("need one test checking the return")
			}
			test := tests[0]
			a := newArena()
			a.fileTests = tests
			a.wrap(test)
			for _, op := range test.Operations {
				if op.Name != "load" || len(op.Results) != 1 {
					continue
				}
				original, known := literalValue(op.Returned)
				if !known {
					t.Fatal("load returned no modeled literal")
				}
				proof, ok := replayAlternativeForSubject(a, test, op.Results[0])
				got := proof.first
				if ok != tc.distinct {
					t.Fatalf("alternative %+v, confirmed %t, want %t", got, ok, tc.distinct)
				}
				if proof.second.Kind != "" && answersEqual(got, original) {
					got = proof.second
				}
				if ok && (got.Kind != original.Kind || answersEqual(got, original)) {
					t.Fatalf("expected different contents of the same kind, got %+v for %+v", got, original)
				}
				return
			}
			t.Fatal("no call to load")
		})
	}
}

func TestSequenceAlternativesRespectDeclaredElements(t *testing.T) {
	for _, syntax := range []string{"ts", "tsx"} {
		for _, tc := range []struct{ declaration, result, items, fill string }{
			{"", "string[]", "'a', 'b'", `["", ""]`},
			{"", "Array<string>", "'a', 'b'", `["", ""]`},
			{"", "ReadonlyArray<string>", "'a', 'b'", `["", ""]`},
			{"", "Array<number>", "2, 3", `[0, 0]`},
			{"", "boolean[]", "true, true", `[false, false]`},
			{"", "Array<'a'>", "'a', 'a'", ""},
			{"", "'a'[]", "'a', 'a'", ""},
			{"", "[string, string]", "'a', 'b'", ""},
			{"type Array<T> = ['a', 'a'];", "Array<string>", "'a', 'a'", ""},
			{"type Tag = 'a';", "Array<Tag>", "'a', 'a'", ""},
		} {
			t.Run(syntax+"/"+tc.declaration+tc.result, func(t *testing.T) {
				idx := index.New(nil, nil)
				testFile := "read.test." + syntax
				if err := idx.Add("prod.ts", []byte(tc.declaration+" export function load(): "+tc.result+" {return ["+tc.items+"]; }")); err != nil {
					t.Fatal(err)
				}
				if err := idx.Add(testFile, []byte(`import { load } from "./prod";
test("read", () => { expect(load()).toHaveLength(2); });`)); err != nil {
					t.Fatal(err)
				}
				tests, readErr := idx.Open().Tests(testFile, graph.FileLimit)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if len(tests) != 1 || len(tests[0].Checks) != 1 {
					t.Fatal("need one test checking the return")
				}
				test := tests[0]
				a := newArena()
				a.fileTests = tests
				a.wrap(test)
				for _, op := range test.Operations {
					if op.Name != "load" || len(op.Results) != 1 {
						continue
					}
					proof, ok := replayAlternativeForSubject(a, test, op.Results[0])
					if ok != (tc.fill != "") || ok && (proof.first.Kind != "collection" || proof.first.Raw != tc.fill) {
						t.Fatalf("declared %v returned %v: got %+v, confirmed %t, want %q", op.ResultTypes, op.Returned, proof, ok, tc.fill)
					}
					return
				}
				t.Fatal("no call to load")
			})
		}
	}
}
