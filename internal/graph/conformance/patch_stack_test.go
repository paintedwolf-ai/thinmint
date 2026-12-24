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
