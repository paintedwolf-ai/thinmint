package conformance_test

import (
	"runtime"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Each test needs its own values, paths and checks. Doubling the callers of
// one function or fixture should leave the cost per caller roughly constant.
func TestSharedBodyCost(t *testing.T) {
	const goFile = "package shop\nimport \"testing\"\n"
	const call = "func TestValue#(t *testing.T){ if value(#) != # { t.Fatal(#) } }\n"
	const pyFile = "from os import getenv\n"
	choices := repeat(5, "    if getenv('FEATURE_#'):\n        total += #\n")
	// Allow about a quarter above measured work and values per invocation.
	// A ratio alone misses increases that affect every caller equally.
	for _, tc := range []struct {
		name, file, setup, caller string
		support                   map[string]string
		work, values              int
	}{
		{"Go helper", "a_test.go", goFile + "func check(t *testing.T, i int) { if i < 0 { t.Fatal(i) } }\n",
			"func TestValue#(t *testing.T){ check(t, #) }\n", nil, 72, 8},
		{"Go production", "a_test.go", goFile, call,
			map[string]string{"a.go": "package shop\nfunc value(i int) int { if i < 0 { return 0 }; return i }\n"}, 96, 10},
		{"Go production exit", "a_test.go", goFile, call,
			map[string]string{"a.go": "package shop\nimport \"os\"\nfunc value(i int) int { if i < 0 { os.Exit(1) }; return i }\n"}, 136, 14},
		{"Python helper", "test_a.py", pyFile + "def check(total):\n" + choices + "    assert total >= 0\n",
			"def test_value_#():\n    check(#)\n", nil, 980, 44},
		{"Python fixture", "test_a.py", "", "def test_value_#(cost):\n    assert cost >= 0\n",
			map[string]string{"conftest.py": pyFile + "import pytest\n@pytest.fixture\ndef cost():\n    total = 0\n" + choices + "    return total\n"}, 1420, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(n int) int {
				files := map[string]string{tc.file: tc.setup + repeat(n, tc.caller)}
				for file, body := range tc.support {
					files[file] = body
				}
				var start, end runtime.MemStats
				runtime.ReadMemStats(&start)
				r, err := readCore(files)
				runtime.ReadMemStats(&end)
				if err != nil {
					t.Fatal(err)
				}
				tests := r.tests[tc.file]
				if len(tests) != n || r.unclassified != 0 {
					t.Fatalf("got %d tests and %d unclassified, want %d tests", len(tests), r.unclassified, n)
				}
				work, entered, values := 0, 0, 0
				for _, x := range tests {
					if len(x.Checks) == 0 || len(x.Cost.Limits) != 0 || x.Cost.Work == 0 {
						t.Fatalf("%s: %d checks, cost %+v", x.Name, len(x.Checks), x.Cost)
					}
					if x.Cost.Work > tc.work || len(x.Values) > tc.values {
						t.Errorf("%s: got %d work and %d values, bounds %d and %d", x.Name, x.Cost.Work, len(x.Values), tc.work, tc.values)
					}
					if _, fixture := files["conftest.py"]; fixture && !slices.ContainsFunc(x.Values, func(v *graph.Value) bool { return v.Path == "conftest.py" }) {
						t.Fatalf("%s: no fixture value", x.Name)
					}
					work += x.Cost.Work
					entered += x.Cost.Entered
					values += len(x.Values)
				}
				// TotalAlloc includes unrelated process activity. Use it for diagnosis only.
				bytes := end.TotalAlloc - start.TotalAlloc
				t.Logf("%d tests: %d bytes, %d work, %d entered, %d values", n, bytes, work, entered, values)
				return work
			}
			read(4)
			first := read(24)
			second := read(48)
			if second > 3*first {
				t.Errorf("doubling callers more than tripled lowering work")
			}
		})
	}
}
