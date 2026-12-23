package conformance_test

import (
	"strings"
	"testing"
)

// TestReplacedFunctions calls a function that another place may have replaced.
// The rules must not take it for the old one. What the test itself put there, and
// the walk has seen, is known.
func TestReplacedFunctions(t *testing.T) {
	plan := *pairPlan(t)
	const (
		shop   = "def price(n):\n    return n + 1\n\n\ndef tax(n):\n    return n + 2\n\n\nclass Cart:\n    def total(self):\n        return 1\n\n    def size(self):\n        return 2\n"
		swaps  = "\n\ndef swap(f):\n    globals()['price'] = f\n"
		head   = "import itertools\nfrom unittest.mock import patch\nimport pytest\nimport helper, shop, tools\nfrom shop import Cart\nturns = itertools.count()\n\n\ndef fake(*a):\n    return next(turns)\n\n\ndef steady(n):\n    return 10\n\n\n"
		twice  = "    assert shop.price(1) == shop.price(1)\n"
		method = "    assert Cart().total() == Cart().total()\n"
		ten    = "    assert shop.price(1) == 10\n"
		alone  = "    shop.price(1)\n"
	)
	test := func(first string) string { return "def test_it(monkeypatch):\n    " + first + "\n" }
	fixture := func(first string) string {
		return "@pytest.fixture\ndef swapped():\n    " + first + "\n\n\ndef test_it(swapped):\n"
	}
	for _, c := range []struct{ name, rule, want, source string }{
		{"nothing", "T605", "match", test("pass") + twice},
		{"setattr", "T605", "unknown", test("setattr(shop, 'price', fake)") + twice},
		{"vars", "T605", "unknown", test("vars(shop)['price'] = fake") + twice},
		{"globals", "T605", "unknown", test("shop.swap(fake)") + twice},
		{"helper by name", "T605", "unknown", test("helper.put(shop, fake)") + twice},
		{"helper", "T605", "unknown", test("helper.give(shop, fake)") + twice},
		{"fixture by setattr", "T605", "unknown", fixture("setattr(shop, 'price', fake)") + twice},
		{"module", "T605", "unknown", "shop.price = fake\n\n\n" + test("pass") + twice},
		{"module by setattr", "T605", "unknown", "setattr(shop, 'price', fake)\n\n\n" + test("pass") + twice},
		{"put there by the test", "T605", "match", test("shop.price = steady") + twice},
		{"put there after a call", "T605", "match", test("shop.price(1)") + "    shop.price = steady\n" + twice},
		{"another module", "T605", "match", test("setattr(tools, 'price', fake)") + twice},
		{"another function", "T605", "match", test("setattr(shop, 'tax', fake)") + twice},
		{"read by its name", "T605", "match", test("vars(shop)['price']") + twice},
		{"another function patched", "T605", "match", test("monkeypatch.setattr(shop, 'tax', fake)") + twice},
		{"method", "T605", "match", test("pass") + method},
		{"method by setattr", "T605", "unknown", test("setattr(Cart, 'total', fake)") + method},
		{"method in a fixture", "T605", "unknown", fixture("setattr(Cart, 'total', fake)") + method},
		{"another method", "T605", "match", test("setattr(Cart, 'size', fake)") + method},

		{"only called", "T702", "match", test("pass") + alone},
		{"only called after setattr", "T702", "unknown", test("setattr(shop, 'price', fake)") + alone},
		{"only called beside another", "T702", "match", test("setattr(shop, 'tax', fake)") + alone},

		{"patched", "T609", "match", test("monkeypatch.setattr(shop, 'price', lambda n: 10)") + ten},
		{"patched and set elsewhere", "T609", "match", test("monkeypatch.setattr(shop, 'price', lambda n: 10)") + ten + "\n\ndef test_other():\n    setattr(shop, 'price', fake)\n"},
		{"patch that ended, and set elsewhere", "T605", "unknown", test("with patch('shop.price', fake): pass") + twice + "\n\ndef test_other():\n    setattr(shop, 'price', fake)\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"shop.py": shop, "tools.py": "def price(n):\n    return n\n", "helper.py": "x = 1\n", "test_shop.py": head + c.source}
			if strings.Contains(c.source, "helper.") {
				files["helper.py"] = "def put(m, f):\n    setattr(m, 'price', f)\n\n\ndef give(m, f):\n    m.price = f\n"
			}
			if strings.Contains(c.source, "swap(") {
				files["shop.py"] += swaps
			}
			got, detail, r := answer(plan, pair{Surface: "py", Rule: c.rule}, &pairCase{Expect: []string{c.want}, files: files})
			if got != c.want {
				t.Errorf("got %s, want %s; %s; open: %s", got, c.want, detail, r.reasons())
			}
		})
	}
}
