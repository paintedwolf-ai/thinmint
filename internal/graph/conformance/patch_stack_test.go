package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestPatchStackLifetime(t *testing.T) {
	const start = "monkeypatch.setattr(shop, 'price', Mock(return_value=7))"
	const configure = "mocker.patch('shop.price', return_value=7)"
	const local = `@pytest.fixture
def monkeypatch(monkeypatch):
    monkeypatch.setattr(shop, 'price', Mock(return_value=7))
    with pytest.MonkeyPatch.context() as inner:
        yield inner

`
	for _, tc := range []struct {
		name, provider, patch, parameter, action string
		active                                   bool
	}{
		{"independent context", "monkeypatch", start, "monkeypatch", "with monkeypatch.context() as other:\n        other.undo()", true},
		{"same fixture", "monkeypatch", start, "monkeypatch", "monkeypatch.undo()", false},
		{"still active", "monkeypatch", start, "monkeypatch", "pass", true},
		{"same mocker", "mocker", configure, "mocker", "mocker.stopall()", false},
		{"different mocker", "mocker", configure, "class_mocker", "class_mocker.stopall()", true},
		{"overridden fixture", "", local, "monkeypatch", "monkeypatch.undo()", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := tc.patch
			if tc.provider != "" {
				setup = "@pytest.fixture(autouse=True)\ndef install(" + tc.provider + "):\n    " + tc.patch + "\n    yield\n\n"
			}
			files := map[string]string{
				"shop.py":      "def price(n):\n    return n + 1\n",
				"test_shop.py": "import pytest, shop\nfrom unittest.mock import Mock\n" + setup + "def test_price(" + tc.parameter + "):\n    " + tc.action + "\n    assert shop.price(6) == 7\n",
			}
			g := lowered(t, files)
			if g.Failed() || len(g.Checks) != 1 || len(g.Unknowns) != 0 {
				t.Fatalf("checks=%d unknowns=%v", len(g.Checks), g.Unknowns)
			}
			var patch *graph.Replacement
			var call *graph.Operation
			for _, op := range g.Operations {
				if op.Replacement != nil {
					patch = op.Replacement
				}
				if op.Production && op.Target != "" {
					call = op
				}
			}
			if patch == nil || call == nil || slices.Contains(patch.Possible, call) {
				t.Fatal("expected a patch and a resolved production call")
			}
			if answered := slices.Contains(patch.Answered, call); answered != tc.active {
				t.Fatalf("patch supplied answer = %v, want %v", answered, tc.active)
			}
		})
	}
}

// Repeating undo consumes only registrations made since the preceding undo.
func TestRepeatUndo(t *testing.T) {
	const setup = "monkeypatch.setattr(shop, 'price', Mock(return_value=3))"
	const assign = "shop.price = lambda n: str(n)\n    monkeypatch.undo()\n    assert shop.price(6) == "
	const patch = "with patch('shop.price', return_value=9):\n        "
	const second = "monkeypatch.undo()\n    "
	for _, tc := range []struct{ name, body, want string }{
		{"pending write", assign + "7", "original"},
		{"later write", second + assign + "'6'", "assigned"},
		{"independent stack", second + patch + "monkeypatch.undo()\n        assert shop.price(6) == 9", "other"},
		{"new registration", second + setup + "\n    monkeypatch.undo()\n    assert shop.price(6) == 7", "original"},
		{"nested", second + patch + setup + "\n        monkeypatch.undo()\n        assert shop.price(6) == 9", "other"},
		{"reinstall", "saved = shop.price\n    " + second + "monkeypatch.setattr(shop, 'price', saved)\n    assert shop.price(6) == 3", "reinstalled"},
		{"conditional undo", "if FLAG:\n        monkeypatch.undo()\n    " + second + "assert shop.price(6) == 7", "original"},
		{"conditional", "if FLAG:\n        monkeypatch.undo()\n    " + patch + "monkeypatch.undo()\n        assert shop.price(6) > 5", "open"},
	} {
		for scope, src := range map[string]string{
			"fixture": "@pytest.fixture(autouse=True)\ndef install(monkeypatch):\n    " + setup + "\n    yield\n\ndef test_price(monkeypatch):\n    ",
			"direct":  "def test_price(monkeypatch):\n    " + setup + "\n    ",
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"shop.py":      "def price(n):\n    return n + 1\n",
					"test_shop.py": "import pytest, shop\nfrom unittest.mock import Mock, patch\nfrom settings import FLAG\n" + src + tc.body + "\n",
				})
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
					t.Fatal("missing check")
				}
				result := g.Checks[0].Operands[0]
				checked := result.Origin
				if checked == nil {
					t.Fatal("missing checked operation")
				}
				var answered *graph.Operation
				var possible bool
				for _, op := range g.Operations {
					if r := op.Replacement; r != nil {
						possible = possible || slices.Contains(r.Possible, checked)
						if slices.Contains(r.Answered, checked) {
							if answered != nil {
								t.Fatal("two patches supplied the same call")
							}
							answered = op
						}
					}
				}
				if possible != (tc.want == "open") || (answered != nil) != (tc.want == "other" || tc.want == "reinstalled") {
					t.Fatalf("replacement possible=%t answered=%t, want %s", possible, answered != nil, tc.want)
				}
				switch tc.want {
				case "original":
					if !checked.Production || checked.Target == "" {
						t.Fatal("original call was not restored")
					}
				case "assigned":
					if checked.Production || checked.Line >= g.Checks[0].Line {
						t.Fatal("lost the conversion in the assigned function")
					}
				case "reinstalled":
					if answered.Line != checked.Line-1 {
						t.Fatal("the first registration was already consumed")
					}
				case "other":
					if !slices.ContainsFunc(result.Deps, func(v *graph.Value) bool {
						return v != nil && v.Raw == "9" && v.Line == answered.Line
					}) {
						t.Fatal("answer did not come from the independent patch")
					}
				}
			})
		}
	}
}

