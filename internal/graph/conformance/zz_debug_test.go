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
	fix := func(body string) string {
		return "import socket\nimport pytest\nimport vcr\nimport shop\n\n\n@pytest.fixture(autouse=True)\ndef ready(request, monkeypatch):\n    " + body + "\n\n\ndef test_price():\n    assert shop.price(1) == 2\n"
	}
	refuse := "def refuse(*args):\n        raise AssertionError('offline')\n    monkeypatch.setattr(socket, 'getaddrinfo', refuse)\n    "
	type shape struct{ rule, name, source string }
	for _, c := range []shape{
		{"T409", "patched module variables", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    kept = []\n    store = Mock()\n    with (\n        patch.object(shop, '_loop', 'x'),\n        patch.object(shop, '_users', 3),\n        patch.object(shop, '_stores', store),\n        patch.object(shop, '_kept', kept),\n    ):\n        shop.forget()\n        assert shop._loop is None\n        assert shop._users == 0\n        assert shop._stores is None\n    assert kept == [store]\n"},
		{"T624", "loop in a fixture", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\n@pytest.fixture\ndef path(monkeypatch):\n    shop.pop(1)\n    yield 1\n    shop.pop(2)\n\n\n@pytest.fixture\ndef clean(monkeypatch):\n    for f in shop.fields():\n        if f.alias:\n            monkeypatch.delenv(f.alias, raising=False)\n    return monkeypatch\n\n\ndef test_a(path, clean):\n    assert shop.price(1) == 2\n"},
		{"T624", "only the loop", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\n@pytest.fixture\ndef clean(monkeypatch):\n    for f in shop.fields():\n        monkeypatch.delenv(f.alias, raising=False)\n    return monkeypatch\n\n\ndef test_a(clean):\n    assert shop.price(1) == 2\n"},
		{"T624", "loop behind the yield", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\n@pytest.fixture(autouse=True)\ndef clean():\n    state = (shop._kept, shop._more)\n    yield\n    for s in state:\n        s.clear()\n\n\ndef test_a():\n    assert shop.price(1) == 2\n"},
		{"T610", "next line", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    with patch('shop.price') as p:\n        shop.total(1)\n        p.assert_called_once_with(ANY)\n        assert callable(p.call_args.args[0])\n"},
		{"T405", "list that a patched function fills", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    seen = []\n    with patch('shop.price', side_effect=lambda x: seen.append(x)):\n        shop.total(1)\n    assert seen == []\n"},
		{"T405", "list that a patched function fills, unresolved", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    seen = []\n    with patch('shop.price', side_effect=lambda x: seen.append(x)):\n        shop.fields()\n    assert seen == []\n"},
		{"T409", "function that replaces", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a(monkeypatch):\n    def fake(x):\n        assert x == 1\n        return 3\n    monkeypatch.setattr(shop, 'price', fake)\n    assert shop.total(1) == 3\n"},
		{"T409", "function that replaces, unresolved", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a(monkeypatch):\n    def fake(x):\n        assert x == 1\n        return 3\n    monkeypatch.setattr(shop, 'price', fake)\n    assert shop.fields() == 3\n"},
		{"T409", "function that replaces and may raise", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    calls = [0]\n    def fake(x):\n        calls[0] += 1\n        if calls[0] == 1:\n            raise ValueError('no')\n        return 3\n    with patch('shop.price', side_effect=fake):\n        r = shop.twice(1)\n    assert r == 3\n"},
		{"T409", "function that a fixture gets", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\n@pytest.fixture\ndef session(monkeypatch):\n    def make(responder):\n        monkeypatch.setattr(shop, 'price', responder)\n        return 1\n    return make\n\n\ndef test_a(session):\n    def fake(x):\n        if x == 5:\n            return 4\n        assert x == 1\n        return 3\n    session(fake)\n    assert shop.total(1) == 3\n"},
		{"T408", "compiled", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    r = shop.twice(1)\n    assert r == 1\n    shop.promote(1) == 2\n"},
		{"T408", "compiled, by name", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    r = shop.twice(1)\n    assert r == 1\n    shop.demote(1) == 2\n"},
		{"T408", "module variable", "import pytest\nfrom unittest.mock import Mock, patch, ANY\nimport shop\n\n\ndef test_a():\n    r = shop.twice(1)\n    assert r == 1\n    'a' in shop.types\n"},
		{"T624", "return after yield", fix("yield\n    return")},
		{"T624", "return after yield in a branch", fix("if not request.names:\n        yield\n        return\n    with vcr.use('x'):\n        yield")},
		{"T624", "a manager of others", fix("with vcr.use('x') as c:\n        yield c")},
		{"T624", "a manager of others behind refuse", fix(refuse + "with vcr.use('x') as c:\n        yield c")},
		{"T624", "jodi, a loop behind", "import pytest\nimport vcr\nimport shop\n\n\n@pytest.fixture\ndef tape(request):\n    with vcr.use('x') as c:\n        yield c\n\n\n@pytest.fixture(autouse=True)\ndef clean():\n    stores = shop.stores()\n    yield\n    for s in stores:\n        s.clear()\n\n\ndef test_price(tape):\n    assert shop.price(1) == 2\n"},
		{"T624", "jodi, a call behind", "import pytest\nimport vcr\nimport shop\n\n\n@pytest.fixture\ndef tape(request):\n    with vcr.use('x') as c:\n        yield c\n\n\n@pytest.fixture(autouse=True)\ndef clean():\n    stores = shop.stores()\n    yield\n    vcr.end()\n\n\ndef test_price(tape):\n    assert shop.price(1) == 2\n"},
		{"T624", "refuse alone", fix(refuse + "yield")},
		{"T624", "a loop behind", fix("yield\n    for s in request.all:\n        s.clear()")},
		{"T624", "a manager of others in the test", "import vcr\nimport shop\n\n\ndef test_price():\n    with vcr.use('x'):\n        assert shop.price(1) == 2\n"},
		{"T405", "a check by raise", "import shop\n\n\ndef absent(x):\n    if shop.price(x):\n        raise AssertionError('there')\n\n\ndef test_price():\n    absent(1)\n    assert shop.price(1) == 2\n"},
		{"T405", "a check by raise twice", "import shop\n\n\nclass Files:\n    def absent(self, x):\n        if shop.price(x):\n            raise AssertionError('there')\n\n    def present(self, x):\n        if not shop.price(x):\n            raise AssertionError('not there')\n\n\nclass TestShop(Files):\n    def test_price(self):\n        name = shop.price(2)\n        self.present(name)\n        self.absent(name)\n        assert shop.price(1) == 2\n"},
		{"T405", "a check by raise of a known path", "from pathlib import Path\nimport shop\n\n\ndef absent(path):\n    if Path(path).resolve().is_file():\n        raise AssertionError(f'there: {path}')\n\n\ndef test_price():\n    dst = shop.price(1)\n    shop.price(dst)\n    absent(dst)\n    assert dst is not None\n"},
		{"T405", "an assert that repeats", "import shop\n\n\ndef test_price():\n    d = shop.price(1)\n    assert d is not None\n    assert d is not None\n    assert d == 2\n"},
		{"T409", "a row in another branch", "import pytest\nimport shop\n\n\n@pytest.mark.parametrize('kind', ['a', 'b'])\ndef test_price(kind):\n    assert shop.price(1) == 2\n    if kind == 'b':\n        assert shop.price(2) == 4\n"},
		{"T609", "production calls what is replaced", "from unittest.mock import patch\nimport shop\n\n\ndef test_total():\n    with patch.object(shop, 'price', return_value=3):\n        assert shop.total(1) == 3\n"},
		{"T609", "helper", "from unittest.mock import Mock, patch\nimport shop\n\n\ndef price_of(x):\n    return shop.price(x)\n\n\ndef test_price():\n    with patch('shop.price', return_value=3):\n        assert price_of(1) == 3\n"},
		{"T609", "mock argument", "from unittest.mock import Mock, patch\nimport shop\n\n\ndef test_price():\n    with patch('shop.price', return_value=3):\n        assert shop.price(Mock(count=1).count) == 3\n"},
		{"T609", "helper with mock", "from unittest.mock import Mock, patch\nimport shop\n\n\ndef price_of(cart):\n    return shop.price(cart.count)\n\n\ndef test_price():\n    with patch('shop.price', return_value=3):\n        assert price_of(Mock(count=1)) == 3\n"},
		{"T609", "direct", "from unittest.mock import Mock, patch\nimport shop\n\n\ndef test_price():\n    with patch('shop.price', return_value=3):\n        assert shop.price(1) == 3\n"},
		{"T609", "helper unknown", "from unittest.mock import Mock, patch\nimport shop\nfrom fakes import FAKE\n\n\ndef price_of(x):\n    return shop.price(x)\n\n\ndef test_price():\n    with patch('shop.price', side_effect=FAKE):\n        assert price_of(1) == 3\n"},
	} {
		files := map[string]string{"shop.py": "from vendor import load\nfrom ._compiled import *\nfrom ._other import demote\n\n_loop = None\n_users = 0\n_stores = None\n_kept = []\n_more = []\ntypes = {'a': 1}\n\n\ndef fields():\n    return load(1)\n\n\ndef pop(x):\n    return load(x)\n\n\ndef forget():\n    global _loop, _users, _stores\n    if _stores is not None:\n        _kept.append(_stores)\n    _loop = None\n    _users = 0\n    _stores = None\n\n\ndef price(x):\n    if x < 0:\n        raise ValueError('x')\n    return x * 2\n\n\ndef total(x):\n    return price(x)\n\n\ndef twice(x):\n    try:\n        return price(x)\n    except ValueError:\n        return price(x)\n\n\n", "test_shop.py": c.source}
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
						fmt.Printf("  check %d %s %q\n", i, k.Kind, k.Expr)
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
