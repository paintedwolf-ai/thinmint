package conformance_test

import (
	"slices"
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
	pyHead = `from unittest.mock import patch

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

type Options struct{ Size int }

var Defaults = Options{Size: 4}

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
	"strings"
	"testing"
)

func TestIt(t *testing.T) {
	`
)

// claim is the body of a test, with a rule and its answer.
type claim struct{ name, surface, rule, want, source string }

// claims are small tests with the rule that reads them and its answer. Each group
// has a control that differs in one place, and one that stays unknown.
var claims = []claim{
	// Two calls that can fail, of which the test names neither.
	{"nested call of a helper", "py", "T626", "match", "with pytest.raises(Exception):\n        work(prep())"},
	{"nested call that cannot fail", "py", "T626", "clear", "with pytest.raises(Exception):\n        work(plain(1))"},
	{"nested call that is not known", "py", "T626", "unknown", "with pytest.raises(Exception):\n        work(other())"},
	{"one of the calls stands before", "py", "T626", "clear", "y = prep()\n    with pytest.raises(Exception):\n        work(y)"},
	{"two helpers in turn", "py", "T627", "match", "with pytest.raises(ValueError):\n        prep()\n        work(1)"},
	{"one helper", "py", "T627", "clear", "with pytest.raises(ValueError):\n        work(1)"},
	{"a helper that leads to one that fails", "py", "T627", "unknown", "with pytest.raises(KeyError):\n        shop.load(1)\n        wraps(1)"},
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
	{"single call with two failure exits", "py", "T626", "match", "with pytest.raises(Exception):\n        shop.both(1)"},
	{"single call with two failure exits and unresolved call", "py", "T626", "match", "with pytest.raises(Exception):\n        shop.both(1)\n        other()"},
	{"single call with two failure exits, narrow type", "py", "T626", "clear", "with pytest.raises(ValueError):\n        shop.both(1)"},

	// A result of the code under test decides whether it is checked.
	{"returns on a result", "go", "T623", "match", "x := Price(3)\n\tif x == 0 {\n\t\treturn\n\t}\n\tif x != 6 {\n\t\tt.Fatal()\n\t}"},
	{"fails before it returns", "go", "T623", "clear", "x := Price(3)\n\tif x == 0 {\n\t\tt.Error()\n\t\treturn\n\t}\n\tif x != 6 {\n\t\tt.Fatal()\n\t}"},
	{"checks another result", "go", "T623", "clear", "x := Price(3)\n\tif x == 0 {\n\t\treturn\n\t}\n\tif Price(4) != 8 {\n\t\tt.Fatal()\n\t}"},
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

	// A comparison that only decides whether something is written.
	{"or writes", "py", "T408", "match", "shop.price(60) == 120 or shop.note('wrong')"},
	{"and writes", "py", "T408", "match", "shop.price(60) != 120 and shop.note('wrong')"},
	{"or fails", "py", "T408", "clear", "shop.price(60) == 120 or pytest.fail('wrong')"},
	{"or throws", "py", "T408", "clear", "shop.price(60) == 120 or shop.refuse('wrong')"},
	{"or something that is not known", "py", "T408", "unknown", "shop.price(60) == 120 or other('wrong')"},
	{"a constant of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.TOP == 3"},
	{"a constant of production, used later", "py", "T408", "clear", "ok = shop.TOP == 3\n    assert ok"},
	{"a constant in a class of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.Cart.LIMIT == 4"},
	{"a constant in a class of production, asserted", "py", "T408", "clear", "assert shop.price(1) == 2\n    assert shop.Cart.LIMIT == 4"},
	{"a constant in a class of the test", "py", "T408", "clear", "assert shop.price(1) == 2\n    Own.LIMIT == 4"},
	{"a constant in a class that no source shows", "py", "T408", "unknown", "assert shop.price(1) == 2\n    other.LIMIT == 4"},
	{"a constant that comes with the language", "py", "T408", "clear", "import math\n    assert shop.price(1) == 2\n    math.pi == 3"},
	{"an enum of production", "py", "T408", "match", "assert shop.price(1) == 2\n    shop.Color.RED == 1"},
	{"a field of a variable of production", "go", "T408", "match", "if Defaults.Size != 4 {\n\t\tt.Log(\"wrong\")\n\t}"},
	{"a field of a variable of production, checked", "go", "T408", "clear", "if Defaults.Size != 4 {\n\t\tt.Error(\"wrong\")\n\t}"},
	{"a field of a variable of the test", "go", "T408", "clear", "own := Options{Size: 4}\n\tif own.Size != 4 {\n\t\tt.Log(\"wrong\")\n\t}"},
	{"two written constants", "py", "T408", "clear", "assert shop.price(1) == 2\n    3 == 3"},

	// A function that reads the value of a check later.
	{"nothing reads it", "py", "T307", "match", "out = other('alpha')\n    assert 'alpha' in out"},
	{"a function that is called rejects the input", "py", "T307", "clear", "fn = lambda: out\n    out = other('alpha')\n    assert 'alpha' in out\n    assert fn() == 'alpha!'"},
	{"a function that is called accepts the input", "py", "T307", "match", "fn = lambda: out\n    out = other('alpha')\n    assert 'alpha' in out\n    assert fn() == 'alpha'"},
	{"a function that other code gets", "py", "T307", "unknown", "out = other('alpha')\n    assert 'alpha' in out\n    other(lambda: out)"},

	// A double for a name outside the project, which another root can give to the
	// module of the test.
	{"a double for the module", "py", "T609", "match", "with patch('shop.price', return_value=2):\n        assert shop.price(1) == 2"},
	{"a double for the module from another root", "py", "T609", "unknown", "with patch('src.shop.price', return_value=2):\n        assert shop.price(1) == 2"},
	{"a double for something else from another root", "py", "T609", "clear", "with patch('src.shop.load', return_value=2):\n        assert shop.price(1) == 2"},
	{"a double from another root that ended", "py", "T609", "clear", "with patch('src.shop.price', return_value=2):\n        pass\n    assert shop.price(1) == 2"},

	// Only what the source shows to be possible is certain.
	{"loop over the arguments", "py", "T621", "match", "import sys\n    for x in sys.argv[1:]:\n        assert x == 'a'"},
	{"loop over the name of the program", "py", "T621", "unknown", "import sys\n    for x in sys.argv[:1]:\n        assert x == 'a'"},
	{"loop over a written list", "py", "T621", "clear", "for x in ['a']:\n        assert x == 'a'"},
	{"loop over a call that is not known", "py", "T621", "unknown", "for x in other(1):\n        assert x == 'a'"},
	{"loop over a name that nothing declares", "py", "T621", "unknown", "for x in missing:\n        assert x == 'a'"},
	{"loop over a method of the arguments", "py", "T621", "unknown", "import sys\n    for x in sys.argv[1:].rest():\n        assert x == 'a'"},

	// A check that only code outside the source lets run may never run.
	{"left by a condition that no source shows", "py", "T409", "unknown", "if other(1):\n        return\n    assert shop.price(1) == 2"},
	{"left by the environment", "py", "T409", "clear", "import os\n    if os.environ.get('CI'):\n        return\n    assert shop.price(1) == 2"},
	{"left by the environment and what no source shows", "py", "T409", "unknown", "import os\n    if os.environ.get('CI') and other(1):\n        assert shop.price(1) == 2"},
	{"in some rounds of a loop", "py", "T409", "clear", "for x in ['a', 'b']:\n        if x == 'b':\n            assert shop.price(1) == 2"},
	{"after a condition that leaves nothing", "py", "T409", "clear", "if other(1):\n        shop.price(2)\n    assert shop.price(1) == 2"},
	{"after a condition that skips", "py", "T409", "unknown", "import pytest\n    if other(1):\n        pytest.skip()\n    assert shop.price(1) == 2"},
	{"after a condition inside another", "py", "T409", "unknown", "if other(1):\n        if other(2):\n            shop.price(2)\n        assert shop.price(1) == 2"},
	{"after two of three ways", "py", "T409", "unknown", "if other(1):\n        shop.price(2)\n    elif other(2):\n        shop.price(3)\n    else:\n        return\n    assert shop.price(1) == 2"},
	{"left by a condition of two parts", "py", "T409", "unknown", "if not (other(1) and other(2)):\n        return\n    assert shop.price(1) == 2"},
	{"after a call that must throw", "py", "T409", "unknown", "try:\n        other(1)\n        return\n    except Exception:\n        pass\n    assert shop.price(1) == 2"},
	{"after a call that may throw", "py", "T409", "clear", "try:\n        other(1)\n    except Exception:\n        pass\n    assert shop.price(1) == 2"},
	{"in a loop that counts", "go", "T409", "clear", "for i := 0; i < 3; i++ {\n\t\tif Name(\"red\") != \"red\" {\n\t\t\tt.Fatal()\n\t\t}\n\t}"},
	{"in a loop that counts to what no source shows", "go", "T409", "unknown", "for i := 0; i < limit(); i++ {\n\t\tif Name(\"red\") != \"red\" {\n\t\t\tt.Fatal()\n\t\t}\n\t}"},

	// Two conditions of one check are two checks.
	{"two parts of a text", "py", "T307", "match", "out = shop.label('alpha')\n    assert 'alpha' in out and 'al' in out"},
	{"a part that the input does not have", "py", "T307", "clear", "out = shop.label('alpha')\n    assert 'alpha' in out and 'beta' in out"},
	{"one of two parts", "py", "T307", "unknown", "out = shop.label('alpha')\n    assert 'alpha' in out or 'beta' in out"},
	{"fails without one of two parts", "go", "T307", "match", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") || !strings.Contains(text, \"re\") {\n\t\tt.Fatal()\n\t}"},
	{"fails without a part that the input does not have", "go", "T307", "clear", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") || !strings.Contains(text, \"red!\") {\n\t\tt.Fatal()\n\t}"},
	{"fails without both parts", "go", "T307", "unknown", "text := Name(\"red\")\n\tif !strings.Contains(text, \"red\") && !strings.Contains(text, \"re\") {\n\t\tt.Fatal()\n\t}"},
	{"a function that nothing declares", "go", "T307", "unknown", "if !strings.Contains(render(\"red\"), \"re\") {\n\t\tt.Fatal()\n\t}"},

	{"runs only", "py", "T702", "match", "shop.price(1)"},
	{"a pair that a call gives", "py", "T702", "unknown", "a, b = shop.price(1)"},
	{"a pair that is written", "py", "T702", "match", "a, b = shop.price(1), 2"},
	{"a part of what a call gives", "py", "T702", "unknown", "for a, b in [shop.price(1)]:\n        pass"},

	{"state of an object", "py", "T702", "clear", "c = shop.Cart()\n    c.add(2)\n    assert c.total() == 1"},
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
			want := strings.Fields(c.want)
			if got, detail, r := answer(plan, pair{Surface: c.surface, Rule: c.rule}, &pairCase{Expect: want, files: c.files()}); !slices.Contains(want, got) {
				t.Errorf("got %s, want %s: %s [%s]\n%s", got, c.want, detail, r.reasons(), c.source)
			}
		})
	}
}