// A saved binding may already be conditional. Neither alternative comes
// from the temporary patch, even when a later call cannot be resolved.
func TestUndoRestoresAlternatives(t *testing.T) {
	g := lowered(t, map[string]string{
		"shop.py": "def price(n):\n    return n+1\ndef left(n):\n    return n+2\ndef right(n):\n    return n+3\n",
		"test_shop.py": `import shop
from settings import FLAG
from unittest.mock import Mock

def test_price(monkeypatch):
    if FLAG:
        shop.price = shop.left
    else:
        shop.price = shop.right
    assert shop.price is not None
    monkeypatch.setattr(shop, "price", Mock(return_value=3))
    monkeypatch.undo()
    assert shop.price is not None
    assert shop.price(6) > 0
`,
	})
	if g.Failed() || len(g.Checks) != 3 {
		t.Fatal("missing checks")
	}
	prior, restored := g.Checks[0].Operands[0], g.Checks[1].Operands[0]
	if prior != restored || len(prior.Deps) != 2 {
		t.Fatal("expected both alternatives of the original binding")
	}
	call := g.Checks[2].Operands[0].Origin
	if call == nil {
		t.Fatal("missing call")
	}
	for _, op := range g.Operations {
		if r := op.Replacement; r != nil {
			if slices.Contains(r.Possible, call) || slices.Contains(r.Answered, call) {
				t.Fatal("ended patch attributed to restored call")
			}
			return
		}
	}
	t.Fatal("missing patch")
}

func TestRestoredPatchAnswers(t *testing.T) {
	const install = "monkeypatch.setattr(shop, 'price', Mock(return_value=3))"
	const undo = "monkeypatch.undo()"
	const context = "with patch('shop.price', return_value=9):\n        "
	for _, tc := range []struct{ name, body, want string }{
		{"context restores first", install + "\n    " + context + undo, "3"},
		{"repeat after restoration", install + "\n    " + context + undo + "\n    " + undo, "3"},
		{"undo restores first", context + install + "\n    " + undo, "9"},
		{"last installed undone first", context + install + "\n        " + undo, "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"shop.py":      "def price(n):\n    return n + 1\n",
				"test_shop.py": "import shop\nfrom unittest.mock import Mock, patch\ndef test_price(monkeypatch):\n    " + tc.body + "\n    assert shop.price(6) == " + tc.want + "\n",
			})
			if g.Failed() || len(g.Checks) != 1 || len(g.Unknowns) != 0 || len(g.Checks[0].Operands) == 0 {
				t.Fatal("expected a resolved check")
			}
			result := g.Checks[0].Operands[0]
			if result.Origin == nil || !result.Origin.Production {
				t.Fatal("missing call to the patched target")
			}
			patches := 0
			for _, op := range g.Operations {
				if r := op.Replacement; r != nil {
					patches++
					want := tc.want != "7" && op.Line == 4
					if slices.Contains(r.Possible, result.Origin) || slices.Contains(r.Answered, result.Origin) != want {
						t.Fatalf("wrong attribution for patch at line %d", op.Line)
					}
					if want && !slices.ContainsFunc(result.Deps, func(v *graph.Value) bool {
						return v != nil && v.Line == op.Line && v.Raw == tc.want
					}) {
						t.Fatal("missing first patch's configured value")
					}
				}
			}
			if patches != 2 {
				t.Fatalf("got %d registrations, want both", patches)
			}
		})
	}
}
