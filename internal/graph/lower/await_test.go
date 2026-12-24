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
			pending := operationNamed(t, test, "read").Results[0]
			if got == key || got == pending || !got.OfProduction || got.Unknown || got.Type != graph.TextType || !slices.Contains(got.Deps, key) || !slices.Contains(got.Deps, pending) {
				t.Errorf("awaited output: %+v, key %p, pending %p", got, key, pending)
			}
			if got.AlwaysTruthy || !pending.AlwaysTruthy || !pending.Awaited {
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
