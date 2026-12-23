package conformance_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestZZDebug(t *testing.T) {
	plan := *pairPlan(t)
	regions := func(r *graph.Region) string {
		var out []string
		for ; r != nil; r = r.Parent {
			out = append(out, r.Kind)
		}
		return strings.Join(out, "<")
	}
	type shape struct{ rule, name, source string }
	for _, c := range []shape{
		{"T409", "both branches, resolved", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize(\"kind\", [\"a\", \"b\"])\ndef test_price(kind):\n    r = shop.twice(1)\n    assert r\n    if kind == \"b\":\n        assert r.x == 4\n    else:\n        assert r.x == 5\n"},
		{"T409", "both branches, unresolved", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize(\"kind\", [\"a\", \"b\"])\ndef test_price(kind):\n    r = shop.fields()\n    assert r\n    if kind == \"b\":\n        assert r.x == 4\n    else:\n        assert r.x == 5\n"},
		{"T409", "both branches, a fixture", "import pytest\nimport shop\n\n\n@pytest.fixture\ndef long(request):\n    return shop.fields()\n\n\n@pytest.mark.parametrize(\"kind\", [\"a\", \"b\"])\ndef test_price(kind, long):\n    r = shop.pop(long)\n    assert r\n    if kind == \"b\":\n        assert r.x == 4\n    else:\n        assert r.x == 5\n"},
		{"T409", "both branches, all none", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize(\"kind\", [\"a\", \"c\"])\ndef test_price(kind):\n    r = shop.fields()\n    assert r\n    assert all(isinstance(x, int) for x in r)\n    if kind == \"b\":\n        assert r.x == 4\n"},
		{"T409", "return in the test", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize(\"kind\", [\"a\", \"c\"])\ndef test_price(kind):\n    assert shop.price(1) == 2\n    if kind != \"b\":\n        return\n    assert shop.price(2) == 4\n"},
		{"T409", "always returns", "import pytest\nimport shop\n\n\ndef test_price():\n    assert shop.price(1) == 2\n    return\n    assert shop.price(2) == 4\n"},
		{"T409", "try, raise in the block", "import pytest\nimport shop\n\n\ndef test_price():\n    try:\n        raise ValueError(1)\n        assert shop.price(2) == 4\n    except ValueError:\n        pass\n"},
		{"T409", "try, helper that always raises", "import pytest\nimport shop\n\n\ndef fail(x):\n    raise ValueError(x)\n\n\ndef test_price():\n    try:\n        y = fail(2)\n        assert y == 4\n    except ValueError:\n        pass\n"},
		{"T409", "try, helper that raises for the row", "import pytest\nimport shop\n\n\ndef price_of(x):\n    if x < 0:\n        raise ValueError(x)\n    return shop.price(x)\n\n\ndef test_price():\n    try:\n        y = price_of(-1)\n        assert y == 4\n    except ValueError:\n        pass\n"},
		{"T409", "raises, production for the row", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize(\"x\", [-1, -2])\ndef test_price(x):\n    with pytest.raises(ValueError):\n        y = shop.price(x)\n        assert y == 4\n"},
		{"T408", "copied constant", "from shop import LIMIT\n\n\ndef test_price():\n    known = [LIMIT]\n    assert LIMIT > 0\n    known[0] == 4\n"},
		{"T408", "copied constant, in", "from shop import LIMIT\n\n\ndef test_price():\n    known = [LIMIT]\n    assert LIMIT > 0\n    4 in known\n"},
		{"T408", "constant alone", "from shop import LIMIT\n\n\ndef test_price():\n    assert LIMIT > 0\n    LIMIT == 4\n"},
	} {
		files := map[string]string{"shop.py": "from vendor import load\nfrom ._compiled import *\nfrom ._other import demote\n\n_loop = None\nLIMIT = 3\n_users = 0\n_stores = None\n_kept = []\n_more = []\ntypes = {'a': 1}\n\n\ndef fields():\n    return load(1)\n\n\ndef pop(x):\n    return load(x)\n\n\ndef forget():\n    global _loop, _users, _stores\n    if _stores is not None:\n        _kept.append(_stores)\n    _loop = None\n    _users = 0\n    _stores = None\n\n\ndef price(x):\n    if x < 0:\n        raise ValueError('x')\n    return x * 2\n\n\ndef total(x):\n    return price(x)\n\n\ndef twice(x):\n    try:\n        return price(x)\n    except ValueError:\n        return price(x)\n\n\n", "test_shop.py": c.source}
		{
			{
				got, detail, r := answer(plan, pair{Surface: "py", Rule: c.rule}, &pairCase{Expect: []string{"clear"}, files: files})
				t.Fail() // so that the output is shown
				fmt.Printf("=== %s %s\n    -> %s [%s]\n", c.rule, c.name, got, r.reasons())
				if r == nil {
					fmt.Println(detail)
					continue
				}
				for _, x := range r.all() {
					fmt.Printf("  test %s\n", x.Name)
					for _, op := range x.Operations {
						fmt.Printf("  operation %s line %d of %s production=%v\n", op.Name, op.Line, op.Path, op.Production)
					}
					for i, k := range x.Checks {
						in := "none"
						for _, r := range x.Regions {
							if slices.Contains(r.Checks, k) {
								in = regions(r)
							}
						}
						on, known := x.OnModeledPath(k)
						exits, sure := x.AllPathsExitBefore(k)
						fmt.Printf("  check %d %s %q variant=%s in %s on=%v/%v exits=%v/%v\n", i, k.Kind, k.Expr, k.Variant, in, on, known, exits, sure)
						for _, o := range k.Operands {
							fmt.Printf("    operand %s %q line %d production=%v\n", o.Kind, o.Raw, o.Line, o.OfProduction)
						}
					}
					for _, u := range x.Unknowns {
						fmt.Printf("  unknown %q %v\n", u.Reason, u.Extent)
					}
					for i, p := range x.Paths {
						fmt.Printf("  path %d unknown=%v merged=%v checks=", i, p.Unknown, p.Merged)
						for _, k := range p.Checks {
							fmt.Print(slices.Index(x.Checks, k), " ")
						}
						for _, e := range p.Exits {
							fmt.Printf("| %s caught=%v implicit=%v certain=%v uncond=%v check=%d order=%d in %s ", e.Kind, e.Caught, e.Implicit, e.Certain, e.Unconditional, slices.Index(x.Checks, e.Check), e.Order, regions(e.Region))
						}
						fmt.Println()
					}
				}
			}
		}
	}
}
