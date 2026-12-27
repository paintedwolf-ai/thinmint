package conformance_test

import (
	"fmt"
	"strings"
	"testing"
)

const (
	pyShop = `from enum import Enum


class Color(Enum):
    RED = 1


def price(x):
    return x * 2


def load(x):
    if x > 9:
        raise KeyError(x)
    return x


def both(x):
    if x < 0:
        raise ValueError(x)
    raise KeyError(x)


def label(x) -> str:
    return "%s" % x


TOP = 3


def title(x) -> str | None:
    if x > 9:
        return None
    return "%s" % x


async def fetch(x):
    return x


def lines():
    yield 1


def note(text):
    print(text)


def refuse(text):
    raise AssertionError(text)


class Cart:
    LIMIT = 4

    def __init__(self):
        self.items = []

    def add(self, x):
        self.items.append(x)

    def total(self):
        return len(self.items)
`
	pyHead = `import os
from unittest.mock import patch

import pytest
import shop
from away import other


def prep():
    if shop.price(1) > 5:
        raise ValueError("prep")
    return 1


def work(x):
    if x < 0:
        raise ValueError("work")
    return x


def late():
    if os.environ.get("LATE"):
        raise ValueError("late")
    return os.environ.get("NAME")


def quiet():
    try:
        return late()
    except Exception:
        return None


def plain(x):
    return x


def wraps(x):
    return shop.load(x)


class Own:
    LIMIT = 4


def test_it():
    `
	goShop = `package shop

import (
	"errors"
	"os"
)

type Options struct{ Unit string }

var Defaults = Options{Unit: "cm"}

func Price(x int) int { return x * 2 }

func Name(x string) string { return x + os.Getenv("SUFFIX") }

func Check(x string) error {
	if os.Getenv(x) == "" {
		return errors.New("missing " + x)
	}
	return nil
}
`
	goHead = `package shop

import (
	"os"
	"strings"
	"testing"
)

func late() string {
	if os.Getenv("LATE") != "" {
		panic("late")
	}
	return os.Getenv("NAME")
}

func TestIt(t *testing.T) {
	`
)

// claim is the body of a test, with a rule and its answer.
type claim struct{ name, surface, rule, want, source string }

