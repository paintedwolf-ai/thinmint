package main

import "testing"

func TestWrittenNumberTruth(t *testing.T) {
	for _, test := range []struct {
		expr   string
		always bool
	}{
		{"0.5", true}, {"-0.5", true}, {"+3", true},
		{"-0", false}, {"+0.0", false}, {"-0.0", false},
		{"-amount", false}, {"+amount", false}, {"-Price()", false},
		{"read() or -1", true},
		{"read() == 2 if flag else -2", true},
		{"read() == (2 if flag else -2)", false},
	} {
		t.Run(test.expr, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"price.py":      "def read():\n    return -2\n\nclass Price:\n    def __neg__(self):\n        return 0\n",
				"test_price.py": "from price import Price, read\n\ndef test_price():\n    amount = 3\n    flag = False\n    assert " + test.expr + "\n",
			})
			if got := hasRule(r, "T405"); got != test.always {
				t.Fatalf("T405 = %v, want %v", got, test.always)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" && (f.Witness == nil || f.Witness.Type != "source_span" || f.Span.Line != 6) {
						t.Fatalf("missing assertion evidence: %+v", f)
					}
				}
			}
		})
	}
	t.Run("signed expected value", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"price.go":      "package price\nfunc Read() float64 { return -0.5 }",
			"price_test.go": "package price\nimport \"testing\"\nfunc TestPrice(t *testing.T) { if Read() != -0.5 { t.Fatal() } }",
		})
		if hasRule(r, "T405") {
			t.Fatal("comparison against the signed expected value can fail")
		}
	})
}

// Storing a caller-owned list makes the engine enter the method.
const priceReader = `class Reader:
    def amount(self, items):
        self.items = items
        return 3

    def quote(self, items):
        self.items = items
        return {"ready": 3}

def ordinary():
    return 3
`

const readPrice = `from price import Reader, ordinary

def test_price():
    items = []
    obj = Reader()
`

func TestReturnedNumbersAreNotWrittenLiterals(t *testing.T) {
	for _, expr := range []string{"obj.amount(items)", "-obj.amount(items)", "+obj.amount(items)", "obj.quote(items)['ready']"} {
		t.Run(expr, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"price.py":      priceReader,
				"test_price.py": readPrice + "    assert " + expr + "\n",
			})
			if hasRule(r, "T405") {
				t.Fatal("the condition depends on the return value")
			}
		})
	}
}
