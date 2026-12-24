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
				checked := g.Checks[0].Operands[0].Origin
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
				got := ""
				switch {
				case possible && answered == nil:
					got = "open"
				case answered != nil && !possible && checked.Configuration != nil && checked.Configuration.Span == answered.Span:
					got = "other"
				case answered == nil && checked.Production && checked.Target != "":
					got = "original"
				case answered == nil && checked.Line < g.Checks[0].Line:
					got = "assigned"
				}
				if got != tc.want {
					t.Fatalf("checked %s at %d, want %s", got, checked.Line, tc.want)
				}
			})
		}
	}
}
