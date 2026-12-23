package conformance_test

import "testing"

// TestReplacedFunctions calls a function that a place outside the test may
// replace. No test calls that place, so nothing but the name itself tells of it.
func TestReplacedFunctions(t *testing.T) {
	plan := *pairPlan(t)
	const (
		shop   = "def price(n):\n    return n + 1\n\n\ndef tax(n):\n    return n + 2\n\n\nclass Cart:\n    def total(self):\n        return 2\n\n    def size(self):\n        return 3\n\n\n"
		head   = "from unittest.mock import patch\nimport pytest\nimport shop\n\n\ndef steady(n):\n    return 2\n\n\n"
		equal  = "assert shop.price(1) == 2"
		method = "assert shop.Cart().total() == 2"
		alone  = "shop.price(1)"
		put    = "shop.price = steady\n    "
		double = "monkeypatch.setattr(shop, 'price', lambda n: 2)\n    "
		over   = "with patch('shop.price', steady):\n        pass\n    "
	)
	by := func(code string) string { return "def put(m, name, f):\n    " + code + "\n" }
	for _, c := range []struct{ name, rule, want, body, helper, shop string }{
		{name: "nothing", rule: "equal_to_production", want: "match", body: equal},
		{name: "setattr", rule: "equal_to_production", want: "unknown", body: equal, helper: by("setattr(shop, 'price', f)")},
		{name: "setattr on any object", rule: "equal_to_production", want: "unknown", body: equal, helper: by("setattr(m, 'price', f)")},
		{name: "setattr of any name", rule: "equal_to_production", want: "unknown", body: equal, helper: by("setattr(shop, name, f)")},
		{name: "assigned", rule: "equal_to_production", want: "unknown", body: equal, helper: by("shop.price = f")},
		{name: "assigned to any object", rule: "equal_to_production", want: "unknown", body: equal, helper: by("m.price = f")},
		{name: "vars", rule: "equal_to_production", want: "unknown", body: equal, helper: by("vars(shop)['price'] = f")},
		{name: "globals", rule: "equal_to_production", want: "unknown", body: equal, shop: by("globals()['price'] = f")},
		{name: "another module", rule: "equal_to_production", want: "match", body: equal, helper: by("setattr(tools, 'price', f)")},
		{name: "another function", rule: "equal_to_production", want: "match", body: equal, helper: by("setattr(shop, 'tax', f)")},
		{name: "another function assigned", rule: "equal_to_production", want: "match", body: equal, helper: by("shop.tax = f")},
		{name: "read by its name", rule: "equal_to_production", want: "match", body: equal, helper: by("vars(shop)['price']")},
		{name: "another function through globals", rule: "equal_to_production", want: "match", body: equal, shop: by("globals()['tax'] = f")},

		{name: "method", rule: "equal_to_production", want: "match", body: method},
		{name: "method by setattr", rule: "equal_to_production", want: "unknown", body: method, helper: by("setattr(shop.Cart, 'total', f)")},
		{name: "another method", rule: "equal_to_production", want: "match", body: method, helper: by("setattr(shop.Cart, 'size', f)")},
		{name: "class by setattr", rule: "equal_to_production", want: "unknown", body: method, helper: by("setattr(shop, 'Cart', f)")},

		{name: "only called", rule: "T702", want: "match", body: alone},
		{name: "only called, and set elsewhere", rule: "T702", want: "unknown", body: alone, helper: by("setattr(shop, 'price', f)")},
		{name: "only called, and another set", rule: "T702", want: "match", body: alone, helper: by("setattr(shop, 'tax', f)")},

		// What the walk has seen the test put there is known, also if another place may set it.
		{name: "put there", rule: "equal_to_production", want: "clear", body: put + equal},
		{name: "put there, and set elsewhere", rule: "equal_to_production", want: "clear", body: put + equal, helper: by("setattr(shop, 'price', f)")},
		{name: "patched", rule: "T609", want: "match", body: double + equal},
		{name: "patched, and set elsewhere", rule: "T609", want: "match", body: double + equal, helper: by("setattr(shop, 'price', f)")},
		{name: "patch that ended", rule: "equal_to_production", want: "match", body: over + equal},
		{name: "patch that ended, and set elsewhere", rule: "equal_to_production", want: "unknown", body: over + equal, helper: by("setattr(shop, 'price', f)")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, detail, r := answer(plan, pair{Surface: "py", Rule: c.rule}, &pairCase{Expect: []string{c.want}, files: map[string]string{
				"shop.py":      shop + c.shop,
				"tools.py":     "def price(n):\n    return n\n",
				"helper.py":    "import shop, tools\n\n\n" + c.helper,
				"test_shop.py": head + "def test_it(monkeypatch):\n    " + c.body + "\n",
			}})
			if got != c.want {
				t.Errorf("got %s, want %s; %s; open: %s", got, c.want, detail, r.reasons())
			}
		})
	}
}
