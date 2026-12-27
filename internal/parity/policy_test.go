package parity

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestImportAssumptionChangesBlocking(t *testing.T) {
	policy := []query.Source{{Name: "gate.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: CONSTANT
    title: Constant assertion
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where: {call: [check.positive_constant, item]}
    witness: source_span
    risk: A constant cannot detect changes.
    advice: Check the result instead.
`)}}
	read := func(root, padding string, blocks int) *report {
		t.Helper()
		scan, raw := scanRealFixture(t, map[string]string{
			root + "/shop/__init__.py": "",
			root + "/shop/stock.py":    "def count(): return 2\n",
			"tests/test_stock.py":      padding + "from shop.stock import count\ndef test_stock():\n    count()\n    assert True\n",
		}, policy)
		if len(scan.Groups) != 1 || scan.Groups[0].Incomplete || len(scan.GateFindings(false)) != blocks {
			t.Fatalf("root %s: expected a complete test and %d blockers, got %+v", root, blocks, scan.Groups)
		}
		r, err := decodeReport(raw)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	local := read("tests", "", 1)
	external := read("src", "", 0)
	d := compare(local, external)
	if len(d.Changed) != 1 || d.Changed[0].Before.Assumed || !d.Changed[0].After.Assumed {
		t.Fatalf("missing change to the matched finding's import assumption: %+v", d)
	}
	if moved := compare(external, read("src", "\n\n", 0)); !moved.Empty() {
		t.Fatalf("moving the same import changed its meaning: %+v", moved)
	}
}
