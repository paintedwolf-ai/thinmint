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

func TestRuntimeTypeEvidence(t *testing.T) {
	check := func(name, path string, files map[string]string, want graph.TypeDomain, accepted bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			a, test, op := testedOperation(t, files, path, "read")
			if len(test.Checks) == 0 || test.Checks[0].Kind != "type" || test.Checks[0].Accepts != want {
				t.Fatalf("expected a type check with domain %v, got %+v", want, test.Checks)
			}
			if proof, ok := replayAlternativeForSubject(a, test, op.Results[0]); ok != accepted {
				t.Fatalf("replayed %v, want %v, proof %+v", ok, accepted, proof)
			}
		})
	}
	for _, message := range []string{"", ", 'text expected'", ", msg='text expected'"} {
		check("message"+message, "test_shop.py", map[string]string{
			"shop.py": "def read(): return 'ok'\n",
			"test_shop.py": "from shop import read\nfrom unittest import TestCase\n" +
				"class T(TestCase):\n    def test_kind(self): self.assertIsInstance(read(), str" + message + ")\n",
		}, graph.TextDomain, true)
	}
	const custom = "class Only(type):\n    def __instancecheck__(self, x): return x == [1]\n"
	for _, tc := range []struct{ setup, operand string }{
		{"", "list"},
		{custom + "class List(metaclass=Only): pass\n", "List"},
		{custom + "class list(metaclass=Only): pass\n", "list"},
		{"from external import List\n", "List"},
		{"from external import Rows as list\n", "list"},
	} {
		domain := graph.UnknownDomain
		if tc.setup == "" {
			domain = graph.ListDomain
		}
		check(tc.setup+tc.operand, "test_shop.py", map[string]string{
			"shop.py":      "def read(): return [1]\n",
			"test_shop.py": "from shop import read\n" + tc.setup + "def test_item(): assert isinstance(read(), " + tc.operand + ")\n",
		}, domain, tc.setup == "")
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "shop.test." + ext
		for _, tc := range []struct {
			setup, operand, result, extra string
			domain                        graph.TypeDomain
		}{
			{"", "Array", "[1]", "", graph.ListDomain},
			{"class Array {static [Symbol.hasInstance](v){return v.length===1}}", "Array", "[1]", "", graph.UnknownDomain},
			{"class Number {static [Symbol.hasInstance](v){return v===1}}", "Number", "1", "", graph.UnknownDomain},
			{"", "Map", "new Map()", "expect(typeof r.size).toBe('number')", graph.UnknownDomain},
		} {
			check(ext+tc.setup+tc.operand, path, map[string]string{
				"shop." + ext: "export function read(){return " + tc.result + "}",
				path: "import {test,expect} from 'vitest'; import {read} from './shop'; " + tc.setup +
					" test('kind',()=>{const r=read(); expect(r).toBeInstanceOf(" + tc.operand + ");" + tc.extra + "})",
			}, tc.domain, tc.domain != graph.UnknownDomain)
		}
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
