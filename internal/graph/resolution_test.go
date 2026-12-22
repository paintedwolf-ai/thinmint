package graph

import (
	"testing"
)

func resolutionTest(t *testing.T, idx *Index, files map[string]string, test string, want bool) {
	t.Helper()
	for p, source := range files {
		if err := idx.Add(p, []byte(source)); err != nil {
			t.Fatal(err)
		}
	}
	tests := idx.Lowerer(nil)(test)
	if len(tests) != 1 || len(tests[0].Checks) != 1 || len(tests[0].Operations) == 0 {
		t.Fatalf("bad fixture %+v", tests)
	}
	op := tests[0].Operations[0]
	if (op.Target != "") != want || want && (len(op.Results) != 1 || op.Unknown || op.Returned == nil || op.Returned.Name != "+") {
		t.Errorf("resolved operation %+v", op)
	}
}

func TestModuleResolution(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			imports, body string
			want          bool
		}{
			{"import * as lib from './calc';", "expect(lib.add(2)).toBe(3)", true},
			{"import plus from './calc';", "expect(plus(2)).toBe(3)", true},
			{"import {add as local} from './calc';", "expect(local(2)).toBe(3)", true},
			{"import * as lib from './calc';", "const lib={};expect(lib.add(2)).toBe(3)", false},
			{"import {hidden} from './calc';", "expect(hidden(2)).toBe(3)", false},
		} {
			path := "a.test." + ext
			t.Run(ext+tc.body, func(t *testing.T) {
				resolutionTest(t, &Index{}, map[string]string{path: tc.imports + "test('math',()=>{" + tc.body + "})", "calc." + ext: "export default function increment(n){return n+1};function hidden(n){return n+1};export {increment as add};"}, path, tc.want)
			})
		}
	}
	resolutionTest(t, &Index{}, map[string]string{"test_a.py": "import calc as ref\ndef test_math():\n    assert ref.add(2)==3", "calc.py": "def add(n):\n    return n+1"}, "test_a.py", true)
	for _, base := range []string{"Base", "Missing", "Base,Other"} {
		resolutionTest(t, &Index{}, map[string]string{"test_a.py": "class Base:\n    def add(obj,n):\n        return n+1\nclass TestChild(" + base + "):\n    def test_math(case):\n        assert case.add(2)==3"}, "test_a.py", base == "Base")
	}
	for _, name := range []string{"super::add", "local", "add"} {
		resolutionTest(t, &Index{}, map[string]string{"lib.rs": "fn add(n:i32)->i32{n+1} mod test {use super::add as local; #[test] fn math(){assert_eq!(" + name + "(2),3);}}"}, "lib.rs", name != "add")
	}
}

func TestFrameworkEffectReceiver(t *testing.T) {
	const start = "package p\nfunc TestX(handle *testing.T){"
	x := one(t, "suite_test.go", start+`handle.Parallel();handle.Setenv("x","y")}`)
	if x.Incomplete() || len(x.Operations) != 2 {
		t.Fatalf("framework calls: %+v", x)
	}
	for _, op := range x.Operations {
		if len(op.Effects) != 1 || !op.Effects[0].Escapes || op.Unknown {
			t.Fatalf("untracked effect: %+v", op)
		}
	}
	for _, body := range []string{"other.Parallel()", "handle:=other;handle.Parallel()"} {
		if y := one(t, "suite_test.go", start+body+"}"); !y.Incomplete() {
			t.Errorf("resolved unrelated receiver: %s", body)
		}
	}
}
