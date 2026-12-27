package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestAwaitedProductionResult(t *testing.T) {
	for _, call := range []string{"await read(key)", "await pending"} {
		setup := ""
		if call == "await pending" {
			setup = "pending = read(key)\n    "
		}
		t.Run(call, func(t *testing.T) {
			test := lowerFiles(t, map[string]string{
				"store.py":      "async def read(key): return key\n",
				"test_store.py": "from store import read\nasync def test_read():\n    key = ''\n    " + setup + "value = " + call + "\n    assert value == key\n    alias = value\n    assert alias == value\n",
			}, "test_store.py")
			if len(test.Checks) != 2 || len(test.Checks[0].Operands) != 2 || len(test.Checks[1].Operands) != 2 {
				t.Fatalf("comparisons: %+v", test.Checks)
			}
			got, key := test.Checks[0].Operands[0], test.Checks[0].Operands[1]
			op := operationNamed(t, test, "read")
			if !op.Production || got.Origin != op || len(op.Results) != 1 || op.Results[0] != got || len(got.Deps) == 0 {
				t.Fatalf("execution and result: %+v, %+v", op, got)
			}
			i := slices.IndexFunc(got.Deps, func(dep *graph.Value) bool { return dep.Truth == graph.HandleTruth })
			if i < 0 {
				t.Fatalf("missing awaited dependency on %+v", got)
			}
			pending := got.Deps[i]
			if got == key || got == pending || got.Unknown || got.Type != graph.TextType || !slices.Contains(got.Deps, key) {
				t.Errorf("awaited output: %+v, key %p, pending %p", got, key, pending)
			}
			if got.AlwaysTruthy() || !pending.AlwaysTruthy() {
				t.Errorf("truth of pending object and result: %+v, %+v", pending, got)
			}
			if alias := test.Checks[1].Operands; alias[0] != got || alias[1] != got {
				t.Errorf("aliases of the result: %p, %p, want %p", alias[0], alias[1], got)
			}
		})
	}
}

func TestAwaitedTruth(t *testing.T) {
	test := lowerFiles(t, map[string]string{
		"service.py": "async def ready(): return True\n",
		"test_service.py": `from service import ready
async def test_ready():
    assert await ready()
    assert True
`,
	}, "test_service.py")
	if len(test.Checks) != 2 || test.Checks[0].Kind != string(frameworks.Truthy) || test.Checks[1].Kind != "constant" {
		t.Fatalf("expected a check of the result and a written constant, got %+v", test.Checks)
	}
}

func TestAwaitedOperationOrder(t *testing.T) {
	for _, tc := range []struct {
		name, body       string
		runs, incomplete bool
	}{
		{"pending", "assert pending", false, false},
		{"disabled", "if False:\n        assert await pending", false, false},
		{"live after disabled", "if False:\n        assert await pending\n    assert await pending", true, false},
		{"repeated", "assert await pending\n    assert await pending", true, true},
		{"alternate consumers", "if flag:\n        assert await pending\n    else:\n        assert await pending", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := lowerFiles(t, map[string]string{
				"service.py":   "async def read(v): return v\ndef side(): return 3\n",
				"test_case.py": "from service import read, side\nfrom settings import flag\nimport pytest\n@pytest.mark.asyncio\nasync def test_case():\n    pending = read(1)\n    side()\n    " + tc.body + "\n",
			}, "test_case.py")
			ops := test.Operations
			want := []string{"side"}
			if tc.runs {
				want = append(want, "read")
			}
			var names []string
			for _, op := range ops {
				names = append(names, op.Name)
			}
			if !slices.Equal(names, want) {
				t.Fatalf("operations %v, want %v", names, want)
			}
			if test.Incomplete() != tc.incomplete {
				t.Fatalf("incomplete %t, want %t", test.Incomplete(), tc.incomplete)
			}
			if tc.incomplete && !slices.ContainsFunc(test.Unknowns, func(u *graph.Unknown) bool { return u.Call == ops[1] && u.MayCheck && u.MayExit }) {
				t.Fatal("second consumption must leave the possible body effects open")
			}
			if tc.runs && !slices.ContainsFunc(test.Paths, func(p *graph.Path) bool { return slices.Equal(p.Operations, ops) }) {
				t.Fatal("missing execution after side call")
			}
		})
	}
}