// claims are small tests with the rule that reads them and its answer. Each group
// has a control that differs in one place, and one that stays unknown.
var claims = []claim{
	// The length guard can keep the only check from running.
	{"empty sequence", "go", "T409", "match", "rows := []int{}; if len(rows) == 0 { return }; if Price(1) != 2 { t.Fatal() }"},
	{"populated sequence", "go", "T409", "clear", "rows := []int{1}; if len(rows) == 0 { return }; if Price(1) != 2 { t.Fatal() }"},
	{"empty sequence", "py", "T409", "match", "rows = []\n    if len(rows) == 0: return\n    assert shop.price(1) == 2"},
	{"populated sequence", "py", "T409", "clear", "rows = [1]\n    if len(rows) == 0: return\n    assert shop.price(1) == 2"},

	// Two calls that can fail, of which the test names neither.
	{"nested call of a helper", "py", "T626", "match", "with pytest.raises(Exception):\n        work(prep())"},
	{"nested call that cannot fail", "py", "T626", "clear", "with pytest.raises(Exception):\n        work(plain(1))"},
	{"nested call that is not known", "py", "T626", "unknown", "with pytest.raises(Exception):\n        work(other())"},
	{"one of the calls stands before", "py", "T626", "clear", "y = prep()\n    with pytest.raises(Exception):\n        work(y)"},
	{"calls in a branch", "py", "T626", "match", "with pytest.raises(Exception):\n        if other:\n            prep()\n        work(1)"},
	{"calls in a function that is given", "py", "T626", "match", "pytest.raises(Exception, lambda: work(prep()))"},
	{"one call in a function that is given", "py", "T626", "clear", "pytest.raises(Exception, lambda: work(1))"},
	{"a type that is not known", "py", "T626", "unknown", "with pytest.raises(other.Exception):\n        prep()\n        work(1)"},
	{"a narrow type of the language", "py", "T626", "clear", "with pytest.raises(ValueError):\n        prep()\n        work(1)"},
	{"broad failure with competing calls and unresolved call", "py", "T626", "match", "with pytest.raises(Exception):\n        prep()\n        work(1)\n        other()"},
	{"narrow failure with competing calls and unresolved call", "py", "T626", "clear", "with pytest.raises(ValueError):\n        prep()\n        work(1)\n        other()"},
	{"unresolved failure type with competing calls and unresolved call", "py", "T626", "unknown", "with pytest.raises(other.Exception):\n        prep()\n        work(1)\n        other()"},
	{"broad failure with inner doubtful handler", "py", "T626", "match", "with pytest.raises(Exception):\n        try:\n            raise ValueError('x')\n        except other.Error:\n            pass\n        prep()\n        work(1)"},
	{"broad failure behind earlier doubtful handler", "py", "T626", "unknown", "try:\n        raise ValueError('x')\n    except other.Error:\n        pass\n    with pytest.raises(Exception):\n        prep()\n        work(1)"},
	{"single call with two failure exits", "py", "T626", "clear", "with pytest.raises(Exception):\n        shop.both(1)"},
	{"single call with two failure exits and unresolved call", "py", "T626", "clear", "with pytest.raises(Exception):\n        shop.both(1)\n        other()"},
	{"unresolved call before single call with two failure exits", "py", "T626", "unknown", "with pytest.raises(Exception):\n        other()\n        shop.both(1)"},
	{"single call with two failure exits, narrow type", "py", "T626", "clear", "with pytest.raises(ValueError):\n        shop.both(1)"},
	{"a type that nothing declares", "py", "T626", "unknown", "with pytest.raises(CustomError):\n        prep()\n        work(1)"},
	{"a known and an unknown type", "py", "T626", "unknown", "with pytest.raises((ValueError, other.Error)):\n        prep()\n        work(1)"},
	{"the widest and an unknown type", "py", "T626", "match", "with pytest.raises((Exception, other.Error)):\n        prep()\n        work(1)"},
	{"two narrow types", "py", "T626", "clear", "with pytest.raises((ValueError, KeyError)):\n        prep()\n        work(1)"},

	// A check behind the call that has to fail. Its own failure is no ValueError,
	// but an unknown type may take it.
	{"behind a narrow type", "py", "T409", "match", "with pytest.raises(ValueError):\n        x = late()\n        assert x == 1"},
	{"behind two narrow types", "py", "T409", "match", "with pytest.raises((ValueError, KeyError)):\n        x = late()\n        assert x == 1"},
	{"behind the widest type", "py", "T409", "clear", "with pytest.raises(Exception):\n        x = late()\n        assert x == 1"},
	{"behind an outside type", "py", "T409", "unknown", "with pytest.raises(other.Exception):\n        x = late()\n        assert x == 1"},
	{"behind a type that nothing declares", "py", "T409", "unknown", "with pytest.raises(CustomError):\n        x = late()\n        assert x == 1"},
	{"behind a known and an unknown type", "py", "T409", "unknown", "with pytest.raises((ValueError, other.Error)):\n        x = late()\n        assert x == 1"},
	{"behind a call that fails for its argument", "py", "T409", "match", "with pytest.raises(ValueError):\n        x = work(shop.price(-1))\n        assert x == 1"},
	{"behind a call that fails for its argument and an unknown type", "py", "T409", "unknown", "with pytest.raises(other.Exception):\n        x = work(shop.price(-1))\n        assert x == 1"},
	{"behind a call that stands before the block", "py", "T409", "clear", "x = late()\n    with pytest.raises(ValueError):\n        assert x is None"},
	{"behind a call that takes its own failure", "py", "T409", "clear", "with pytest.raises(ValueError):\n        x = quiet()\n        assert x is None"},
	{"before another call that fails", "py", "T409", "clear", "x = late()\n    assert x == 1\n    with pytest.raises(ValueError):\n        late()"},
	{"in a branch behind a block that fails", "py", "T409", "clear", "with pytest.raises(ValueError):\n        late()\n    if shop.price(1) == 2:\n        assert os.environ.get('X') == 'y'\n        pytest.fail()"},
	{"in the second of two blocks", "py", "T409", "clear", "with pytest.raises(ValueError):\n        late()\n    with pytest.raises(AssertionError):\n        assert shop.price(1) == 1"},
	{"behind the call in the second of two blocks", "py", "T409", "match", "with pytest.raises(ValueError):\n        late()\n    with pytest.raises(ValueError):\n        x = late()\n        assert x == 1"},
	{"in a block around the one that fails", "py", "T409", "clear", "with pytest.raises(KeyError):\n        with pytest.raises(ValueError):\n            late()\n        assert shop.price(1) == 2\n        raise KeyError()"},
	{"in a block that may pass", "py", "T409", "clear", "try:\n        x = late()\n        assert x == 1\n    except ValueError:\n        pass"},
	{"in a block that fails at its end", "py", "T409", "match", "try:\n        x = late()\n        assert x == 1\n        pytest.fail()\n    except ValueError:\n        pass"},
	{"in a block that fails at its end, an unknown type", "py", "T409", "unknown", "try:\n        x = late()\n        assert x == 1\n        pytest.fail()\n    except other.Exception:\n        pass"},
	{"in a block that fails at its end, a call that takes its own failure", "py", "T409", "clear", "try:\n        x = quiet()\n        assert x is None\n        pytest.fail()\n    except ValueError:\n        pass"},
	{"behind a call that never fails", "py", "T409", "clear", "with pytest.raises(ValueError):\n        x = work(1)\n        assert x == 1"},
	{"in a nested finally behind a call that fails", "py", "T409", "clear", "with pytest.raises(ValueError):\n        try:\n            late()\n        finally:\n            assert shop.price(1) == 2"},
	{"after an inner raise with a finally", "py", "T409", "match", "with pytest.raises(ValueError):\n        try:\n            x = late()\n            assert x == 1\n        finally:\n            pass"},

	{"behind a call that panics", "go", "T409", "match", "defer func() {\n\t\tif recover() == nil {\n\t\t\tt.Error()\n\t\t}\n\t}()\n\tif late() != \"a\" {\n\t\tt.Error()\n\t}"},
	{"beside a call that panics", "go", "T409", "clear", "if late() != \"a\" {\n\t\tt.Error()\n\t}"},

	// A handler that may take the failure of a check.
	{"known swallow", "py", "T624", "match", "try:\n        assert False\n    except AssertionError as failure:\n        if False: raise"},
	{"known rethrow", "py", "T624", "clear", "try:\n        assert False\n    except AssertionError as failure:\n        if True: raise"},
	{"unmodified environment", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        if os.environ.get('STRICT'): raise"},
	{"forced environment", "py", "T624", "unknown", "os.environ['STRICT'] = 'yes'\n    try:\n        assert False\n    except AssertionError as failure:\n        if os.environ.get('STRICT'): raise"},
	{"computed environment", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        if len(os.environ.get('STRICT', '')) >= 0: raise"},
	{"caught object", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        if failure is not None: raise"},
	{"unseen decision", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        if other(): raise"},
	{"two conditions", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        if os.getenv('A') or os.getenv('B'): raise"},
	{"unconditional rethrow", "py", "T624", "clear", "try:\n        assert False\n    except AssertionError as failure:\n        raise"},
	{"skip in handler", "py", "T624", "no_evaluated_targets", "try:\n        assert False\n    except AssertionError as failure:\n        pytest.skip()"},
	{"alternate assertion", "py", "T624", "clear", "try:\n        assert False\n    except AssertionError as failure:\n        assert shop.price(2) == 4"},
	{"aliased rethrow", "py", "T624", "unknown", "try:\n        assert False\n    except AssertionError as failure:\n        alias = failure\n        if failure is not None: raise alias"},
	{"constrained environment", "py", "T624", "unknown", "assert os.getenv('STRICT')\n    try:\n        assert False\n    except AssertionError as failure:\n        if os.getenv('STRICT'): raise"},
	{"conditional new failure", "py", "T624", "clear", "try:\n        assert False\n    except AssertionError as failure:\n        if failure is not None: raise AssertionError()"},
	{"takes every exception", "py", "T624", "match", "try:\n        assert shop.price(1) == 2\n    except Exception:\n        pass"},
	{"takes a narrow type", "py", "T624", "clear", "try:\n        assert shop.price(1) == 2\n    except ValueError:\n        pass"},
	{"takes two narrow types", "py", "T624", "clear", "try:\n        assert shop.price(1) == 2\n    except (ValueError, KeyError):\n        pass"},
	{"takes the failure and an unknown type", "py", "T624", "match", "try:\n        assert shop.price(1) == 2\n    except (AssertionError, other.Error):\n        pass"},
	{"takes an outside type", "py", "T624", "unknown", "try:\n        assert shop.price(1) == 2\n    except other.Exception:\n        pass"},
	{"takes a type that nothing declares", "py", "T624", "unknown", "try:\n        assert shop.price(1) == 2\n    except CustomError:\n        pass"},
	{"takes a known and an unknown type", "py", "T624", "unknown", "try:\n        assert shop.price(1) == 2\n    except (ValueError, other.Error):\n        pass"},

	// The expected failure comes after many checks.
	{"late, any of two calls", "py", "T626", "match", "x = shop.price(1)\n    " + strings.Repeat("if other:\n        assert x == 2\n    ", 60) + "with pytest.raises(Exception):\n        prep()\n        work(1)"},
	{"late, one call", "py", "T626", "clear", "x = shop.price(1)\n    " + strings.Repeat("if other:\n        assert x == 2\n    ", 60) + "with pytest.raises(Exception):\n        prep()"},
	{"late, a narrow type", "py", "T626", "clear", "x = shop.price(1)\n    " + strings.Repeat("if other:\n        assert x == 2\n    ", 60) + "with pytest.raises(ValueError):\n        prep()\n        work(1)"},
	{"late, a type that is not known", "py", "T626", "unknown", "x = shop.price(1)\n    " + strings.Repeat("if other:\n        assert x == 2\n    ", 60) + "with pytest.raises(other.Exception):\n        prep()\n        work(1)"},

	// A result of the code under test decides whether it is checked.
	{"returns on a result", "go", "T623", "match", "x := Price(3)\n\tif x == 0 {\n\t\treturn\n\t}\n\tif x != 6 {\n\t\tt.Fatal()\n\t}"},
	{"fails before it returns", "go", "T623", "clear", "x := Price(3)\n\tif x == 0 {\n\t\tt.Error()\n\t\treturn\n\t}\n\tif x != 6 {\n\t\tt.Fatal()\n\t}"},
	{"checks another result", "go", "T623", "clear", "x := Price(3)\n\tif x == 0 {\n\t\treturn\n\t}\n\tif Price(4) != 8 {\n\t\tt.Fatal()\n\t}"},
	{"reference guard", "py", "T622", "unknown", "marker = object()\n    result = shop.load(3)\n    if result is not marker: assert result == 3"},
	{"singleton guard", "py", "T622", "unknown", "result = shop.load(3)\n    if result is not None: assert result == 3"},
	{"reference exit", "py", "T623", "unknown", "marker = object()\n    result = shop.load(3)\n    if result is marker: return\n    assert result == 3"},
	{"singleton exit", "py", "T623", "unknown", "result = shop.load(3)\n    if result is None: return\n    assert result == 3"},
	{"missing result", "py", "T622", "match", "result = shop.price(3)\n    if result != 0: assert result == 6"},
	{"result already checked", "py", "T622", "clear", "result = shop.price(3)\n    assert result != 0\n    if result != 0: assert result == 6"},
	{"impossible comparison", "py", "T622", "unknown", "result = shop.price(3)\n    if result != result: assert result == 6"},
	{"unrelated arms", "py", "T622", "unknown", "if shop.price(1):\n        if shop.price(3) != 0: assert shop.price(4) == 8"},
	{"forced environment", "py", "T622", "clear", "os.environ['CI'] = '1'\n    if os.environ.get('CI'): return\n    assert shop.price(3) == 6"},
	{"true skip", "py", "T622", "clear", "if os.environ.get('CI'): pytest.skip()\n    assert shop.price(3) == 6"},
	{"type test", "py", "T622", "clear", "r = shop.Cart()\n    if isinstance(r, shop.Cart): assert r.items == []"},
	{"guard cannot pass", "py", "T622", "clear", "r = shop.price(3)\n    if r == 3: assert r == 6"},
	{"checked else", "py", "T622", "match", "r = shop.price(3)\n    if r != 6: pass\n    else: assert r == 6"},
	{"repeated guard", "py", "T622", "match", "r = shop.price(3)\n    if 6 == r: assert r == 6"},
	{"false branch contradicts equality", "py", "T622", "clear", "r = shop.price(3)\n    if not r: assert 6 == r"},
	{"truth contradicts equality", "py", "T622", "clear", "r = shop.price(3)\n    if r: assert r == 0"},
	{"swapped check operands", "py", "T622", "clear", "r = shop.price(3)\n    if r != 3: assert 3 == r"},
	{"unconditional failure", "py", "T622", "clear", "r = shop.price(3)\n    if r != 0: assert False"},
	{"wrong result passes contradictory checks", "py", "T622", "match", "r = shop.price(3)\n    if r != 0:\n        assert r == 6\n        assert r == 7"},
	{"opposite literal", "py", "T622", "clear", "r = shop.price(3)\n    if 3 != r: assert 3 == r"},
	{"computed flag", "py", "T622", "unknown", "r = shop.price(3)\n    if r > 1: assert r == 6"},
	{"ambient expression", "py", "T622", "clear", "mode = os.getenv('CI')\n    if mode == 'on' and mode != 'on': return\n    assert shop.price(3) == 6"},
	{"ordered comparison", "go", "T622", "unknown", "if Price(1) > 0 { if Price(3) != 6 { t.Fatal() } }"},
	{"result already checked", "go", "T622", "clear", "got := Name(\"a\"); if got == \"\" { t.Fatal() }; if got != \"\" { if got != \"a\" { t.Error() } }"},
	{"checks only some results", "go", "T622", "match", "got := Name(\"a\")\n\tif got != \"\" {\n\t\tif !strings.Contains(got, \"a\") {\n\t\t\tt.Error()\n\t\t}\n\t}"},
	{"checks only an error", "go", "T622", "match", "if err := Check(\"a\"); err != nil {\n\t\tif !strings.Contains(err.Error(), \"a\") {\n\t\t\tt.Fatal()\n\t\t}\n\t}"},
	{"no error is a failure", "go", "T622", "clear", "if err := Check(\"a\"); err == nil {\n\t\tt.Fatal()\n\t} else if !strings.Contains(err.Error(), \"a\") {\n\t\tt.Fatal()\n\t}"},
	{"what decides is not known", "go", "T622", "unknown", "if missing(t) {\n\t\tif Price(3) != 6 {\n\t\t\tt.Fatal()\n\t\t}\n\t}"},

	// A body that nothing awaits makes an object, and that is always true.
	{"a call that is not awaited", "py", "T405", "match", "assert shop.fetch(1)"},
	{"a generator", "py", "T405", "match", "assert shop.lines()"},
	{"a call that runs", "py", "T405", "clear", "assert shop.price(1)"},
	{"compared, not awaited", "py", "T405", "clear", "assert shop.fetch(1) == 1"},
	{"a call that is not known", "py", "T405", "unknown", "assert other(1)"},
	{"a function", "py", "T405", "match", "assert lambda: shop.price(1)"},

	{"every text starts with nothing", "py", "T405", "match", "text = 'abc'\n    assert text.startswith('')"},
	{"some text starts so", "py", "T405", "clear", "text = 'abc'\n    assert text.startswith('a')"},
	{"a function that states text", "py", "T405", "match", "text = shop.label(1)\n    assert text.startswith('')"},
	{"what a function that states text just gave", "py", "T405", "match", "assert shop.label(1).startswith('')"},
	{"what a replaced function gives", "py", "T405", "unknown", "with patch('shop.label') as label:\n        label.return_value = other(1)\n        assert shop.label(1).startswith('')"},
	{"a function that states text or nothing", "py", "T405", "unknown", "text = shop.title(1)\n    assert text.startswith('')"},
	{"text that other code may have replaced", "py", "T405", "unknown", "text = 'abc'\n    def change():\n        nonlocal text\n        text = other(1)\n    other(change)\n    assert text.startswith('')"},
	{"what has the method is not known", "py", "T405", "unknown", "text = other(1)\n    assert text.startswith('')"},

	// A comparison used for control flow has a consumer.
	{"or writes", "py", "T408", "clear", "shop.price(60) == 120 or shop.note('wrong')"},
	{"and writes", "py", "T408", "clear", "shop.price(60) != 120 and shop.note('wrong')"},
	{"or fails", "py", "T408", "clear", "shop.price(60) == 120 or pytest.fail('wrong')"},
	{"or throws", "py", "T408", "clear", "shop.price(60) == 120 or shop.refuse('wrong')"},
	{"or something that is not known", "py", "T408", "clear", "shop.price(60) == 120 or other('wrong')"},
	{"a constant of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.TOP == 3"},
	{"a constant of production, used later", "py", "T408", "clear", "ok = shop.TOP == 3\n    assert ok"},
	{"a constant in a class of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.Cart.LIMIT == 4"},
	{"a constant in a class of production, asserted", "py", "T408", "clear", "assert shop.price(1) == 2\n    assert shop.Cart.LIMIT == 4"},
	{"a constant in a class of the test", "py", "T408", "clear", "assert shop.price(1) == 2\n    Own.LIMIT == 4"},
	{"a constant in a class that no source shows", "py", "T408", "unknown", "assert shop.price(1) == 2\n    other.LIMIT == 4"},
	{"a constant that comes with the language", "py", "T408", "clear", "import math\n    assert shop.price(1) == 2\n    math.pi == 3"},
	{"an enum of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.Color.RED == 1"},
	{"a field of a variable of production", "go", "T408", "match", `strings.EqualFold(Defaults.Unit, "CM")`},
	{"a field of a variable of production, checked", "go", "T408", "clear", `if !strings.EqualFold(Defaults.Unit, "CM") { t.Error("wrong") }`},
	{"a field of a variable of the test", "go", "T408", "clear", `own := Options{Unit: "cm"}; strings.EqualFold(own.Unit, "CM")`},
	{"two written constants", "py", "T408", "clear", "assert shop.price(1) == 2\n    3 == 3"},

	// A function that reads the value of a check later.
	{"nothing reads it", "py", "T307", "match", "out = other('alpha')\n    assert 'alpha' in out"},
	{"a function that is called rejects the input", "py", "T307", "clear", "fn = lambda: out\n    out = other('alpha')\n    assert 'alpha' in out\n    assert fn() == 'alpha!'"},
	{"a function that is called accepts the input", "py", "T307", "match", "fn = lambda: out\n    out = other('alpha')\n    assert 'alpha' in out\n    assert fn() == 'alpha'"},
	{"a function that other code gets", "py", "T307", "unknown", "out = other('alpha')\n    assert 'alpha' in out\n    other(lambda: out)"},

	// Only what the source shows to be possible is certain.
	{"loop over the arguments", "py", "T621", "match", "import sys\n    for x in sys.argv[1:]:\n        assert x == 'a'"},
	{"loop over the name of the program", "py", "T621", "unknown", "import sys\n    for x in sys.argv[:1]:\n        assert x == 'a'"},
	{"loop over a written list", "py", "T621", "clear", "for x in ['a']:\n        assert x == 'a'"},
	{"loop over a call that is not known", "py", "T621", "unknown", "for x in other(1):\n        assert x == 'a'"},
	{"loop over a name that nothing declares", "py", "T621", "unknown", "for x in missing:\n        assert x == 'a'"},
	{"loop over a method of the arguments", "py", "T621", "unknown", "import sys\n    for x in sys.argv[1:].rest():\n        assert x == 'a'"},

	// Two conditions of one check are two checks.
	{"two parts of a text", "py", "T307", "match", "out = shop.label('alpha')\n    assert 'alpha' in out and 'al' in out"},
	{"a part that the input does not have", "py", "T307", "clear", "out = shop.label('alpha')\n    assert 'alpha' in out and 'beta' in out"},
	{"one of two parts", "py", "T307", "unknown", "out = shop.label('alpha')\n    assert 'alpha' in out or 'beta' in out"},
	{"fails without one of two parts", "go", "T307", "match", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") || !strings.Contains(text, \"re\") {\n\t\tt.Fatal()\n\t}"},
	{"fails without a part that the input does not have", "go", "T307", "clear", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") || !strings.Contains(text, \"red!\") {\n\t\tt.Fatal()\n\t}"},
	{"fails without both parts", "go", "T307", "unknown", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") && !strings.Contains(text, \"re\") {\n\t\tt.Fatal()\n\t}"},
	{"a function that nothing declares", "go", "T307", "unknown", "if !strings.Contains(render(\"red\"), \"re\") {\n\t\tt.Fatal()\n\t}"},

	{"runs only", "py", "check_reachable", "clear", "shop.price(1)"},

	{"state of an object", "py", "check_reachable", "match", "c = shop.Cart()\n    c.add(2)\n    assert c.total() == 1"},
}

func (c claim) files() map[string]string {
	if c.surface == "go" {
		return map[string]string{"shop.go": goShop, "shop_test.go": goHead + c.source + "\n}\n"}
	}
	return map[string]string{"shop.py": pyShop, "test_shop.py": pyHead + c.source + "\n"}
}

func TestClaimsThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	for _, c := range claims {
		t.Run(c.surface+"/"+c.rule+"/"+c.name, func(t *testing.T) {
			got, detail, r := answer(plan, pair{Surface: c.surface, Rule: c.rule}, &pairCase{Expect: c.want, files: c.files()})
			settle(t, c.surface+"/"+c.rule+"/"+c.name, got == c.want, got == "unknown",
				fmt.Sprintf("got %s, want %s: %s [%s]\n%s", got, c.want, detail, r.reasons(), c.source))
		})
	}
}

func TestScalarBranchProof(t *testing.T) {
	plan := *pairPlan(t)
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, c := range []struct{ guard, body, want string }{
			{`v !== ""`, `expect(v).toBe("ok")`, "match"},
			{`v === ""`, `expect(v).toBe("ok")`, "clear"},
			{`"" !== v`, `expect(v).toBe("")`, "clear"},
			{`!(v === "")`, `expect(v).toBe("ok")`, "match"},
			{`true === v`, `expect(v).toBe(true)`, "match"},
			{`v !== true`, `expect(v).toBe(true)`, "clear"},
			{`v != ""`, `expect(v).toBe("ok")`, "unknown"},
			{`v !== 0`, `expect(v).toBe(1)`, "unknown"},
			{`v !== marker`, `expect(v).toBe("ok")`, "unknown"},
			{`v !== ""`, `verify(v)`, "unknown"},
		} {
			files := map[string]string{
				"prod." + ext: "export function read(raw) { return JSON.parse(raw) }",
				"view.test." + ext: fmt.Sprintf(`import { read } from "./prod"
import { test, expect } from "vitest"
import { input, marker, verify } from "external"
test("view", () => { const v = read(input); if (%s) { %s } })`, c.guard, c.body),
			}
			got, detail, _ := answer(plan, pair{Surface: ext, Rule: "T622"}, &pairCase{Expect: c.want, files: files})
			if got != c.want {
				t.Errorf("%s %s %s got %s, want %s (%s)", ext, c.guard, c.body, got, c.want, detail)
			}
		}
	}
}

func TestLiteralKeyGuard(t *testing.T) {
	plan := *pairPlan(t)
	for _, c := range []struct{ setup, guard, want string }{
		{`k := "skip"; rows := map[string]bool{k:true}`, `rows["skip"]`, "match"},
		{`k := "skip"; rows := cfg.Flags{k:true}`, `rows["skip"]`, "match"},
		{`k := "skip"; rows := cfg.Flags{k:false}`, `rows["skip"]`, "clear"},
		{`k := "skip"; rows := []cfg.Flags{{k:true}}`, `rows[0]["skip"]`, "match"},
		{`const first=0; rows := []bool{first:false,true}`, "rows[0]", "clear"},
		{`const first=0; rows := cfg.Sequence{first:false,true}`, "rows[0]", "clear"},
		{`const first=0; rows := cfg.Sequence{first:false,true}`, "rows[1]", "match"},
		{`const first=0; rows := cfg.Pair{first:true,false}`, "rows[0]", "match"},
		{`rows := cfg.Pair{0:true,false}`, "rows[1]", "clear"},
		{`key := "skip"; Key := key; _ = Key; row := cfg.Row{Key:true}`, "row.Key", "match"},
		{`key := "skip"; Key := key; _ = Key; rows := []cfg.Row{{Key:false}}`, "rows[0].Key", "clear"},
	} {
		files := golang(`import ("testing"; "example.com/shop/cfg")
func TestCase(t *testing.T) { ` + c.setup + `; if ` + c.guard + ` {return}; if cfg.Price(1)!=2 { t.Fatal() } }`)
		files["cfg/flags.go"] = `package cfg
type Flags map[string]bool
type Sequence []bool
type Pair [2]bool
type Row struct{ Key bool }
func Price(x int) int {return x*2}
`
		got, detail, r := answer(plan, pair{Surface: "go", Rule: "T409"}, &pairCase{Expect: c.want, files: files})
		if got != c.want {
			t.Errorf("%s: %s got %s, want %s (%s) %s", c.setup, c.guard, got, c.want, detail, r.reasons())
		}
	}
}
